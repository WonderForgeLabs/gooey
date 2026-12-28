package serve

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
)

// These are the control plane's markup verbs (package control: Validate,
// SwapMarkup, PatchMarkup) for a served surface. control.Service needs a
// running gooey.App and its Composer; a session has neither. The rules
// differ where a served surface does: what a verb is given passes what Open
// asks of the host's own markup, so it reaches the role set, the serve
// commands and the capabilities of the client's hello, and nothing more.
//
// Whoever may call them may say anything to the person who looks at the
// surface, and may bind any of its commands to any button. A host that
// passes them on decides who that is.

// Markup returns the markup the session shows now.
func (s *Session) Markup() []byte {
	var src []byte
	s.run(func() { src = bytes.Clone(s.src) })
	return src
}

// ValidateMarkup reports why SwapMarkup would refuse src, or nil. It
// changes nothing.
func (s *Session) ValidateMarkup(src []byte) error {
	err := checkNamespaces(src, s.hello, s.cfg)
	if err != nil {
		return err
	}
	if rerr := s.run(func() { _, err = s.build(src) }); rerr != nil {
		return rerr
	}
	return err
}

// SwapMarkup replaces what the surface shows with new markup, and returns
// what that did to the tree, as SetValues does. The values stay, and with
// them what a person typed. A capability request that waits for its answer
// is dropped, because what asked for it is gone.
//
// src has to pass what Open asks of a surface's markup. If it does not, the
// error says why, and the session is as it was.
func (s *Session) SwapMarkup(src []byte) (Result, error) {
	return s.reshape(func([]byte) ([]byte, error) { return src, nil })
}

// PatchMarkup replaces the one element that has the Name name, an element of
// an ItemTemplate included. src is rooted at <Gooey> with one child, which
// has that same Name: the name is the address, and has to survive. Layout
// attributes that the child does not state (Width, Grid.Col, Visibility, …)
// stay as they were, as they are its parent's business. The rest is as with
// SwapMarkup.
func (s *Session) PatchMarkup(name string, src []byte) (Result, error) {
	return s.reshape(func(page []byte) ([]byte, error) { return patch(page, name, src) })
}

func (s *Session) reshape(edit func(page []byte) ([]byte, error)) (Result, error) {
	var res Result
	var err error
	if rerr := s.run(func() {
		res.Revision = s.rev
		var src []byte
		if src, err = edit(s.src); err != nil {
			return
		}
		if err = checkNamespaces(src, s.hello, s.cfg); err != nil {
			return
		}
		s.settle()
		var b built
		if b, err = s.build(src); err != nil {
			return
		}
		s.show(src, b)
		s.requests = nil
		clear(s.pending)
		res = s.commit()
	}); rerr != nil {
		return Result{}, rerr
	}
	return res, err
}

// built is a document on handles of its own.
type built struct {
	root    gooey.Component
	names   map[gooey.Component]string
	handles map[string]any
}

// build checks src and builds it over the session's values as they are now.
// Its handles are new ones, so that nothing of the tree it may replace is
// kept alive by them.
func (s *Session) build(src []byte) (built, error) { return s.buildOver(src, s.values()) }

func (s *Session) buildOver(src []byte, vals map[string]any) (built, error) {
	ctx, _, err := s.context(vals)
	if err != nil {
		return built{}, err
	}
	if err := Validate(src, s.kind, ctx); err != nil {
		return built{}, err
	}
	// A context that Validate has not built with, so that its handles are
	// those the tree binds.
	ctx, handles, err := s.context(vals)
	if err != nil {
		return built{}, err
	}
	root, err := markup.Build(src, ctx)
	if err != nil {
		return built{}, err
	}
	names := make(map[gooey.Component]string, len(ctx.Named))
	for n, c := range ctx.Named {
		names[c] = n
	}
	return built{root, names, handles}, nil
}

// show makes b, built from src, what the session holds. The tree sent is
// the caller's to bring up to date.
func (s *Session) show(src []byte, b built) {
	s.src = bytes.Clone(src)
	s.root, s.names, s.handles = b.root, b.names, b.handles
}

// parentsAttributes are the undotted layout attributes that a patch keeps
// (control.PatchMarkup keeps the same). A dotted one, Grid.Col say, is always
// the parent's.
var parentsAttributes = []string{"Width", "Height", "Margin", "HAlign", "VAlign", "Visibility"}

