package packs_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/handlers/pure"
	"github.com/WonderForgeLabs/gooey/handlers/pure/purenative"
	"github.com/WonderForgeLabs/gooey/handlers/str/strcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/chart/chartcore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/cipher/ciphercore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/dates/datescore"
	"github.com/WonderForgeLabs/gooey/hosts/packs/math/mathcore"
	"github.com/WonderForgeLabs/gooey/markup"
)

// Every page in the player's samples/modules builds against the packs it
// declares, run natively: each call passes its pack's load-time check. The
// Digest of a page in the tree is a placeholder, @name@, for the build to
// fill in; it names the pack the entry's Id and Source name.
func TestTheModuleSamplesBuild(t *testing.T) {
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
	placeholder := regexp.MustCompile(`Digest="@([a-z]+)@"`)
	const stamped = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	for _, page := range pages {
		t.Run(filepath.Base(page), func(t *testing.T) {
			src, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			names := placeholder.FindAllStringSubmatch(string(src), -1)
			src = placeholder.ReplaceAll(src, []byte(`Digest="`+stamped+`"`))
			pkgs, err := markup.Packages(src)
			if err != nil {
				t.Fatal(err)
			}
			loaded := map[string]markup.PackageDecl{}
			for i, d := range pkgs {
				loaded[d.ID] = d
				name := strings.TrimPrefix(d.ID, "gooey.dev/packs/")
				want := name + ".wasm" // beside the page, so it opens with no server
				if filepath.Base(page) == "download.gooey" {
					want = "gooey://127.0.0.1:5000/packs/" + name
				}
				if d.Source != want {
					t.Errorf("%s comes from %s, want %s", d.ID, d.Source, want)
				}
				if d.Digest == stamped && names[i][1] != name {
					t.Errorf("%s has the digest of %s", d.ID, names[i][1])
				}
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
			if _, err := markup.Build(src, &markup.Context{Values: values, LoadedPackages: loaded}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
