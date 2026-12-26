package markup

import (
	"sync"
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/components"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
)

// held is an async provider whose calls answer when the test says so.
// Every one it starts is in started, in order, with the target it answers
// into. {{t:Loose …}} does without Target.ForCall.
type held struct{ started []Target }

func (h *held) NewCommand(c *Call) (gooey.Command, error) {
	return func() {
		target := c.Target
		if c.Fn != "Loose" {
			target = target.ForCall()
		}
		h.started = append(h.started, target)
	}, nil
}

func (*held) TypedCalls() {}

// heldPage builds a page's body with its handlers granted to h, and
// returns the click of its nth focus stop and the Dispatcher's Drain.
func heldPage(t *testing.T, h *held, body string, values map[string]any) (click func(n int), drain func() int) {
	t.Helper()
	ctx := &Context{Values: values, Dispatcher: gooey.NewDispatcher(), Providers: map[string]HandlerProvider{typedURI: h}}
	w, err := Build([]byte(`<Gooey xmlns:t="`+typedURI+`">`+body+`</Gooey>`), ctx)
	if err != nil {
		t.Fatal(err)
	}
	comp := gooey.NewComposer(w, 40, 12)
	comp.Frame()
	return func(n int) {
		t.Helper()
		comp.Focus().SetFocus(comp.Focus().Order()[n])
		before := len(h.started)
		comp.HandleKey(input.Named(input.KeyEnter))
		if len(h.started) != before+1 {
			t.Fatalf("focus stop %d started %d calls, want one", n, len(h.started)-before)
		}
	}, ctx.Dispatcher.Drain
}

func TestATargetKeepsTheAnswerToTheLastCall(t *testing.T) {
	const go1 = `<Button Content="go" Click="{{t:Run | into .Out}}"/>`
	for name, tc := range map[string]struct {
		body   string
		clicks []int
	}{
		"one event site clicked twice":   {go1, []int{0, 0}},
		"two event sites":                {`<VStack>` + go1 + go1 + `</VStack>`, []int{0, 1}},
		"two paths to the same property": {`<VStack>` + go1 + `<Button Content="go" Click="{{t:Run | into .M.Same}}"/></VStack>`, []int{0, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			h, out := &held{}, prop.NewSource("-")
			click, drain := heldPage(t, h, tc.body, map[string]any{"Out": out, "M": map[string]any{"Same": out}})
			for _, n := range tc.clicks {
				click(n)
			}
			h.started[1].Deliver("new")
			drain()
			h.started[0].Deliver("old")
			drain()
			if got := out.Get(); got != "new" {
				t.Errorf("the target holds %q, the answer to the first call; want the last one's", got)
			}

			// Both answers can wait for one drain, and the order then is
			// theirs too.
			click(0)
			click(0)
			h.started[3].Deliver("newer")
			h.started[2].Deliver("older")
			drain()
			if got := out.Get(); got != "newer" {
				t.Errorf("the target holds %q, want the last call's answer", got)
			}
		})
	}
}

// Each row of a list builds its own handlers, in a context of its own. What
// the rows hold is one property here, so they answer into the same target.
func TestRowsShareTheTargetTheyDeliverTo(t *testing.T) {
	h, out := &held{}, prop.NewSource("-")
	ctx := &Context{Dispatcher: gooey.NewDispatcher(), Providers: map[string]HandlerProvider{typedURI: h},
		Values: map[string]any{"Rows": prop.NewSource(rows{{"Out": out}, {"Out": out}})}}
	root, err := Build([]byte(`<Gooey xmlns:t="`+typedURI+`"><ItemsView Items="{{.Rows}}"><ItemsView.ItemTemplate>`+
		`<Button Content="go" Click="{{t:Run | into .Out}}"/></ItemsView.ItemTemplate></ItemsView></Gooey>`), ctx)
	if err != nil {
		t.Fatal(err)
	}
	comp := gooey.NewComposer(root, 20, 6)
	comp.Frame()
	var clicks []gooey.Action
	var walk func(gooey.Component)
	walk = func(c gooey.Component) {
		if b, ok := c.(*components.Button); ok {
			clicks = append(clicks, b.Click)
		}
		if p, ok := c.(gooey.Container); ok {
			for _, k := range p.ChildComponents() {
				walk(k)
			}
		}
	}
	walk(root)
	if len(clicks) != 2 {
		t.Fatalf("the list has %d buttons, want one in each row", len(clicks))
	}
	clicks[0].Run()
	clicks[1].Run()
	h.started[1].Deliver("second row")
	h.started[0].Deliver("first row")
	ctx.Dispatcher.Drain()
	if got := out.Get(); got != "second row" {
		t.Errorf("the target holds %q, want the answer to the row pressed last", got)
	}
}

