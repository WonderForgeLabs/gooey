package arch

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// module is the import path of the tree's root. A nested module's path is
// this plus its directory, so an import names a directory either way.
const module = "github.com/WonderForgeLabs/gooey"

// Package is what the check knows of one directory with Go files: each import,
// and a file that has it.
type Package struct {
	Imports     map[string]string // of the files that build into a program
	TestImports map[string]string // of the _test.go files
}

// Scan reads the imports of every Go file below fsys, whatever its build
// constraints. It skips vendor and node_modules, and what the go command does
// not see either: testdata, and names that start with a dot or an underscore.
func Scan(fsys fs.FS) (map[string]Package, error) {
	pkgs := map[string]Package{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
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
		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir := path.Dir(p)
		pkg, ok := pkgs[dir]
		if !ok {
			pkg = Package{Imports: map[string]string{}, TestImports: map[string]string{}}
			pkgs[dir] = pkg
		}
		into := pkg.Imports
		if strings.HasSuffix(p, "_test.go") {
			into = pkg.TestImports
		}
		for _, im := range f.Imports {
			name, err := strconv.Unquote(im.Path.Value)
			if err != nil {
				return err
			}
			into[name] = p
		}
		return nil
	})
	return pkgs, err
}

// dirOf is the directory in the tree that an import names, and whether it
// names one.
func dirOf(imp string) (string, bool) {
	if imp == module {
		return ".", true
	}
	return strings.CutPrefix(imp, module+"/")
}

// partOf is the part that dir belongs to: the one with the longest match.
func partOf(parts []Part, dir string) (part *Part, pattern string) {
	for i := range parts {
		for _, d := range parts[i].Dirs {
			if matches(d, dir) && len(d) > len(pattern) {
				part, pattern = &parts[i], d
			}
		}
	}
	return part, pattern
}

func matches(pattern, dir string) bool {
	if tree, ok := strings.CutSuffix(pattern, "/..."); ok {
		return dir == tree || strings.HasPrefix(dir, tree+"/")
	}
	return pattern == dir
}

// under reports whether imp is prefix or below it.
func under(imp, prefix string) bool {
	return imp == prefix || strings.HasPrefix(imp, prefix+"/")
}

func isPower(imp string) bool {
	return !slices.Contains(harmless, imp) &&
		slices.ContainsFunc(powers, func(p string) bool { return under(imp, p) })
}

// Problems compares the packages with the map, both ways, and says each
// difference in words that name the fix.
func Problems(parts []Part, pkgs map[string]Package) []string {
	c := checker{parts: parts, used: map[string]bool{}}
	c.table()
	for _, dir := range slices.Sorted(maps.Keys(pkgs)) {
		c.pkg(dir, pkgs[dir])
	}
	c.unused()
	slices.Sort(c.problems)
	return c.problems
}

type checker struct {
	parts    []Part
	used     map[string]bool // allowances that some import needed, see key
	problems []string
}

func (c *checker) add(format string, args ...any) {
	c.problems = append(c.problems, fmt.Sprintf(format, args...))
}

func key(part, kind, what string) string { return part + "\x00" + kind + "\x00" + what }

