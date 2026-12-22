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
// arguments with ",". It records every Load.
type fakeHost struct{ loads []hostLoad }

func (f *fakeHost) Load(id, source, digest string) ([]packs.Function, error) {
	f.loads = append(f.loads, hostLoad{id, source, digest})
	return []packs.Function{{Name: "Echo", Positions: packs.ValuePosition}}, nil
}

func (f *fakeHost) Check(id, fn string, args []packs.Shape) error { return nil }

func (f *fakeHost) Call(id, fn string, args []packs.Value) (packs.Value, error) {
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
	if !slices.Contains(markup.RegisteredValues(), "acme:a") {
		t.Fatal("after the first document, acme:a has no value provider; the test cannot show it goes")
	}
	if _, _, err := load.Document(page("  <Text>plain</Text>"), "page.gooey", nil, h); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(markup.RegisteredValues(), "acme:a") || slices.Contains(markup.RegisteredHandlers(), "acme:a") {
		t.Fatalf("after a document without it, acme:a still has a provider: values %v, handlers %v",
			markup.RegisteredValues(), markup.RegisteredHandlers())
	}
}
