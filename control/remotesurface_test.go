package control

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// helpers are the exported methods of Service that no remote client calls:
// two accessors, and the damage filter that the runtime's paint path uses.
var helpers = []string{"Bind", "Grant", "VisibleDamage"}

// TestTheArchitectureDocListsEveryRemoteMethod holds docs/architecture/control.md to
// its claim that the methods it names are the whole remote surface.
//
// What makes a method remote is that it RETURNS AN ERROR: the app may have no
// live composition yet, the name may be unknown, or the session's Grant may not
// reach it, and a client has to be told which. A new method that returns none
// is reported as well, unless helpers names it, so neither kind can be added in
// silence.
func TestTheArchitectureDocListsEveryRemoteMethod(t *testing.T) {
	methods := map[string]bool{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		maps.Copy(methods, serviceMethods(f))
	}
	doc, err := os.ReadFile("../docs/architecture/control.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range surfaceProblems(methods, helpers, string(doc)) {
		t.Error(p)
	}
}

// serviceMethods is each exported method of Service in f, and whether its last
// result is an error.
func serviceMethods(f *ast.File) map[string]bool {
	out := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || !fn.Name.IsExported() {
			continue
		}
		recv := fn.Recv.List[0].Type
		if star, ok := recv.(*ast.StarExpr); ok {
			recv = star.X
		}
		if id, ok := recv.(*ast.Ident); !ok || id.Name != "Service" {
			continue
		}
		fails := false
		if r := fn.Type.Results; r != nil && len(r.List) > 0 {
			id, ok := r.List[len(r.List)-1].Type.(*ast.Ident)
			fails = ok && id.Name == "error"
		}
		out[fn.Name.Name] = fails
	}
	return out
}

// surfaceProblems compares the methods with the list in doc, both ways.
func surfaceProblems(methods map[string]bool, helpers []string, doc string) []string {
	const from, to = "The methods are the whole remote surface:", "Failures are classified"
	_, list, ok := strings.Cut(doc, from)
	list, _, ok2 := strings.Cut(list, to)
	if !ok || !ok2 {
		return []string{"docs/architecture/control.md has no list between " + from + " and " + to +
			". Point this test at the new wording"}
	}
	var listed, problems []string
	for _, m := range regexp.MustCompile("`([A-Z][A-Za-z0-9_]*)`").FindAllStringSubmatch(list, -1) {
		listed = append(listed, m[1])
		if !methods[m[1]] {
			problems = append(problems, "docs/architecture/control.md lists "+m[1]+
				" as remote, and Service has no such method that returns an error")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(methods)) {
		helper := slices.Contains(helpers, name)
		switch {
		case methods[name] && !slices.Contains(listed, name):
			problems = append(problems, "Service."+name+" returns an error, so a transport "+
				"can offer it, and docs/architecture/control.md does not list it")
		case !methods[name] && !helper:
			problems = append(problems, "Service."+name+" returns no error. If a remote "+
				"client calls it, it needs one; if not, add it to helpers")
		}
	}
	for _, name := range helpers {
		if fails, ok := methods[name]; !ok || fails {
			problems = append(problems, "helpers names "+name+
				", and Service has no such method without an error")
		}
	}
	return problems
}

func TestTheRemoteSurfaceCheckSeesEachDifference(t *testing.T) {
	const src = `package control
func (s *Service) Tree(depth int) (*Node, error) { return nil, nil }
func (s Service) Focus(name string) error        { return nil }
func (s *Service) Bind() *Context                { return nil }
func (s *Service) scoped() error                 { return nil }
func (g *Grant) Allows() error                   { return nil }
func Open() error                                { return nil }
`
	const doc = "The methods are the whole remote surface: the tree (`Tree`), `v1Tools()`, " +
		"focus (`Focus`). Failures are classified (`KindNotFound`)."
	for _, tc := range []struct {
		name, src, doc string
		want           string // the start of the only problem, "" for none
	}{
		{"they agree", src, doc, ""},
		{"a name with a digit", src + "func (s *Service) Tree2() error { return nil }\n",
			strings.Replace(doc, "`Tree`", "`Tree`/`Tree2`", 1), ""},
		{"a method that is not listed", src + "func (s *Service) Resize() error { return nil }\n", doc,
			"Service.Resize returns an error"},
		{"a method without an error", src + "func (s *Service) Count() int { return 0 }\n", doc,
			"Service.Count returns no error"},
		{"a listed method that is gone", src, strings.Replace(doc, "`Focus`", "`Focus`/`Blur`", 1),
			"docs/architecture/control.md lists Blur"},
		{"a listed helper", src, strings.Replace(doc, "`Focus`", "`Focus`/`Bind`", 1),
			"docs/architecture/control.md lists Bind"},
		{"a helper that is gone", strings.Replace(src, ") Bind(", ") bind(", 1), doc,
			"helpers names Bind"},
		{"another wording", src, strings.Replace(doc, "whole", "full", 1),
			"docs/architecture/control.md has no list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), "fixture.go", tc.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			got := surfaceProblems(serviceMethods(f), []string{"Bind"}, tc.doc)
			if tc.want == "" && len(got) == 0 {
				return
			}
			if tc.want == "" || len(got) != 1 || !strings.HasPrefix(got[0], tc.want) {
				t.Errorf("got %q, want one that starts with %q", got, tc.want)
			}
		})
	}
}