func (c *checker) part(name string) *Part {
	i := slices.IndexFunc(c.parts, func(p Part) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return &c.parts[i]
}

// table checks the map itself.
func (c *checker) table() {
	names, dirs := map[string]bool{}, map[string]string{}
	for _, p := range c.parts {
		if names[p.Name] {
			c.add("the map has two parts named %q", p.Name)
		}
		names[p.Name] = true
		if p.What == "" || p.Page == "" {
			c.add("part %q needs a What and a Page", p.Name)
		}
		for _, d := range p.Dirs {
			if other, ok := dirs[d]; ok {
				c.add("the map gives %s to both %q and %q", d, other, p.Name)
			}
			dirs[d] = p.Name
		}
		uses := slices.Clone(p.Uses)
		for _, e := range p.Only {
			if e.Why == "" {
				c.add("part %q lets %s import %s and does not say why", p.Name, e.Dir, e.Import)
			}
			if !slices.ContainsFunc(p.Dirs, func(d string) bool { return matches(d, e.Dir) }) {
				c.add("part %q has an exception for %s, which is not one of its folders", p.Name, e.Dir)
			}
			if c.part(e.Import) != nil {
				uses = append(uses, e.Import)
			}
		}
		for _, u := range uses {
			switch q := c.part(u); {
			case q == nil:
				c.add("part %q uses %q, and there is no such part", p.Name, u)
			case q.Layer > p.Layer:
				c.add("part %q (%s) uses %q (%s), which is a layer above it. "+
					"Imports only go down: move the shared piece down, or invert the call",
					p.Name, LayerName(p.Layer), u, LayerName(q.Layer))
			}
		}
	}
}

func (c *checker) pkg(dir string, pkg Package) {
	p, pattern := partOf(c.parts, dir)
	if p == nil {
		c.add("%s has no place on the map. Add it to a part in internal/arch/map.go, "+
			"or give it one of its own", dir)
		return
	}
	c.used[key(p.Name, "dir", pattern)] = true

	if p.Layer == Programs {
		return
	}
	for _, imp := range slices.Sorted(maps.Keys(pkg.TestImports)) {
		c.testImp(p, dir, imp, pkg.TestImports[imp])
	}
	for _, imp := range slices.Sorted(maps.Keys(pkg.Imports)) {
		c.imp(p, dir, imp, pkg.Imports[imp])
	}
}

// testImp checks one import of a test of p. A test may reach across parts: the
// core's own tests drive real components. It may not lean on a program, and a
// dependency from outside is as much a part of its module as any other.
func (c *checker) testImp(p *Part, dir, imp, file string) {
	if to, ok := dirOf(imp); ok {
		if q, _ := partOf(c.parts, to); q != nil && q.Layer == Programs {
			c.add("%s imports %s, a program. Not even a test may", file, to)
		}
		return
	}
	if !thirdParty(imp) || slices.ContainsFunc(p.ThirdParty, func(a string) bool { return under(imp, a) }) ||
		slices.ContainsFunc(p.Only, func(e Exception) bool { return e.Dir == dir && under(imp, e.Import) }) {
		return
	}
	for _, a := range p.ForTests {
		if under(imp, a) {
			c.used[key(p.Name, "test", a)] = true
			return
		}
	}
	c.add("%s imports %s, and the map does not allow the tests of %q that dependency", file, imp, p.Name)
}

func thirdParty(imp string) bool {
	host, _, _ := strings.Cut(imp, "/")
	return strings.Contains(host, ".")
}

// imp checks one import of a package of p.
func (c *checker) imp(p *Part, dir, imp, file string) {
	// what is the name an allowance would have, and allowed the list it is in.
	what, kind, allowed := imp, "", []string(nil)
	if to, ok := dirOf(imp); ok {
		q, _ := partOf(c.parts, to)
		if q == nil || q.Name == p.Name {
			return // an unplaced package is reported where it is declared
		}
		what, kind, allowed = q.Name, "part", p.Uses
	} else if thirdParty(imp) {
		kind, allowed = "third party", p.ThirdParty
	} else if isPower(imp) {
		kind, allowed = "power", p.Powers
	} else {
		return
	}

	for _, a := range allowed {
		if a == what || kind != "part" && under(what, a) {
			c.used[key(p.Name, kind, a)] = true
			return
		}
	}
	for _, e := range p.Only {
		if e.Dir == dir && (e.Import == what || kind == "third party" && under(what, e.Import)) {
			c.used[key(p.Name, "only", e.Dir+" "+e.Import)] = true
			return
		}
	}

	switch kind {
	case "part":
		c.add("%s imports %s, so %q uses %q, and the map does not allow it", file, imp, p.Name, what)
	case "third party":
		c.add("%s imports %s, and the map does not allow %q that dependency. "+
			"A heavy one belongs in a nested module (CLAUDE.md, Invariants)", file, imp, p.Name)
	case "power":
		c.add("%s imports %s, which reaches outside the process, and the map does not "+
			"allow %q to", file, imp, p.Name)
	}
}

// unused reports what the map allows and nothing needs. A leftover allowance
// is a door that nobody is watching.
func (c *checker) unused() {
	for _, p := range c.parts {
		check := func(kind string, list []string, format string) {
			for _, a := range list {
				if !c.used[key(p.Name, kind, a)] {
					c.add(format, p.Name, a)
				}
			}
		}
		check("dir", p.Dirs, "part %q names the folder %s, which holds no Go package")
		known := slices.DeleteFunc(slices.Clone(p.Uses), func(u string) bool { return c.part(u) == nil })
		check("part", known, "part %q may use %q and does not. Remove it from the map")
		check("third party", p.ThirdParty, "part %q may import %s and does not. Remove it from the map, "+
			"or move it to ForTests if a test does")
		check("test", p.ForTests, "the tests of %q may import %s and do not. Remove it from the map")
		check("power", p.Powers, "part %q may import %s and does not. Remove it from the map")
		for _, e := range p.Only {
			if !c.used[key(p.Name, "only", e.Dir+" "+e.Import)] {
				c.add("part %q lets %s import %s, and it does not. Remove the exception", p.Name, e.Dir, e.Import)
			}
		}
	}
}

// LayerName is a layer's name on the map.
func LayerName(l Layer) string {
	for _, row := range Layers {
		if row.Layer == l {
			return row.Name
		}
	}
	return fmt.Sprintf("layer %d", int(l))
}
