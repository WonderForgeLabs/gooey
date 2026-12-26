package packs_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/hosts/player/packs"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

type loadCall struct{ id, source, digest string }

type checkCall struct {
	id, fn string
	args   []packs.Shape
}

type callCall struct {
	id, fn string
	args   []packs.Value
}

// fakeHost is a packs.Host whose answers are Go closures, recording
// every call. A nil closure answers as the fixture pack would: Load
// lists fxFunctions, Check passes, Call joins its arguments with ",".
type fakeHost struct {
	load  func(id, source, digest string) ([]packs.Function, error)
	check func(id, fn string, args []packs.Shape) error
	call  func(id, fn string, args []packs.Value) (packs.Value, error)

	declare  error
	declared [][]string

	loads  []loadCall
	checks []checkCall
	calls  []callCall

	// start answers Start when set; else calls are numbered from 1. The
	// test ends one with finish.
	start   func(id, fn string, args []packs.Value) (uint64, error)
	started []callCall
	mu      sync.Mutex
	ended   []packs.Finished
}

func (f *fakeHost) Start(id, fn string, args []packs.Value) (uint64, error) {
	f.started = append(f.started, callCall{id, fn, args})
	if f.start != nil {
		return f.start(id, fn, args)
	}
	return uint64(len(f.started)), nil
}

func (f *fakeHost) finish(e ...packs.Finished) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, e...)
}

func (f *fakeHost) Finished() []packs.Finished {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.ended
	f.ended = nil
	return e
}

var fxFunctions = []packs.Function{
	{Name: "Echo", Positions: packs.ValuePosition},
	{Name: "Picky", Positions: packs.ValuePosition},
	{Name: "Number", Positions: packs.ValuePosition},
	{Name: "Loop", Positions: packs.ValuePosition},
	{Name: "Shout", Positions: packs.EventPosition},
}

func (f *fakeHost) Strict() error { return nil }

func (f *fakeHost) Declare(ids []string) error {
	f.declared = append(f.declared, ids)
	return f.declare
}

func (f *fakeHost) Load(id, source, digest string) ([]packs.Function, error) {
	f.loads = append(f.loads, loadCall{id, source, digest})
	if f.load != nil {
		return f.load(id, source, digest)
	}
	return fxFunctions, nil
}

func (f *fakeHost) Check(id, fn string, args []packs.Shape) error {
	f.checks = append(f.checks, checkCall{id, fn, args})
	if f.check != nil {
		return f.check(id, fn, args)
	}
	return nil
}

func (f *fakeHost) Call(id, fn string, args []packs.Value) (packs.Value, error) {
	f.calls = append(f.calls, callCall{id, fn, args})
	if f.call != nil {
		return f.call(id, fn, args)
	}
	texts := make([]string, len(args))
	for i, a := range args {
		texts[i] = a.Text
	}
	return packs.Value{Kind: packs.KindText, Text: strings.Join(texts, ",")}, nil
}

const digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func wasm(id, source, digest string) markup.PackageDecl {
	return markup.PackageDecl{ID: id, Mode: "wasm", Source: source, Digest: digest}
}

// register runs packs.Register and removes every provider it registered
// when the test ends: the registries are process-wide.
func register(t *testing.T, h packs.Host, dir string, decls ...markup.PackageDecl) (map[string]markup.PackageDecl, error) {
	t.Helper()
	t.Cleanup(packs.Forget)
	return packs.Register(h, dir, decls)
}

// mustRegister registers acme:a (a.wasm, digestA) through h.
func mustRegister(t *testing.T, h packs.Host) {
	t.Helper()
	if _, err := register(t, h, ".", wasm("acme:a", "a.wasm", digestA)); err != nil {
		t.Fatal(err)
	}
}

