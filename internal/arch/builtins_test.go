package arch

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
)

func init() {
	generated["builtins"] = builtinTable
}

// builtins are the components that package components exports. The table on
// docs/architecture/components.md asks each one what it takes part in.
var builtins = []struct {
	c    gooey.Component
	does string
}{
	{&components.Text{}, "words, with the parts of a line in their own styles"},
	{&components.Button{}, "runs a command; a one-row label or a pill of pixels"},
	{&components.Checkbox{}, "a yes or no with a label"},
	{&components.Toggle{}, "the same, as a switch"},
	{&components.Segmented{}, "one of a few choices, side by side"},
	{&components.TextBox{}, "one line of text to edit, with its own error"},
	{&components.ColorPicker{}, "a color, picked on a plane of pixels or cells"},
	{&components.Gauge{}, "a value against a limit"},
	{&components.Sparkline{}, "a short history as bars"},
	{&components.ProgressBar{}, "how far, or that work goes on"},
	{&components.Spinner{}, "that work goes on, in one cell"},
	{&components.Image{}, "a picture, in pixels or in half blocks"},

	{&components.VStack{}, "children under each other"},
	{&components.HStack{}, "children beside each other"},
	{&components.Grid{}, "children in rows and columns"},
	{&components.Canvas{}, "children at their own coordinates"},
	{&components.Border{}, "a box with a title around one child"},
	{&components.ItemsView{}, "a row for each item, built from a template"},
	{&components.Tabs{}, "one page of several, with a strip to pick it"},
	{&components.ButtonBar{}, "buttons in a row, with arrows between them"},
	{&components.StatusBar{}, "three sections on one row"},
	{&components.MenuBar{}, "menus that open over the page"},
	{&components.Frozen{}, "shows its child, which does not act"},

	{&components.AdornmentLayer{}, "holds what is placed against another component"},
	{&components.ToastHost{}, "holds the messages that come and go"},
	{&components.Toast{}, "one such message"},
	{&components.DragGhost{}, "what follows the pointer in a drag"},

	{&components.Timer{}, "runs a command at an interval"},
	{&components.FileWatcher{}, "runs a command when a file changes"},
	{&components.Companion{}, "runs a program beside the page"},
	{&components.Tooltip{}, "a hint for the component that holds it"},
	{&components.ValidationMarker{}, "a floating error for the input that holds it"},
	{&components.TypeAhead{}, "typing moves the selection of the list that holds it"},
}

func builtinTable(string) (string, error) {
	is := func(yes bool) string {
		if yes {
			return "yes"
		}
		return ""
	}
	var b strings.Builder
	b.WriteString("\n| Component | What it is for | Focus | Keys | Mouse | Runs by itself | Over the page | Patch a child | Role |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	for _, x := range builtins {
		_, focus := x.c.(gooey.Focusable)
		_, keys := x.c.(gooey.KeyHandler)
		_, preview := x.c.(gooey.PreviewKeyHandler)
		_, mouse := x.c.(gooey.MouseHandler)
		_, moves := x.c.(gooey.MouseMoveHandler)
		_, starts := x.c.(gooey.Startable)
		_, over := x.c.(gooey.Overlay)
		_, sets := x.c.(gooey.ChildSetter)
		pointer := is(mouse)
		if moves {
			pointer = "yes, and drags"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			reflect.TypeOf(x.c).Elem().Name(), upperFirst(x.does),
			is(focus), is(keys || preview), pointer, is(starts), is(over), is(sets), string(gooey.SemanticsOf(x.c).Role))
	}
	b.WriteString("\n")
	return b.String(), nil
}

// TestTheTableNamesEachBuiltin: a component is an exported struct that embeds
// gooey.Base, so the source says which there are.
func TestTheTableNamesEachBuiltin(t *testing.T) {
	var want, got []string
	dir := os.DirFS("../../components")
	files, err := fs.Glob(dir, "*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || !ts.Name.IsExported() {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if ok && slices.ContainsFunc(st.Fields.List, isBase) {
				want = append(want, ts.Name.Name)
			}
			return false
		})
	}
	for _, x := range builtins {
		got = append(got, reflect.TypeOf(x.c).Elem().Name())
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) < 30 {
		t.Errorf("found only %d components, so this no longer reads the package", len(want))
	}
	if !slices.Equal(want, got) {
		t.Errorf("package components has\n%v\nand the table has\n%v\nChange builtins in internal/arch/builtins_test.go, then run go test ./internal/arch -update", want, got)
	}
}

// isBase says whether f is an embedded gooey.Base.
func isBase(f *ast.Field) bool {
	sel, ok := f.Type.(*ast.SelectorExpr)
	if !ok || len(f.Names) != 0 || sel.Sel.Name != "Base" {
		return false
	}
	from, ok := sel.X.(*ast.Ident)
	return ok && from.Name == "gooey"
}
