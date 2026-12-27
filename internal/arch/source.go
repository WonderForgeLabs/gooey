package arch

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Kind is a thing in the source that a rule is about.
type Kind string

const (
	Reflection  Kind = "reflection"   // an import of reflect
	FdCall      Kind = "Fd call"      // a call x.Fd()
	ChildLayout Kind = "child layout" // x.Measure(…) or x.Arrange(…), but for x.Base's own
	FuncEvent   Kind = "func event"   // an exported field of type func()
	TreeWalk    Kind = "tree walk"    // a call x.ChildComponents()
	Goroutine   Kind = "goroutine"    // a go statement, or x.Go(f)
)

// Site is one place in the source that has something of a kind.
type Site struct {
	Kind Kind
	Dir  string
	File string // from the root of the tree
	Func string // the function around it, T.Method for a method, or T.Field
	Line int
}

func (s Site) String() string {
	if s.Func == "" {
		return fmt.Sprintf("%s:%d", s.File, s.Line)
	}
	return fmt.Sprintf("%s:%d (%s)", s.File, s.Line, s.Func)
}

// Sites finds what the rules are about in every Go file below fsys, but for
// tests and generated files. It reads syntax only, so it goes by the names
// of methods: a call x.Measure(size) counts whatever x is.
func Sites(fsys fs.FS) ([]Site, error) {
	var sites []Site
	err := walkGo(fsys, func(p string, src []byte) error {
		if strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return err
		}
		if ast.IsGenerated(f) {
			return nil
		}
		in := ""
		add := func(k Kind, at ast.Node) {
			sites = append(sites, Site{k, path.Dir(p), p, in, fset.Position(at.Pos()).Line})
		}
		for _, im := range f.Imports {
			if name, _ := strconv.Unquote(im.Path.Value); name == "reflect" {
				add(Reflection, im)
			}
		}
		for _, d := range f.Decls {
			in = declName(d)
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.GoStmt:
					add(Goroutine, n)
				case *ast.CallExpr:
					if k, ok := callKind(n); ok {
						add(k, n)
					}
				case *ast.TypeSpec:
					if st, ok := n.Type.(*ast.StructType); ok && n.Name.IsExported() {
						around := in // a type can stand in a function
						for _, name := range funcFields(st) {
							in = n.Name.Name + "." + name.Name
							add(FuncEvent, name)
						}
						in = around
					}
				}
				return true
			})
		}
		return nil
	})
	return sites, err
}

func declName(d ast.Decl) string {
	fn, ok := d.(*ast.FuncDecl)
	if !ok {
		return ""
	}
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name + "." + fn.Name.Name
		default:
			return fn.Name.Name
		}
	}
}

func callKind(c *ast.CallExpr) (Kind, bool) {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	switch name := sel.Sel.Name; {
	case name == "Fd" && len(c.Args) == 0:
		return FdCall, true
	case name == "ChildComponents" && len(c.Args) == 0:
		return TreeWalk, true
	case (name == "Measure" || name == "Arrange") && len(c.Args) == 1:
		// x.Base.Arrange(r) is how a component stores its own rectangle.
		base, ok := sel.X.(*ast.SelectorExpr)
		return ChildLayout, !ok || base.Sel.Name != "Base"
	case name == "Go" && len(c.Args) == 1:
		return Goroutine, true // of a sync.WaitGroup, or an errgroup
	}
	return "", false
}

// funcFields are the exported fields of type func(), with no parameter and no
// result. A field that has either is a callback and not an event.
func funcFields(st *ast.StructType) []*ast.Ident {
	var out []*ast.Ident
	for _, f := range st.Fields.List {
		ft, ok := f.Type.(*ast.FuncType)
		if !ok || ft.Params.NumFields() > 0 || ft.Results.NumFields() > 0 {
			continue
		}
		for _, n := range f.Names {
			if n.IsExported() {
				out = append(out, n)
			}
		}
	}
	return out
}

