// Package load builds a markup-only .gooey document the way the player
// runs it: with Gooey's built-in namespaces granted and the page's own
// <x:Property> declarations as its state. It has no WebAssembly in it, so
// it tests natively.
package load

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	envhandlers "github.com/WonderForgeLabs/gooey/handlers/env"
	fshandlers "github.com/WonderForgeLabs/gooey/handlers/fs"
	nethandlers "github.com/WonderForgeLabs/gooey/handlers/net"
	sethandlers "github.com/WonderForgeLabs/gooey/handlers/sets"
	strhandlers "github.com/WonderForgeLabs/gooey/handlers/str"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/render"
)

// Document reads name from fsys and returns it as an app's content, with
// the context it builds against.
//
// A top-level page has no instantiation site to give its <x:Property>
// declarations values, so Document makes one handle per declaration
// (Declaration.AbsentValue, which carries the Default) and puts it in
// Context.Values. Those handles are the document's whole state: a
// TextBox bound to {{.Who}} writes the same property a Text reading
// {{.Who}} shows. A build of the page after an edit declares it again: a
// property with the Type it had keeps its handle, and so its value; any
// other gets a new one, and what the page no longer declares is gone.
//
// The grants are the str, sets and env value namespaces (env with no
// names granted), the fs handler namespace rooted at fsys, which is the
// read-only boundary for every path the page names, and the net handler
// namespace. The player has no network (no host import gives it one), so
// a net call fails when it runs, with net's own "ERROR: …" result, and a
// page that declares net still loads
// (docs/specs/2026-12-21-gooey-runner-design.md §4.1). Every
// registration is process-wide, and the player's process runs one
// document, so they are its grants alone.
//
// disp is the Dispatcher handler results come back through; a document
// that uses fs: fails to load without one. A caller whose Dispatcher is
// made later (gooey.App's) sets the returned Context's Dispatcher before
// the content is built.
//
// host is the gooey:host/packs the document's WASM packages load
// through; nil loads none. In order (docs/specs/2026-12-21-gooey-packs-wasm.md
// §8.4), Document removes the providers the previous call registered for
// WASM packages, registers the natives, reads the page's
// <Gooey.Packages> and runs packs.Register, whose refusal of a native Id
// comes before any load, and puts what the host loaded this run in
// Context.LoadedPackages. The content's every build, a reload's
// included, reads the block again and runs packs.Register on it before
// it builds, so a reloaded page reaches the packages it declares and no
// others, as a fresh load of it would (§8.4).
func Document(fsys fs.FS, name string, disp *gooey.Dispatcher, host packs.Host) (gooey.Content, *markup.Context, error) {
	packs.Forget()
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, nil, err
	}
	values, types, err := declare(src, nil, nil)
	if err != nil {
		return nil, nil, err
	}

	// Process-wide, and each call replaces the last call's grants (the fs
	// root among them). That is right for the player, which runs one
	// document per process; this package's tests rely on running serially
	// (no t.Parallel) for the same reason.
	markup.RegisterValues(strhandlers.URI, strhandlers.New())
	markup.RegisterValues(sethandlers.URI, sethandlers.New())
	markup.RegisterValues(envhandlers.URI, envhandlers.New())
	markup.RegisterHandlers(fshandlers.URI, fshandlers.New(fsys))
	markup.RegisterHandlers(nethandlers.URI, nethandlers.New())

	pkgs, err := markup.Packages(src)
	if err != nil {
		return nil, nil, err
	}
	ctx := &markup.Context{Values: values, Dispatcher: disp}
	p := &page{Content: markup.Page(fsys, name, ctx), fsys: fsys, name: name, host: host, ctx: ctx, types: types}
	strict, err := markup.PackagesStrict(src)
	if err != nil {
		return nil, nil, err
	}
	if err := p.load(pkgs, strict); err != nil {
		return nil, nil, err
	}
	return p, ctx, nil
}

