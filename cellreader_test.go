package gooey

import (
	"go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// runeReadMarker starts a comment line that says that a loop reads runes on
// purpose. It belongs to one loop: the one that starts on the next line, or
// else the innermost one around it.
const runeReadMarker = "rune read on purpose:"

// TestNoLoopBuildsTextFromCellRunes: a loop that builds a string from
// Cell.Rune writes render.Continuation into it, so no test that reads through
// it can hold a wide glyph (#516). It walks every module, so a new loop in a
// nested module turns the ROOT suite red.
func TestNoLoopBuildsTextFromCellRunes(t *testing.T) {
	paths, modules := treeWalk(t)
	marked := 0
	for _, path := range paths {
		fset := gotoken.NewFileSet()
		f, err := goparser.ParseFile(fset, path, nil, goparser.ParseComments)
		if err != nil || ast.IsGenerated(f) {
			continue
		}
		lines, skipped := runeReaders(fset, f)
		marked += skipped
		for _, line := range lines {
			t.Errorf("%s:%d builds text from Cell.Rune, which writes the continuation "+
				"marker of a wide glyph into it. Use render.RowText, render.SpanText or "+
				"render.BufferText. If the loop needs the runes, say why in a comment "+
				"that starts with %q%s", path, line, runeReadMarker,
				moduleNote(moduleOwningDir(filepath.Dir(path), modules)))
		}
	}
	if marked == 0 {
		t.Error("no loop in the tree carries the marker. The tests of the readers do, " +
			"so the matcher no longer sees the shape it looks for")
	}
}

// runeReaders is the line of each cell rune that a loop in f adds to text, and
// how many more the marker excuses. A cell is what At returns, an element of
// a Cells slice, or a local that holds either.
func runeReaders(fset *gotoken.FileSet, f *ast.File) (lines []int, marked int) {
	var loops []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, n)
		}
		return true
	})
	// Inspect goes from the outside in, so the last match is the innermost.
	innermost := func(at gotoken.Pos) (l ast.Node) {
		for _, n := range loops {
			if n.Pos() <= at && at < n.End() {
				l = n
			}
		}
		return l
	}
	excused := map[ast.Node]bool{}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if !strings.HasPrefix(strings.TrimSpace(strings.TrimLeft(c.Text, "/*")), runeReadMarker) {
				continue
			}
			l := innermost(c.Pos())
			for _, n := range loops {
				if fset.Position(n.Pos()).Line == fset.Position(g.End()).Line+1 {
					l = n
					break
				}
			}
			excused[l] = true
		}
	}
	seen := map[gotoken.Pos]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		var body *ast.BlockStmt
		tainted := map[string]bool{}
		switch l := n.(type) {
		case *ast.ForStmt:
			body = l.Body
		case *ast.RangeStmt:
			body = l.Body
			if v, ok := l.Value.(*ast.Ident); ok && isCells(l.X) {
				tainted[v.Name] = true
			}
		default:
			return true
		}
		report := func(at gotoken.Pos) {
			if seen[at] {
				return
			}
			seen[at] = true
			if excused[innermost(at)] {
				marked++
				return
			}
			lines = append(lines, fset.Position(at).Line)
		}
		ast.Inspect(body, func(n ast.Node) bool {
			switch s := n.(type) {
			case *ast.AssignStmt:
				for i, r := range s.Rhs {
					if s.Tok == gotoken.ADD_ASSIGN {
						if at := cellRune(r, tainted); at.IsValid() {
							report(at)
						}
						continue
					}
					if len(s.Lhs) != len(s.Rhs) {
						continue
					}
					switch l := s.Lhs[i].(type) {
					case *ast.Ident:
						if isCell(r, tainted) || isCellRune(r, tainted) {
							tainted[l.Name] = true
						} else if s.Tok == gotoken.DEFINE {
							delete(tainted, l.Name)
						}
						// s = s + string(cell.Rune)
						if b, ok := r.(*ast.BinaryExpr); ok && b.Op == gotoken.ADD {
							if at := cellRune(b, tainted); at.IsValid() {
								report(at)
							}
						}
					case *ast.IndexExpr:
						if at := cellRune(r, tainted); at.IsValid() {
							report(at)
						}
					}
				}
			case *ast.CallExpr:
				if !addsText(s) {
					return true
				}
				for _, a := range s.Args {
					if at := cellRune(a, tainted); at.IsValid() {
						report(at)
					}
				}
			}
			return true
		})
		return true
	})
	return lines, marked
}