// page is a document reaching acme:a through the prefix fx.
func page(body string) []byte {
	return []byte(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="acme:a">` + body + `</Gooey>`)
}

type built struct {
	comp *gooey.Composer
	ctx  *markup.Context
	disp *gooey.Dispatcher
}

func build(t *testing.T, body string, values map[string]any) (*built, error) {
	t.Helper()
	disp := gooey.NewDispatcher()
	ctx := &markup.Context{Values: values, Dispatcher: disp}
	root, err := markup.Build(page(body), ctx)
	if err != nil {
		return nil, err
	}
	return &built{comp: gooey.NewComposer(root, 80, 1), ctx: ctx, disp: disp}, nil
}

func mustBuild(t *testing.T, body string, values map[string]any) *built {
	t.Helper()
	b, err := build(t, body, values)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// row composes a frame and returns its first row, right-trimmed.
func (b *built) row() string {
	b.comp.Frame()
	return strings.TrimRight(render.RowText(b.comp.Cells(), 0), " ")
}

func TestRegisterLoadsEachWasmPackage(t *testing.T) {
	h := &fakeHost{}
	got, err := register(t, h, ".",
		wasm("acme:a", "a.wasm", digestA),
		markup.PackageDecl{ID: "acme:b", Mode: "native"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []loadCall{{"acme:a", "a.wasm", digestA}}; !slices.Equal(h.loads, want) {
		t.Fatalf("Load calls = %v, want %v", h.loads, want)
	}
	if want := map[string]markup.PackageDecl{"acme:a": wasm("acme:a", "a.wasm", digestA)}; !maps.Equal(got, want) {
		t.Fatalf("Register returned %v, want %v", got, want)
	}
}

func TestRegisterReusesAPackageThisRunLoaded(t *testing.T) {
	h := &fakeHost{}
	mustRegister(t, h)
	// As load.Document does before each document: the providers go, the
	// host's loaded pack stays.
	packs.Forget()
	got, err := register(t, h, ".", wasm("acme:a", "a.wasm", digestA))
	if err != nil {
		t.Fatal(err)
	}
	if len(h.loads) != 1 {
		t.Fatalf("Load calls = %v, want the first Register's only", h.loads)
	}
	if _, ok := got["acme:a"]; !ok {
		t.Fatalf("Register returned %v, want acme:a in it", got)
	}
	b := mustBuild(t, "<Text>{{fx:Echo `x` `y`}}</Text>", nil)
	if got := b.row(); got != "x,y" {
		t.Fatalf("screen reads %q, want %q", got, "x,y")
	}
}

func TestRegisterRefusesAChangedPackage(t *testing.T) {
	h := &fakeHost{}
	mustRegister(t, h)
	const want = `<Package Id="acme:a" Mode="wasm">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them`
	for name, d := range map[string]markup.PackageDecl{
		"another Source": wasm("acme:a", "b.wasm", digestA),
		"another Digest": wasm("acme:a", "a.wasm", digestB),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := register(t, h, ".", d)
			if err == nil || err.Error() != want {
				t.Fatalf("Register = %v, want %q", err, want)
			}
		})
	}
	if len(h.loads) != 1 {
		t.Fatalf("Load calls = %v, want the first Register's only", h.loads)
	}
}

func TestRegisterSaysWhichPackagesThePageHas(t *testing.T) {
	h := &fakeHost{}
	a, b := wasm("acme:a", "a.wasm", digestA), wasm("acme:b", "b.wasm", digestB)
	native := markup.PackageDecl{ID: "acme:n", Mode: "native"}
	for _, page := range [][]markup.PackageDecl{{a, native, b}, {b, a}, {b}} {
		if _, err := register(t, h, ".", page...); err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{{"acme:a", "acme:b"}, {"acme:b", "acme:a"}, {"acme:b"}}
	if !slices.EqualFunc(h.declared, want, slices.Equal[[]string]) {
		t.Fatalf("Declare was told %v, want %v", h.declared, want)
	}

	h = &fakeHost{declare: errors.New(hostile)}
	if _, err := register(t, h, ".", a); err == nil || err.Error() != escaped {
		t.Fatalf("Register = %v, want %q", err, escaped)
	}
	if len(h.loads) != 0 {
		t.Fatalf("Load calls = %v, want none after Declare failed", h.loads)
	}
}

func TestSourceIsJoinedToTheDocumentsDirectory(t *testing.T) {
	for dir, want := range map[string]string{
		"sub": "sub/packs/a.wasm",
		".":   "packs/a.wasm",
	} {
		t.Run(dir, func(t *testing.T) {
			h := &fakeHost{}
			if _, err := register(t, h, dir, wasm("acme:a", "packs/a.wasm", digestA)); err != nil {
				t.Fatal(err)
			}
			if len(h.loads) != 1 || h.loads[0].source != want {
				t.Fatalf("Load calls = %v, want one with source %q", h.loads, want)
			}
		})
	}
}

func TestARemoteSourceReachesTheHostUnchanged(t *testing.T) {
	const url = "gooey://h/acme/str"
	h := &fakeHost{}
	if _, err := register(t, h, "sub", wasm("acme:a", url, digestA)); err != nil {
		t.Fatal(err)
	}
	if len(h.loads) != 1 || h.loads[0].source != url {
		t.Fatalf("Load calls = %v, want one with source %q", h.loads, url)
	}
	h = &fakeHost{load: func(string, string, string) ([]packs.Function, error) {
		return nil, &packs.LoadError{Kind: packs.LoadDigestMismatch, Declared: digestA, Actual: digestB}
	}}
	_, err := register(t, h, "sub", wasm("acme:a", url, digestA))
	want := `package "acme:a" (` + url + `): ` + url + ` has digest ` + digestB + `; the document says ` + digestA
	if err == nil || err.Error() != want {
		t.Fatalf("Register = %v, want %q", err, want)
	}
}

func TestAWasmPackageWithANativeIdIsALoadError(t *testing.T) {
	markup.RegisterValues("acme:native", markup.ValueFunc(func(*markup.Call) (*prop.Property[string], error) {
		return prop.NewSource("native"), nil
	}))
	t.Cleanup(func() { markup.RegisterValues("acme:native", nil) })
	h := &fakeHost{}
	_, err := register(t, h, ".",
		wasm("acme:a", "a.wasm", digestA),
		wasm("acme:native", "n.wasm", digestB))
	const want = `<Package Id="acme:native" Mode="wasm">: "acme:native" is a native package of this host; a WASM package needs an Id of its own`
	if err == nil || err.Error() != want {
		t.Fatalf("Register = %v, want %q", err, want)
	}
	if len(h.loads) != 0 {
		t.Fatalf("Load calls = %v, want none: the check runs before any Load", h.loads)
	}
}

func TestALoadErrorNamesThePackage(t *testing.T) {
	cases := []struct {
		name string
		dir  string
		err  *packs.LoadError
		want string
	}{
		{"refused", ".", &packs.LoadError{Kind: packs.LoadRefused, Message: "this host does not grant WASM packages"},
			`package "acme:a" (a.wasm): this host does not grant WASM packages`},
		{"not found", ".", &packs.LoadError{Kind: packs.LoadNotFound, Message: "a.wasm: no such file in the document's root"},
			`package "acme:a" (a.wasm): a.wasm: no such file in the document's root`},
		{"invalid", ".", &packs.LoadError{Kind: packs.LoadInvalid, Message: "a.wasm is not a regular file"},
			`package "acme:a" (a.wasm): a.wasm is not a regular file`},
		{"digest mismatch", ".", &packs.LoadError{Kind: packs.LoadDigestMismatch, Declared: digestA, Actual: digestB},
			`package "acme:a" (a.wasm): a.wasm has digest ` + digestB + `; the document says ` + digestA},
		{"digest mismatch below the root", "sub", &packs.LoadError{Kind: packs.LoadDigestMismatch, Declared: digestA, Actual: digestB},
			`package "acme:a" (a.wasm): sub/a.wasm has digest ` + digestB + `; the document says ` + digestA},
		{"forbidden import", ".", &packs.LoadError{Kind: packs.LoadForbiddenImport, Message: "wasi:sockets/tcp@0.2.12"},
			`package "acme:a" (a.wasm): a.wasm imports wasi:sockets/tcp@0.2.12, which this host does not grant a pack`},
		{"trapped", ".", &packs.LoadError{Kind: packs.LoadTrapped, Message: "wasm trap: wasm `unreachable` instruction executed"},
			"package \"acme:a\" (a.wasm): the pack trapped while starting: wasm trap: wasm `unreachable` instruction executed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &fakeHost{load: func(string, string, string) ([]packs.Function, error) { return nil, c.err }}
			_, err := register(t, h, c.dir, wasm("acme:a", "a.wasm", digestA))
			if err == nil || err.Error() != c.want {
				t.Fatalf("Register = %v, want %q", err, c.want)
			}
		})
	}
}

