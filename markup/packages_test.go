package markup_test

// <Gooey.Packages> (docs/specs/2026-12-21-gooey-packs-wasm.md §6). Every
// message these tests assert is a row of the spec's §6.2 markup table,
// written out here rather than built from a format string, so a drift in
// the code's wording fails a test instead of following it.

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// pkgDigest is a well-formed Digest; pkgOther is another one.
var (
	pkgDigest = "sha256:" + strings.Repeat("a", 64)
	pkgOther  = "sha256:" + strings.Repeat("b", 64)
)

// pkgPage wraps a <Gooey.Packages> block in a page whose xmlns names
// every Id the table rows use, so a row fails for its own reason and
// not for the namespace check.
func pkgPage(block, body string) string {
	return `<Gooey xmlns:a="acme:t/a" xmlns:b="acme:t/b" xmlns:n="acme:t/n"` +
		` xmlns:hs="gooey.dev/handlers/str" xmlns:ws="wonderforge.io/gooey/serve">` +
		block + body + `</Gooey>`
}

// pkgValues registers a value provider for uri whose every function
// renders text, and revokes it when the test ends.
func pkgValues(t *testing.T, uri, text string) {
	t.Helper()
	markup.RegisterValues(uri, markup.ValueFunc(func(c *markup.Call) (*prop.Property[string], error) {
		return prop.NewComputed(func() string { return text }), nil
	}))
	t.Cleanup(func() { markup.RegisterValues(uri, nil) })
}

// pkgPaint builds src against ctx and returns its first row at 80
// columns, trailing blanks trimmed.
func pkgPaint(t *testing.T, src string, ctx *markup.Context) string {
	t.Helper()
	w, err := markup.Build([]byte(src), ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := gooey.NewComposer(w, 80, 1)
	c.Frame()
	return strings.TrimRight(render.RowText(c.Cells(), 0), " ")
}

// pkgRefused asserts both readers refuse src with an error containing want.
func pkgRefused(t *testing.T, src, want string, ctx *markup.Context) {
	t.Helper()
	if _, err := markup.Packages([]byte(src)); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Packages: err = %v, want it to contain %q", err, want)
	}
	if ctx == nil {
		ctx = &markup.Context{}
	}
	if _, err := markup.Build([]byte(src), ctx); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Build: err = %v, want it to contain %q", err, want)
	}
}

