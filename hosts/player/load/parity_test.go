package load_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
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
// Load, and refuses the load of the Id refuse.
type fakeHost struct {
	loads     []hostLoad
	result    string
	refuse    string
	strict    int
	strictErr error
	onLoad    func()
}

func (f *fakeHost) Strict() error {
	f.strict++
	return f.strictErr
}

func (f *fakeHost) Declare([]string) error { return nil }

func (f *fakeHost) Load(id, source, digest string) ([]packs.Function, error) {
	f.loads = append(f.loads, hostLoad{id, source, digest})
	if f.onLoad != nil {
		f.onLoad()
	}
	if id == f.refuse {
		return nil, &packs.LoadError{Kind: packs.LoadInvalid, Message: "refused by the test"}
	}
	return []packs.Function{{Name: "Echo", Positions: packs.ValuePosition}}, nil
}

func (f *fakeHost) Check(id, fn string, args []packs.Shape) error { return nil }

func (f *fakeHost) Start(id, fn string, args []packs.Value) (uint64, error) {
	return 0, errors.New("unexpected event call")
}

func (f *fakeHost) Finished() []packs.Finished { return nil }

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

// strictly is page with its block asking for strict mode.
func strictly(page fstest.MapFS) fstest.MapFS {
	src := strings.Replace(string(page["page.gooey"].Data), "<Gooey.Packages>", `<Gooey.Packages Strict="true">`, 1)
	return fstest.MapFS{"page.gooey": {Data: []byte(src)}}
}

