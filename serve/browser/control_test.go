package browser

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/WonderForgeLabs/gooey/serve"
)

func (c *client) control(req map[string]any) (out struct {
	Source string
	Values map[string]any
	Error  string
}) {
	c.t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := json.Unmarshal(c.v.control(b), &out); err != nil {
		c.t.Fatal(err)
	}
	return out
}

func controlled(t *testing.T) *client {
	return start(t, func(_ context.Context, v *View) (serve.Surface, serve.Config, error) {
		s := surface()
		for k, x := range map[string]any{"N": 1, "Big": int64(2), "On": false, "F": 0.5, "Rows": []map[string]any{{"ID": "a"}}} {
			s.Values[k] = x
		}
		return s, serve.Config{OnCommand: func(_, name string, args []string) error {
			return v.SetValues(map[string]any{"Count": name + " " + strings.Join(args, ",")})
		}}, nil
	})
}

func TestThePageChangesAnOpenView(t *testing.T) {
	c := controlled(t)
	first := c.next().Snapshot
	name := "Ada"
	c.v.act(serve.Act{NodeID: id(t, first.Node, "Who"), SetValue: &name})
	c.next()

	if got := c.control(map[string]any{"method": "GetMarkup"}); got.Source != page {
		t.Errorf("the markup is %q, %s", got.Source, got.Error)
	}
	if got := c.control(map[string]any{"method": "ListValues"}); got.Values["Who"] != "Ada" || got.Values["N"] != 1.0 {
		t.Errorf("the values are %v, %s", got.Values, got.Error)
	}
	if got := c.control(map[string]any{"method": "SetProperty", "name": "Count", "value": "from the page"}); got.Error != "" {
		t.Fatal(got.Error)
	}
	if d := c.next().Diff; d == nil || d.Ops[0].Fields["name"] != "from the page" {
		t.Fatalf("the value came as %+v", d)
	}

	patch := `<Gooey xmlns="wonderforge.io/gooey/2026"><Text Name="Count" Style="warn">Now {{.Count}}</Text></Gooey>`
	if got := c.control(map[string]any{"method": "PatchMarkup", "name": "Count", "source": patch}); got.Error != "" {
		t.Fatal(got.Error)
	}
	s := c.next().Snapshot
	if s == nil || s.Surface.Version != "4" {
		t.Fatalf("the patch came as %+v", s)
	}
	// The program runs on: the button still has its command, and what was
	// typed is still there.
	c.v.act(serve.Act{NodeID: id(t, s.Node, "Add"), Invoke: "Click"})
	if d := c.next().Diff; d == nil || d.Ops[0].Fields["name"] != "Now add Ada" {
		t.Fatalf("the click came as %+v", d)
	}

	swap := `<Gooey xmlns="wonderforge.io/gooey/2026"><Text>{{.Who}}</Text></Gooey>`
	if got := c.control(map[string]any{"method": "ValidateMarkup", "source": swap}); got.Error != "" {
		t.Fatal(got.Error)
	}
	c.quiet()
	if got := c.control(map[string]any{"method": "SwapMarkup", "source": swap}); got.Error != "" {
		t.Fatal(got.Error)
	}
	if s := c.next().Snapshot; s == nil || s.Surface.Version != "5" || s.Node["name"] != "Ada" {
		t.Fatalf("the swap came as %+v", s)
	}
}

func TestAValueKeepsItsType(t *testing.T) {
	c := controlled(t)
	c.next()
	for _, x := range []struct {
		name  string
		value any
		err   string
	}{
		{"N", 7, ""}, {"Big", 8, ""}, {"On", true, ""}, {"F", 2, ""},
		{"N", 7.5, "a whole number"}, {"N", "7", "a whole number"}, {"Big", 1e300, "a whole number"}, {"On", 1, "true or false"},
		{"F", "x", "a number"}, {"Count", 1, "a string"}, {"Count", nil, "a string"},
		{"Rows", []any{}, "a list"}, {"Nope", 1, "no value"},
	} {
		if got := c.control(map[string]any{"method": "SetProperty", "name": x.name, "value": x.value}); (x.err == "") != (got.Error == "") || !strings.Contains(got.Error, x.err) {
			t.Errorf("%s = %v: %q", x.name, x.value, got.Error)
		}
	}
	if v := c.v.sess.Values(); v["N"] != 7 || v["Big"] != int64(8) || v["On"] != true || v["F"] != 2.0 {
		t.Errorf("the values are %v", v)
	}
	c.quiet() // nothing on the page shows them
}

func TestARefusedChangeLeavesTheView(t *testing.T) {
	c := controlled(t)
	c.next()
	for _, req := range []map[string]any{
		{"method": "SwapMarkup", "source": "<Gooey"},
		{"method": "PatchMarkup", "name": "Nobody", "source": page},
		{"method": "ValidateMarkup", "source": ""},
		{"method": "SendKeys"},
	} {
		if got := c.control(req); got.Error == "" {
			t.Errorf("%v was done", req)
		}
	}
	if got := c.v.control([]byte("{")); !strings.Contains(string(got), "error") {
		t.Errorf("no JSON was answered with %s", got)
	}
	c.quiet()
	c.v.sess.Close()
	if got := c.control(map[string]any{"method": "SwapMarkup", "source": page}); got.Error == "" {
		t.Error("a session that ended took new markup")
	}
	if m := c.next(); m.Ended == "" {
		t.Errorf("the page got %+v, and not that the view ended", m)
	}
	if got := c.control(map[string]any{"method": "GetMarkup"}); !strings.Contains(got.Error, "not open") {
		t.Errorf("a closed view answered %+v", got)
	}
}
