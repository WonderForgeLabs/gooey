package serve

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/markup"
	"github.com/WonderForgeLabs/gooey/prop"
)

// served wraps body in a document that declares the serve prefix.
func served(body string) []byte {
	return []byte(`<Gooey xmlns:serve="wonderforge.io/gooey/serve">` + body + `</Gooey>`)
}

// servedNFC also declares the nfc capability's prefix.
func servedNFC(body string) []byte {
	return []byte(`<Gooey xmlns:serve="wonderforge.io/gooey/serve" xmlns:nfc="wonderforge.io/gooey/cap/nfc">` + body + `</Gooey>`)
}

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
  <Tabs Name="tabs" Selected="{{.Tab}}"><Tab Header="One"><Text>a</Text></Tab><Tab Header="Two"><Text>b</Text></Tab></Tabs>
</VStack>`

func formSurface() Surface {
	return Surface{ID: "s1", Kind: KindPage, Version: 1, Revision: 3, Markup: served(formDoc), Values: map[string]any{
		"Who":  "",
		"OK":   false,
		"Size": 0,
		"Row":  0,
		"Tab":  0,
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
		{"r/n:tabs", "1", "Tab", 1},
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
	return Surface{ID: "s1", Kind: KindPage, Markup: servedNFC(scanDoc), Values: map[string]any{"Tag": ""}}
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
	if req.RequestID == "" || req.Capability != "nfc" || req.Fn != "Read" || req.NodeID != "r/n:scan" || !slices.Equal(req.Args, []string{"ntag"}) {
		t.Fatalf("request = %+v, want a fresh id, nfc, Read, r/n:scan, [ntag]", req)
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
		{SurfaceID: "s1", NodeID: "r/n:tabs", SetValue: strp("1")},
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

func TestOpenRefusesUngrantedNamespaces(t *testing.T) {
	const handlerURI, valueURI = "evil.example/x", "evil.example/env"
	markup.RegisterHandlers(handlerURI, markup.HandlerFunc(func(c *markup.Call) (gooey.Command, error) {
		return func() { t.Error("a globally registered handler ran from served markup") }, nil
	}))
	t.Cleanup(func() { markup.RegisterHandlers(handlerURI, nil) })
	markup.RegisterValues(valueURI, markup.ValueFunc(func(c *markup.Call) (*prop.Property[string], error) {
		return prop.NewSource("secret"), nil
	}))
	t.Cleanup(func() { markup.RegisterValues(valueURI, nil) })

	docs := map[string]string{
		"global handler":   `<Gooey xmlns:x="` + handlerURI + `"><Button Name="b" Content="b" Click="{{x:Go}}"/></Gooey>`,
		"global value":     `<Gooey><VStack xmlns:env="` + valueURI + `"><Text>{{env:Home}}</Text></VStack></Gooey>`,
		"ungranted cap":    `<Gooey xmlns:cam="wonderforge.io/gooey/cap/camera"><Button Content="b" Click="{{cam:Shoot}}"/></Gooey>`,
		"language x":       `<Gooey xmlns:x="` + markup.XNamespace + `"><Text>a</Text></Gooey>`,
		"foreign default":  `<Gooey xmlns="urn:other"><Text>a</Text></Gooey>`,
		"declared, unused": `<Gooey><Text xmlns:x="` + handlerURI + `">a</Text></Gooey>`,
	}
	for name, doc := range docs {
		s, err := Open(Surface{ID: "s1", Kind: KindPage, Markup: []byte(doc)}, hello("nfc"), Config{})
		if err == nil {
			s.Close()
			t.Errorf("%s: Open accepted it", name)
			continue
		}
		if !strings.Contains(err.Error(), "namespace") && !strings.Contains(err.Error(), "xmlns") {
			t.Errorf("%s: error %q does not name the namespace", name, err)
		}
	}
	if _, err := Open(Surface{ID: "s1", Kind: KindPage, Markup: []byte(`<Gooey xmlns="wonderforge.io/gooey/2026"><Text>a</Text></Gooey>`)}, hello(), Config{}); err != nil {
		t.Errorf("the default Gooey namespace was refused: %v", err)
	}

	// The session's context is sealed whatever the document declares.
	ss := &Session{hello: hello()}
	ctx, _, err := ss.context(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"global handler", "global value"} {
		if _, err := markup.Build([]byte(docs[name]), ctx); err == nil {
			t.Errorf("%s: the session's context resolved a global namespace", name)
		}
	}
}

func TestABlockedOnCommandDoesNotStallAnotherSession(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	doc := served(`<Button Name="go" Content="Go" Click="{{serve:Command ` + "`wait`" + `}}"/>`)
	a := open(t, Surface{ID: "a", Kind: KindPage, Markup: doc}, hello(), Config{OnCommand: func(string, string, []string) error {
		close(entered)
		<-release
		return nil
	}})
	b := open(t, formSurface(), hello(), Config{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free) // before a's Close, so a failure cannot hang it

	applied := make(chan error, 1)
	go func() {
		_, err := a.Apply(Act{SurfaceID: "a", NodeID: "r", Invoke: "Click"})
		applied <- err
	}()
	<-entered
	got := make(chan struct{})
	go func() {
		b.Snapshot()
		a.Snapshot() // the blocked session's own graph is free too
		close(got)
	}()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("a blocked OnCommand stalled Snapshot")
	}
	free()
	if err := <-applied; err != nil {
		t.Fatal(err)
	}
}

func TestPendingCapabilityRequestsAreBounded(t *testing.T) {
	s := open(t, scanSurface(), hello("nfc"), Config{})
	var first string
	for i := range MaxPendingRequests {
		res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
		if err != nil || len(res.Requests) != 1 {
			t.Fatalf("request %d: %v, %+v", i, err, res)
		}
		if i == 0 {
			first = res.Requests[0].RequestID
		}
	}
	_, rev := s.Snapshot()
	res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
	if err == nil || len(res.Requests) != 0 || res.Revision != rev {
		t.Fatalf("one request past the bound gave %v, %+v; want an error, no request, revision %d", err, res, rev)
	}
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", CapabilityResult: &CapabilityResult{RequestID: first, Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"}); err != nil || len(res.Requests) != 1 {
		t.Errorf("after an answer freed a slot: %v, %+v", err, res)
	}
}

func TestSetValueRefusesAnIndexOutOfRange(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	_, rev := s.Snapshot()
	for _, c := range []struct{ node, value, key string }{
		{"r/n:size", "3", "Size"}, {"r/n:size", "-1", "Size"},
		{"r/n:rows", "2", "Row"}, {"r/n:rows", "-1", "Row"},
		{"r/n:tabs", "2", "Tab"}, {"r/n:tabs", "-1", "Tab"},
	} {
		if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: c.node, SetValue: strp(c.value)}); err == nil {
			t.Errorf("set %s = %s was accepted", c.node, c.value)
		}
		if got := s.Values()[c.key]; got != 0 {
			t.Errorf("a refused set %s = %s wrote %s = %v", c.node, c.value, c.key, got)
		}
	}
	if _, now := s.Snapshot(); now != rev {
		t.Errorf("refused sets moved the revision from %d to %d", rev, now)
	}
}

func TestSetValueFiresChangedCommandsWithItsNode(t *testing.T) {
	var got []string
	s := open(t, Surface{ID: "s1", Kind: KindPage, Markup: servedNFC(`<VStack>
  <Segmented Name="pick" Options="a|b" Selected="{{.Pick}}" Changed="{{serve:Command ` + "`picked`" + ` .Pick}}"/>
  <Segmented Name="scan" Options="a|b" Selected="{{.Scan}}" Changed="{{nfc:Read | into .Tag}}"/>
