package gooey

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

type subtreeNode struct {
	Base
	name string
	kids []Component
}

func (n *subtreeNode) Measure(Size) Size            { return Size{} }
func (n *subtreeNode) Render(*Frame)                {}
func (n *subtreeNode) ChildComponents() []Component { return n.kids }

func TestSubtreeYieldsEachContainerOnceInDocumentOrder(t *testing.T) {
	node := func(name string, kids ...Component) *subtreeNode { return &subtreeNode{name: name, kids: kids} }
	loop := node("loop")
	loop.kids = []Component{loop, loop}
	// Containers that all hold each other: a check of ancestors alone does not
	// end that walk in any useful time.
	all := make([]Component, 12)
	for i := range all {
		all[i] = node(string(rune('a' + i)))
	}
	for _, w := range all {
		w.(*subtreeNode).kids = all
	}
	shared := node("s", node("t"))
	for _, tc := range []struct {
		name, want string
		root       Component
		skip       string
	}{
		{"nil", "", nil, ""},
		{"in order", "r a b c d", node("r", node("a", node("b")), nil, node("c"), node("d")), ""},
		{"skip leaves out what is below, too", "r c", node("r", node("a", node("b")), node("c")), "a"},
		{"skip the root", "", node("r", node("a")), "r"},
		{"its own child twice", "loop", loop, ""},
		{"all hold each other", "a b c d e f g h i j k l", all[0], ""},
		{"one container in two places", "r s t", node("r", shared, shared), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var skip func(Component) bool
			if tc.skip != "" {
				skip = func(w Component) bool { return w.(*subtreeNode).name == tc.skip }
			}
			got := ""
			for w := range Subtree(tc.root, skip) {
				if got != "" {
					got += " "
				}
				got += w.(*subtreeNode).name
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	for range Subtree(node("r", node("a", node("b")), node("c")), nil) {
		break // must not go on, which would panic
	}
}

// TestEveryRecursiveWalkSaysWhatEndsIt finds each function that recurses over
// ChildComponents, and asks for a comment line that starts with "bounded:" and
// says what ends it on a tree with a cycle. The compiler cannot tell a walk
// that ends from one that does not, and on a tree without a cycle no test can.
//
// A search has no need of its own walk: Subtree is bounded.
func TestEveryRecursiveWalkSaysWhatEndsIt(t *testing.T) {
	paths, _ := treeWalk(t)
	dirs := map[string][]*ast.File{}
	fset := token.NewFileSet()
	for _, path := range paths {
		if regexp.MustCompile(`_test\.go$`).MatchString(path) {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil || ast.IsGenerated(f) {
			continue
		}
		dirs[filepath.Dir(path)] = append(dirs[filepath.Dir(path)], f)
	}
	found := 0
	for _, files := range dirs {
		walks, bare := recursiveWalks(files)
		found += len(walks)
		for _, fn := range bare {
			t.Errorf("%s: %s recurses over ChildComponents. Range over gooey.Subtree, or bound "+
				"the walk and say how in a comment line that starts with \"bounded:\"",
				fset.Position(fn.Pos()), fn.Name.Name)
		}
	}
	if found < 5 {
		t.Errorf("found %d recursive walks, which is too few for this tree: this test looks past them", found)
	}
}

var boundedLine = regexp.MustCompile(`(?m)^\s*(//)?\s*bounded:\s+\S`)

// recursiveWalks is each function of one package that can reach itself again
// and reads ChildComponents on the way, and those of them without a reason.
// Calls are matched by name, so two methods of one name count as one.
func recursiveWalks(files []*ast.File) (walks, bare []*ast.FuncDecl) {
	calls := map[string]map[string]bool{}
	reads := map[string]bool{}
	decls := map[string][]*ast.FuncDecl{}
	called := func(n ast.Node) (string, bool) {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return "", false
		}
		switch f := c.Fun.(type) {
		case *ast.Ident:
			return f.Name, true
		case *ast.SelectorExpr:
			return f.Sel.Name, true
		}
		return "", false
	}
	comments := map[*ast.FuncDecl]string{}
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			decls[name] = append(decls[name], fn)
			if calls[name] == nil {
				calls[name] = map[string]bool{}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if to, ok := called(n); ok {
					calls[name][to] = true
					reads[name] = reads[name] || to == "ChildComponents"
				}
				// A closure that calls the variable it is assigned to.
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 {
					id, ok1 := as.Lhs[0].(*ast.Ident)
					lit, ok2 := as.Rhs[0].(*ast.FuncLit)
					if ok1 && ok2 {
						ast.Inspect(lit, func(n ast.Node) bool {
							if to, ok := called(n); ok && to == id.Name {
								calls[name][name] = true
							}
							return true
						})
					}
				}
				return true
			})
			for _, g := range f.Comments {
				if fn.Doc == g || g.Pos() > fn.Pos() && g.End() < fn.End() {
					for _, c := range g.List {
						comments[fn] += c.Text + "\n"
					}
				}
			}
		}
	}
	reaches := func(from, to string) bool {
		seen := map[string]bool{}
		todo := []string{from}
		for len(todo) > 0 {
			at := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			for next := range calls[at] {
				if next == to {
					return true
				}
				if !seen[next] && decls[next] != nil {
					seen[next] = true
					todo = append(todo, next)
				}
			}
		}
		return false
	}
	for name, fns := range decls {
		if name == "ChildComponents" || !reaches(name, name) {
			continue
		}
		read := reads[name]
		for to := range calls[name] {
			// A helper that only hands the children over.
			read = read || reads[to] && !reaches(to, to)
		}
		if !read {
			continue
		}
		for _, fn := range fns {
			walks = append(walks, fn)
			if !boundedLine.MatchString(comments[fn]) {
				bare = append(bare, fn)
			}
		}
	}
	slices.SortFunc(bare, func(a, b *ast.FuncDecl) int { return int(a.Pos() - b.Pos()) })
	return walks, bare
}