func TestCheckRunsAtLoad(t *testing.T) {
	h := &fakeHost{check: func(string, string, []packs.Shape) error {
		return &packs.Failure{Kind: packs.FailPack, Message: "Picky takes literals only, got .X"}
	}}
	mustRegister(t, h)
	_, err := build(t, "<Text>{{fx:Picky .X}}</Text>", map[string]any{"X": prop.NewSource("x")})
	const want = "markup: {{fx:Picky …}}: Picky takes literals only, got .X"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build = %v, want an error containing %q", err, want)
	}
	want0 := []packs.Shape{{Literal: false, Text: "X"}}
	if len(h.checks) != 1 || h.checks[0].id != "acme:a" || h.checks[0].fn != "Picky" || !slices.Equal(h.checks[0].args, want0) {
		t.Fatalf("Check calls = %v, want one: acme:a Picky %v", h.checks, want0)
	}

	// Spec §4's "At load" column, row by row.
	rows := []struct {
		f    *packs.Failure
		want string
	}{
		{&packs.Failure{Kind: packs.FailPack, Message: "m"}, "m"},
		{&packs.Failure{Kind: packs.FailTrapped, Message: "m"}, `package "acme:a": the pack trapped: m`},
		{&packs.Failure{Kind: packs.FailOutOfFuel}, `package "acme:a": the pack ran past its fuel limit`},
		{&packs.Failure{Kind: packs.FailOutOfMemory}, `package "acme:a": the pack ran past its memory limit`},
		{&packs.Failure{Kind: packs.FailTimedOut}, `package "acme:a": the pack ran past its time limit`},
		{&packs.Failure{Kind: packs.FailDisabled, Message: "m"}, "m"},
		{&packs.Failure{Kind: packs.FailNotLoaded, Message: "acme:a"}, `package "acme:a" is not loaded`},
	}
	for _, r := range rows {
		t.Run(r.want, func(t *testing.T) {
			h.check = func(string, string, []packs.Shape) error { return r.f }
			_, err := build(t, "<Text>{{fx:Echo `x`}}</Text>", nil)
			if want := "markup: {{fx:Echo …}}: " + r.want; err == nil || err.Error() != want {
				t.Fatalf("Build = %v, want %q", err, want)
			}
		})
	}
}

