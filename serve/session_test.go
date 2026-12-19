package serve

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WonderForgeLabs/gooey/markup"
)

const nsDecls = `xmlns:serve="wonderforge.io/gooey/serve" xmlns:nfc="wonderforge.io/gooey/cap/nfc"`

// served wraps body in a document that declares the serve and nfc
// prefixes.
func served(body string) []byte { return []byte(`<Gooey ` + nsDecls + `>` + body + `</Gooey>`) }

func hello(caps ...string) Hello {
	return Hello{Client: "test", RoleSetVersion: RoleSetVersion, Capabilities: caps}
}

func open(t *testing.T, s Surface, h Hello, cfg Config) *Session {
	t.Helper()
	ss, err := Open(s, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ss.Close)
	return ss
}

func strp(s string) *string { return &s }

func snapshotDump(t *testing.T, s *Session) (string, int64) {
	t.Helper()
	n, rev := s.Snapshot()
	return dump(t, n), rev
}

const formDoc = `<VStack>
  <TextBox Name="who" Text="{{.Who}}"/>
  <Text Name="echo">{{.Who}}</Text>
  <Checkbox Name="ok" Label="ok" Checked="{{.OK}}"/>
  <Segmented Name="size" Options="S|M|L" Selected="{{.Size}}"/>
  <ItemsView Name="rows" Items="{{.Rows}}" Key="ID" Selected="{{.Row}}"><ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>
</VStack>`

func formSurface() Surface {
	return Surface{ID: "s1", Kind: KindPage, Version: 1, Revision: 3, Markup: served(formDoc), Values: map[string]any{
		"Who":  "",
		"OK":   false,
		"Size": 0,
		"Row":  0,
		"Rows": []map[string]any{{"ID": "a", "Label": "A"}, {"ID": "b", "Label": "B"}},
	}}
}

func TestOpenRefusesOldRoleSet(t *testing.T) {
	h := hello()
	h.RoleSetVersion = RoleSetVersion - 1
	s, err := Open(formSurface(), h, Config{})
	if err == nil {
		s.Close()
		t.Fatal("Open accepted a client on an older role set")
	}
	if !strings.Contains(err.Error(), "role set") {
		t.Errorf("error %q does not name the role set", err)
	}
}

func TestOpenRefusesMissingValue(t *testing.T) {
	sf := formSurface()
	delete(sf.Values, "Who")
	s, err := Open(sf, hello(), Config{})
	if err == nil {
		s.Close()
		t.Fatal("Open accepted markup that binds a value the surface does not hold")
	}
	if !strings.Contains(err.Error(), "Who") {
		t.Errorf("error %q does not name the missing value", err)
	}
}

func TestInvokeServeCommandCallsOnCommand(t *testing.T) {
	type call struct {
		surface, name string
		args          []string
	}
	var got []call
	cfg := Config{OnCommand: func(surfaceID, name string, args []string) error {
		got = append(got, call{surfaceID, name, args})
		if name == "fail" {
			return errors.New("refused by host")
		}
		return nil
	}}
	s := open(t, Surface{ID: "s1", Kind: KindPage, Markup: served(`<VStack>
  <TextBox Name="who" Text="{{.Who}}"/>
  <Button Name="go" Content="Go" Click="{{serve:Command ` + "`approve`" + ` .Who}}"/>
  <Button Name="bad" Content="Bad" Click="{{serve:Command ` + "`fail`" + `}}"/>
</VStack>`), Values: map[string]any{"Who": "ann"}}, hello(), cfg)

	_, rev := s.Snapshot()
	res, err := s.Apply(Act{SurfaceID: "s1", RevisionSeen: rev, NodeID: "r/n:go", Invoke: "Click"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].surface != "s1" || got[0].name != "approve" || !slices.Equal(got[0].args, []string{"ann"}) {
		t.Fatalf("OnCommand calls = %+v, want one (s1, approve, [ann])", got)
	}
	if res.Revision != rev || len(res.Ops) != 0 || res.Snapshot != nil {
		t.Errorf("a command that changes nothing gave %+v, want revision %d and no ops", res, rev)
	}

	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:bad", Invoke: "Click"}); err == nil || !strings.Contains(err.Error(), "refused by host") {
		t.Errorf("an OnCommand error gave %v, want it returned", err)
	}
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:go", Invoke: "Activate"}); err == nil {
		t.Error("invoking an action the node does not have was accepted")
	}
	if _, err := s.Apply(Act{SurfaceID: "other", NodeID: "r/n:go", Invoke: "Click"}); err == nil {
		t.Error("an act for another surface was accepted")
	}
	if len(got) != 2 {
		t.Errorf("OnCommand ran %d times, want 2", len(got))
	}
}