// addsText is a call that adds its arguments to text being built.
func addsText(c *ast.CallExpr) bool {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name == "append"
	case *ast.SelectorExpr:
		switch f.Sel.Name {
		case "WriteRune", "WriteString", "Fprint", "Fprintf", "AppendRune":
			return true
		}
	}
	return false
}

func isCells(e ast.Expr) bool {
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Cells"
}

func isCell(e ast.Expr, tainted map[string]bool) bool {
	switch e := e.(type) {
	case *ast.CallExpr:
		s, ok := e.Fun.(*ast.SelectorExpr)
		return ok && s.Sel.Name == "At" && len(e.Args) == 2
	case *ast.IndexExpr:
		return isCells(e.X)
	case *ast.Ident:
		return tainted[e.Name]
	}
	return false
}

func isCellRune(e ast.Expr, tainted map[string]bool) bool {
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Rune" && isCell(s.X, tainted)
}

// cellRune is where e uses a cell's rune as a value. A comparison is a probe
// of the rune, not text, so it does not count.
func cellRune(e ast.Expr, tainted map[string]bool) (at gotoken.Pos) {
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			return n.Op == gotoken.ADD
		case *ast.SelectorExpr:
			if isCellRune(n, tainted) {
				at = n.Pos()
			}
			return false
		case *ast.Ident:
			if tainted[n.Name] {
				at = n.Pos()
			}
		}
		return !at.IsValid()
	})
	return at
}

func TestTheCellReaderMatcherSeesEverySpelling(t *testing.T) {
	for _, tc := range []struct {
		name, loop string
		want       int
	}{
		{"WriteRune", `for x := 0; x < 9; x++ { sb.WriteRune(b.At(x, y).Rune) }`, 1},
		{"append", `for x := 0; x < 9; x++ { out = append(out, f.Cells.At(x, y).Rune) }`, 1},
		{"concatenation", `for x := range 9 { s += string(b.At(x, y).Rune) }`, 1},
		{"long concatenation", `for x := range 9 { s = s + string(b.At(x, y).Rune) }`, 1},
		{"through a rune local", `for x := range 9 { r := b.At(x, y).Rune; sb.WriteRune(r) }`, 1},
		{"through a cell local", `for x := range 9 { c := b.At(x, y); sb.WriteString(string(c.Rune)) }`, 1},
		{"by index", `for x := range 9 { out[x] = b.Cells[x].Rune }`, 1},
		{"over the cells", `for _, c := range b.Cells { sb.WriteRune(c.Rune) }`, 1},
		{"nested loops report once", `for y := range 9 { for x := range 9 { sb.WriteRune(b.At(x, y).Rune) } }`, 1},
		{"formatted", `for x := range 9 { fmt.Fprintf(&sb, "%c", b.At(x, y).Rune) }`, 1},
		{"marked", "// rune read on purpose: a test\nfor x := range 9 { sb.WriteRune(b.At(x, y).Rune) }", 0},
		{"marked inside", "for x := range 9 {\n// rune read on purpose: a test\nsb.WriteRune(b.At(x, y).Rune)\n}", 0},
		{"one of two marked", "for range cs {\n// rune read on purpose: a test\nfor x := range 9 { sb.WriteRune(b.At(x, y).Rune) }\nfor x := range 9 { sb.WriteRune(b.At(x, y).Rune) }\n}", 1},
		{"the outer loop beside a marked one", "for x := range 9 {\nsb.WriteRune(b.At(x, y).Rune)\n// rune read on purpose: a test\nfor x := range 9 { sb.WriteRune(b.At(x, y).Rune) }\n}", 1},
		{"the marker of an outer loop", "// rune read on purpose: a test\nfor range cs {\nfor x := range 9 { sb.WriteRune(b.At(x, y).Rune) }\n}", 1},
		{"the marker in a sentence", "// no rune read on purpose: here\nfor x := range 9 { sb.WriteRune(b.At(x, y).Rune) }", 1},
		{"the cell's text", `for x := range 9 { sb.WriteString(b.At(x, y).Text()) }`, 0},
		{"a probe", `for x := range 9 { if b.At(x, y).Rune == 'x' { n++ } }`, 0},
		{"a key", `for _, ev := range evs { sb.WriteRune(ev.Rune) }`, 0},
		{"one cell", `sb.WriteRune(b.At(1, 1).Rune)`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fset := gotoken.NewFileSet()
			f, err := goparser.ParseFile(fset, "x.go", "package p\nfunc f() {\n"+tc.loop+"\n}\n", goparser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := runeReaders(fset, f); len(got) != tc.want {
				t.Errorf("found %s readers, want %d", strconv.Itoa(len(got)), tc.want)
			}
		})
	}
}