func TestValueCallsAreComputedOverEveryArgument(t *testing.T) {
	h := &fakeHost{}
	mustRegister(t, h)
	a, bsrc := prop.NewSource("1"), prop.NewSource("2")
	b := mustBuild(t, "<Text>{{fx:Echo .A .B}}</Text>", map[string]any{"A": a, "B": bsrc})
	if got := b.row(); got != "1,2" {
		t.Fatalf("screen reads %q, want %q", got, "1,2")
	}
	bsrc.Set("3")
	if got := b.row(); got != "1,3" {
		t.Fatalf("after B.Set(\"3\") the screen reads %q, want %q", got, "1,3")
	}
	last := h.calls[len(h.calls)-1]
	want := []packs.Value{{Kind: packs.KindText, Text: "1"}, {Kind: packs.KindText, Text: "3"}}
	if last.id != "acme:a" || last.fn != "Echo" || !slices.Equal(last.args, want) {
		t.Fatalf("last Call = %+v, want acme:a Echo %v", last, want)
	}
}

func TestAnInvalidUTF8ArgumentIsSentAsValidText(t *testing.T) {
	h := &fakeHost{}
	mustRegister(t, h)
	b := mustBuild(t, "<Text>{{fx:Echo .A}}</Text>", map[string]any{"A": prop.NewSource("a\xffb")})
	b.row()
	if len(h.calls) == 0 {
		t.Fatal("no Call reached the host")
	}
	if got := h.calls[0].args[0].Text; got != "a\uFFFDb" {
		t.Fatalf("Call got %q, want %q", got, "a\uFFFDb")
	}
}