// declare is Context.Values for the page src, and the Type of each property
// it declares, when values and types were those before: a property that is
// declared with the Type it had keeps its handle, one that is not declared
// any more is left out, and what the caller of Document put into the
// Context stays.
func declare(src []byte, values map[string]any, types map[string]string) (map[string]any, map[string]string, error) {
	decls, err := markup.Declarations(src)
	if err != nil {
		return nil, nil, err
	}
	next := make(map[string]any, len(values)+len(decls))
	for name, h := range values {
		if _, ok := types[name]; !ok {
			next[name] = h
		}
	}
	now := make(map[string]string, len(decls))
	for _, d := range decls {
		h := values[d.Name]
		if was, ok := types[d.Name]; !ok || was != d.Type {
			if h, err = d.AbsentValue(); err != nil {
				return nil, nil, err
			}
		}
		next[d.Name], now[d.Name] = h, d.Type
	}
	return next, now, nil
}

// page is markup.Page (whose Watch it keeps) with the page's properties
// declared and its packages registered before each build.
type page struct {
	gooey.Content
	fsys fs.FS
	name string
	host packs.Host
	ctx  *markup.Context
	// built is the <Gooey.Packages> of the last page that built: the
	// packages the screen still up reaches.
	built []markup.PackageDecl
	// types is the Type of each property that page declares.
	types map[string]string
}

// Build reads the page once, registers the packages its
// <Gooey.Packages> declares (register), declares its properties (declare)
// and builds it from the same bytes, clearing Context.Named and
// Context.Declared first as markup.Page's build does. When the
// registration or the build fails, it registers the last built page's
// packages again (restore) and puts its properties and names back: the App
// keeps that page's tree on screen, and a row an ItemsView realizes later
// resolves its providers and its paths then.
func (p *page) Build() (gooey.Component, error) {
	src, err := fs.ReadFile(p.fsys, p.name)
	if err != nil {
		return nil, err
	}
	pkgs, err := markup.Packages(src)
	if err != nil {
		return nil, err
	}
	strict, err := markup.PackagesStrict(src)
	if err != nil {
		return nil, err
	}
	values, types, err := declare(src, p.ctx.Values, p.types)
	if err != nil {
		return nil, err
	}
	if err := p.load(pkgs, strict); err != nil {
		return nil, p.restore(err)
	}
	before := *p.ctx
	p.ctx.Values = values
	p.ctx.Named = map[string]gooey.Component{}
	p.ctx.Declared = nil
	root, err := markup.Load(pinned{FS: p.fsys, name: p.name, data: src}, p.name, p.ctx)
	if err != nil {
		p.ctx.Values, p.ctx.Named, p.ctx.Declared = before.Values, before.Named, before.Declared
		return nil, p.restore(err)
	}
	p.built, p.types = pkgs, types
	return root, nil
}

// load is register, after packs.Strict for a page that asks for it.
func (p *page) load(pkgs []markup.PackageDecl, strict bool) error {
	if strict {
		if err := packs.Strict(p.host); err != nil {
			return err
		}
	}
	return p.register(pkgs)
}

// register runs packs.Register on pkgs, which first forgets every
// package provider and then registers those pkgs declares, and puts what
// the host loaded this run in Context.LoadedPackages.
func (p *page) register(pkgs []markup.PackageDecl) error {
	loaded, err := packs.Register(p.host, path.Dir(p.name), pkgs)
	if err != nil {
		return err
	}
	p.ctx.LoadedPackages = loaded
	return nil
}

// restore registers the last built page's packages again and returns
// err. The host loaded each of them this run, as declared, so Register
// loads nothing and refuses none of them.
func (p *page) restore(err error) error {
	if rerr := p.register(p.built); rerr != nil {
		return errors.Join(err, rerr)
	}
	return err
}

// pinned is an fs.FS that reads name as data and every other file from
// the FS it wraps, so a build parses the bytes its packages were read
// from.
type pinned struct {
	fs.FS
	name string
	data []byte
}