// An older answer that comes first still shows, and a call may deliver
// more than once: its progress, then its result.
func TestAnswersThatComeInOrderAllShow(t *testing.T) {
	h, out, other := &held{}, prop.NewSource("-"), prop.NewSource("-")
	click, drain := heldPage(t, h, `<VStack><Button Content="go" Click="{{t:Run | into .Out}}"/>`+
		`<Button Content="other" Click="{{t:Run | into .Other}}"/></VStack>`, map[string]any{"Out": out, "Other": other})
	click(0)
	click(0)
	click(1)
	first, second, third := h.started[0], h.started[1], h.started[2]
	for _, step := range []struct {
		target Target
		text   string
		want   string
	}{
		{first, "loading 1", "loading 1"},
		{first, "result 1", "result 1"},
		{third, "elsewhere", "result 1"},
		{second, "loading 2", "loading 2"},
		{first, "result 1 again", "loading 2"},
		{second, "result 2", "result 2"},
	} {
		step.target.Deliver(step.text)
		drain()
		if got := out.Get(); got != step.want {
			t.Fatalf("after %q the target holds %q, want %q", step.text, got, step.want)
		}
	}
	if got := other.Get(); got != "elsewhere" {
		t.Errorf("the other target holds %q: a call for one target counts for no other", got)
	}
}

// Post is what sets a target that is not text, and its error: an older
// call sets neither and clears neither.
func TestAnOlderCallSetsNoTypedTargetAndNoError(t *testing.T) {
	h, out, errs := &held{}, prop.NewSource(0), prop.NewSource("")
	click, drain := heldPage(t, h, `<Button Content="go" Click="{{t:Run | into .N}}"/>`, map[string]any{"N": out, "NError": errs})
	answer := func(call, n int, text string) {
		target := h.started[call]
		target.Post(func() {
			if n != 0 {
				out.Set(n)
			}
			target.Errors().Set(text)
		})
		drain()
	}
	click(0)
	click(0)
	answer(1, 0, "ERROR: new")
	answer(0, 1, "")
	if out.Get() != 0 || errs.Get() != "ERROR: new" {
		t.Errorf("the target holds %d and its error %q, want the last call's failure", out.Get(), errs.Get())
	}
	click(0)
	click(0)
	answer(3, 4, "")
	answer(2, 0, "ERROR: old")
	if out.Get() != 4 || errs.Get() != "" {
		t.Errorf("the target holds %d and its error %q, want the last call's value", out.Get(), errs.Get())
	}
	h.started[3].Post(nil) // nothing to run, as for the Dispatcher
	drain()
}

// A provider that does not say which call it answers is shown when it
// delivers, and takes no answer away from a call that does.
func TestADeliveryForNoOneCallShowsWhenItComes(t *testing.T) {
	h, out := &held{}, prop.NewSource("-")
	click, drain := heldPage(t, h, `<VStack><Button Content="loose" Click="{{t:Loose | into .Out}}"/>`+
		`<Button Content="go" Click="{{t:Run | into .Out}}"/></VStack>`, map[string]any{"Out": out})
	click(1)
	click(0)
	for _, step := range []struct {
		call int
		text string
	}{{1, "loose"}, {0, "numbered"}, {1, "loose again"}} {
		h.started[step.call].Deliver(step.text)
		drain()
		if got := out.Get(); got != step.text {
			t.Errorf("the target holds %q, want %q", got, step.text)
		}
	}
	Target{}.ForCall().Deliver("a call with no target is no harm")
}

// Answers come from goroutines of the calls' own while the UI goroutine
// starts more; under -race this is also the confinement check.
func TestTheLastOfManyCallsWins(t *testing.T) {
	h, out := &held{}, prop.NewSource("-")
	click, drain := heldPage(t, h, `<Button Content="go" Click="{{t:Run | into .Out}}"/>`, map[string]any{"Out": out})
	var wg sync.WaitGroup
	for i := range 50 {
		click(0)
		target, text := h.started[i], "old"
		if i == 49 {
			text = "last"
		}
		wg.Go(func() { target.Deliver(text) })
		drain()
	}
	wg.Wait()
	drain()
	if got := out.Get(); got != "last" {
		t.Errorf("the target holds %q, want the last call's answer", got)
	}
}
