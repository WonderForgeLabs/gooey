package arch

import (
	"fmt"
	"go/doc"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func init() {
	generated["programs"] = programTables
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

// programs are those below dir, each with the first sentence of its own comment.
func programs(dir string) ([]program, error) {
	says := map[string]string{} // by the program's name
	err := walkGo(os.DirFS(filepath.Join(root, filepath.FromSlash(dir))), func(p string, src []byte) error {
		name := path.Dir(p)
		other := slices.ContainsFunc(elsewhere, func(e string) bool { return strings.HasPrefix(path.Join(dir, name), e+"/") })
		inner := strings.Contains("/"+name+"/", "/internal/") // a tool of one program
		if other || inner || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ParseComments|parser.PackageClauseOnly)
		if err == nil && f.Name.Name == "main" && says[name] == "" {
			says[name] = new(doc.Package).Synopsis(f.Doc.Text())
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	var all []program
	for _, name := range slices.Sorted(maps.Keys(says)) {
		if says[name] == "" {
			return nil, fmt.Errorf("%s/%s says nothing about itself above its package clause", dir, name)
		}
		s := strings.TrimPrefix(strings.TrimPrefix(says[name], name+": "), name+" is ")
		all = append(all, program{path.Join(dir, name), upperFirst(s)})
	}
	return all, nil
}

func programTables(string) (string, error) {
	var b strings.Builder
	for _, s := range shows {
		all, err := programs(s.dir)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\n**`%s`**, %s\n\n| Program | What it says of itself |\n|---|---|\n", s.dir, s.what)
		for _, p := range all {
			says := strings.NewReplacer("|", "\\|", "<", "&lt;").Replace(p.says)
			fmt.Fprintf(&b, "| `%s` | %s |\n", p.dir, says)
		}
	}
	b.WriteString("\n")
	return b.String(), nil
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
	// A new cmd folder must be in shows too.
	pkgs, err := Scan(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	cmds := map[string]bool{}
	for dir := range pkgs {
		if up := path.Dir(dir); path.Base(up) == "cmd" {
			cmds[up] = true
		}
	}
	for rel := range cmds {
		known := slices.ContainsFunc(shows, func(s struct{ dir, what string }) bool { return s.dir == rel })
		if !known && !slices.Contains(elsewhere, rel) {
			t.Errorf("%s holds programs that docs/architecture/programs.md does not list", rel)
		}
	}
	if n < 20 || !cmds["cmd"] {
		t.Errorf("found only %d programs, and folders %v", n, cmds)
	}
}

// elsewhere are folders of programs that show nothing of gooey by themselves.
var elsewhere = []string{"hosts/registry/cmd", "apps/store/cmd"}
