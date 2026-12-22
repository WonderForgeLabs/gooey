package load_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
)

// The parity page as written uses the native str and sets; the Rust
// host's the_parity_page_renders_the_same_through_wasm renders the same
// page through their WASM builds and compares it with the same golden
// (docs/specs/2026-12-21-gooey-packs-wasm.md §9).
func TestTheParityPageRendersNatively(t *testing.T) {
	const dir = "../../packs/testdata"
	want, err := os.ReadFile(dir + "/parity-page.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := load.Snapshot(os.DirFS(dir), "parity-page.gooey", nil, 80, 8)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("the parity page reads\n%s\nwant (parity-page.txt)\n%s", got, want)
	}
}

const packDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// packPage is a page that reaches the WASM package acme:a through the
// prefix fx, declared with Source a.wasm and packDigest.
func packPage(body string) fstest.MapFS {
	src := `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="acme:a">
  <Gooey.Packages>
    <Package Id="acme:a" Mode="wasm" Source="a.wasm" Digest="` + packDigest + `"/>
  </Gooey.Packages>
` + body + "\n</Gooey>"
	return fstest.MapFS{"page.gooey": {Data: []byte(src)}}
}

type hostLoad struct{ id, source, digest string }

// fakeHost serves acme:a with one value function, Echo, which joins its
// arguments with ",", or returns result when it is set. It records every
// Load.
type fakeHost struct {
	loads  []hostLoad
	result string
}

func (f *fakeHost) Load(id, source, digest string) ([]packs.Function, error) {
	f.loads = append(f.loads, hostLoad{id, source, digest})
	return []packs.Function{{Name: "Echo", Positions: packs.ValuePosition}}, nil
}

func (f *fakeHost) Check(id, fn string, args []packs.Shape) error { return nil }

func (f *fakeHost) Call(id, fn string, args []packs.Value) (packs.Value, error) {
	if f.result != "" {
		return packs.Value{Kind: packs.KindText, Text: f.result}, nil
	}
	texts := make([]string, len(args))
	for i, a := range args {
		texts[i] = a.Text
	}
	return packs.Value{Kind: packs.KindText, Text: strings.Join(texts, ",")}, nil
}

func TestWithoutAHostAWasmPackageIsALoadError(t *testing.T) {
	t.Cleanup(packs.Forget)
	err := load.Check(packPage("  <Text>{{fx:Echo `a`}}</Text>"), "page.gooey", nil)
	if err == nil || !strings.Contains(err.Error(), "this host does not load WASM packages") {
		t.Fatalf("got %v, want an error saying this host does not load WASM packages", err)
	}
}

func TestAPageWithPackagesLoadsThemThroughTheHost(t *testing.T) {
	t.Cleanup(packs.Forget)
	h := &fakeHost{}
	if err := load.Check(packPage("  <Text>{{fx:Echo `a`}}</Text>"), "page.gooey", h); err != nil {
		t.Fatal(err)
	}
	want := []hostLoad{{"acme:a", "a.wasm", packDigest}}
	if !slices.Equal(h.loads, want) {
		t.Fatalf("the host saw loads %v, want %v", h.loads, want)
	}
}

func TestDocumentForgetsTheLastDocumentsPackages(t *testing.T) {
	t.Cleanup(packs.Forget)
	h := &fakeHost{}
	if _, _, err := load.Document(packPage("  <Text>{{fx:Echo `a`}}</Text>"), "page.gooey", nil, h); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(markup.RegisteredValues(), "acme:a") || !slices.Contains(markup.RegisteredHandlers(), "acme:a") {
		t.Fatalf("after the first document, acme:a lacks a provider (values %v, handlers %v); the test cannot show they go",
			markup.RegisteredValues(), markup.RegisteredHandlers())
	}
	if _, _, err := load.Document(page("  <Text>plain</Text>"), "page.gooey", nil, h); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(markup.RegisteredValues(), "acme:a") || slices.Contains(markup.RegisteredHandlers(), "acme:a") {
		t.Fatalf("after a document without it, acme:a still has a provider: values %v, handlers %v",
			markup.RegisteredValues(), markup.RegisteredHandlers())
	}
}