func TestPackagesReadsEachPackage(t *testing.T) {
	src := pkgPage(`<Gooey.Packages>
	    <Package Id="acme:t/a" Mode="wasm" Source="packs/a.wasm" Digest="`+pkgDigest+`"/>
	    <Package Id="acme:t/n"/>
	  </Gooey.Packages>`, `<Text>x</Text>`)
	got, err := markup.Packages([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []markup.PackageDecl{
		{ID: "acme:t/a", Mode: "wasm", Source: "packs/a.wasm", Digest: pkgDigest},
		{ID: "acme:t/n", Mode: "native"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Packages = %+v, want %+v", got, want)
	}

	none, err := markup.Packages([]byte(`<Gooey><Text>x</Text></Gooey>`))
	if err != nil || none != nil {
		t.Fatalf("a page with no block: Packages = %+v, %v; want nil, nil", none, err)
	}
}

func TestPackagesRefusesEachBadEntry(t *testing.T) {
	wasm := func(attrs string) string {
		return `<Gooey.Packages><Package Id="acme:t/a" Mode="wasm" ` + attrs + `/></Gooey.Packages>`
	}
	src := func(s string) string { return `Source="` + s + `" Digest="` + pkgDigest + `"` }
	dig := func(d string) string { return `Source="a.wasm" Digest="` + d + `"` }
	for _, tc := range []struct{ name, block, want string }{
		{"an attribute on the block", `<Gooey.Packages Discovery="auto"><Package Id="acme:t/n"/></Gooey.Packages>`,
			`<Gooey.Packages> takes no attributes in this version, got Discovery; list each package in a <Package> element`},
		{"another attribute on the block", `<Gooey.Packages DefaultMode="wasm"></Gooey.Packages>`,
			`<Gooey.Packages> takes no attributes in this version, got DefaultMode; list each package in a <Package> element`},
		{"a child other than Package", `<Gooey.Packages><Module Id="acme:t/a"/></Gooey.Packages>`,
			`<Gooey.Packages> holds <Package> elements only, got <Module>`},
		{"text in the block", `<Gooey.Packages> hello <Package Id="acme:t/n"/></Gooey.Packages>`,
			`<Gooey.Packages> holds <Package> elements only, got text "hello"`},
		{"no Id", `<Gooey.Packages><Package Mode="native"/></Gooey.Packages>`,
			`<Package> needs an Id`},
		{"an empty Id", `<Gooey.Packages><Package Id=""/></Gooey.Packages>`,
			`<Package> needs an Id`},
		{"two entries with one Id", `<Gooey.Packages><Package Id="acme:t/n"/><Package Id="acme:t/n"/></Gooey.Packages>`,
			`<Package Id="acme:t/n"> is declared twice`},
		{"an Id no xmlns names", `<Gooey.Packages><Package Id="acme:t/zz"/></Gooey.Packages>`,
			`<Package Id="acme:t/zz"> is declared, but no xmlns: in this document names it`},
		{"mode http", `<Gooey.Packages><Package Id="acme:t/a" Mode="http"/></Gooey.Packages>`,
			`<Package Id="acme:t/a" Mode="http">: mode http is not supported yet; this version runs native and wasm packages`},
		{"mode serve", `<Gooey.Packages><Package Id="acme:t/a" Mode="serve"/></Gooey.Packages>`,
			`<Package Id="acme:t/a" Mode="serve">: mode serve is not supported yet; this version runs native and wasm packages`},
		{"mode temporal", `<Gooey.Packages><Package Id="acme:t/a" Mode="temporal"/></Gooey.Packages>`,
			`<Package Id="acme:t/a" Mode="temporal">: mode temporal is not supported yet; this version runs native and wasm packages`},
		{"another mode", `<Gooey.Packages><Package Id="acme:t/a" Mode="Native"/></Gooey.Packages>`,
			`<Package Id="acme:t/a" Mode="Native">: the modes are native and wasm`},
		{"an empty mode", `<Gooey.Packages><Package Id="acme:t/a" Mode=""/></Gooey.Packages>`,
			`<Package Id="acme:t/a" Mode="">: the modes are native and wasm`},
		{"another attribute", `<Gooey.Packages><Package Id="acme:t/a" Endpoint="http://x"/></Gooey.Packages>`,
			`<Package Id="acme:t/a"> does not accept the attribute Endpoint`},
		{"a property element", `<Gooey.Packages><Package Id="acme:t/a"><Package.Configuration/></Package></Gooey.Packages>`,
			`<Package Id="acme:t/a"> takes no child elements in this version, got <Package.Configuration>`},
		{"a child element", `<Gooey.Packages><Package Id="acme:t/a"><Option/></Package></Gooey.Packages>`,
			`<Package Id="acme:t/a"> takes no child elements in this version, got <Option>`},
		{"text in a Package", `<Gooey.Packages><Package Id="acme:t/a">str</Package></Gooey.Packages>`,
			`<Package Id="acme:t/a"> takes no text`},
		{"a binding in Source", wasm(`Source="{{.S}}" Digest="` + pkgDigest + `"`),
			`<Package Id="acme:t/a"> Source is read once, at load, and must be a literal`},
		{"a binding in Mode", `<Gooey.Packages><Package Id="acme:t/a" Mode="{{.M}}"/></Gooey.Packages>`,
			`<Package Id="acme:t/a"> Mode is read once, at load, and must be a literal`},
		{"wasm without Source", wasm(`Digest="` + pkgDigest + `"`),
			`<Package Id="acme:t/a" Mode="wasm"> needs Source and Digest`},
		{"wasm without Digest", wasm(`Source="a.wasm"`),
			`<Package Id="acme:t/a" Mode="wasm"> needs Source and Digest`},
		{"native with Source", `<Gooey.Packages><Package Id="acme:t/n" Source="n.wasm"/></Gooey.Packages>`,
			`<Package Id="acme:t/n" Mode="native"> takes no Source or Digest: a native package is the host's own`},
		{"native with Digest", `<Gooey.Packages><Package Id="acme:t/n" Mode="native" Digest="` + pkgDigest + `"/></Gooey.Packages>`,
			`<Package Id="acme:t/n" Mode="native"> takes no Source or Digest: a native package is the host's own`},
		{"a data: Source", wasm(src("data:x")),
			`<Package Id="acme:t/a">: Source "data:x": only a file beside the document is supported in this version`},
		{"a scheme with a plus", wasm(src("a+b:x")),
			`<Package Id="acme:t/a">: Source "a+b:x": only a file beside the document is supported in this version`},
		{"an https Source", wasm(src("https://example.com/a.wasm")),
			`<Package Id="acme:t/a">: Source "https://example.com/a.wasm": only a file beside the document is supported in this version`},
		{"an absolute Source", wasm(src("/packs/a.wasm")),
			`<Package Id="acme:t/a">: Source "/packs/a.wasm" must be a path relative to the document's directory, with no ".."`},
		{"a Source that climbs", wasm(src("../a.wasm")),
			`<Package Id="acme:t/a">: Source "../a.wasm" must be a path relative to the document's directory, with no ".."`},
		{"a Source that climbs inside", wasm(src("packs/../a.wasm")),
			`<Package Id="acme:t/a">: Source "packs/../a.wasm" must be a path relative to the document's directory, with no ".."`},
		{"an empty Source", wasm(src("")),
			`<Package Id="acme:t/a">: Source "" must be a path relative to the document's directory, with no ".."`},
		{"a dot Source", wasm(src(".")),
			`<Package Id="acme:t/a">: Source "." must be a path relative to the document's directory, with no ".."`},
		{"an uppercase Digest", wasm(dig("sha256:" + strings.Repeat("A", 64))),
			`<Package Id="acme:t/a">: Digest "sha256:` + strings.Repeat("A", 64) + `" must be sha256: and 64 lowercase hex digits`},
		{"a short Digest", wasm(dig("sha256:abc")),
			`<Package Id="acme:t/a">: Digest "sha256:abc" must be sha256: and 64 lowercase hex digits`},
		{"another algorithm", wasm(dig("md5:" + strings.Repeat("a", 64))),
			`<Package Id="acme:t/a">: Digest "md5:` + strings.Repeat("a", 64) + `" must be sha256: and 64 lowercase hex digits`},
		{"an empty Digest", wasm(dig("")),
			`<Package Id="acme:t/a">: Digest "" must be sha256: and 64 lowercase hex digits`},
		{"a reserved handlers Id", `<Gooey.Packages><Package Id="gooey.dev/handlers/str" Mode="wasm" ` + src("s.wasm") + `/></Gooey.Packages>`,
			`<Package Id="gooey.dev/handlers/str" Mode="wasm">: "gooey.dev/handlers/str" is a native package of this host; a WASM package needs an Id of its own`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkgRefused(t, pkgPage(tc.block, `<Text>x</Text>`), tc.want, nil)
		})
	}

	// The whitespace the spec allows: between entries, around them, and
	// inside an entry. Each of these reads and builds.
	pkgValues(t, "acme:t/n", "n")
	loaded := map[string]markup.PackageDecl{
		"acme:t/a": {ID: "acme:t/a", Mode: "wasm", Source: "a.wasm", Digest: pkgDigest},
	}
	for _, tc := range []struct{ name, block string }{
		{"newlines between entries", "<Gooey.Packages>\n\t<Package Id=\"acme:t/n\"/>\n\n  <Package Id=\"acme:t/a\" Mode=\"wasm\" " + src("a.wasm") + "/>\n</Gooey.Packages>"},
		{"whitespace inside an entry", "<Gooey.Packages><Package Id=\"acme:t/n\"> \n\t </Package></Gooey.Packages>"},
		{"an empty block", "<Gooey.Packages>\n</Gooey.Packages>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := pkgPage(tc.block, `<Text>x</Text>`)
			if _, err := markup.Packages([]byte(s)); err != nil {
				t.Fatalf("Packages: %v", err)
			}
			if _, err := markup.Build([]byte(s), &markup.Context{LoadedPackages: loaded}); err != nil {
				t.Fatalf("Build: %v", err)
			}
		})
	}
}

func TestADuplicatePackageIdIsALoadError(t *testing.T) {
	s := pkgPage(`<Gooey.Packages>
	    <Package Id="acme:t/a" Mode="wasm" Source="a.wasm" Digest="`+pkgDigest+`"/>
	    <Package Id="acme:t/a" Mode="wasm" Source="b.wasm" Digest="`+pkgOther+`"/>
	  </Gooey.Packages>`, `<Text>x</Text>`)
	pkgRefused(t, s, `markup: <Package Id="acme:t/a"> is declared twice`, nil)
}

func TestAWasmPackageUnderAReservedPrefixIsALoadError(t *testing.T) {
	for _, id := range []string{"gooey.dev/handlers/str", "wonderforge.io/gooey/serve"} {
		t.Run(id, func(t *testing.T) {
			s := pkgPage(`<Gooey.Packages><Package Id="`+id+`" Mode="wasm" Source="p.wasm" Digest="`+pkgDigest+`"/></Gooey.Packages>`, `<Text>x</Text>`)
			pkgRefused(t, s, `markup: <Package Id="`+id+`" Mode="wasm">: "`+id+`" is a native package of this host; a WASM package needs an Id of its own`, nil)
		})
	}
}

func TestAPackageNoNamespaceNamesIsALoadError(t *testing.T) {
	// The block names acme:t/x; the page's xmlns: tables name a, b and n.
	s := pkgPage(`<Gooey.Packages><Package Id="acme:t/x"/></Gooey.Packages>`, `<Text>x</Text>`)
	pkgRefused(t, s, `markup: <Package Id="acme:t/x"> is declared, but no xmlns: in this document names it`, nil)
}

func TestANativePackageTheHostLacksIsALoadError(t *testing.T) {
	s := `<Gooey xmlns:z="acme:none"><Gooey.Packages><Package Id="acme:none"/></Gooey.Packages><Text>x</Text></Gooey>`
	if _, err := markup.Packages([]byte(s)); err != nil {
		t.Fatalf("Packages needs no registry, so it reads the entry: %v", err)
	}
	_, err := markup.Build([]byte(s), &markup.Context{})
	want := `markup: <Package Id="acme:none" Mode="native">: this host has no native package "acme:none"`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build: err = %v, want it to contain %q", err, want)
	}

	// Either registry is a native provider: a handler provider counts.
	markup.RegisterHandlers("acme:none", markup.HandlerFunc(func(c *markup.Call) (gooey.Command, error) {
		return gooey.Command(func() {}), nil
	}))
	t.Cleanup(func() { markup.RegisterHandlers("acme:none", nil) })
	if _, err := markup.Build([]byte(s), &markup.Context{}); err != nil {
		t.Fatalf("Build with a handler provider: %v", err)
	}
}