func TestTheRecursiveWalkCheckSeesEachShape(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"direct", "func a(w C) { for _, k := range w.ChildComponents() { a(k) } }", "[a]"},
		{"through another function", "func a(w C) { for _, k := range w.ChildComponents() { b(k) } }\nfunc b(w C) { a(w) }", "[a]"},
		{"through a helper that reads", "func kids(w C) []C { return w.ChildComponents() }\nfunc a(w C) { for _, k := range kids(w) { a(k) } }", "[a]"},
		{"a method", "func (s *S) a(w C) { for _, k := range w.ChildComponents() { s.a(k) } }", "[a]"},
		{"a closure", "func a(r C) { var f func(C); f = func(w C) { for _, k := range w.ChildComponents() { f(k) } }; f(r) }", "[a]"},
		{"with a reason", "// a walks.\n//\n// bounded: met holds each container.\nfunc a(w C) { for _, k := range w.ChildComponents() { a(k) } }", "[]"},
		{"a reason inside", "func a(w C) {\n\t// bounded: by met.\n\tfor _, k := range w.ChildComponents() { a(k) }\n}", "[]"},
		{"the word in a sentence", "// a is not bounded: it hangs.\nfunc a(w C) { for _, k := range w.ChildComponents() { a(k) } }", "[a]"},
		{"no recursion", "func a(w C) { for _, k := range w.ChildComponents() { b(k) } }\nfunc b(w C) {}", "[]"},
		{"recursion without children", "func a(n int) { if n > 0 { a(n - 1) } }", "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), "fixture.go", "package p\n\n"+tc.src, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			_, bare := recursiveWalks([]*ast.File{f})
			names := []string{}
			for _, fn := range bare {
				names = append(names, fn.Name.Name)
			}
			if got := fmt.Sprint(names); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}
