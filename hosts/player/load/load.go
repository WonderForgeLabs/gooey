// Package load builds a markup-only .gooey document the way the player
// runs it: with Gooey's built-in namespaces granted and the page's own
// <x:Property> declarations as its state. It has no WebAssembly in it, so
// it tests natively.
package load

import (
	"io/fs"

	"github.com/WonderForgeLabs/gooey"
	envhandlers "github.com/WonderForgeLabs/gooey/handlers/env"
	fshandlers "github.com/WonderForgeLabs/gooey/handlers/fs"
	nethandlers "github.com/WonderForgeLabs/gooey/handlers/net"
	sethandlers "github.com/WonderForgeLabs/gooey/handlers/sets"
	strhandlers "github.com/WonderForgeLabs/gooey/handlers/str"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
)

// Document reads name from fsys and returns it as an app's content, with
// the context it builds against.
//
// A top-level page has no instantiation site to give its <x:Property>
// declarations values, so Document makes one handle per declaration
// (Declaration.AbsentValue, which carries the Default) and puts it in
// Context.Values. Those handles are the document's whole state: a
// TextBox bound to {{.Who}} writes the same property a Text reading
// {{.Who}} shows.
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
// through; nil loads none. Nothing reads it until plan Task 3.
func Document(fsys fs.FS, name string, disp *gooey.Dispatcher, host packs.Host) (gooey.Content, *markup.Context, error) {
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, nil, err
	}
	decls, err := markup.Declarations(src)
	if err != nil {
		return nil, nil, err
	}
	values := make(map[string]any, len(decls))
	for _, d := range decls {
		v, err := d.AbsentValue()
		if err != nil {
			return nil, nil, err
		}
		values[d.Name] = v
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

	ctx := &markup.Context{Values: values, Dispatcher: disp}
	return markup.Page(fsys, name, ctx), ctx, nil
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
