package packs_test

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/handlers/pure/purenative"
	"github.com/WonderForgeLabs/gooey/handlers/str/strcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/chart/chartcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/cipher/ciphercore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/dates/datescore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/math/mathcore"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/render"
)

var update = flag.Bool("update", false, "write testdata/samples from the native packs")

// Every page in the player's samples/modules builds against the packs it
// declares, run natively, and draws testdata/samples/<page>.txt. The Rust
// host's the_sample_pages_render_through_wasm draws the same pages through
// the packs' WASM builds and compares them with the same files. The Digest
// of a page in the tree is a placeholder, @name@, that build.sh fills in;
// it names the pack the entry's Id and Source name. download.gooey pins
// the digest of a published pack instead, because its Source is GitHub's
// registry, which has no bytes of a local build.
func TestTheModuleSamplesRender(t *testing.T) {
	all := map[string]pure.Pack{
		"str": strcore.Pack, "math": mathcore.Pack, "chart": chartcore.Pack,
		"dates": datescore.Pack, "cipher": ciphercore.Pack,
	}
	for name, p := range all {
		id := "gooey.dev/packs/" + name
		markup.RegisterValues(id, purenative.Values(p))
		t.Cleanup(func() { markup.RegisterValues(id, nil) })
	}
	pages, err := filepath.Glob("../player/samples/modules/*.gooey")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no module samples: %v", err)
	}
	placeholder := regexp.MustCompile(`Digest="@[a-z]+@"`)
	entry := regexp.MustCompile(`<Package Id="([^"]+)"[^>]*Digest="@([a-z]+)@"`)
	const stamped = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	for _, page := range pages {
		t.Run(filepath.Base(page), func(t *testing.T) {
			src, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]string{} // the pack each Id's placeholder names
			for _, m := range entry.FindAllStringSubmatch(string(src), -1) {
				names[m[1]] = m[2]
			}
			src = placeholder.ReplaceAll(src, []byte(`Digest="`+stamped+`"`))
			pkgs, err := markup.Packages(src)
			if err != nil {
				t.Fatal(err)
			}
			loaded := map[string]markup.PackageDecl{}
			for _, d := range pkgs {
				loaded[d.ID] = d
				name := strings.TrimPrefix(d.ID, "gooey.dev/packs/")
				want := name + ".wasm" // beside the page, so it opens with no server
				if filepath.Base(page) == "download.gooey" {
					want = "gooey://ghcr.io/wonderforgelabs/gooey-packs"
					if d.Digest == stamped {
						t.Errorf("%s has a local build's digest, want a published one", d.ID)
					}
				}
				if d.Source != want {
					t.Errorf("%s comes from %s, want %s", d.ID, d.Source, want)
				}
				if d.Digest == stamped && names[d.ID] != name {
					t.Errorf("%s has the digest of %q", d.ID, names[d.ID])
				}
			}
			if filepath.Base(page) == "folder.gooey" {
				return // it reads a folder, which the Rust host's test grants it
			}
			decls, err := markup.Declarations(src)
			if err != nil {
				t.Fatal(err)
			}
			values := map[string]any{}
			for _, d := range decls {
				if values[d.Name], err = d.AbsentValue(); err != nil {
					t.Fatal(err)
				}
			}
			root, err := markup.Build(src, &markup.Context{Values: values, LoadedPackages: loaded})
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(page) == "tampered.gooey" {
				return // native code has no digest to refuse
			}
			comp := gooey.NewComposer(root, 100, 24)
			comp.Frame()
			var screen strings.Builder
			for y := range 24 {
				screen.WriteString(strings.TrimRight(render.RowText(comp.Cells(), y), " ") + "\n")
			}
			golden := filepath.Join("testdata", "samples", strings.TrimSuffix(filepath.Base(page), ".gooey")+".txt")
			if *update {
				if err := os.WriteFile(golden, []byte(screen.String()), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if screen.String() != string(want) {
				t.Errorf("the page reads\n%s\nwant (%s)\n%s", &screen, golden, want)
			}
		})
	}
}