func TestAFailedCallRendersAsAnError(t *testing.T) {
	rows := []struct {
		name string
		f    *packs.Failure
		want string
	}{
		{"pack", &packs.Failure{Kind: packs.FailPack, Message: "the pack said no"}, "the pack said no"},
		{"trapped", &packs.Failure{Kind: packs.FailTrapped, Message: "wasm trap"}, "the pack trapped: wasm trap"},
		{"out of fuel", &packs.Failure{Kind: packs.FailOutOfFuel}, "the pack ran past its fuel limit"},
		{"out of memory", &packs.Failure{Kind: packs.FailOutOfMemory}, "the pack ran past its memory limit"},
		{"timed out", &packs.Failure{Kind: packs.FailTimedOut}, "the pack ran past its time limit"},
		{"result too large", &packs.Failure{Kind: packs.FailResultTooLarge, Message: "the pack returned 9 bytes; a result may be at most 8"},
			"the pack returned 9 bytes; a result may be at most 8"},
		{"disabled", &packs.Failure{Kind: packs.FailDisabled, Message: `package "acme:a" failed 3 times and is disabled for this run`},
			`package "acme:a" failed 3 times and is disabled for this run`},
		{"not loaded", &packs.Failure{Kind: packs.FailNotLoaded, Message: "acme:a"}, `package "acme:a" is not loaded`},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			h := &fakeHost{call: func(string, string, []packs.Value) (packs.Value, error) { return packs.Value{}, r.f }}
			mustRegister(t, h)
			b := mustBuild(t, "<Text>{{fx:Loop}}</Text>", nil)
			if got, want := b.row(), "ERROR: fx:Loop: "+r.want; got != want {
				t.Fatalf("screen reads %q, want %q", got, want)
			}
		})
	}
}

// Of the kinds that are not text, an image is the one text cannot show.
func TestANonTextResultRendersAsAnError(t *testing.T) {
	h := &fakeHost{call: func(string, string, []packs.Value) (packs.Value, error) {
		return packs.Value{Kind: packs.KindImage}, nil
	}}
	mustRegister(t, h)
	b := mustBuild(t, "<Text>{{fx:Number}}</Text>", nil)
	if got, want := b.row(), "ERROR: fx:Number: the pack returned image, which text cannot show"; got != want {
		t.Fatalf("screen reads %q, want %q", got, want)
	}
}