func TestAWasmPackageTheHostDidNotLoadIsALoadError(t *testing.T) {
	s := `<Gooey xmlns:w="acme:t/w"><Gooey.Packages>` +
		`<Package Id="acme:t/w" Mode="wasm" Source="w.wasm" Digest="` + pkgDigest + `"/>` +
		`</Gooey.Packages><Text>[{{w:F}}]</Text></Gooey>`
	_, err := markup.Build([]byte(s), &markup.Context{})
	want := `markup: <Package Id="acme:t/w" Mode="wasm">: this host does not load WASM packages`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build: err = %v, want it to contain %q", err, want)
	}

	pkgValues(t, "acme:t/w", "wasm")
	ctx := &markup.Context{LoadedPackages: map[string]markup.PackageDecl{
		"acme:t/w": {ID: "acme:t/w", Mode: "wasm", Source: "w.wasm", Digest: pkgDigest},
	}}
	if got := pkgPaint(t, s, ctx); got != "[wasm]" {
		t.Fatalf("row = %q, want %q", got, "[wasm]")
	}
}

func TestANativePackageBuildsAsWithoutTheBlock(t *testing.T) {
	pkgValues(t, "acme:t/native", "native text")
	without := `<Gooey xmlns:p="acme:t/native"><Text>[{{p:F}}]</Text></Gooey>`
	with := `<Gooey xmlns:p="acme:t/native"><Gooey.Packages><Package Id="acme:t/native" Mode="native"/></Gooey.Packages><Text>[{{p:F}}]</Text></Gooey>`
	a, b := pkgPaint(t, without, &markup.Context{}), pkgPaint(t, with, &markup.Context{})
	if a != b || a != "[native text]" {
		t.Fatalf("with the block %q, without %q; want both %q", b, a, "[native text]")
	}
}