func TestAPageCanTurnStrictModeOnBeforeItsPackagesLoad(t *testing.T) {
	t.Cleanup(packs.Forget)
	page := packPage(`<Text>x</Text>`)
	h := &fakeHost{}
	h.onLoad = func() {
		if h.strict == 0 {
			t.Error("a package was loaded before strict mode was on")
		}
	}
	content, _, err := load.Document(strictly(page), "page.gooey", gooey.NewDispatcher(), h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := content.Build(); err != nil {
		t.Fatal(err)
	}
	if h.strict != 2 || len(h.loads) != 1 {
		t.Errorf("strict %d times, %d loads; want once a build and 1", h.strict, len(h.loads))
	}
	plain := &fakeHost{}
	if _, _, err := load.Document(page, "page.gooey", gooey.NewDispatcher(), plain); err != nil || plain.strict != 0 {
		t.Errorf("a page that does not ask: strict %d times, err %v", plain.strict, err)
	}
}

// The host knows whether it can still hold the page to strict mode, and why
// not.
func TestAReloadThatAsksForStrictModeAsksTheHost(t *testing.T) {
	t.Cleanup(packs.Forget)
	page := packPage(`<Text>x</Text>`)
	h := &fakeHost{}
	content, _, err := load.Document(page, "page.gooey", gooey.NewDispatcher(), h)
	if err != nil {
		t.Fatal(err)
	}
	page["page.gooey"] = strictly(page)["page.gooey"]
	if _, err := content.Build(); err != nil || h.strict != 1 {
		t.Errorf("strict %d times, err %v", h.strict, err)
	}
	h.strictErr = errors.New("too late\x1b")
	const want = `<Gooey.Packages Strict="true">: too late\x1b`
	if _, err := content.Build(); err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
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
// pack has no provider, so the page cannot reach it. Once a page without
// it builds, the pack has no provider.
func TestAReloadThatDropsAPackageForgetsIt(t *testing.T) {
	t.Cleanup(packs.Forget)
	err := reload(t, packPage("  <Text>{{fx:Echo `a`}}</Text>"), &fakeHost{},
		reloadHead+"  <Text>{{fx:Echo `a`}}</Text>\n</Gooey>")
	if err == nil {
		t.Fatal("the reloaded page reached acme:a, which it no longer declares")
	}
	if err := reload(t, packPage("  <Text>{{fx:Echo `a`}}</Text>"), &fakeHost{},
		reloadHead+"  <Text>plain</Text>\n</Gooey>"); err != nil {
		t.Fatalf("the reload without acme:a: %v", err)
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

// An edited page's declarations are its state, as a fresh load of it has
// them: a property the edit adds is there with its Default, one whose Type
// the edit changes is of the new type, and one it drops is gone. A property
// that is declared as before keeps its value, and so does everything of the
// page on the screen when the edited one does not load.
func TestAReloadReadsThePagesDeclarations(t *testing.T) {
	src := func(body string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x">` + body + `</Gooey>`)}
	}
	fsys := fstest.MapFS{"page.gooey": src(
		`<x:Property Name="A" Type="string" Default="one"/><x:Property Name="N" Type="string" Default="7"/><Text>{{.A}} {{.N}}</Text>`)}
	content, ctx, err := load.Document(fsys, "page.gooey", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := content.Build(); err != nil {
		t.Fatal(err)
	}
	ctx.Values["A"].(*prop.Property[string]).Set("typed")

	fsys["page.gooey"] = src(`<x:Property Name="A" Type="string" Default="one"/><x:Property Name="B" Type="string" Default="two"/>` +
		`<x:Property Name="N" Type="int" Default="8"/><Text Name="shown">{{.A}} {{.B}} {{.N}}</Text>`)
	root, err := content.Build()
	if err != nil {
		t.Fatalf("the reload that adds .B: %v", err)
	}
	if got := screen(root); !strings.HasPrefix(got, "typed two 8 ") {
		t.Fatalf("the reloaded page shows %q", got)
	}
	if _, ok := ctx.Values["N"].(*prop.Property[int]); !ok {
		t.Fatalf(".N is a %T after the edit made it an int", ctx.Values["N"])
	}

	kept := maps.Clone(ctx.Values)
	fsys["page.gooey"] = src(`<x:Property Name="A" Type="string" Default="one"/><Text>{{.B}}</Text>`)
	if _, err := content.Build(); err == nil {
		t.Fatal("the reloaded page reads .B, which it no longer declares")
	}
	if !maps.Equal(ctx.Values, kept) || ctx.Named["shown"] == nil {
		t.Fatalf("a page that did not load left %v and the names %v, want the last page's %v and shown", ctx.Values, ctx.Named, kept)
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

// listPage is a page whose ItemsView calls acme:a's Echo in each row, so
// a row realized later resolves the pack's provider then. packages is
// its <Gooey.Packages> entries and body anything after the list.
func listPage(packages, body string) string {
	return `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="acme:a" xmlns:fy="acme:b">
  <Gooey.Packages>
` + packages + `
  </Gooey.Packages>
  <VStack>
    <ItemsView Items="{{.Items}}" Selected="{{.Sel}}">
      <ItemsView.ItemTemplate>
        <Text>{{fx:Echo .S}}</Text>
      </ItemsView.ItemTemplate>
    </ItemsView>
` + body + `
  </VStack>
</Gooey>`
}

func entryFor(id, digest string) string {
	return `    <Package Id="` + id + `" Mode="wasm" Source="a.wasm" Digest="` + digest + `"/>`
}

const otherDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// A reload that fails leaves the screen that is still up working: the
// packages it reaches keep their providers, so a row the list realizes
// after the failure still calls the pack.
func TestAFailedReloadKeepsTheLiveScreensPackages(t *testing.T) {
	for _, tc := range []struct {
		name string
		next string
	}{
		// Ruling 6 refuses it after Register has forgotten the providers.
		{"a changed digest", listPage(entryFor("acme:a", otherDigest), "")},
		// Register fails at acme:b, before it reaches acme:a.
		{"a load that fails partway", listPage(entryFor("acme:b", packDigest)+"\n"+entryFor("acme:a", packDigest), "")},
		// Register succeeds without acme:a, then the build fails.
		{"a build error after Register", listPage("", "    <Nope/>")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(packs.Forget)
			fsys := fstest.MapFS{"page.gooey": {Data: []byte(listPage(entryFor("acme:a", packDigest), ""))}}
			content, ctx, err := load.Document(fsys, "page.gooey", nil, &fakeHost{refuse: "acme:b"})
			if err != nil {
				t.Fatal(err)
			}
			items := prop.NewSource([]string{"first"})
			ctx.Values["Items"] = components.Items(items, func(s string) map[string]any {
				return map[string]any{"S": s}
			})
			ctx.Values["Sel"] = prop.NewSource(0)
			root, err := content.Build()
			if err != nil {
				t.Fatal(err)
			}
			comp := gooey.NewComposer(root, 40, 4)
			comp.Frame()

			fsys["page.gooey"] = &fstest.MapFile{Data: []byte(tc.next)}
			if _, err := content.Build(); err == nil {
				t.Fatal("the reload built; the test needs it to fail")
			}
			items.Set([]string{"first", "second"})
			comp.Frame()
			if got := strings.TrimRight(render.RowText(comp.Cells(), 1), " "); got != "second" {
				t.Fatalf("the row realized after the failed reload reads %q, want %q; the screen:\n%s",
					got, "second", render.BufferText(comp.Cells()))
			}
		})
	}
}

// readCounter counts the reads of page.gooey.
type readCounter struct {
	fstest.MapFS
	reads int
}

func (r *readCounter) Open(name string) (fs.File, error) {
	if name == "page.gooey" {
		r.reads++
	}
	return r.MapFS.Open(name)
}

func (r *readCounter) ReadFile(name string) ([]byte, error) {
	if name == "page.gooey" {
		r.reads++
	}
	return r.MapFS.ReadFile(name)
}

// A build reads the page once, so the packages it registers are the
// ones of the page it builds.
func TestABuildReadsThePageOnce(t *testing.T) {
	t.Cleanup(packs.Forget)
	fsys := &readCounter{MapFS: packPage("  <Text>{{fx:Echo `a`}}</Text>")}
	content, _, err := load.Document(fsys, "page.gooey", nil, &fakeHost{})
	if err != nil {
		t.Fatal(err)
	}
	before := fsys.reads
	if _, err := content.Build(); err != nil {
		t.Fatal(err)
	}
	if n := fsys.reads - before; n != 1 {
		t.Fatalf("a build read page.gooey %d times, want 1", n)
	}
}