</VStack>`), Values: map[string]any{"Pick": 0, "Scan": 0, "Tag": ""}}, hello("nfc"), Config{OnCommand: func(_, name string, args []string) error {
		got = append(got, name+" "+strings.Join(args, " "))
		return errors.New("host said no")
	}})
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:pick", SetValue: strp("1")}); err == nil || !strings.Contains(err.Error(), "host said no") {
		t.Errorf("the Changed command's OnCommand error gave %v", err)
	}
	if !slices.Equal(got, []string{"picked 1"}) {
		t.Errorf("OnCommand calls = %q, want [picked 1]", got)
	}
	res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", SetValue: strp("1")})
	if err != nil || len(res.Requests) != 1 || res.Requests[0].NodeID != "r/n:scan" {
		t.Errorf("a capability fired by Changed: %v, %+v; want one request on r/n:scan", err, res.Requests)
	}
}

// sessionOver starts a session over a component tree built in Go, for
// what markup cannot build from plain values.
func sessionOver(t *testing.T, root gooey.Component) *Session {
	t.Helper()
	s := newSession("s", Config{})
	go s.loop()
	t.Cleanup(s.Close)
	if err := s.run(func() { s.root = root; s.tree, s.targets = treeAndTargets(root, nil) }); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestActsOnADisabledNodeOrAComputedBindingAreRefused(t *testing.T) {
	ran := false
	btn := &components.Button{Content: prop.NewSource("go"), Click: gooey.NewCommand(func() { ran = true }).When(prop.NewSource(false))}
	src := prop.NewSource("a")
	box := &components.TextBox{Text: prop.NewComputed(func() string { return src.Get() + "!" })}
	s := sessionOver(t, &components.VStack{Children: []gooey.Component{btn, box}})

	if _, err := s.Apply(Act{SurfaceID: "s", NodeID: "r/0", Invoke: "Click"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("invoke on a disabled button gave %v", err)
	}
	if _, err := s.Apply(Act{SurfaceID: "s", NodeID: "r/1", SetValue: strp("b")}); err == nil || !strings.Contains(err.Error(), "settable") {
		t.Errorf("set on a computed binding gave %v", err)
	}
	s.run(func() {
		if ran || src.Get() != "a" {
			t.Errorf("a refused act ran (%v) or wrote (%q)", ran, src.Get())
		}
	})
}

func TestApplyAfterCloseIsErrClosed(t *testing.T) {
	s, err := Open(formSurface(), hello(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s.Close()
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:who", SetValue: strp("x")}); !errors.Is(err, ErrClosed) {
		t.Errorf("Apply after Close gave %v, want ErrClosed", err)
	}
	if n, rev := s.Snapshot(); n != nil || rev != 0 {
		t.Errorf("Snapshot after Close gave %v, %d", n, rev)
	}
	if v := s.Values(); v != nil {
		t.Errorf("Values after Close gave %v", v)
	}
}

func TestAPanicClosesOnlyItsSession(t *testing.T) {
	boom := prop.NewSource(false)
	label := prop.NewComputed(func() string {
		if boom.Get() {
			panic("computed boom")
		}
		return "ok"
	})
	for name, root := range map[string]gooey.Component{
		"command": &components.Button{Content: prop.NewSource("go"), Click: gooey.Command(func() { panic("command boom") })},
		"computed": &components.VStack{Children: []gooey.Component{
			&components.Button{Content: prop.NewSource("go"), Click: gooey.Command(func() { boom.Set(true) })},
			&components.TextBox{Text: label},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			other := open(t, formSurface(), hello(), Config{})
			s := sessionOver(t, root)
			node := "r"
			if name == "computed" {
				node = "r/0"
			}
			_, err := s.Apply(Act{SurfaceID: "s", NodeID: node, Invoke: "Click"})
			if err == nil || !strings.Contains(err.Error(), "panic") {
				t.Fatalf("a panicking act gave %v", err)
			}
			if _, err := s.Apply(Act{SurfaceID: "s", NodeID: node, Invoke: "Click"}); !errors.Is(err, ErrClosed) {
				t.Errorf("the session after a panic gave %v, want ErrClosed", err)
			}
			if _, err := other.Apply(Act{SurfaceID: "s1", NodeID: "r/n:who", SetValue: strp("still here")}); err != nil {
				t.Errorf("another session after the panic: %v", err)
			}
			var depth int
			other.run(func() { depth = prop.EvalDepth() })
			if depth != 0 {
				t.Errorf("the panic left %d evaluations running", depth)
			}
		})
	}
}

// A panic tells the session to stop and then answers the act, so the
// next act can arrive before the goroutine is gone. The tests hold the
// session in that state: quit is closed, and stopped is not.
func TestASessionToldToStopRunsNothingMore(t *testing.T) {
	stopping := func() *Session {
		s := newSession("s", Config{})
		s.stop()
		return s
	}

	t.Run("run", func(t *testing.T) {
		s := stopping()
		// run would wait for a goroutine that this session does not have.
		time.AfterFunc(5*time.Second, func() { close(s.stopped) })
		start := time.Now()
		if err := s.run(func() { t.Error("ran on a closed session") }); !errors.Is(err, ErrClosed) {
			t.Errorf("run gave %v, want ErrClosed", err)
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("run waited %v for the goroutine", d)
		}
	})

	// The loop's select picks between quit and queued work at random, so
	// one pass proves nothing.
	t.Run("loop", func(t *testing.T) {
		ran := 0
		for range 100 {
			s := stopping()
			s.disp.Post(func() { ran++ })
			s.async.Post(func() { ran++ })
			s.loop()
		}
		if ran != 0 {
			t.Errorf("a closed session ran %d pieces of queued work", ran)
		}
	})
}

func TestClientFaultRefusalsAreErrRefused(t *testing.T) {
	// A disabled node and a computed binding.
	btn := &components.Button{Content: prop.NewSource("go"), Click: gooey.NewCommand(func() {}).When(prop.NewSource(false))}
	src := prop.NewSource("a")
	box := &components.TextBox{Text: prop.NewComputed(func() string { return src.Get() + "!" })}
	s := sessionOver(t, &components.VStack{Children: []gooey.Component{btn, box}})
	for name, a := range map[string]Act{
		"disabled":         {SurfaceID: "s", NodeID: "r/0", Invoke: "Click"},
		"computed binding": {SurfaceID: "s", NodeID: "r/1", SetValue: strp("b")},
	} {
		if _, err := s.Apply(a); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v is not ErrRefused", name, err)
		}
	}

	// A value that does not parse, an index out of range, no action.
	f := open(t, formSurface(), hello(), Config{})
	for name, a := range map[string]Act{
		"bad bool":     {SurfaceID: "s1", NodeID: "r/n:ok", SetValue: strp("maybe")},
		"out of range": {SurfaceID: "s1", NodeID: "r/n:size", SetValue: strp("9")},
		"no action":    {SurfaceID: "s1", NodeID: "r/n:echo", SetValue: strp("x")},
		"no kind":      {SurfaceID: "s1", NodeID: "r/n:ok"},
	} {
		if _, err := f.Apply(a); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v is not ErrRefused", name, err)
		}
	}

	// Open: an old role set, a namespace not granted, a role the set lacks.
	old := hello()
	old.RoleSetVersion = 0
	if _, err := Open(formSurface(), old, Config{}); !errors.Is(err, ErrRefused) {
		t.Errorf("old role set: %v is not ErrRefused", err)
	}
	if _, err := Open(Surface{ID: "x", Kind: KindPage, Markup: servedNFC(`<Text>a</Text>`)}, hello(), Config{}); !errors.Is(err, ErrRefused) {
		t.Errorf("a capability the hello does not list: %v is not ErrRefused", err)
	}
	// What does not depend on the client is the host's fault: markup the
	// role set refuses, and a namespace no client could be granted.
	for name, src := range map[string]string{
		"validate":  `<Gooey><Canvas/></Gooey>`,
		"namespace": `<Gooey xmlns:evil="example.com/x"><Text>a</Text></Gooey>`,
		"default":   `<Gooey xmlns="example.com/x"><Text>a</Text></Gooey>`,
	} {
		if _, err := Open(Surface{ID: "x", Kind: KindPage, Markup: []byte(src)}, hello(), Config{}); err == nil || errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v must be an error that is not ErrRefused", name, err)
		}
	}

	// The host's own faults are not refusals.
	sf := formSurface()
	delete(sf.Values, "Who")
	if _, err := Open(sf, hello(), Config{}); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("a missing value is the host's: %v", err)
	}
}

// Ruling 33: a row's input carries no set action, so an act that sets it
// is refused and writes nothing, rather than reporting success for a
// value the next Tree would lose.
func TestSetOnARowInputIsRefused(t *testing.T) {
	var boxes []*components.TextBox
	v := &components.ItemsView{
		Items: components.RecordsSource(prop.NewSource([]map[string]any{{"ID": "a"}})), Key: "ID",
		Template: func(map[string]any) (gooey.Component, error) {
			b := &components.TextBox{Text: prop.NewSource("x")}
			boxes = append(boxes, b)
			return b, nil
		},
	}
	s := sessionOver(t, v)
	_, err := s.Apply(Act{SurfaceID: "s", NodeID: "r/k:a/0", SetValue: strp("y")})
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "has no action") {
		t.Fatalf("set on a row input gave %v, want a refusal", err)
	}
	s.run(func() {
		for _, b := range boxes {
			if b.Text.Get() != "x" {
				t.Errorf("a refused set wrote %q into a row", b.Text.Get())
			}
		}
	})
}

// Pending lists the unanswered capability requests in the order they were
// made, and drops one once it is answered. Review of #611.
func TestPendingListsUnansweredRequestsInOrder(t *testing.T) {
	s := open(t, scanSurface(), hello("nfc"), Config{})
	var made []CapabilityRequest
	for range 3 {
		res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, res.Requests...)
	}
	if got := s.Pending(); !slices.EqualFunc(got, made, func(a, b CapabilityRequest) bool {
		return a.RequestID == b.RequestID && a.Fn == b.Fn && slices.Equal(a.Args, b.Args)
	}) {
		t.Fatalf("Pending = %+v, want %+v", got, made)
	}
	if _, err := s.Apply(Act{SurfaceID: "s1", CapabilityResult: &CapabilityResult{RequestID: made[1].RequestID, Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Pending(); len(got) != 2 || got[0].RequestID != made[0].RequestID || got[1].RequestID != made[2].RequestID {
		t.Errorf("after answering %s, Pending = %+v", made[1].RequestID, got)
	}
}

// A client may answer its requests in any order. The target keeps the
// answer to the last one made, and an older one is still answered: it is
// no longer pending.
func TestAnOlderCapabilityResultDoesNotReplaceANewerOne(t *testing.T) {
	s := open(t, scanSurface(), hello("nfc"), Config{})
	var made []CapabilityRequest
	for range 2 {
		res, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:scan", Invoke: "Click"})
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, res.Requests...)
	}
	for _, r := range []CapabilityResult{{RequestID: made[1].RequestID, Value: "new"}, {RequestID: made[0].RequestID, Value: "old"}} {
		if _, err := s.Apply(Act{SurfaceID: "s1", CapabilityResult: &r}); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Values()["Tag"]; got != "new" {
		t.Errorf("Values()[Tag] = %v, want the answer to the last request", got)
	}
	if got := s.Pending(); len(got) != 0 {
		t.Errorf("Pending = %+v, want none", got)
	}
}

// TestAnActAfterALateResultReadsTheGraphAsItIs: a handler's result can
// reach the graph between two acts, from the handler's own goroutine and
// with no commit. The next act must run on the graph as that result left
// it, not on the targets of the last commit.
func TestAnActAfterALateResultReadsTheGraphAsItIs(t *testing.T) {
	row := func(id string) map[string]any { return map[string]any{"ID": id, "Label": id} }

	t.Run("an activated row keeps its record when the rows move", func(t *testing.T) {
		s := open(t, Surface{ID: "s", Kind: KindPage, Markup: served(
			`<ItemsView Name="rows" Items="{{.Rows}}" Key="ID" Selected="{{.Row}}" Activate="{{serve:Command ` + "`open`" + `}}">` +
				`<ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`),
			Values: map[string]any{"Row": 0, "Rows": []map[string]any{row("a"), row("b")}},
		}, hello(), Config{OnCommand: func(string, string, []string) error { return nil }})
		rows := s.handles["Rows"].(*prop.Property[[]map[string]any])

		// b moves to the third row; c takes its place.
		s.async.Post(func() { rows.Set([]map[string]any{row("a"), row("c"), row("b")}) })
		res, err := s.Apply(Act{SurfaceID: "s", NodeID: "r/k:b", Invoke: "Activate"})
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Values()["Row"]; got != 2 {
			t.Errorf("activating b selected row %v, want 2, where b is now", got)
		}
		// The diff also brings the client up to the late result.
		if len(res.Ops) == 0 {
			t.Error("the act's diff leaves out the rows that arrived before it")
		}
		if n, _ := s.Snapshot(); findNode(n, "r/k:c") == nil {
			t.Error("the current tree has no row c")
		}

		// b leaves the list: the act on it is stale, and selects nothing.
		s.async.Post(func() { rows.Set([]map[string]any{row("a"), row("c")}) })
		if _, err := s.Apply(Act{SurfaceID: "s", NodeID: "r/k:b", Invoke: "Activate"}); !errors.Is(err, ErrStale) {
			t.Errorf("activating a row that is gone gave %v, want ErrStale", err)
		}
	})

	t.Run("a button the result disabled refuses the click", func(t *testing.T) {
		ran, can := false, prop.NewSource(true)
		s := sessionOver(t, &components.Button{Content: prop.NewSource("go"), Click: gooey.NewCommand(func() { ran = true }).When(can)})
		s.async.Post(func() { can.Set(false) })
		_, err := s.Apply(Act{SurfaceID: "s", NodeID: "r", Invoke: "Click"})
		if err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Errorf("the click gave %v, want a refusal that says disabled", err)
		}
		s.run(func() {
			if ran {
				t.Error("the command ran")
			}
		})
	})
}

// Snapshot and Values describe one state: a handler's result that arrived
// between two acts is in both, at a revision of its own, once.
func TestSnapshotHoldsALateResult(t *testing.T) {
	row := func(id string) map[string]any { return map[string]any{"ID": id, "Label": id} }
	s := open(t, Surface{ID: "s", Kind: KindPage, Markup: served(
		`<ItemsView Name="rows" Items="{{.Rows}}" Key="ID" Selected="{{.Row}}">` +
			`<ItemsView.ItemTemplate><Text>{{.Label}}</Text></ItemsView.ItemTemplate></ItemsView>`),
		Values: map[string]any{"Row": 0, "Rows": []map[string]any{row("a")}},
	}, hello(), Config{})
	rows := s.handles["Rows"].(*prop.Property[[]map[string]any])
	_, before := s.Snapshot()

	s.async.Post(func() { rows.Set([]map[string]any{row("a"), row("b")}) })
	n, rev := s.Snapshot()
	if findNode(n, "r/k:b") == nil {
		t.Error("the snapshot has no row b")
	}
	if got := s.Values()["Rows"].([]map[string]any); len(got) != 2 {
		t.Errorf("the values have %d rows, want 2", len(got))
	}
	if rev != before+1 {
		t.Errorf("revision %d after the result, want %d", rev, before+1)
	}
	if _, again := s.Snapshot(); again != rev {
		t.Errorf("a second snapshot moved the revision from %d to %d", rev, again)
	}

	// A result that changes nothing on the surface is no new revision.
	s.async.Post(func() {})
	if _, now := s.Snapshot(); now != rev {
		t.Errorf("an empty result moved the revision from %d to %d", rev, now)
	}
}

func TestAHostGrantsASurfaceItsValueNamespaces(t *testing.T) {
	const uri = "urn:test:shout"
	shout := markup.ValueFunc(func(c *markup.Call) (*prop.Property[string], error) { return prop.NewSource("HEY"), nil })
	granted := Config{Values: map[string]markup.ValueProvider{uri: shout}}
	page := func(body string) Surface {
		return Surface{ID: "s1", Kind: KindPage, Markup: []byte(`<Gooey xmlns:v="` + uri + `">` + body + `</Gooey>`)}
	}

	s := open(t, page(`<Text>{{v:Shout}}</Text>`), hello(), granted)
	if got, _ := snapshotDump(t, s); !strings.Contains(got, "HEY") {
		t.Errorf("the page shows %s, not what the granted namespace gives", got)
	}
	if _, err := s.SwapMarkup(page(`<Text>{{v:Shout}} again</Text>`).Markup); err != nil {
		t.Errorf("new markup lost the host's grant: %v", err)
	}

	for name, c := range map[string]struct {
		sf   Surface
		cfg  Config
		want string
	}{
		"not granted":         {page(`<Text>{{v:Shout}}</Text>`), Config{}, "may not declare"},
		"no such prefix":      {page(`<Text>{{w:Shout}}</Text>`), granted, `the prefix "w"`},
		"as an event handler": {page(`<Button Content="go" Click="{{v:Shout}}"/>`), granted, "Click"},
		"the package's own":   {page(`<Text>a</Text>`), Config{Values: map[string]markup.ValueProvider{ServeURI: shout}}, "own namespaces"},
		"the language's":      {page(`<Text>a</Text>`), Config{Values: map[string]markup.ValueProvider{markup.XNamespace: shout}}, "own namespaces"},
		"no provider":         {page(`<Text>a</Text>`), Config{Values: map[string]markup.ValueProvider{uri: nil}}, "no provider"},
		"a capability's":      {page(`<Text>a</Text>`), Config{Values: map[string]markup.ValueProvider{CapabilityURIPrefix + "nfc": shout}}, "own namespaces"},
	} {
		s, err := Open(c.sf, hello(), c.cfg)
		if err == nil {
			s.Close()
			t.Errorf("%s: it opened", name)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, c.want)
		}
	}
}