func TestAControlFileMayNotDeclarePackages(t *testing.T) {
	const want = `<Gooey.Packages> belongs to the page; a control or include may not declare packages`
	pkgValues(t, "acme:t/c", "c")
	fsys := fstest.MapFS{"card.gooey": {Data: []byte(
		`<Gooey xmlns:c="acme:t/c"><Gooey.Packages><Package Id="acme:t/c"/></Gooey.Packages><Text>{{c:F}}</Text></Gooey>`)}}
	page := []byte(`<Gooey><Card/></Gooey>`)

	t.Run("include", func(t *testing.T) {
		_, err := markup.Build(page, &markup.Context{Includes: fsys})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to contain %q", err, want)
		}
	})
	t.Run("UserControl", func(t *testing.T) {
		ctx := &markup.Context{Components: map[string]markup.Builder{
			"Card": markup.UserControl(fsys, "card.gooey", func(e markup.Element, parent *markup.Context) (*markup.Context, error) {
				return &markup.Context{}, nil
			}),
		}}
		_, err := markup.Build(page, ctx)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %v, want it to contain %q", err, want)
		}
	})
}

func TestAnIncludeReachesAPageDeclaredPackage(t *testing.T) {
	pkgValues(t, "acme:a", "from the pack")
	fsys := fstest.MapFS{"card.gooey": {Data: []byte(
		`<Gooey xmlns:a="acme:a"><Text>[{{a:F}}]</Text></Gooey>`)}}
	page := `<Gooey xmlns:a="acme:a"><Gooey.Packages>` +
		`<Package Id="acme:a" Mode="wasm" Source="a.wasm" Digest="` + pkgDigest + `"/>` +
		`</Gooey.Packages><Card/></Gooey>`
	ctx := &markup.Context{Includes: fsys, LoadedPackages: map[string]markup.PackageDecl{
		"acme:a": {ID: "acme:a", Mode: "wasm", Source: "a.wasm", Digest: pkgDigest},
	}}
	if got := pkgPaint(t, page, ctx); got != "[from the pack]" {
		t.Fatalf("row = %q, want %q", got, "[from the pack]")
	}
}