func TestSetValueUpdatesTheBoundPropertyAndDiffs(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	before, rev := s.Snapshot()
	if rev != 3 {
		t.Fatalf("revision %d, want the surface's 3", rev)
	}

	res, err := s.Apply(Act{SurfaceID: "s1", RevisionSeen: rev, NodeID: "r/n:who", SetValue: strp("ann")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Revision != 4 || len(res.Ops) == 0 {
		t.Fatalf("set_value gave revision %d with %d ops, want 4 and a diff", res.Revision, len(res.Ops))
	}
	after, rev := s.Snapshot()
	if rev != 4 {
		t.Errorf("Snapshot revision %d, want 4", rev)
	}
	if got := mustFind(t, after, "r/n:echo").Name; got != "ann" {
		t.Errorf("echo text = %q, want ann", got)
	}
	patched, err := Apply(before, res.Ops)
	if err != nil {
		t.Fatal(err)
	}
	if dump(t, patched) != dump(t, after) {
		t.Errorf("the ops do not turn the old snapshot into the new one:\n%s\n%s", dump(t, patched), dump(t, after))
	}
	if got := s.Values()["Who"]; got != "ann" {
		t.Errorf("Values()[Who] = %v, want ann", got)
	}

	for _, c := range []struct {
		node, value string
		key         string
		want        any
	}{
		{"r/n:ok", "true", "OK", true},
		{"r/n:size", "2", "Size", 2},
		{"r/n:rows", "1", "Row", 1},
	} {
		if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: c.node, SetValue: strp(c.value)}); err != nil {
			t.Fatalf("set %s = %s: %v", c.node, c.value, err)
		}
		if got := s.Values()[c.key]; got != c.want {
			t.Errorf("after set %s = %s, Values()[%s] = %v, want %v", c.node, c.value, c.key, got, c.want)
		}
	}

	_, rev = s.Snapshot()
	for _, c := range []struct{ node, value string }{
		{"r/n:ok", "maybe"},
		{"r/n:size", "two"},
		{"r/n:echo", "x"}, // a Text takes no value
	} {
		if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: c.node, SetValue: strp(c.value)}); err == nil {
			t.Errorf("set %s = %q was accepted", c.node, c.value)
		}
	}
	if got := s.Values()["OK"]; got != true {
		t.Errorf("a refused set wrote OK = %v", got)
	}
	if _, now := s.Snapshot(); now != rev {
		t.Errorf("refused sets moved the revision from %d to %d", rev, now)
	}
}

func TestStaleActOnRemovedNodeReturnsSnapshot(t *testing.T) {
	sf := formSurface()
	s := open(t, sf, hello(), Config{})
	want, rev := snapshotDump(t, s)

	res, err := s.Apply(Act{SurfaceID: "s1", RevisionSeen: rev - 1, NodeID: "r/n:rows/k:zz", Invoke: "Activate"})
	if !errors.Is(err, ErrStale) {
		t.Fatalf("an act on a node that is gone gave %v, want ErrStale", err)
	}
	if res.Snapshot == nil || dump(t, res.Snapshot) != want || res.Revision != rev {
		t.Fatalf("a stale act gave revision %d and snapshot %v, want the current tree at %d", res.Revision, res.Snapshot, rev)
	}
	if len(res.Ops) != 0 {
		t.Errorf("a stale act returned ops: %+v", res.Ops)
	}
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:gone", SetValue: strp("x")}); !errors.Is(err, ErrStale) {
		t.Errorf("a set_value on a node that is gone gave %v, want ErrStale", err)
	}
}

