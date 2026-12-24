package serve

import (
	"strings"
	"sync"
	"testing"
)

func TestSetValuesIsOneStepThatMovesTheTree(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	old, rev := s.Snapshot()
	res, err := s.SetValues(map[string]any{
		"Who": "ann", "OK": true, "Size": 2, "Tab": 1,
		"Rows": []map[string]any{{"ID": "b", "Label": "B2"}, {"ID": "c", "Label": "C"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Revision != rev+1 || len(res.Ops) == 0 {
		t.Fatalf("revision %d with %d ops, from revision %d", res.Revision, len(res.Ops), rev)
	}
	now, at := s.Snapshot()
	if at != res.Revision {
		t.Errorf("the snapshot is at %d, the result at %d", at, res.Revision)
	}
	applied, err := Apply(old, res.Ops)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := dump(t, applied), dump(t, now); got != want {
		t.Errorf("the ops give\n%s\nwant\n%s", got, want)
	}
	for _, want := range []string{"ann", "B2", "k:c"} {
		if !strings.Contains(dump(t, now), want) {
			t.Errorf("no %q in\n%s", want, dump(t, now))
		}
	}
	if got := s.Values()["Size"]; got != 2 {
		t.Errorf("Values has Size %v", got)
	}
}

func TestSetValuesLeavesTheOthersAlone(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:who", SetValue: strp("typed")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetValues(map[string]any{"Size": 1}); err != nil {
		t.Fatal(err)
	}
	if got := s.Values()["Who"]; got != "typed" {
		t.Errorf("what a person typed became %q", got)
	}
}

func TestSetValuesToTheSameValuesKeepsTheRevision(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	_, rev := s.Snapshot()
	res, err := s.SetValues(formSurface().Values)
	if err != nil || res.Revision != rev || len(res.Ops) != 0 {
		t.Errorf("revision %d with %d ops, %v; want revision %d and none", res.Revision, len(res.Ops), err, rev)
	}
}

func TestSetValuesSetsAllOrNothing(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	before, rev := snapshotDump(t, s)
	for _, c := range []struct {
		vals map[string]any
		text string
	}{
		{map[string]any{"Who": "ann", "Nope": 1}, `no value "Nope"`},
		{map[string]any{"Who": "ann", "Size": "2"}, `"Size" is string; the surface was opened with int`},
		{map[string]any{"Who": "ann", "Size": int64(2)}, `"Size" is int64`},
		{map[string]any{"Who": "ann", "Rows": "x"}, `"Rows" is string`},
		{map[string]any{"Who": "ann", "OK": nil}, `"OK" is <nil>`},
	} {
		if _, err := s.SetValues(c.vals); err == nil || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%v: error %v, want %q in it", c.vals, err, c.text)
		}
		if got, at := snapshotDump(t, s); got != before || at != rev {
			t.Errorf("%v: part of it was set", c.vals)
		}
	}
}

func TestSetValuesCopiesTheRows(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	rows := []map[string]any{{"ID": "a", "Label": "one"}}
	if _, err := s.SetValues(map[string]any{"Rows": rows}); err != nil {
		t.Fatal(err)
	}
	rows[0]["Label"] = "changed by the host"
	if _, err := s.SetValues(map[string]any{"OK": true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := snapshotDump(t, s); strings.Contains(got, "changed by the host") {
		t.Error("the session holds the caller's own rows")
	}
}

func TestSetValuesFromACommandAndFromManyGoroutines(t *testing.T) {
	var s *Session
	s = open(t, Surface{ID: "s1", Kind: KindPage, Markup: served(`<VStack>
  <Text Name="n">{{.N}}</Text>
  <Button Name="go" Content="Go" Click="{{serve:Command ` + "`go`" + `}}"/>
</VStack>`), Values: map[string]any{"N": 0}}, hello(), Config{OnCommand: func(string, string, []string) error {
		_, err := s.SetValues(map[string]any{"N": -1})
		return err
	}})
	if _, err := s.Apply(Act{SurfaceID: "s1", NodeID: "r/n:go", Invoke: "Click"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Values()["N"]; got != -1 {
		t.Fatalf("N is %v after the command set it", got)
	}
	_, rev := s.Snapshot()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, err := s.SetValues(map[string]any{"N": 100 + i}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, at := s.Snapshot(); at != rev+8 {
		t.Errorf("8 changes moved the revision from %d to %d", rev, at)
	}
}

func TestSetValuesOnAClosedSession(t *testing.T) {
	s := open(t, formSurface(), hello(), Config{})
	s.Close()
	if _, err := s.SetValues(map[string]any{"Who": "x"}); err != ErrClosed {
		t.Errorf("error %v", err)
	}
}
