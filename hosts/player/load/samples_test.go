package load_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey/hosts/player/load"
)

var update = flag.Bool("update", false, "write testdata/samples")

const samples = "../samples/more"

// Every page in samples/more draws its committed first screen.
func TestTheSamplePagesRender(t *testing.T) {
	pages, err := filepath.Glob(samples + "/*.gooey")
	if err != nil || len(pages) == 0 {
		t.Fatalf("no sample pages: %v", err)
	}
	for _, page := range pages {
		name := filepath.Base(page)
		t.Run(name, func(t *testing.T) {
			got, err := load.Snapshot(os.DirFS(samples), name, nil, 110, 40)
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata", "samples", strings.TrimSuffix(name, ".gooey")+".txt")
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("the page reads\n%s\nwant (%s)\n%s", got, golden, want)
			}
		})
	}
}

// Each set of answers in quest shows its own ending and no other.
func TestQuestShowsOneEnding(t *testing.T) {
	src, err := os.ReadFile(samples + "/quest.gooey")
	if err != nil {
		t.Fatal(err)
	}
	endings := []string{
		"The ticking does not wait", `"Tock," says the cat`, "Your pockets are empty",
		"ROBIN the winding key", "too dark to see", "ROBIN sets it right", "The path leads back",
	}
	for _, c := range []struct{ answers, ending string }{
		{"", "The ticking does not wait"},
		{"Gate=1", ""},
		{"Gate=1 Cat=1", `"Tock," says the cat`},
		{"Gate=1 Cat=2", "Your pockets are empty"},
		{"Gate=1 Cat=2 Fish=true", "ROBIN the winding key"},
		{"Gate=2", ""},
		{"Gate=2 Well=1", "too dark to see"},
		{"Gate=2 Well=1 Lamp=true", "ROBIN sets it right"},
		{"Gate=2 Well=2", "The path leads back"},
		{"Gate=2 Cat=2 Fish=true", ""},
	} {
		page := string(src)
		for a := range strings.FieldsSeq(c.answers) {
			name, value, _ := strings.Cut(a, "=")
			_, after, ok := strings.Cut(page, `<x:Property Name="`+name+`"`)
			if !ok {
				t.Fatalf("quest has no property %s", name)
			}
			decl, _, _ := strings.Cut(after, "/>")
			page = strings.Replace(page, name+`"`+decl+"/>", name+`"`+decl+` Default="`+value+`"/>`, 1)
		}
		got, err := load.Snapshot(fstest.MapFS{"quest.gooey": {Data: []byte(page)}}, "quest.gooey", nil, 110, 40)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range endings {
			if shows := strings.Contains(got, e); shows != (e == c.ending) {
				t.Errorf("answers %q: shows %q = %v; the page reads\n%s", c.answers, e, shows, got)
			}
		}
	}
}