// eventually drains b until want is what out holds.
func (b *built) eventually(t *testing.T, out *prop.Property[string], want string) {
	t.Helper()
	for range 500 {
		b.disp.Drain()
		if out.Get() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the target holds %q, want %q", out.Get(), want)
}

func clicker(t *testing.T, b *built, name string) func() {
	t.Helper()
	btn, err := markup.Find[*components.Button](b.ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	return btn.Click.Run
}

func sameCall(a, b callCall) bool {
	return a.id == b.id && a.fn == b.fn && slices.Equal(a.args, b.args)
}

func said(s string) packs.Value { return packs.Value{Kind: packs.KindText, Text: s} }

// An event starts the call and returns, and each result comes to its own
// target when its call ends, in whatever order they end.
func TestAnEventFunctionDeliversItsResult(t *testing.T) {
	h := &fakeHost{}
	mustRegister(t, h)
	in, one, two := prop.NewSource("hey\xff"), prop.NewSource("-"), prop.NewSource("-")
	b := mustBuild(t, `<HStack><Button Name="one" Content="1" Click="{{fx:Shout .A | into .One}}"/>`+
		`<Button Name="two" Content="2" Click="{{fx:Shout `+"`b`"+` | into .Two}}"/></HStack>`,
		map[string]any{"A": in, "One": one, "Two": two})
	clicker(t, b, "one")()
	in.Set("changed after the click")
	clicker(t, b, "two")()

	want := []callCall{{"acme:a", "Shout", []packs.Value{said("hey\uFFFD")}}, {"acme:a", "Shout", []packs.Value{said("b")}}}
	if !slices.EqualFunc(h.started, want, sameCall) || len(h.calls) != 0 {
		t.Fatalf("started %+v, called %+v; want %+v started", h.started, h.calls, want)
	}
	b.disp.Drain()
	if one.Get() != "-" || two.Get() != "-" {
		t.Fatalf("targets hold %q and %q before a call ended", one.Get(), two.Get())
	}
	h.finish(packs.Finished{Call: 2, Value: said("B")})
	b.eventually(t, two, "B")
	if one.Get() != "-" {
		t.Fatalf("the first target holds %q; its call has not ended", one.Get())
	}
	h.finish(packs.Finished{Call: 1, Err: &packs.Failure{Kind: packs.FailTimedOut}})
	b.eventually(t, one, "ERROR: fx:Shout: the pack ran past its time limit")

	// The player stops asking when no call runs, and starts again.
	clicker(t, b, "two")()
	h.finish(packs.Finished{Call: 3, Value: packs.Value{Kind: packs.KindInt, Int: 7}})
	b.eventually(t, two, "7")
}

// Two calls for one target can end in the other order: a search for "a"
// that is still running when one for "ab" is answered. The target keeps
// the answer of the call that was started last, a failure's text too.
func TestASlowAnswerDoesNotReplaceANewerOne(t *testing.T) {
	h := &fakeHost{}
	mustRegister(t, h)
	in, out, other := prop.NewSource("a"), prop.NewSource("-"), prop.NewSource("-")
	b := mustBuild(t, `<HStack><Button Name="go" Content="go" Click="{{fx:Shout .In | into .Out}}"/>`+
		`<Button Name="again" Content="again" Click="{{fx:Shout .In | into .Out}}"/>`+
		`<Button Name="other" Content="other" Click="{{fx:Shout .In | into .Other}}"/></HStack>`,
		map[string]any{"In": in, "Out": out, "Other": other})
	clicker(t, b, "go")()
	in.Set("ab")
	clicker(t, b, "again")()
	clicker(t, b, "other")()
	h.finish(packs.Finished{Call: 2, Value: said("AB")})
	b.eventually(t, out, "AB")
	h.finish(packs.Finished{Call: 1, Value: said("A")}, packs.Finished{Call: 3, Value: said("O")})
	b.eventually(t, other, "O")
	if got := out.Get(); got != "AB" {
		t.Fatalf("the target holds %q, the answer to a click before the last one; want %q", got, "AB")
	}

	// Answers that come in order all show, and a call that did not start is
	// the last thing asked too: its failure stays.
	clicker(t, b, "go")()
	h.start = func(string, string, []packs.Value) (uint64, error) {
		return 0, &packs.Failure{Kind: packs.FailBusy, Message: "too many"}
	}
	clicker(t, b, "go")()
	b.eventually(t, out, "ERROR: fx:Shout: too many")
	h.start = nil
	clicker(t, b, "other")()
	h.finish(packs.Finished{Call: 4, Value: said("C")}, packs.Finished{Call: 5, Value: said("P")})
	b.eventually(t, other, "P")
	if got := out.Get(); got != "ERROR: fx:Shout: too many" {
		t.Fatalf("the target holds %q, the answer to a click before the one that did not start", got)
	}
}

func TestAnEventCallThatDoesNotStartIsAnError(t *testing.T) {
	h := &fakeHost{start: func(string, string, []packs.Value) (uint64, error) {
		return 0, &packs.Failure{Kind: packs.FailBusy, Message: "too many"}
	}}
	mustRegister(t, h)
	out := prop.NewSource("-")
	b := mustBuild(t, `<Button Name="go" Content="go" Click="{{fx:Shout | into .Out}}"/>`, map[string]any{"Out": out})
	clicker(t, b, "go")()
	b.eventually(t, out, "ERROR: fx:Shout: too many")
}

func TestAnEventSiteNeedsATarget(t *testing.T) {
	mustRegister(t, &fakeHost{})
	_, err := build(t, `<Button Content="go" Click="{{fx:Shout}}"/>`, nil)
	if err == nil || !strings.Contains(err.Error(), "Shout needs a result target") {
		t.Fatalf("err = %v", err)
	}
}

func TestAValueSiteOfAnEventFunctionIsALoadError(t *testing.T) {
	mustRegister(t, &fakeHost{})
	_, err := build(t, "<Text>{{fx:Shout `x`}}</Text>", nil)
	const want = `{{fx:Shout …}} is in a value position, but Shout is an event function of package "acme:a": invoke it from an event attribute`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build = %v, want an error containing %q", err, want)
	}
}

func TestAnEventSiteOfAValueFunctionIsALoadError(t *testing.T) {
	mustRegister(t, &fakeHost{})
	_, err := build(t, `<Button Content="go" Click="{{fx:Echo .A | into .Out}}"/>`,
		map[string]any{"A": prop.NewSource(""), "Out": prop.NewSource("")})
	const want = `Echo is a value function of package "acme:a": write {{fx:Echo …}} where a binding goes`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Build = %v, want an error containing %q", err, want)
	}
}