func TestAChangedPackageIsALoadError(t *testing.T) {
	pkgValues(t, "acme:a", "a")
	loaded := map[string]markup.PackageDecl{
		"acme:a": {ID: "acme:a", Mode: "wasm", Source: "a.wasm", Digest: pkgDigest},
	}
	const want = `markup: <Package Id="acme:a" Mode="wasm">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them`
	for _, tc := range []struct{ name, source, digest string }{
		{"another Source", "b.wasm", pkgDigest},
		{"another Digest", "a.wasm", pkgOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := `<Gooey xmlns:a="acme:a"><Gooey.Packages>` +
				`<Package Id="acme:a" Mode="wasm" Source="` + tc.source + `" Digest="` + tc.digest + `"/>` +
				`</Gooey.Packages><Text>{{a:F}}</Text></Gooey>`
			if _, err := markup.Packages([]byte(s)); err != nil {
				t.Fatalf("Packages needs no LoadedPackages, so it reads the entry: %v", err)
			}
			_, err := markup.Build([]byte(s), &markup.Context{LoadedPackages: loaded})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Build: err = %v, want it to contain %q", err, want)
			}
		})
	}
}

func TestAnotherRootPropertyElementNamesBothSlots(t *testing.T) {
	const want = `markup: <Gooey> does not accept the property element <Gooey.Nope>; the root's slots are <Gooey.Resources> and <Gooey.Packages>`
	_, err := markup.Build([]byte(`<Gooey><Gooey.Nope/><Text>x</Text></Gooey>`), &markup.Context{})
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}