// Broken compares the sites with the rules, both ways: a site that a rule
// forbids and no exception names, an exception that no site needs, a goroutine
// nobody described, and a description of a goroutine that is gone.
func Broken(parts []Part, rules []Rule, jobs []Job, sites []Site) []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }

	type place struct {
		rule     string // or Goroutine, for a job
		file, fn string
	}
	used := map[place]int{}
	for _, s := range sites {
		p, _ := partOf(parts, s.Dir)
		if p == nil {
			continue // Problems reports it
		}
		if s.Kind == Goroutine {
			if p.Layer == Programs {
				continue
			}
			used[place{string(Goroutine), s.File, s.Func}]++
			if !slices.ContainsFunc(jobs, func(j Job) bool { return j.File == s.File && j.Func == s.Func }) {
				add("%s starts a goroutine that is not in Jobs (internal/arch/jobs.go). "+
					"Say there what it does and what ends it, and join it when its owner stops", s)
			}
			continue
		}
		for _, r := range rules {
			if r.Forbids != s.Kind || r.Where != nil && !r.Where(p) {
				continue
			}
			used[place{r.Name, s.File, s.Func}]++
			if !slices.ContainsFunc(r.Except, func(e SiteException) bool { return e.File == s.File && e.Func == s.Func }) {
				add("%s has a %s. %s", s, s.Kind, r.Says)
			}
		}
	}
	for _, r := range rules {
		for _, e := range r.Except {
			switch n := used[place{r.Name, e.File, e.Func}]; {
			case n == 0:
				add("the rule %q makes an exception for %s in %s, and there is no %s there. Remove it",
					r.Name, e.Func, e.File, r.Forbids)
			case n != max(1, e.Times):
				add("the rule %q makes an exception for %d %s in %s, %s, and there are %d. Look at each, then say Times: %d",
					r.Name, max(1, e.Times), r.Forbids, e.File, e.Func, n, n)
			}
			if e.Why == "" {
				add("the rule %q makes an exception for %s in %s and does not say why", r.Name, e.Func, e.File)
			}
		}
	}
	for _, j := range jobs {
		switch n := used[place{string(Goroutine), j.File, j.Func}]; {
		case n == 0:
			add("Jobs describes a goroutine in %s, %s, and there is none. Remove it", j.File, j.Func)
		case n != max(1, j.Times):
			add("Jobs describes a goroutine started in %d place of %s, %s, and there are %d. Describe each, then say Times: %d",
				max(1, j.Times), j.File, j.Func, n, n)
		}
		if j.Does == "" || j.Ends == "" || j.Joined == "" && j.NotJoined == "" {
			add("the job in %s, %s needs a Does, an Ends, and a Joined or a NotJoined", j.File, j.Func)
		}
	}
	slices.Sort(out)
	return out
}

// walkGo calls fn with each Go file below fsys, in every module. It skips
// vendor and node_modules, and what the go command does not see either:
// testdata, and names that start with a dot or an underscore.
func walkGo(fsys fs.FS, fn func(p string, src []byte) error) error {
	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		hidden := p != "." && (n[0] == '.' || n[0] == '_')
		if d.IsDir() {
			if hidden || n == "vendor" || n == "testdata" || n == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if hidden || !strings.HasSuffix(p, ".go") {
			return nil
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		return fn(p, src)
	})
}

// testsIn are the names of the Test functions by package directory.
func testsIn(fsys fs.FS) (map[string]bool, error) {
	names := map[string]bool{}
	err := walkGo(fsys, func(p string, src []byte) error {
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		for line := range bytes.Lines(src) {
			if rest, ok := bytes.CutPrefix(line, []byte("func Test")); ok {
				name, _, _ := bytes.Cut(rest, []byte("("))
				names[path.Dir(p)+"."+"Test"+string(name)] = true
			}
		}
		return nil
	})
	return names, err
}
