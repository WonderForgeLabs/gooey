package arch

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Crate is one member of the Rust workspace hosts/rust.
type Crate struct {
	Name string // and its folder below hosts/rust
	What string
	Uses []string // other crates here that it may depend on
}

var Crates = []Crate{
	{Name: "gooey-host", What: "runs the player and the packs in wasmtime, and is the only one that reaches the machine: files, the network, programs, the terminal"},
	{Name: "gooey-web", What: "the Web engine: a desktop window, its page, and the question of which engine to use", Uses: []string{"gooey-host"}},
	{Name: "gooey", What: "the program a person runs: the command line, the questions about grants, `serve`, and opening `.gooey` files by a double click", Uses: []string{"gooey-host", "gooey-web"}},
	{Name: "gooey-demo", What: "the WebAssembly demo as one file, with its pages and packs inside", Uses: []string{"gooey-host"}},
}

// OnlyHere are dependencies from outside that one crate has and the others do not.
var OnlyHere = []struct{ Dep, Crate, Why string }{
	{"wry", "gooey-web", "a program without a window needs no web view, and builds without one"},
	{"tao", "gooey-web", "the window's event loop goes with it"},
	{"reqwest", "gooey-host", "what goes out to the network is decided in one place"},
	{"oci-client", "gooey-host", "packs come from a registry through that same place"},
	{"wasmtime-wasi", "gooey-host", "what a guest finds of WASI is linked in one place"},
	{"hyper", "gooey-host", "the one server, which listens on this machine only"},
	{"opentelemetry_sdk", "gooey-host", "what is measured is decided in one place, and no argument or result is in it"},
}

// renamed is a dependency under a name of its own: w = { package = "wry" }.
var renamed = regexp.MustCompile(`\bpackage\s*=\s*"([^"]+)"`)

// cargoDeps are the names in the dependency tables of a Cargo.toml that build
// into the crate: those for tests and build scripts do not.
func cargoDeps(toml string) []string {
	var deps []string
	in, long := false, false
	for line := range strings.Lines(toml) {
		line = strings.TrimSpace(line)
		if head, ok := strings.CutPrefix(line, "["); ok {
			long = false
			head = strings.TrimRight(head, "]")
			in = head == "dependencies" || strings.HasSuffix(head, ".dependencies") && !strings.HasPrefix(head, "workspace")
			// [dependencies.name] is the long form of one entry.
			if table, name, ok := strings.Cut(head, "dependencies."); ok && !strings.HasSuffix(table, "dev-") && !strings.HasSuffix(table, "build-") {
				deps, long = append(deps, name), true
			}
			continue
		}
		if m := renamed.FindStringSubmatch(line); long && m != nil {
			deps[len(deps)-1] = m[1]
		}
		if name, _, ok := strings.Cut(line, "="); in && ok && !strings.HasPrefix(line, "#") {
			name, _, _ = strings.Cut(strings.Trim(strings.TrimSpace(name), `"`), ".")
			if m := renamed.FindStringSubmatch(line); m != nil {
				name = m[1]
			}
			deps = append(deps, name)
		}
	}
	slices.Sort(deps)
	return slices.Compact(deps)
}

// crateProblems compares Crates and OnlyHere with the Cargo.toml of each crate.
func crateProblems(crates []Crate, manifests map[string]string) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	known := map[string]bool{}
	for _, c := range crates {
		known[c.Name] = true
	}
	for name := range manifests {
		if !known[name] {
			add("the crate %s is not in Crates", name)
		}
	}
	for _, c := range crates {
		toml, ok := manifests[c.Name]
		if !ok {
			add("%s is in Crates, and hosts/rust has no such crate", c.Name)
			continue
		}
		deps := cargoDeps(toml)
		for _, d := range deps {
			if known[d] && !slices.Contains(c.Uses, d) {
				add("%s depends on %s, which Crates does not allow", c.Name, d)
			}
			for _, k := range OnlyHere {
				if k.Dep == d && k.Crate != c.Name {
					add("%s depends on %s. Only %s may: %s", c.Name, d, k.Crate, k.Why)
				}
			}
		}
		for _, u := range c.Uses {
			if !slices.Contains(deps, u) {
				add("Crates allows %s to depend on %s, and it does not", c.Name, u)
			}
		}
		for _, k := range OnlyHere {
			if k.Crate == c.Name && !slices.Contains(deps, k.Dep) {
				add("%s is said to keep %s to itself, and does not depend on it", c.Name, k.Dep)
			}
		}
	}
	slices.Sort(out)
	return out
}

func crateTables() string {
	var b strings.Builder
	b.WriteString("\n| Crate | What it is | May depend on |\n|---|---|---|\n")
	for _, c := range Crates {
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", c.Name, upperFirst(c.What), list(c.Uses, "`"))
	}
	b.WriteString("\n| Only here | In | Why |\n|---|---|---|\n")
	for _, k := range OnlyHere {
		fmt.Fprintf(&b, "| `%s` | `%s` | %s |\n", k.Dep, k.Crate, upperFirst(k.Why))
	}
	b.WriteString("\n")
	return b.String()
}
