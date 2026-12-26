package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/render"
)

// openHandlerless is the shipped page with a document open that declares
// no namespace, wired as main() wires the running editor.
func openHandlerless(t *testing.T) (*editor, *gooey.Composer, string) {
	t.Helper()
	ed, c, _ := propsPane(t)
	ed.setDispatcher(gooey.NewDispatcher())
	root := workspaceFixture(t)
	file := filepath.Join(root, "plain.gooey")
	doc := "<Gooey>\n" +
		`  <Canvas Name="Root">` + "\n" +
		`    <Button Name="B" Content="go"/>` + "\n" +
		"  </Canvas>\n" +
		"</Gooey>\n"
	if err := os.WriteFile(file, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	ed.setWorkspace(root)
	ed.openWorkspaceFile("plain.gooey")
	if got := ed.status.Get(); !strings.HasPrefix(got, "✓") {
		t.Fatalf("the fixture does not build: %s", got)
	}
	c.Frame()
	return ed, c, file
}

// pressKeys dispatches keys at the page the way the terminal delivers them.
func pressKeys(c *gooey.Composer, evs ...input.KeyEvent) {
	for _, ev := range evs {
		c.Focus().Dispatch(ev)
		c.Frame()
	}
}

func typed(s string) []input.KeyEvent {
	var out []input.KeyEvent
	for _, r := range s {
		out = append(out, input.Rune(r))
	}
	return out
}

// TestAHandlerNamespaceIsDeclaredAndUsedFromThePane is #500 from the
// keyboard: declare a namespace on the document root, type a handler
// expression into a command row, save, and open the file again.
func TestAHandlerNamespaceIsDeclaredAndUsedFromThePane(t *testing.T) {
	const uri = "urn:gooey:test:500:pane"
	handlerNS(t, uri)
	ed, c, file := openHandlerless(t)
	enter := input.Named(input.KeyEnter)

	ed.setSelection(ed.doc())
	c.Frame()
	rowAt(t, ed, c, NamespaceRowName)
	c.Focus().SetFocus(ed.props.list)
	pressKeys(c, enter)
	if got := render.BufferText(c.Cells()); !strings.Contains(got, "granted: "+uri[:20]) {
		t.Errorf("the description does not name the granted URI:\n%s", got)
	}
	pressKeys(c, typed("t="+uri)...)
	pressKeys(c, enter)
	if got := ed.doc().Attrs["xmlns:t"]; got != uri {
		t.Fatalf("xmlns:t on the root = %q, want %q; status %q", got, uri, ed.status.Get())
	}

	ed.setSelection(ed.doc().Kids[0])
	c.Frame()
	rowAt(t, ed, c, "Click")
	// The way the description gives: out of the list, then e.
	pressKeys(c, enter)
	if got := render.BufferText(c.Cells()); !strings.Contains(got, "or esc, then e to type {{prefix:Func}}") {
		t.Errorf("the command row does not say how an expression is typed:\n%s", got)
	}
	pressKeys(c, input.Named(input.KeyEsc), input.Rune('e'))
	if ed.props.Mode() != editCaret {
		t.Fatalf("e on a command row opened %v, want the caret", ed.props.Mode())
	}
	pressKeys(c, typed("{{t:Fire}}")...)
	pressKeys(c, enter)
	if got := ed.status.Get(); !strings.HasPrefix(got, "✓") {
		t.Fatalf("the typed handler expression does not build: %s", got)
	}

	pressKeys(c, input.KeyEvent{Key: input.KeyRune, Rune: 's', Mods: input.ModCtrl})
	onDisk, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<Canvas Name="Root" xmlns:t="` + uri + `">`, `Click="{{t:Fire}}"`} {
		if !strings.Contains(string(onDisk), want) {
			t.Errorf("the saved file has no %s:\n%s", want, onDisk)
		}
	}
	ed.openWorkspaceFile("plain.gooey")
	if got := ed.status.Get(); !strings.HasPrefix(got, "✓") {
		t.Errorf("the saved file reopens as %q", got)
	}
	if got := ed.source.Get(); got != string(onDisk) {
		t.Errorf("the reopened document moved.\nsaved:\n%s\nreopened:\n%s", onDisk, got)
	}
	ed.setSelection(ed.doc())
	if _, r := rowIndex(t, ed, NamespaceRowName); r.value != "t="+uri {
		t.Errorf("the reopened row holds %q, want %q", r.value, "t="+uri)
	}
}

// TestOnlyTheDocumentRootHasANamespaceRow: a declaration is document-wide,
// so a row on every element would show a scope that is not there.
func TestOnlyTheDocumentRootHasANamespaceRow(t *testing.T) {
	ed, _, _ := openHandlerless(t)
	has := func(n *node) bool {
		ed.sel = n
		for _, r := range ed.attrRows() {
			if r.name == NamespaceRowName {
				return true
			}
		}
		return false
	}
	if !has(ed.doc()) {
		t.Error("the document root has no namespace row")
	}
	if has(ed.doc().Kids[0]) {
		t.Error("a child of the root has a namespace row")
	}
}

// TestTheNamespaceRowEditsTheWholeSet: the row holds every prefixed
// declaration of the root, so an edit adds, changes and removes them, and
// touches no other attribute.
func TestTheNamespaceRowEditsTheWholeSet(t *testing.T) {
	ed, _, _ := openHandlerless(t)
	ed.setSelection(ed.doc())
	ed.doc().Attrs["xmlns"] = "wonderforge.io/gooey/2026"

	editAttr(t, ed, NamespaceRowName, "t=urn:a u=urn:b?q=1")
	if _, r := rowIndex(t, ed, NamespaceRowName); r.value != "t=urn:a u=urn:b?q=1" {
		t.Errorf("the row reads back %q", r.value)
	}
	if got := ed.doc().Attrs["xmlns:u"]; got != "urn:b?q=1" {
		t.Errorf("xmlns:u = %q, want the URI whole", got)
	}
	editAttr(t, ed, NamespaceRowName, "u=urn:c")
	a := ed.doc().Attrs
	if _, still := a["xmlns:t"]; still || a["xmlns:u"] != "urn:c" {
		t.Errorf("after removing t and changing u the root has %v", a)
	}
	editAttr(t, ed, NamespaceRowName, "")
	if a["xmlns"] == "" || a["Name"] != "Root" || a["xmlns:u"] != "" {
		t.Errorf("clearing the row left %v, want the other attributes and no declaration", a)
	}
}

// TestARefusedDeclarationLeavesTheDocument: each of these would be lost,
// ignored by the loader, or written into the file as something else.
func TestARefusedDeclarationLeavesTheDocument(t *testing.T) {
	for _, tc := range []struct{ name, text, why string }{
		{"no URI", "t=", "not prefix=URI"},
		{"no prefix", "=urn:b", "cannot be a namespace prefix"},
		{"a prefix that is markup", "t/><Text=urn:b", "cannot be a namespace prefix"},
		{"twice", "t=urn:a t=urn:b", "declared twice"},
		{"bound below", "t=urn:a in=urn:b", "and that one is used"},
		{"still in use", "", "undeclared namespace prefix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handlerNS(t, "urn:a")
			ed, _, _ := openHandlerless(t)
			ed.doc().Attrs["xmlns:t"] = "urn:a"
			ed.doc().Kids[0].Attrs["Click"] = "{{t:Fire}}"
			ed.doc().Kids[0].Attrs["xmlns:in"] = "urn:inner"
			ed.rebuild()
			ed.setSelection(ed.doc())
			before := ed.source.Get()

			editAttr(t, ed, NamespaceRowName, tc.text)

			if got := ed.status.Get(); !strings.HasPrefix(got, "✗ "+NamespaceRowName+" on <Canvas> was not changed") ||
				!strings.Contains(got, tc.why) {
				t.Errorf("status = %q, want a refusal that says %q", got, tc.why)
			}
			if got := ed.source.Get(); got != before {
				t.Errorf("the refused text changed the document:\n%s", got)
			}
			if ed.docRoot == nil {
				t.Error("the refused text left the document unbuilt")
			}
		})
	}
}

// TestEscapeRestoresTheDeclarationsTheFileHeld: a file can hold a
// declaration that the row refuses to take, and esc must still put it back.
func TestEscapeRestoresTheDeclarationsTheFileHeld(t *testing.T) {
	for name, held := range map[string]struct{ attr, uri, inner string }{
		"an inner element binds the prefix too": {"xmlns:t", "urn:a", "urn:inner"},
		"no expression can use the prefix":      {"xmlns:my.ns", "urn:x", ""},
		"the URI has a space":                   {"xmlns:t", "urn:a b", ""},
	} {
		t.Run(name, func(t *testing.T) {
			ed, _, _ := openHandlerless(t)
			ed.doc().Attrs[held.attr] = held.uri
			if held.inner != "" {
				ed.doc().Kids[0].Attrs[held.attr] = held.inner
			}
			ed.rebuild()
			ed.setSelection(ed.doc())
			editAttr(t, ed, NamespaceRowName, "")
			if _, still := ed.doc().Attrs[held.attr]; still {
				t.Fatal("clearing the row removed nothing, so esc has nothing to restore")
			}
			ed.props.PreviewKey(input.Named(input.KeyEsc))
			if got, back := ed.doc().Attrs[held.attr]; !back || got != held.uri {
				t.Errorf("esc left %s = %q, %v; want %q, what the file held", held.attr, got, back, held.uri)
			}
		})
	}
}

// TestADeclarationReachesAnAttachedTarget: the shipped designer grants no
// namespace, so -attach, where the target's grants decide, is where a
// handler expression written here loads.
func TestADeclarationReachesAnAttachedTarget(t *testing.T) {
	const uri = "urn:gooey:test:500:attached"
	handlerNS(t, uri)
	addr, vm := target(t)
	if vm.Dispatcher == nil {
		t.Fatal("the target has no Dispatcher, so no handler expression loads there")
	}
	ed, _, _ := openHandlerless(t)
	ed.doc().Attrs["Name"] = "Doc" // the target has a Root of its own
	if err := ed.attach(t.Context(), addr, "Island"); err != nil {
		t.Fatalf("attach: %v", err)
	}
	t.Cleanup(func() { ed.remote.r.Close() })

	ed.setSelection(ed.doc())
	editAttr(t, ed, NamespaceRowName, "t="+uri)
	ed.setSelection(ed.doc().Kids[0])
	i, _ := rowIndex(t, ed, "Click")
	ed.attrSel.Set(i)
	ed.editSelectedAsText()
	ed.editValue.Set("{{t:Fire}}")
	ed.commitEdit()
	if got := ed.status.Get(); !strings.HasPrefix(got, "✓ patched <Island>") {
		t.Errorf("status = %q, want the target to take the expression", got)
	}
}
