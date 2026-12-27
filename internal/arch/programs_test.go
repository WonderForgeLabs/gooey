package arch

import (
	"fmt"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func init() {
	generated["programs"] = func(string) string { return programTables(programs) }
}

// shows are the folders whose folders are programs that show something.
var shows = []struct{ dir, what string }{
	{"apps", "each a module of its own, but for `intro`"},
	{"cmd", "in the root module, so with no heavy dependency"},
	{"grpc/cmd", "over gRPC, and in a browser"},
	{"mcp/cmd", "over MCP"},
	{"handlers/temporal/cmd", "with a Temporal server"},
	{"paint/cmd", "with 2D drawing"},
}

type program struct {
	dir, says string
}

// programs are those in dir, each with the first sentence of its own comment.
func programs(dir string) ([]program, error) {
	mains, err := filepath.Glob(filepath.Join("../..", filepath.FromSlash(dir), "*", "main.go"))
	if err != nil {
		return nil, err
	}
	var all []program
	for _, file := range mains {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments|parser.PackageClauseOnly)
		if err != nil {
			return nil, err
		}
		name := filepath.Base(filepath.Dir(file))
		says := new(doc.Package).Synopsis(f.Doc.Text())
		if says == "" {
			return nil, fmt.Errorf("%s/%s says nothing about itself above its package clause", dir, name)
		}
		says = strings.TrimPrefix(strings.TrimPrefix(says, name+": "), name+" is ")
		all = append(all, program{path.Join(dir, name), upperFirst(says)})
	}
	return all, nil
}

func programTables(in func(dir string) ([]program, error)) string {
	var b strings.Builder
	for _, s := range shows {
		all, err := in(s.dir)
		if err != nil {
			panic(err) // TestEachProgramSaysWhatItIs reports it
		}
		fmt.Fprintf(&b, "\n**`%s`**, %s\n\n| Program | What it says of itself |\n|---|---|\n", s.dir, s.what)
		for _, p := range all {
			says := strings.NewReplacer("|", "\\|", "<", "&lt;").Replace(p.says)
			fmt.Fprintf(&b, "| `%s` | %s |\n", p.dir, says)
		}
	}
	b.WriteString("\n")
	return b.String()
}

func TestEachProgramSaysWhatItIs(t *testing.T) {
	n := 0
	for _, s := range shows {
		all, err := programs(s.dir)
		if err != nil {
			t.Error(err)
		}
		if len(all) == 0 {
			t.Errorf("no program in %s, so this no longer reads it", s.dir)
		}
		n += len(all)
	}
	// A new */cmd folder must be in shows too.
	cmds, err := filepath.Glob("../../*/cmd")
	if err != nil {
		t.Fatal(err)
	}
	deep, err := filepath.Glob("../../*/*/cmd")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range append(cmds, deep...) {
		rel, err := filepath.Rel("../..", c)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		known := slices.ContainsFunc(shows, func(s struct{ dir, what string }) bool { return s.dir == rel })
		if !known && !slices.Contains(elsewhere, rel) {
			t.Errorf("%s holds programs that docs/architecture/programs.md does not list", rel)
		}
	}
	if _, err := os.Stat("../../cmd"); err != nil || n < 20 {
		t.Errorf("found only %d programs (%v)", n, err)
	}
}

// elsewhere are folders of programs that show nothing of gooey by themselves.
var elsewhere = []string{"hosts/registry/cmd", "apps/store/cmd"}