// Ruling 10: both providers are registered whatever positions the pack
// lists, so a site in the other position gets the player's message, not
// markup's "no registered provider".
func TestASinglePositionPackGetsThePlayersMessage(t *testing.T) {
	cases := []struct {
		name, body, want string
		fns              []packs.Function
	}{
		{"an event site of a value-only pack",
			`<Button Content="go" Click="{{fx:Echo .A | into .Out}}"/>`,
			`Echo is a value function of package "acme:a": write {{fx:Echo …}} where a binding goes`,
			[]packs.Function{{Name: "Echo", Positions: packs.ValuePosition}}},
		{"a value site of an event-only pack",
			"<Text>{{fx:Shout `x`}}</Text>",
			`{{fx:Shout …}} is in a value position, but Shout is an event function of package "acme:a": invoke it from an event attribute`,
			[]packs.Function{{Name: "Shout", Positions: packs.EventPosition}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mustRegister(t, &fakeHost{load: func(string, string, string) ([]packs.Function, error) { return c.fns, nil }})
			_, err := build(t, c.body, map[string]any{"A": prop.NewSource(""), "Out": prop.NewSource("")})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Build = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

func TestAnUnlistedFunctionReachesCheck(t *testing.T) {
	const unknown = `unknown function "Nope"; fx provides: Echo`
	for name, body := range map[string]string{
		"value site": "<Text>{{fx:Nope}}</Text>",
		"event site": `<Button Content="go" Click="{{fx:Nope | into .Out}}"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			h := &fakeHost{
				load: func(string, string, string) ([]packs.Function, error) {
					return []packs.Function{{Name: "Echo", Positions: packs.ValuePosition}}, nil
				},
				check: func(_, fn string, _ []packs.Shape) error {
					return &packs.Failure{Kind: packs.FailPack, Message: `unknown function "` + fn + `"; fx provides: Echo`}
				},
			}
			mustRegister(t, h)
			_, err := build(t, body, map[string]any{"Out": prop.NewSource("")})
			if err == nil || !strings.Contains(err.Error(), unknown) {
				t.Fatalf("Build = %v, want an error containing %q", err, unknown)
			}
			if len(h.checks) != 1 || h.checks[0].fn != "Nope" {
				t.Fatalf("Check calls = %v, want one for Nope", h.checks)
			}
		})
	}
}

func TestRegisterForgetsTheLastRegistersProviders(t *testing.T) {
	mustRegister(t, &fakeHost{})
	if _, err := register(t, &fakeHost{}, "."); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(markup.RegisteredValues(), "acme:a") || slices.Contains(markup.RegisteredHandlers(), "acme:a") {
		t.Fatal("acme:a still has a provider after a Register that does not declare it")
	}
}

// The text from a pack or the host that the player writes outside the
// renderer (load errors, its stderr) carries no terminal control.
const hostile = "a\x1bb\x07c\u009bd\x7fe"
const escaped = `a\x1bb\x07c\u009bd\x7fe`

func TestEscapeControlsWritesEachControlAsAnEscape(t *testing.T) {
	if got := packs.EscapeControls(hostile); got != escaped {
		t.Fatalf("EscapeControls(%q) = %q, want %q", hostile, got, escaped)
	}
	if got := packs.EscapeControls("héllo 日本 \uFFFD"); got != "héllo 日本 \uFFFD" {
		t.Fatalf("EscapeControls changed text with no control: %q", got)
	}
	// A lone 0x9B is CSI on a terminal that does not read UTF-8, so an
	// invalid byte is escaped like a control.
	for in, want := range map[string]string{"a\x9bb": `a\x9bb`, "a\xffb": `a\xffb`} {
		if got := packs.EscapeControls(in); got != want {
			t.Errorf("EscapeControls(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRegisterEscapesTheIdAndSourceInItsErrors(t *testing.T) {
	const id, idEscaped = "acme:\x1bn", `acme:\x1bn`
	t.Run("a native Id", func(t *testing.T) {
		markup.RegisterValues(id, markup.ValueFunc(func(*markup.Call) (*prop.Property[string], error) {
			return prop.NewSource("native"), nil
		}))
		t.Cleanup(func() { markup.RegisterValues(id, nil) })
		_, err := register(t, &fakeHost{}, ".", wasm(id, "n.wasm", digestA))
		want := `<Package Id="` + idEscaped + `" Mode="wasm">: "` + idEscaped + `" is a native package of this host; a WASM package needs an Id of its own`
		if err == nil || err.Error() != want {
			t.Fatalf("Register = %v, want %q", err, want)
		}
	})
	t.Run("a changed package", func(t *testing.T) {
		h := &fakeHost{}
		if _, err := register(t, h, ".", wasm(id, "a.wasm", digestA)); err != nil {
			t.Fatal(err)
		}
		_, err := register(t, h, ".", wasm(id, "b.wasm", digestA))
		want := `<Package Id="` + idEscaped + `" Mode="wasm">: the packages changed since gooey started (Source or Digest differs); restart gooey to load them`
		if err == nil || err.Error() != want {
			t.Fatalf("Register = %v, want %q", err, want)
		}
	})
}

func TestPackAndHostTextIsEscapedInMessages(t *testing.T) {
	t.Run("a load error", func(t *testing.T) {
		h := &fakeHost{load: func(string, string, string) ([]packs.Function, error) {
			return nil, &packs.LoadError{Kind: packs.LoadInvalid, Message: hostile}
		}}
		_, err := register(t, h, ".", wasm("acme:a", "a.wasm", digestA))
		if want := `package "acme:a" (a.wasm): ` + escaped; err == nil || err.Error() != want {
			t.Fatalf("Register = %v, want %q", err, want)
		}
	})
	t.Run("a LoadError", func(t *testing.T) {
		e := &packs.LoadError{Kind: packs.LoadTrapped, Message: hostile}
		if want := "the pack trapped while starting: " + escaped; e.Error() != want {
			t.Fatalf("Error() = %q, want %q", e.Error(), want)
		}
		d := &packs.LoadError{Kind: packs.LoadDigestMismatch, Declared: hostile, Actual: hostile}
		if want := "has digest " + escaped + "; the document says " + escaped; d.Error() != want {
			t.Fatalf("Error() = %q, want %q", d.Error(), want)
		}
	})
	t.Run("a check failure", func(t *testing.T) {
		mustRegister(t, &fakeHost{check: func(string, string, []packs.Shape) error {
			return &packs.Failure{Kind: packs.FailPack, Message: hostile}
		}})
		_, err := build(t, "<Text>{{fx:Echo `x`}}</Text>", nil)
		if want := "markup: {{fx:Echo …}}: " + escaped; err == nil || err.Error() != want {
			t.Fatalf("Build = %v, want %q", err, want)
		}
	})
	t.Run("the Id in a trapped check", func(t *testing.T) {
		// XML 1.0 allows a C1 control, such as CSI, in an attribute.
		const id = "acme:\u009b2J"
		h := &fakeHost{check: func(string, string, []packs.Shape) error {
			return &packs.Failure{Kind: packs.FailOutOfFuel}
		}}
		if _, err := register(t, h, ".", wasm(id, "a.wasm", digestA)); err != nil {
			t.Fatal(err)
		}
		src := `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:fx="` + id + `"><Text>{{fx:Echo ` + "`x`" + `}}</Text></Gooey>`
		_, err := markup.Build([]byte(src), &markup.Context{})
		want := `markup: {{fx:Echo …}}: package "acme:\u009b2J": the pack ran past its fuel limit`
		if err == nil || err.Error() != want {
			t.Fatalf("Build = %v, want %q", err, want)
		}
	})
	t.Run("a call failure", func(t *testing.T) {
		f := &packs.Failure{Kind: packs.FailTrapped, Message: hostile}
		if want := "the pack trapped: " + escaped; f.Error() != want {
			t.Fatalf("Error() = %q, want %q", f.Error(), want)
		}
	})
}
