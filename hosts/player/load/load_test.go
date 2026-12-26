package load_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/hosts/player/load"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
	"github.com/WonderForgeLabs/gooey/term"
)

const head = `<Gooey xmlns="wonderforge.io/gooey/2026"
       xmlns:x="wonderforge.io/gooey/x"
       xmlns:str="gooey.dev/handlers/str"
       xmlns:fs="gooey.dev/handlers/fs">
`

func page(body string) fstest.MapFS {
	return fstest.MapFS{"page.gooey": {Data: []byte(head + body + "\n</Gooey>")}}
}

// build loads name from fsys the way the player does and returns the
// built tree with its context.
func build(t *testing.T, fsys fs.FS, disp *gooey.Dispatcher) (gooey.Component, *markup.Context) {
	t.Helper()
	content, ctx, err := load.Document(fsys, "page.gooey", disp, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := content.Build()
	if err != nil {
		t.Fatal(err)
	}
	return root, ctx
}

func screen(root gooey.Component) string {
	f := gooey.Compose(root, term.Caps{Cols: 30, Rows: 4}, nil)
	return render.BufferText(f.Cells)
}

const whoPage = `  <x:Property Name="Who" Type="string" Default="ann"/>
  <VStack>
    <TextBox Name="who" Text="{{.Who}}"/>
    <Text>hi {{str:Upper .Who}}</Text>
  </VStack>`

func TestPageDeclarationsAreItsState(t *testing.T) {
	root, _ := build(t, page(whoPage), gooey.NewDispatcher())
	if got := screen(root); !strings.Contains(got, "hi ANN") {
		t.Fatalf("want %q on screen:\n%s", "hi ANN", got)
	}
}

func TestTwoWayBindingWritesDeclaredState(t *testing.T) {
	root, ctx := build(t, page(whoPage), gooey.NewDispatcher())
	tb, err := markup.Find[*components.TextBox](ctx, "who")
	if err != nil {
		t.Fatal(err)
	}
	tb.Text.Set("zed")
	if got := screen(root); !strings.Contains(got, "hi ZED") {
		t.Fatalf("want %q on screen:\n%s", "hi ZED", got)
	}
}

func TestUndeclaredNamespaceIsALoadError(t *testing.T) {
	body := `  <x:Property Name="Out" Type="string"/>
  <Button Content="run" Click="{{exec:Run ` + "`ls`" + ` | into .Out}}"/>`
	cases := map[string]fstest.MapFS{
		// The prefix has no xmlns declaration at all.
		"undeclared prefix": page(body),
		// The prefix is declared, but the player grants no exec namespace.
		"ungranted uri": {"page.gooey": {Data: []byte(strings.Replace(head, "<Gooey ", `<Gooey xmlns:exec="gooey.dev/handlers/exec" `, 1) + body + "\n</Gooey>")}},
	}
	for name, fsys := range cases {
		t.Run(name, func(t *testing.T) {
			err := load.Check(fsys, "page.gooey", nil)
			if err == nil || !strings.Contains(err.Error(), "exec") {
				t.Fatalf("Check = %v, want a load error naming exec", err)
			}
		})
	}
}

// The player grants net, so a page that calls it loads. The call itself
// fails when it runs, in the component, where Go cannot dial:
// hosts/rust/gooey-host/tests/player.rs
// a_click_that_fetches_shows_the_net_error runs it there.
func TestNetIsGranted(t *testing.T) {
	fsys := fstest.MapFS{"page.gooey": {Data: []byte(strings.Replace(head, "<Gooey ", `<Gooey xmlns:net="gooey.dev/handlers/net" `, 1) +
		`  <x:Property Name="Out" Type="string"/>
  <Button Content="get" Click="{{net:Get ` + "`http://127.0.0.1:1/`" + ` | into .Out}}"/>` + "\n</Gooey>")}}
	if err := load.Check(fsys, "page.gooey", nil); err != nil {
		t.Fatalf("Check = %v, want a page that declares net to load", err)
	}
}

func TestFsReadRefusesAPathOutsideTheRoot(t *testing.T) {
	// The page's root is a directory with a secret file BESIDE it, read
	// through os.DirFS, the FS type the player hands Document. This checks
	// the fs namespace's own refusal on a real directory. The boundary the
	// player relies on is the WASI preopen of the document's directory as
	// /, which this native test cannot reach; the Rust host's tests check
	// it (Task 3).
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "doc")
	secret := filepath.Join(tmp, "secret.txt")
	src := page(`  <x:Property Name="Path" Type="string"/>
  <x:Property Name="Out" Type="string" Default="(nothing yet)"/>
  <VStack>
    <Button Content="read" Click="{{fs:Read .Path | into .Out}}"/>
    <Text>{{.Out}}</Text>
  </VStack>`)["page.gooey"].Data
	for name, data := range map[string][]byte{
		filepath.Join(dir, "page.gooey"): src,
		filepath.Join(dir, "notes.txt"):  []byte("the notes"),
		secret:                           []byte("SECRET"),
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	disp := gooey.NewDispatcher()
	root, ctx := build(t, os.DirFS(dir), disp)
	comp := gooey.NewComposer(root, 30, 4)
	path := ctx.Values["Path"].(*prop.Property[string])
	out := ctx.Values["Out"].(*prop.Property[string])

	read := func(p string) string {
		t.Helper()
		path.Set(p)
		if !comp.HandleKey(input.Named(input.KeyEnter)) {
			t.Fatal("enter did not reach the button")
		}
		select {
		case <-disp.Wake():
			disp.Drain()
		case <-time.After(5 * time.Second):
			t.Fatal("fs:Read never delivered")
		}
		return out.Get()
	}

	if got := read("notes.txt"); got != "the notes" {
		t.Fatalf("fs:Read notes.txt = %q, want the file", got)
	}
	for _, p := range []string{"../secret.txt", secret} {
		if got := read(p); !strings.HasPrefix(got, "ERROR") || strings.Contains(got, "SECRET") {
			t.Fatalf("fs:Read %q = %q, want the fs namespace's ERROR result", p, got)
		}
	}
	// os.DirFS FOLLOWS a symlink out of its directory, so natively the
	// link delivers the secret. The fs namespace does not stop it, and
	// nothing in this package does: only the WASI preopen does, and that
	// is why Task 3 must test a symlink out of the document's directory.
	// If this starts failing, os.DirFS or the fs namespace began refusing
	// the escape; update this comment and Task 3's test.
	if got := read("link.txt"); got != "SECRET" {
		t.Fatalf("fs:Read link.txt = %q; os.DirFS was measured to follow a symlink out of its root", got)
	}
}

func TestBadDefaultIsALoadError(t *testing.T) {
	fsys := page(`  <x:Property Name="Count" Type="int" Default="x"/>
  <Text>{{.Count}}</Text>`)
	if _, _, err := load.Document(fsys, "page.gooey", gooey.NewDispatcher(), nil); err == nil {
		t.Fatal("Document accepted Type=\"int\" Default=\"x\"")
	}
	if err := load.Check(fsys, "page.gooey", nil); err == nil {
		t.Fatal("Check accepted Type=\"int\" Default=\"x\"")
	}
}

// A top-level page has no caller to supply a Required declaration, so it
// gets the type's zero handle (Declaration.AbsentValue) rather than an
// error.
func TestRequiredDeclarationGetsTheZeroHandle(t *testing.T) {
	fsys := page(`  <x:Property Name="Count" Type="int" Required="true"/>
  <Text>n={{.Count}}</Text>`)
	root, ctx := build(t, fsys, gooey.NewDispatcher())
	count, ok := ctx.Values["Count"].(*prop.Property[int])
	if !ok {
		t.Fatalf("Count is %T, want *prop.Property[int]", ctx.Values["Count"])
	}
	if got := count.Get(); got != 0 {
		t.Fatalf("Count = %d, want the zero value", got)
	}
	if got := screen(root); !strings.Contains(got, "n=0") {
		t.Fatalf("want %q on screen:\n%s", "n=0", got)
	}
}

func TestSampleLoads(t *testing.T) {
	fsys := os.DirFS("../samples")
	if err := load.Check(fsys, "hello.gooey", nil); err != nil {
		t.Fatal(err)
	}
	// The same page built through markup's own entry point, against the
	// Context the player gives it, shows its declared defaults.
	_, ctx, err := load.Document(fsys, "hello.gooey", gooey.NewDispatcher(), nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := markup.Page(fsys, "hello.gooey", ctx).Build()
	if err != nil {
		t.Fatal(err)
	}
	if got := screen(root); !strings.Contains(got, "hello, WORLD") {
		t.Fatalf("want %q on screen:\n%s", "hello, WORLD", got)
	}
}

func TestSnapshotRendersTheFirstFrame(t *testing.T) {
	fsys := os.DirFS("../samples")
	got, err := load.Snapshot(fsys, "hello.gooey", nil, 40, 6)
	if err != nil {
		t.Fatal(err)
	}
	content, _, err := load.Document(fsys, "hello.gooey", gooey.NewDispatcher(), nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := content.Build()
	if err != nil {
		t.Fatal(err)
	}
	comp := gooey.NewComposer(root, 40, 6)
	comp.Frame()
	first, _, _ := strings.Cut(got, "\n")
	if want := strings.TrimRight(render.RowText(comp.Cells(), 0), " "); first != want {
		t.Fatalf("snapshot's first line is %q, want %q", first, want)
	}
	if !strings.HasSuffix(got, "\n") || strings.HasSuffix(got, "\n\n") {
		t.Fatalf("snapshot %q does not end in one newline", got)
	}
	if n := strings.Count(got, "\n"); n != 6 {
		t.Fatalf("snapshot has %d lines, want 6:\n%s", n, got)
	}
}

func TestParseSize(t *testing.T) {
	cols, rows, err := load.ParseSize("40x6")
	if err != nil || cols != 40 || rows != 6 {
		t.Fatalf("ParseSize(%q) = %d, %d, %v; want 40, 6, nil", "40x6", cols, rows, err)
	}
	for _, s := range []string{"0x6", "1001x6", "40", "x6", "40x6x1", "40x", "-1x6", "+4x6", "40X6"} {
		_, _, err := load.ParseSize(s)
		want := `--snapshot "` + s + `": want COLSxROWS, each from 1 to 1000`
		if err == nil || err.Error() != want {
			t.Errorf("ParseSize(%q) = %v, want %q", s, err, want)
		}
	}
}

// The host reads what a page asks for before anything of it runs, so
// Wants gives it as data and touches no pack.
func TestWantsIsWhatThePackagesAskForAsJSON(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	fsys := fstest.MapFS{
		"p.gooey": {Data: []byte(`<Gooey xmlns:a="acme:t/a"><Gooey.Packages>
			<Package Id="acme:t/a" Mode="wasm" Source="not-there.wasm" Digest="` + digest + `"><Want Access="exec:v=git log ..."/></Package>
		</Gooey.Packages><Text>x</Text></Gooey>`)},
		"none.gooey": {Data: []byte(`<Gooey><Text>x</Text></Gooey>`)},
		"bad.gooey":  {Data: []byte(`<Gooey><Gooey.Packages><Package/></Gooey.Packages><Text>x</Text></Gooey>`)},
	}
	for name, want := range map[string]string{
		"p.gooey":    `[{"digest":"` + digest + `","access":"exec:v=git log ..."}]` + "\n",
		"none.gooey": "[]\n",
	} {
		if got, err := load.Wants(fsys, name); err != nil || string(got) != want {
			t.Errorf("Wants(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"bad.gooey", "missing.gooey"} {
		if got, err := load.Wants(fsys, name); err == nil {
			t.Errorf("Wants(%s) = %q, and no error", name, got)
		}
	}
}

func TestPackagesAreTheWasmOnesAsJSON(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	page := func(attrs, packages string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`<Gooey xmlns:a="acme:t/a" xmlns:s="gooey.dev/handlers/str"><Gooey.Packages` + attrs + `>` +
			packages + `</Gooey.Packages><Text>x</Text></Gooey>`)}
	}
	a := `<Package Id="acme:t/a" Mode="wasm" Source="not-there.wasm" Digest="` + digest + `"/>`
	fsys := fstest.MapFS{
		"p.gooey":      page("", a+`<Package Id="gooey.dev/handlers/str"/>`),
		"strict.gooey": page(` Strict="true"`, a),
		"none.gooey":   {Data: []byte(`<Gooey><Text>x</Text></Gooey>`)},
		"bad.gooey":    page("", `<Package/>`),
	}
	one := `[{"id":"acme:t/a","source":"not-there.wasm","digest":"` + digest + `"}]`
	for name, want := range map[string]string{
		"p.gooey":      `{"strict":false,"packages":` + one + "}\n",
		"strict.gooey": `{"strict":true,"packages":` + one + "}\n",
		"none.gooey":   `{"strict":false,"packages":[]}` + "\n",
	} {
		if got, err := load.Packages(fsys, name); err != nil || string(got) != want {
			t.Errorf("Packages(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"bad.gooey", "missing.gooey"} {
		if got, err := load.Packages(fsys, name); err == nil {
			t.Errorf("Packages(%s) = %q, and no error", name, got)
		}
	}
}
