package load_test

import (
	"os"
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
func build(t *testing.T, fsys fstest.MapFS, disp *gooey.Dispatcher) (gooey.Component, *markup.Context) {
	t.Helper()
	content, ctx, err := load.Document(fsys, "page.gooey", disp)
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
  <Button Content="get" Click="{{net:Get ` + "`http://example.com`" + ` | into .Out}}"/>`
	cases := map[string]fstest.MapFS{
		// The prefix has no xmlns declaration at all.
		"undeclared prefix": page(body),
		// The prefix is declared, but the player grants no net namespace.
		"ungranted uri": {"page.gooey": {Data: []byte(strings.Replace(head, "<Gooey ", `<Gooey xmlns:net="gooey.dev/handlers/net" `, 1) + body + "\n</Gooey>")}},
	}
	for name, fsys := range cases {
		t.Run(name, func(t *testing.T) {
			err := load.Check(fsys, "page.gooey")
			if err == nil || !strings.Contains(err.Error(), "net") {
				t.Fatalf("Check = %v, want a load error naming net", err)
			}
		})
	}
}

func TestFsReadCannotLeaveTheRoot(t *testing.T) {
	fsys := page(`  <x:Property Name="Path" Type="string"/>
  <x:Property Name="Out" Type="string" Default="(nothing yet)"/>
  <VStack>
    <Button Content="read" Click="{{fs:Read .Path | into .Out}}"/>
    <Text>{{.Out}}</Text>
  </VStack>`)
	fsys["notes.txt"] = &fstest.MapFile{Data: []byte("the notes")}
	disp := gooey.NewDispatcher()
	root, ctx := build(t, fsys, disp)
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
	if got := read("../notes.txt"); !strings.HasPrefix(got, "ERROR") {
		t.Fatalf("fs:Read ../notes.txt = %q, want the fs namespace's ERROR result", got)
	}
}

func TestSampleLoads(t *testing.T) {
	fsys := os.DirFS("../samples")
	if err := load.Check(fsys, "hello.gooey"); err != nil {
		t.Fatal(err)
	}
	// The same page built through markup's own entry point, against the
	// Context the player gives it, shows its declared defaults.
	_, ctx, err := load.Document(fsys, "hello.gooey", gooey.NewDispatcher())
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