func TestStaleActOnLiveNodeApplies(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	_, rev := s.Snapshot()
	if _, err := s.Apply(Act{SurfaceID: "s1", RevisionSeen: rev, NodeID: "r/n:who", SetValue: strp("ann")}); err != nil {
		t.Fatal(err)
	}
	// The client still holds the older revision; the checkbox is live.
	res, err := s.Apply(Act{SurfaceID: "s1", RevisionSeen: rev, NodeID: "r/n:ok", SetValue: strp("true")})
	if err != nil {
		t.Fatalf("an act on a live node seen at an older revision: %v", err)
	}
	if res.Snapshot != nil || res.Revision != rev+2 || len(res.Ops) == 0 {
		t.Errorf("got revision %d, %d ops, snapshot %v; want revision %d and a diff", res.Revision, len(res.Ops), res.Snapshot != nil, rev+2)
	}
	if got := s.Values()["OK"]; got != true {
		t.Errorf("Values()[OK] = %v, want true", got)
	}
}

const scanDoc = `<VStack>
  <Button Name="scan" Content="Scan" Click="{{nfc:Read ` + "`ntag`" + ` | into .Tag}}"/>
  <Text Name="tag">{{.Tag}}</Text>
</VStack>`

func scanSurface() Surface {
	return Surface{ID: "s1", Kind: KindPage, Markup: served(scanDoc), Values: map[string]any{"Tag": ""}}
}

func TestCapabilityRoundTrip(t *testing.T) {
	s := open(t, scanSurface(), hello("nfc"), Config{})
	before, rev := s.Snapshot()

	res, err := s.Apply(Act{SurfaceID: "s1", RevisionSeen: rev, NodeID: "r/n:scan", Invoke: "Click"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Requests) != 1 {
		t.Fatalf("invoke gave %d capability requests, want 1", len(res.Requests))
	}
	req := res.Requests[0]
	if req.RequestID == "" || req.Capability != "nfc" || req.NodeID != "r/n:scan" || !slices.Equal(req.Args, []string{"Read", "ntag"}) {
		t.Fatalf("request = %+v, want a fresh id, nfc, r/n:scan, [Read ntag]", req)
	}
	if res.Revision != rev+1 {
		t.Errorf("a capability request gave revision %d, want %d", res.Revision, rev+1)
	}

	res, err = s.Apply(Act{SurfaceID: "s1", RevisionSeen: res.Revision, NodeID: "r/n:scan", CapabilityResult: &CapabilityResult{RequestID: req.RequestID, Value: "04A1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Revision != rev+2 || len(res.Ops) == 0 || len(res.Requests) != 0 {
		t.Fatalf("capability_result gave %+v, want revision %d and a diff", res, rev+2)
	}
	after, _ := s.Snapshot()
	if got := mustFind(t, after, "r/n:tag").Name; got != "04A1" {
		t.Errorf("tag text = %q, want 04A1", got)
	}
	if got := s.Values()["Tag"]; got != "04A1" {
		t.Errorf("Values()[Tag] = %v, want 04A1", got)
	}
	patched, err := Apply(before, res.Ops)
	if err != nil {
		t.Fatal(err)
	}
	if dump(t, patched) != dump(t, after) {
		t.Errorf("the ops do not reach the new snapshot:\n%s\n%s", dump(t, patched), dump(t, after))
	}

	res2, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Requests) != 1 || res2.Requests[0].RequestID == req.RequestID {
		t.Errorf("a second invoke reused request id %q: %+v", req.RequestID, res2.Requests)
	}
}

func TestUnknownOrUsedRequestIDIsRefused(t *testing.T) {
	s := open(t, scanSurface(), hello("nfc"), Config{})
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", CapabilityResult: &CapabilityResult{RequestID: "nope", Value: "x"}}); !errors.Is(err, ErrUnknownRequest) {
		t.Errorf("an unknown request id gave %v, want ErrUnknownRequest", err)
	}
	res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Requests[0].RequestID
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", CapabilityResult: &CapabilityResult{RequestID: id, Value: "first"}}); err != nil {
		t.Fatal(err)
	}
	_, rev := s.Snapshot()
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", CapabilityResult: &CapabilityResult{RequestID: id, Value: "second"}}); !errors.Is(err, ErrUnknownRequest) {
		t.Errorf("a used request id gave %v, want ErrUnknownRequest", err)
	}
	if got := s.Values()["Tag"]; got != "first" {
		t.Errorf("Values()[Tag] = %v, want first: a used id must not deliver again", got)
	}
	if _, now := s.Snapshot(); now != rev {
		t.Errorf("a refused result moved the revision from %d to %d", rev, now)
	}
}

