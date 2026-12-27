package arch

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTheCratesFollowTheMap(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(root, "hosts/rust/*/Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	manifests := map[string]string{}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		manifests[filepath.Base(filepath.Dir(f))] = string(src)
	}
	for _, p := range crateProblems(Crates, manifests) {
		t.Error(p)
	}
}

func TestTheCrateCheckCatchesDrift(t *testing.T) {
	right := map[string]string{
		"gooey-host": "[dependencies]\nreqwest.workspace = true\noci-client = { version = \"1\" }\nwasmtime-wasi.workspace = true\n\"hyper\" = \"1\"\nopentelemetry_sdk.workspace = true\n# wry = \"1\"\n[dev-dependencies]\nwry = \"1\"\n",
		"gooey-web":  "[dependencies]\ngooey-host = { path = \"../gooey-host\" }\ntao = \"1\"\n[target.'cfg(unix)'.dependencies]\nwry = \"1\"\n",
		"gooey":      "[dependencies]\ngooey-host.workspace = true\n[dependencies.gooey-web]\npath = \"../gooey-web\"\n[build-dependencies]\nreqwest = \"1\"\n[target.'cfg(unix)'.dev-dependencies.wry]\nversion = \"1\"\n",
		"gooey-demo": "[dependencies]\ngooey-host.workspace = true\n",
	}
	if got := crateProblems(Crates, right); len(got) != 0 {
		t.Fatalf("a right tree has problems: %q", got)
	}
	for name, tc := range map[string]struct{ crate, toml, want string }{
		"an arrow that is not allowed": {"gooey-host", right["gooey-host"] + "[dependencies]\ngooey-web = \"1\"\n", "gooey-host depends on gooey-web"},
		"a window outside gooey-web":   {"gooey-demo", right["gooey-demo"] + "wry = \"1\"\n", "gooey-demo depends on wry"},
		"a window by another name":     {"gooey-demo", right["gooey-demo"] + "w = { package = \"wry\", version = \"1\" }\n", "gooey-demo depends on wry"},
		"the same in the long form":    {"gooey-demo", right["gooey-demo"] + "[dependencies.w]\nversion = \"1\"\npackage = \"wry\"\n", "gooey-demo depends on wry"},
		"the network elsewhere":        {"gooey", right["gooey"] + "[target.'cfg(windows)'.dependencies]\nreqwest = \"1\"\n", "gooey depends on reqwest"},
		"an arrow that is gone":        {"gooey-demo", "[dependencies]\n", "Crates allows gooey-demo to depend on gooey-host"},
		"a crate nobody listed":        {"gooey-new", "", "the crate gooey-new is not in Crates"},
	} {
		m := maps.Clone(right)
		m[tc.crate] = tc.toml
		got := crateProblems(Crates, m)
		if !slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, tc.want) }) {
			t.Errorf("%s: got %q", name, got)
		}
	}
}