// A snapshot is text for a test to read, so a pack's result reaches it
// with its controls escaped, whatever the cells hold.
func TestASnapshotEscapesTheControlsInAPacksResult(t *testing.T) {
	t.Cleanup(packs.Forget)
	h := &fakeHost{result: "\x1b]52;c;eA==\x07\u009b2J\rforged"}
	got, err := load.Snapshot(packPage("  <Text>{{fx:Echo `a`}}</Text>"), "page.gooey", h, 80, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "forged") || strings.ContainsFunc(got, func(r rune) bool {
		return r != '\n' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f))
	}) {
		t.Fatalf("the snapshot reads %q, want the result with no control but its row ends", got)
	}
}

// reload builds the content Document returns, replaces page.gooey in
// fsys with next, and builds it again, the way gooey.App's watch
// rebuilds an edited page. It returns the second build's error.
func reload(t *testing.T, fsys fstest.MapFS, h packs.Host, next string) error {
	t.Helper()
	content, _, err := load.Document(fsys, "page.gooey", nil, h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := content.Build(); err != nil {
		t.Fatal(err)
	}
	fsys["page.gooey"] = &fstest.MapFile{Data: []byte(next)}
	_, err = content.Build()
	return err
}

const reloadHead = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="acme:a">
`

// A reload that drops the page's <Package> for a WASM package, but keeps
// the xmlns that names it, builds as a fresh load of that page does: the
// pack has no provider, so the page cannot reach it.
func TestAReloadThatDropsAPackageForgetsIt(t *testing.T) {
	t.Cleanup(packs.Forget)
	err := reload(t, packPage("  <Text>{{fx:Echo `a`}}</Text>"), &fakeHost{},
		reloadHead+"  <Text>{{fx:Echo `a`}}</Text>\n</Gooey>")
	if err == nil {
		t.Fatal("the reloaded page reached acme:a, which it no longer declares")
	}
	if slices.Contains(markup.RegisteredValues(), "acme:a") || slices.Contains(markup.RegisteredHandlers(), "acme:a") {
		t.Fatalf("after a reload without it, acme:a still has a provider: values %v, handlers %v",
			markup.RegisteredValues(), markup.RegisteredHandlers())
	}
}

// A reload that adds a <Package> loads it through the host, as a fresh
// load of the page does.
func TestAReloadThatAddsAPackageLoadsIt(t *testing.T) {
	t.Cleanup(packs.Forget)
	h := &fakeHost{}
	first := fstest.MapFS{"page.gooey": {Data: []byte(reloadHead + "  <Text>plain</Text>\n</Gooey>")}}
	next := string(packPage("  <Text>{{fx:Echo `a`}}</Text>")["page.gooey"].Data)
	if err := reload(t, first, h, next); err != nil {
		t.Fatalf("the reload that adds acme:a: %v", err)
	}
	want := []hostLoad{{"acme:a", "a.wasm", packDigest}}
	if !slices.Equal(h.loads, want) {
		t.Fatalf("the host saw loads %v, want %v", h.loads, want)
	}
}

// A reload may not relabel an Id the run loaded as WASM as native: the
// host has no native package by that Id.
func TestAReloadMayNotRelabelAWasmPackageNative(t *testing.T) {
	t.Cleanup(packs.Forget)
	err := reload(t, packPage("  <Text>{{fx:Echo `a`}}</Text>"), &fakeHost{}, reloadHead+
		"  <Gooey.Packages>\n    <Package Id=\"acme:a\" Mode=\"native\"/>\n  </Gooey.Packages>\n"+
		"  <Text>{{fx:Echo `a`}}</Text>\n</Gooey>")
	const want = `markup: <Package Id="acme:a" Mode="native">: this host has no native package "acme:a"`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}