func TestCapabilityNotInHelloFailsToLoad(t *testing.T) {
	for _, caps := range [][]string{nil, {"camera"}} {
		s, err := Open(scanSurface(), hello(caps...), Config{})
		if err == nil {
			s.Close()
			t.Fatalf("hello %v: markup naming nfc loaded", caps)
		}
		if !strings.Contains(err.Error(), "wonderforge.io/gooey/cap/nfc") {
			t.Errorf("hello %v: error %q does not name the capability's namespace", caps, err)
		}
	}
}

func TestTwoSessionsDoNotShareGrants(t *testing.T) {
	a := open(t, scanSurface(), hello("nfc"), Config{})
	sf := scanSurface()
	sf.ID = "s2"
	if b, err := Open(sf, hello(), Config{}); err == nil {
		b.Close()
		t.Fatal("a session without nfc loaded markup that a session with nfc granted")
	}
	for _, uri := range markup.RegisteredHandlers() {
		if strings.HasPrefix(uri, "wonderforge.io/gooey/") {
			t.Errorf("Open registered %q process-wide", uri)
		}
	}

	// Each session's serve:Command reaches its own OnCommand only, with
	// both sessions working at once.
	cmdDoc := served(`<VStack><TextBox Name="who" Text="{{.Who}}"/><Text>{{.Who}}</Text><Button Name="go" Content="Go" Click="{{serve:Command ` + "`go`" + ` .Who}}"/></VStack>`)
	var mu sync.Mutex
	calls := map[string][]string{}
	sessions := map[string]*Session{}
	for _, id := range []string{"x", "y"} {
		sessions[id] = open(t, Surface{ID: id, Kind: KindPage, Markup: cmdDoc, Values: map[string]any{"Who": ""}}, hello(), Config{
			OnCommand: func(surfaceID, name string, args []string) error {
				mu.Lock()
				defer mu.Unlock()
				calls[id] = append(calls[id], surfaceID)
				return nil
			},
		})
	}
	var wg sync.WaitGroup
	for id, s := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20 {
				if _, err := s.Apply(Act{SurfaceID: id, NodeID: "r/n:who", SetValue: strp(fmt.Sprint(id, i))}); err != nil {
					t.Error(err)
					return
				}
				if _, err := s.Apply(Act{SurfaceID: id, NodeID: "r/n:go", Invoke: "Click"}); err != nil {
					t.Error(err)
					return
				}
				s.Snapshot()
				s.Values()
			}
		}()
	}
	wg.Wait()
	for id, got := range calls {
		if len(got) != 20 {
			t.Errorf("session %s: OnCommand ran %d times, want 20", id, len(got))
		}
		for _, sid := range got {
			if sid != id {
				t.Errorf("session %s's OnCommand got surface %s", id, sid)
			}
		}
	}

	// The nfc session still works after the others ran.
	res, err := a.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
	if err != nil || len(res.Requests) != 1 {
		t.Fatalf("the nfc session: %v, %+v", err, res)
	}
}

func TestRebuildFromValuesGivesSameTree(t *testing.T) {
	sf := formSurface()
	s := open(t, sf, hello(), Config{})
	for _, a := range []Act{
		{SurfaceID: "s1", NodeID: "r/n:who", SetValue: strp("ann")},
		{SurfaceID: "s1", NodeID: "r/n:ok", SetValue: strp("true")},
		{SurfaceID: "s1", NodeID: "r/n:size", SetValue: strp("1")},
		{SurfaceID: "s1", NodeID: "r/n:rows", SetValue: strp("1")},
	} {
		if _, err := s.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	tree, rev := s.Snapshot()
	vals := s.Values()

	sf.Values, sf.Revision = vals, rev
	again := open(t, sf, hello(), Config{})
	tree2, rev2 := again.Snapshot()
	if rev2 != rev {
		t.Errorf("revision %d, want %d", rev2, rev)
	}
	if !slices.Equal(ids(tree2), ids(tree)) {
		t.Errorf("ids differ:\n%v\n%v", ids(tree2), ids(tree))
	}
	if dump(t, tree2) != dump(t, tree) {
		t.Errorf("trees differ:\n%s\n%s", dump(t, tree2), dump(t, tree))
	}
	if ops := Diff(tree, tree2); len(ops) != 0 {
		t.Errorf("diff between the two: %+v", ops)
	}
}