// patch returns page with its element name replaced by the one child of
// src's <Gooey>.
func patch(page []byte, name string, src []byte) ([]byte, error) {
	if name == "" {
		return nil, refuse("serve: a patch needs the Name of the element it replaces")
	}
	old, err := elementIn(page, func(depth int, el xml.StartElement) bool { return depth > 0 && attr(el, "Name") == name })
	if errors.Is(err, io.EOF) {
		return nil, refuse("serve: no element has the Name %q", name)
	} else if err != nil {
		return nil, err
	}
	fresh, err := elementIn(src, func(depth int, _ xml.StartElement) bool { return depth == 1 })
	if errors.Is(err, io.EOF) {
		return nil, refuse("serve: a patch is rooted at <Gooey> with one child, the element that takes the place of %q", name)
	} else if err != nil {
		return nil, err
	}
	if fresh.siblings {
		return nil, refuse("serve: a patch has one element under <Gooey>, and this one has more")
	}
	if got := attr(fresh.el, "Name"); got != name {
		return nil, refuse("serve: the patch's element has the Name %q, and has to have that of the element it replaces, %q", got, name)
	}
	if err := sameNamespaces(page, src); err != nil {
		return nil, err
	}

	var keep bytes.Buffer
	for _, a := range old.el.Attr {
		k := a.Name.Local
		if a.Name.Space != "" || states(fresh.el, k) || !strings.Contains(k, ".") && !slices.Contains(parentsAttributes, k) {
			continue
		}
		keep.WriteString(" " + k + `="`)
		xml.EscapeText(&keep, []byte(a.Value))
		keep.WriteByte('"')
	}
	at := fresh.start + len("<") + len(fresh.el.Name.Local)
	if prefix := fresh.el.Name.Space; prefix != "" { // a raw token's space is its prefix
		at += len(prefix) + len(":")
	}
	return slices.Concat(page[:old.start], src[fresh.start:at], keep.Bytes(), src[at:fresh.end], page[old.end:]), nil
}

// element is where an element stands in a document's text.
type element struct {
	el         xml.StartElement
	start, end int
	// siblings says that another element follows it, under the same parent.
	siblings bool
}

// elementIn returns the first element that is says, which gets its depth: 0 for
// the root. The error is io.EOF when there is none.
func elementIn(src []byte, is func(depth int, el xml.StartElement) bool) (element, error) {
	dec := xml.NewDecoder(bytes.NewReader(src))
	var e element
	depth, at := 0, -1 // at is the depth of the element that was found
	for {
		start := int(dec.InputOffset())
		tok, err := dec.RawToken()
		if err != nil {
			if err == io.EOF && e.end > 0 {
				return e, nil
			}
			return e, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch {
			case at < 0 && is(depth, t):
				e.el, e.start, at = t.Copy(), start, depth
			case e.end > 0 && depth == at:
				e.siblings = true
			}
			depth++
		case xml.EndElement:
			depth--
			switch {
			case e.end == 0 && depth == at:
				e.end = int(dec.InputOffset())
			case e.end > 0 && depth < at:
				return e, nil
			}
		}
	}
}

func attr(el xml.StartElement, name string) string {
	for _, a := range el.Attr {
		if a.Name.Space == "" && a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// states says that el has the attribute, empty or not.
func states(el xml.StartElement, name string) bool {
	return slices.ContainsFunc(el.Attr, func(a xml.Attr) bool { return a.Name.Space == "" && a.Name.Local == name })
}

// sameNamespaces refuses a patch that uses a prefix the page does not have,
// or has for something else. Only the page's root declares them, so the
// patch's own declarations are not carried over.
func sameNamespaces(page, src []byte) error {
	has, err := markup.Namespaces(page)
	if err != nil {
		return err
	}
	wants, err := markup.Namespaces(src)
	if err != nil {
		return err
	}
	for _, prefix := range slices.Sorted(maps.Keys(wants)) {
		if has[prefix] != wants[prefix] {
			return refuse("serve: the patch declares xmlns:%s=%q, which the page does not; swap the whole markup to add a namespace", prefix, wants[prefix])
		}
	}
	return nil
}
