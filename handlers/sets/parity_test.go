package sethandlers_test

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/WonderForgeLabs/gooey"
	sethandlers "github.com/WonderForgeLabs/gooey/handlers/sets"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// parityFile is the schema of testdata/parity.json
// (docs/specs/2026-12-21-gooey-packs-wasm.md §9). The same file is read
// through the WASM pack by the Rust host's tests, so a case here is the
// native truth that build must match.
type parityFile struct {
	Cases []parityCase `json:"cases"`
}

type parityCase struct {
	Name      string      `json:"name"`
	Fn        string      `json:"fn"`
	Args      []parityArg `json:"args"`
	Want      *string     `json:"want"`
	LoadError *string     `json:"load_error"`
}

// parityArg is {"literal": text} or {"bound": path, "text": value}.
type parityArg struct {
	Literal *string `json:"literal"`
	Bound   *string `json:"bound"`
	Text    *string `json:"text"`
}

func TestParityCasesNative(t *testing.T) {
	raw, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(raw) {
		t.Fatal("testdata/parity.json is not valid UTF-8; no case may hold invalid UTF-8 (spec §4)")
	}
	var f parityFile
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		t.Fatal(err)
	}
	parityCheckFile(t, f)

	markup.RegisterValues(sethandlers.URI, sethandlers.New())
	t.Cleanup(func() { markup.RegisterValues(sethandlers.URI, nil) })
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := parityRender(sethandlers.URI, c)
			if c.LoadError != nil {
				if err == nil {
					t.Fatalf("built, reading %q; want the load error %q", got, *c.LoadError)
				}
				if !strings.Contains(err.Error(), *c.LoadError) {
					t.Fatalf("load error %q does not contain %q", err, *c.LoadError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := "[" + *c.Want + "]"; got != want {
				t.Fatalf("screen reads %q, want %q", got, want)
			}
		})
	}
}

// parityCheckFile holds the file to its schema: unique names, exactly one
// of want and load_error, well-formed arguments with no backtick in a
// literal, valid UTF-8 everywhere, and at least one case of each kind.
// U+FFFD counts as invalid: encoding/json decodes a lone surrogate
// escape to it, so a decoded string cannot show the bad input otherwise.
func parityCheckFile(t *testing.T, f parityFile) {
	t.Helper()
	names := map[string]bool{}
	wants, loadErrors := 0, 0
	for _, c := range f.Cases {
		strs := []string{c.Name, c.Fn}
		if c.Name == "" || names[c.Name] {
			t.Errorf("case %q: a name must be non-empty and unique", c.Name)
		}
		names[c.Name] = true
		switch {
		case c.Want != nil && c.LoadError == nil:
			wants++
			strs = append(strs, *c.Want)
		case c.Want == nil && c.LoadError != nil:
			loadErrors++
			strs = append(strs, *c.LoadError)
		default:
			t.Errorf("case %q: has %s; a case has exactly one of want and load_error",
				c.Name, map[bool]string{true: "both", false: "neither"}[c.Want != nil])
		}
		for i, a := range c.Args {
			switch {
			case a.Literal != nil && a.Bound == nil && a.Text == nil:
				if strings.Contains(*a.Literal, "`") {
					t.Errorf("case %q: argument %d: a literal holds no backtick", c.Name, i+1)
				}
				strs = append(strs, *a.Literal)
			case a.Literal == nil && a.Bound != nil && a.Text != nil:
				strs = append(strs, *a.Bound, *a.Text)
			default:
				t.Errorf("case %q: argument %d is neither {literal} nor {bound, text}", c.Name, i+1)
			}
		}
		for _, s := range strs {
			if !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) {
				t.Errorf("case %q: %q is not valid UTF-8", c.Name, s)
			}
		}
	}
	if wants == 0 || loadErrors == 0 {
		t.Errorf("the file has %d want and %d load_error cases; it needs at least one of each", wants, loadErrors)
	}
}

// parityRender builds <Text>[{{ns:Fn args}}]</Text> with each bound
// argument a source holding its text, composes it 120 columns wide, and
// returns the row right-trimmed, or the build's error.
func parityRender(uri string, c parityCase) (string, error) {
	vals := map[string]any{}
	var call strings.Builder
	call.WriteString("{{ns:" + c.Fn)
	for _, a := range c.Args {
		if a.Literal != nil {
			call.WriteString(" `" + *a.Literal + "`")
			continue
		}
		call.WriteString(" ." + *a.Bound)
		vals[*a.Bound] = prop.NewSource(*a.Text)
	}
	call.WriteString("}}")
	var body strings.Builder
	if err := xml.EscapeText(&body, []byte("["+call.String()+"]")); err != nil {
		return "", err
	}
	src := `<Gooey xmlns:ns="` + uri + `"><Text>` + body.String() + `</Text></Gooey>`
	comp, err := markup.Build([]byte(src), &markup.Context{Values: vals, Dispatcher: gooey.NewDispatcher()})
	if err != nil {
		return "", err
	}
	cmp := gooey.NewComposer(comp, 120, 1)
	cmp.Frame()
	return strings.TrimRight(render.RowText(cmp.Cells(), 0), " "), nil
}