func (p pinned) ReadFile(name string) ([]byte, error) {
	if name == p.name {
		return slices.Clone(p.data), nil
	}
	return fs.ReadFile(p.FS, name)
}

// Snapshot builds the document, composes one cols×rows frame and returns
// its rows, each right-trimmed and with its controls escaped
// (packs.EscapeControls), joined by newlines with a final newline. host
// is as for Document. It is what the player's --snapshot prints, so a
// page through WASM can be compared with the same page natively; the
// escaping keeps a pack's result from putting a control on the terminal
// that stdout may be.
func Snapshot(fsys fs.FS, name string, host packs.Host, cols, rows int) (string, error) {
	content, _, err := Document(fsys, name, gooey.NewDispatcher(), host)
	if err != nil {
		return "", err
	}
	root, err := content.Build()
	if err != nil {
		return "", err
	}
	comp := gooey.NewComposer(root, cols, rows)
	comp.Frame()
	var b strings.Builder
	for y := range rows {
		b.WriteString(packs.EscapeControls(strings.TrimRight(render.RowText(comp.Cells(), y), " ")))
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// ParseSize reads --snapshot's COLSxROWS, each from 1 to 1000.
func ParseSize(s string) (cols, rows int, err error) {
	c, r, ok := strings.Cut(s, "x")
	cols, okc := sizePart(c)
	rows, okr := sizePart(r)
	if !ok || !okc || !okr {
		return 0, 0, fmt.Errorf("--snapshot %q: want COLSxROWS, each from 1 to 1000", s)
	}
	return cols, rows, nil
}

// sizePart reads one side of COLSxROWS: decimal digits only, from 1 to
// 1000.
func sizePart(s string) (int, bool) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1 && n <= 1000
}

// Wants is what the document asks that its packages be allowed
// (markup.PackageWants), for the host to ask the person who opened it
// (docs/specs/2026-12-24-gooey-pack-grants.md §5): a JSON array of
// {"digest", "access"}, in document order, with a final newline. It loads
// nothing.
func Wants(fsys fs.FS, name string) ([]byte, error) {
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	wants, err := markup.PackageWants(src)
	if err != nil {
		return nil, err
	}
	type want struct {
		Digest string `json:"digest"`
		Access string `json:"access"`
	}
	out := make([]want, len(wants))
	for i, w := range wants {
		out[i] = want{w.Digest, w.Access}
	}
	b, err := json.Marshal(out)
	return append(b, '\n'), err
}

// Packages is the document's WASM packages, for a host that serves them and
// draws nothing (docs/functions.md): a JSON object of "strict", whether the
// page asks for strict mode, and "packages", an array of {"id", "source",
// "digest"} in document order, with a final newline. A package of Gooey's own
// is not there: it is part of the player. It loads nothing.
func Packages(fsys fs.FS, name string) ([]byte, error) {
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	decls, err := markup.Packages(src)
	if err != nil {
		return nil, err
	}
	strict, err := markup.PackagesStrict(src)
	if err != nil {
		return nil, err
	}
	type pack struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		Digest string `json:"digest"`
	}
	out := struct {
		Strict   bool   `json:"strict"`
		Packages []pack `json:"packages"`
	}{strict, []pack{}}
	for _, d := range decls {
		if d.Mode == "wasm" {
			out.Packages = append(out.Packages, pack{d.ID, d.Source, d.Digest})
		}
	}
	b, err := json.Marshal(out)
	return append(b, '\n'), err
}

// Check builds the document once, with no terminal, and returns the
// error loading it gives: bad markup, an undeclared or ungranted
// namespace, a binding to a name the page does not declare. host is as
// for Document.
func Check(fsys fs.FS, name string, host packs.Host) error {
	content, _, err := Document(fsys, name, gooey.NewDispatcher(), host)
	if err != nil {
		return err
	}
	_, err = content.Build()
	return err
}
