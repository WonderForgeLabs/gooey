package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey/serve"
)

const page = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:serve="wonderforge.io/gooey/serve">
  <VStack>
    <Text Name="Count">{{.Count}}</Text>
    <TextBox Name="Who" Text="{{.Who}}"/>
    <Button Name="Add" Content="Add" Click="{{serve:Command ` + "`add` .Who" + `}}"/>
    <Button Name="Break" Content="Break" Click="{{serve:Command ` + "`break`" + `}}"/>
  </VStack>
</Gooey>`

func surface() serve.Surface {
	return serve.Surface{Kind: serve.KindPage, Version: 3, Markup: []byte(page), Values: map[string]any{"Count": "0", "Who": ""}}
}

// got is one message, as the page reads it.
type got struct {
	Snapshot, Diff *struct {
		Revision, FromRevision, ToRevision string
		Surface                            struct{ ID, Kind, Version string }
		Node                               map[string]any
		Ops                                []struct {
			Op, ID string
			Fields map[string]any
		}
		Requests []struct{ RequestID, Capability, Fn string }
	}
	Refused, Ended string
}

// client is the page's side of one view.
type client struct {
	t    *testing.T
	v    *View
	msgs chan got
	log  *bytes.Buffer
}

func start(t *testing.T, open Open, caps ...string) *client {
	t.Helper()
	c := &client{t: t, msgs: make(chan got, 64), log: &bytes.Buffer{}}
	opened := make(chan struct{})
	c.v = newView(func(ctx context.Context, v *View) (serve.Surface, serve.Config, error) {
		<-opened // so that c.v and its log are set
		return open(ctx, v)
	}, "s1", serve.Hello{Client: "test", RoleSetVersion: serve.RoleSetVersion, Capabilities: caps}, func(b []byte) {
		var m got
		if err := json.Unmarshal(b, &m); err != nil {
			t.Errorf("a message that is no JSON: %s", b)
		}
		c.msgs <- m
	})
	c.v.log = c.log
	close(opened)
	t.Cleanup(c.v.close)
	return c
}

func (c *client) next() got {
	c.t.Helper()
	select {
	case m := <-c.msgs:
		return m
	case <-time.After(10 * time.Second):
		c.t.Fatal("no message came")
		return got{}
	}
}

func (c *client) quiet() {
	c.t.Helper()
	select {
	case m := <-c.msgs:
		c.t.Fatalf("a message nobody waited for: %+v", m)
	case <-time.After(50 * time.Millisecond):
	}
}

// id finds the node that markup named name.
func id(t *testing.T, n map[string]any, name string) string {
	t.Helper()
	if s, _ := n["id"].(string); strings.HasSuffix(s, "n:"+name) {
		return s
	}
	kids, _ := n["children"].([]any)
	for _, k := range kids {
		if s := id(t, k.(map[string]any), name); s != "" {
			return s
		}
	}
	return ""
}

func TestAPageOpensActsAndGetsNewValues(t *testing.T) {
	c := start(t, func(_ context.Context, v *View) (serve.Surface, serve.Config, error) {
		return surface(), serve.Config{OnCommand: func(_, name string, args []string) error {
			if name == "break" {
				return errors.New("a detail for the log")
			}
			// Two steps in one command: the page sees both, in order.
			if err := v.SetValues(map[string]any{"Count": "adding"}); err != nil {
				return err
			}
			return v.SetValues(map[string]any{"Count": "1 " + args[0]})
		}}, nil
	})
	first := c.next()
	if s := first.Snapshot; s == nil || s.Surface.ID != "s1" || s.Surface.Kind != "page" || s.Surface.Version != "3" {
		t.Fatalf("the first message is not the surface's snapshot: %+v", first)
	}
	node := first.Snapshot.Node
	who, add := id(t, node, "Who"), id(t, node, "Add")
	name := "Ada"
	c.v.act(serve.Act{NodeID: who, SetValue: &name})
	if d := c.next().Diff; d == nil || len(d.Ops) != 1 || d.Ops[0].ID != who || d.FromRevision != first.Snapshot.Revision {
		t.Fatalf("typed text gave %+v", d)
	}
	c.v.act(serve.Act{NodeID: add, Invoke: "Click"})
	one, two := c.next().Diff, c.next().Diff
	if one.Ops[0].Fields["name"] != "adding" || two.Ops[0].Fields["name"] != "1 Ada" || one.ToRevision != two.FromRevision {
		t.Fatalf("the command's two steps came as %+v and %+v", one, two)
	}
	if err := c.v.SetValues(map[string]any{"Count": "2"}); err != nil {
		t.Fatal(err)
	}
	if d := c.next().Diff; d.Ops[0].Fields["name"] != "2" {
		t.Fatalf("a value the program changed came as %+v", d)
	}
	if err := c.v.SetValues(map[string]any{"Count": "2"}); err != nil {
		t.Fatal(err)
	}
	c.quiet() // the same value is no news
	if err := c.v.SetValues(map[string]any{"Nope": "2"}); err == nil {
		t.Fatal("a value the surface does not have was taken")
	}

	c.v.act(serve.Act{NodeID: id(t, node, "Break"), Invoke: "Click"})
	if m := c.next(); m.Refused != failed {
		t.Fatalf("a command that failed gave %+v", m)
	}
	c.v.close()
	c.v.act(serve.Act{NodeID: add, Invoke: "Click"})
	if err := c.v.SetValues(map[string]any{"Count": "3"}); err != nil {
		t.Fatal(err)
	}
	c.quiet()
}

func TestARefusedActAndAStaleOneSendTheWholeTree(t *testing.T) {
	c := start(t, func(context.Context, *View) (serve.Surface, serve.Config, error) {
		return surface(), serve.Config{OnCommand: func(string, string, []string) error { return nil }}, nil
	})
	node := c.next().Snapshot.Node
	for _, tc := range []struct{ node, want string }{
		{id(t, node, "Count"), "That was refused: "},
		{"gone", stale},
	} {
		c.v.act(serve.Act{NodeID: tc.node, Invoke: "Click"})
		if m := c.next(); !strings.HasPrefix(m.Refused, tc.want) {
			t.Errorf("an act on %q gave %+v", tc.node, m)
		}
		if m := c.next(); m.Snapshot == nil {
			t.Errorf("an act on %q was followed by %+v, not by the whole tree", tc.node, m)
		}
	}
}

func TestValuesSetWhileThePageOpensAreInItsFirstTree(t *testing.T) {
	c := start(t, func(_ context.Context, v *View) (serve.Surface, serve.Config, error) {
		for _, vals := range []map[string]any{{"Count": "early"}, {"Count": 7}, {"Nope": ""}} {
			if err := v.SetValues(vals); err != nil {
				t.Error(err)
			}
		}
		return surface(), serve.Config{OnCommand: func(string, string, []string) error { return nil }}, nil
	})
	b, _ := json.Marshal(c.next().Snapshot.Node)
	if !strings.Contains(string(b), `"early"`) {
		t.Fatalf("the first tree does not have the value: %s", b)
	}
	c.quiet()
	c.v.close()
	for _, want := range []string{`"Count" is int`, `no value "Nope"`} {
		if !strings.Contains(c.log.String(), want) {
			t.Errorf("the log does not say %s: %s", want, c.log)
		}
	}
}

func TestAPageThatCannotOpenSaysSoAndKeepsTheReason(t *testing.T) {
	c := start(t, func(context.Context, *View) (serve.Surface, serve.Config, error) {
		return serve.Surface{}, serve.Config{}, errors.New("the reason")
	})
	if m := c.next(); m.Ended != notOpened {
		t.Fatalf("got %+v", m)
	}
	<-c.v.ctx.Done()
	if !strings.Contains(c.log.String(), "the reason") {
		t.Errorf("the log has %q", c.log)
	}
}

func TestACapabilityIsAskedForOnceAndItsAnswerShows(t *testing.T) {
	const src = `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:nfc="wonderforge.io/gooey/cap/nfc">
  <VStack>
    <Text Name="Tag">{{.Tag}}</Text>
    <Button Name="Read" Content="Read" Click="{{nfc:Read ` + "`ntag`" + ` | into .Tag}}"/>
  </VStack>
</Gooey>`
	c := start(t, func(context.Context, *View) (serve.Surface, serve.Config, error) {
		return serve.Surface{Kind: serve.KindPage, Markup: []byte(src), Values: map[string]any{"Tag": "none"}}, serve.Config{}, nil
	}, "nfc")
	c.v.act(serve.Act{NodeID: id(t, c.next().Snapshot.Node, "Read"), Invoke: "Click"})
	d := c.next().Diff
	if len(d.Requests) != 1 || d.Requests[0].Capability != "nfc" || d.Requests[0].Fn != "Read" {
		t.Fatalf("the act asked for %+v", d.Requests)
	}
	c.v.act(serve.Act{CapabilityResult: &serve.CapabilityResult{RequestID: d.Requests[0].RequestID, Value: "S-12"}})
	d = c.next().Diff
	if len(d.Requests) != 0 || len(d.Ops) != 1 || d.Ops[0].Fields["name"] != "S-12" {
		t.Fatalf("the answer gave %+v", d)
	}
}
