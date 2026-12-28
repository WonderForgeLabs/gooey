package components

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

type story struct{ Title, Date string }

func stories(titles ...string) []story {
	out := make([]story, len(titles))
	for i, t := range titles {
		out[i] = story{Title: t, Date: fmt.Sprintf("d%d", i)}
	}
	return out
}

func projectStory(s story) map[string]any {
	return map[string]any{"Title": s.Title, "Date": s.Date}
}

// titleTemplate is the minimal template: one Text bound to the item's
// Title. Tests that care about damage counts want the row to have as few
// paint nodes as possible, so the numbers mean something.
func titleTemplate(values map[string]any) (gooey.Component, error) {
	title, ok := values["Title"].(*prop.Property[string])
	if !ok {
		return nil, fmt.Errorf("Title is %T", values["Title"])
	}
	return &Text{Content: title}, nil
}

func numbered(n int) []story {
	titles := make([]string, n)
	for i := range titles {
		titles[i] = fmt.Sprintf("item%d", i)
	}
	return stories(titles...)
}

func newList(t *testing.T, items []story, cols, rows int) (*prop.Property[[]story], *prop.Property[int], *ItemsView, *gooey.Composer) {
	t.Helper()
	src := prop.NewSource(items)
	sel := prop.NewSource(0)
	v := &ItemsView{
		Items:     Items(src, projectStory),
		Selected:  sel,
		Template:  titleTemplate,
		Highlight: true,
	}
	return src, sel, v, gooey.NewComposer(v, cols, rows)
}

func rowsOf(b *render.Buffer, n int) []string {
	out := make([]string, n)
	for y := 0; y < n; y++ {
		out[y] = row(b, y)
	}
	return out
}

func TestItemsViewRealizesOnlyTheVisibleWindow(t *testing.T) {
	_, _, v, c := newList(t, numbered(100), 20, 4)
	f, _ := c.Frame()

	if got := len(v.rows); got != 4 {
		t.Fatalf("realized %d rows for a 4-row view, want 4", got)
	}
	want := []string{"item0", "item1", "item2", "item3"}
	if got := rowsOf(f.Cells, 4); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

// The acceptance bar from the spec: change one item, repaint one row.
func TestOneItemChangeRepaintsOneRow(t *testing.T) {
	src, _, v, c := newList(t, numbered(10), 20, 5)
	c.Frame()
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("settled frame painted %d, want 0", painted)
	}

	// Item 3 is not the selected row, so its highlight overlay is off and
	// reads nothing but `selected` — the only nodes that can go dirty are
	// the view (it observes Items) and row 3's Text.
	next := numbered(10)
	next[3].Title = "CHANGED"
	src.Set(next)

	f, painted := c.Frame()
	if painted != 2 {
		t.Fatalf("one-item change painted %d components, want 2 (the view's observer node + row 3's Text)", painted)
	}
	if got := row(f.Cells, 3); got != "CHANGED" {
		t.Fatalf("row 3 = %q, want %q", got, "CHANGED")
	}
	if got := row(f.Cells, 2); got != "item2" {
		t.Fatalf("row 2 = %q — a neighbouring row was disturbed", got)
	}
	if len(v.rows) != 5 {
		t.Fatalf("realized rows = %d, want 5 (no re-realization for a value change)", len(v.rows))
	}
}

// Selection is the list's version of the framework's two-component focus
// guarantee: the row that lost it and the row that gained it.
func TestSelectionMoveRepaintsTwoRowsPlusTheObserver(t *testing.T) {
	_, sel, _, c := newList(t, numbered(10), 20, 5)
	c.Frame()

	sel.Set(1)
	f, painted := c.Frame()
	if painted != 3 {
		t.Fatalf("selection move painted %d components, want 3 (two row highlights + the view's observer node)", painted)
	}
	if !reversedRow(f.Cells, 1, 20) {
		t.Fatalf("row 1 is not highlighted after selection moved to it")
	}
	if reversedRow(f.Cells, 0, 20) {
		t.Fatalf("row 0 is still highlighted after losing selection")
	}
	if got := row(f.Cells, 0); got != "item0" {
		t.Fatalf("row 0 text = %q — deselecting must restyle cells, not erase them", got)
	}
}

func TestHighlightSurvivesAContentChangeOnTheSelectedRow(t *testing.T) {
	src, _, _, c := newList(t, numbered(10), 20, 5)
	c.Frame()

	// Row 0 is selected. Its Text repaints; the overlay must repaint
	// AFTER it, or the newly painted cells lose the highlight.
	next := numbered(10)
	next[0].Title = "fresh"
	src.Set(next)
	f, _ := c.Frame()

	if got := row(f.Cells, 0); got != "fresh" {
		t.Fatalf("row 0 = %q", got)
	}
	if !reversedRow(f.Cells, 0, 20) {
		t.Fatalf("selected row lost its highlight when its content changed")
	}
}

func reversedRow(b *render.Buffer, y, w int) bool {
	for x := 0; x < w; x++ {
		if !b.At(x, y).Style.Reverse {
			return false
		}
	}
	return true
}

// TestHighlightSurvivesARepaintThatIsNotTheRowsOwn: the cells under the
// highlight are also written again when the panel behind the list repaints, and
// when a component of the template does for a reason that is not in the item.
// A row that is not selected pays nothing for it.
func TestHighlightSurvivesARepaintThatIsNotTheRowsOwn(t *testing.T) {
	src, sel := prop.NewSource(stories("a", "b", "c")), prop.NewSource(1)
	title, clock := Str("Items (3)"), Str("10:00")
	list := &ItemsView{Items: Items(src, projectStory), Selected: sel, Highlight: true,
		Template: func(map[string]any) (gooey.Component, error) { return &Text{Content: clock}, nil }}
	panel := &Border{Child: list, Title: title, Background: Col(render.RGB(10, 20, 30))}
	c := gooey.NewComposer(panel, 20, 5)
	c.Frame()

	for _, tc := range []struct {
		name    string
		change  func()
		painted int
	}{
		// The panel fills its bounds, so all in it repaints: the list, three
		// rows with a Text each, and one highlight out of three.
		{"the panel's title", func() { title.Set("Items (4)") }, 1 + 1 + 3*2 + 1},
		{"a value from outside the item", func() { clock.Set("10:01") }, 3 + 1},
	} {
		tc.change()
		f, painted := c.Frame()
		for y := 1; y <= 3; y++ {
			if got, want := f.Cells.At(1, y).Style.Reverse, y == 2; got != want {
				t.Errorf("%s changed: row %d highlighted = %v, want %v", tc.name, y, got, want)
			}
		}
		if painted != tc.painted {
			t.Errorf("%s changed: painted %d components, want %d", tc.name, painted, tc.painted)
		}
	}
}

func TestWindowFollowsSelectionAndReusesRows(t *testing.T) {
	_, sel, v, c := newList(t, numbered(20), 20, 4)
	c.Frame()

	sel.Set(3) // still inside the window: nothing scrolls
	c.Frame()
	if v.top != 0 {
		t.Fatalf("top = %d after selecting the last visible row, want 0", v.top)
	}
	before := append([]*itemRow(nil), v.rows...)

	sel.Set(4) // one past the window: scroll by one, reuse three rows
	f, _ := c.Frame()
	if v.top != 1 {
		t.Fatalf("top = %d after selecting one past the window, want 1", v.top)
	}
	for i := 0; i < 3; i++ {
		if v.rows[i] != before[i+1] {
			t.Fatalf("row %d was rebuilt instead of reused across a one-line scroll", i)
		}
	}
	want := []string{"item1", "item2", "item3", "item4"}
	if got := rowsOf(f.Cells, 4); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %v, want %v", got, want)
	}

	// Scrolling back up keeps the selection visible from the other side.
	sel.Set(0)
	c.Frame()
	if v.top != 0 {
		t.Fatalf("top = %d after selecting item 0, want 0", v.top)
	}
}

func TestShrinkingTheListDropsRowsAndClearsTheirCells(t *testing.T) {
	src, _, v, c := newList(t, numbered(6), 20, 6)
	f, _ := c.Frame()
	if got := row(f.Cells, 5); got != "item5" {
		t.Fatalf("row 5 = %q", got)
	}

	src.Set(numbered(2))
	f, _ = c.Frame()
	if len(v.rows) != 2 {
		t.Fatalf("realized %d rows for a 2-item list, want 2", len(v.rows))
	}
	for y := 2; y < 6; y++ {
		if got := row(f.Cells, y); got != "" {
			t.Fatalf("row %d = %q — a dropped row left its cells behind", y, got)
		}
	}
}

// TestEnterOnAShrunkListActivatesTheHighlightedRow: the view clamps a stale
// Selected to paint it, and the Activate command indexes the collection with
// the property. The two must name one row, or enter is an index out of range.
func TestEnterOnAShrunkListActivatesTheHighlightedRow(t *testing.T) {
	src, sel, v, c := newList(t, numbered(10), 20, 6)
	opened := ""
	v.Activate = gooey.Command(func() {
		if items := src.Get(); sel.Get() < len(items) {
			opened = items[sel.Get()].Title
		}
	})
	sel.Set(9)
	c.Frame()
	src.Set(numbered(3))
	f, _ := c.Frame()
	if !reversedRow(f.Cells, 2, 20) {
		t.Fatal("the last of the three rows is not highlighted, so this test checks nothing")
	}

	c.HandleKey(input.Named(input.KeyEnter))
	if opened != "item2" {
		t.Errorf("enter opened %q with Selected = %d, want the highlighted item2", opened, sel.Get())
	}
}

// TestAButtonInAHighlightedRowIsClicked: the highlight lies over the whole
// row, and the pointer goes through it. A press beside the button is still
// the row's.
func TestAButtonInAHighlightedRowIsClicked(t *testing.T) {
	src, sel := prop.NewSource(stories("a", "b", "c")), prop.NewSource(0)
	pressed := 0
	list := &ItemsView{Items: Items(src, projectStory), Selected: sel, Highlight: true,
		Template: func(map[string]any) (gooey.Component, error) {
			return &HStack{Children: []gooey.Component{&Button{Content: Str("go"), Click: gooey.Command(func() { pressed++ })}}}, nil
		}}
	c := gooey.NewComposer(list, 20, 3)
	c.Frame()
	click := func(x, y int) {
		c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: x, Y: y, Button: input.ButtonLeft})
		c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: x, Y: y, Button: input.ButtonLeft})
		c.Frame()
	}
	for y := range 2 { // the highlighted row, and one that is not
		if click(1, y); pressed != y+1 {
			t.Errorf("a click on the button of row %d: %d presses, want %d", y, pressed, y+1)
		}
	}
	if click(15, 2); sel.Get() != 2 {
		t.Errorf("a click beside the button of row 2 selects %d", sel.Get())
	}
}

// TestATemplateErrorGoesWithTheRowThatHadIt: the view shows why a row could
// not be built for as long as it cannot.
func TestATemplateErrorGoesWithTheRowThatHadIt(t *testing.T) {
	src, _, v, c := newList(t, stories("bad"), 30, 3)
	build := v.Template
	v.Template = func(vals map[string]any) (gooey.Component, error) {
		if src.Get()[0].Title == "bad" {
			return nil, errors.New("no such style")
		}
		return build(vals)
	}
	c.Frame()
	if v.Err() == nil {
		t.Fatal("the row was built, so this test checks nothing")
	}
	src.Set(stories("good"))
	f, _ := c.Frame()
	if got := row(f.Cells, 0); v.Err() != nil || !strings.HasPrefix(got, "good") {
		t.Errorf("the list shows %q and its error is %v, after the item was replaced", got, v.Err())
	}
}

func TestItemShapeChangeRebuildsTheRow(t *testing.T) {
	src := prop.NewSource([]story{{Title: "a"}})
	// A projection whose key set depends on the item is the case a row
	// cannot absorb: different keys mean different bindings.
	shape := prop.NewSource(false)
	v := &ItemsView{
		Items: Items(src, func(s story) map[string]any {
			m := map[string]any{"Title": s.Title}
			if shape.Get() {
				m["Extra"] = "x"
			}
			return m
		}),
		Selected: prop.NewSource(0),
		Template: titleTemplate,
	}
	c := gooey.NewComposer(v, 20, 3)
	c.Frame()
	first := v.rows[0]

	shape.Set(true)
	src.Set([]story{{Title: "b"}})
	f, _ := c.Frame()
	if v.rows[0] == first {
		t.Fatalf("row was reused across a change of item shape")
	}
	if got := row(f.Cells, 0); got != "b" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestListKeysMoveTheSelection(t *testing.T) {
	_, sel, v, c := newList(t, numbered(30), 20, 5)
	c.Frame()

	cases := []struct {
		ev   input.KeyEvent
		want int
	}{
		{input.Named(input.KeyDown), 1},
		{input.Rune('j'), 2},
		{input.Rune('k'), 1},
		{input.Named(input.KeyUp), 0},
		// Paging strides by the realized window height (5 rows here),
		// matching scroll mode's PageUp/PageDown.
		{input.Named(input.KeyPageDown), 5},
		{input.Named(input.KeyEnd), 29},
		{input.Named(input.KeyPageUp), 24},
		{input.Named(input.KeyHome), 0},
	}
	for _, tc := range cases {
		if !v.HandleKey(tc.ev) {
			t.Fatalf("%v was not consumed", tc.ev)
		}
		c.Frame()
		if got := sel.Get(); got != tc.want {
			t.Fatalf("after %v selection = %d, want %d", tc.ev, got, tc.want)
		}
	}
}

func TestEnterAndSecondClickActivate(t *testing.T) {
	_, sel, v, c := newList(t, numbered(10), 20, 5)
	opened := 0
	v.Activate = gooey.Command(func() { opened++ })
	c.Frame()

	if !v.HandleKey(input.Named(input.KeyEnter)) {
		t.Fatal("enter was not consumed")
	}
	if opened != 1 {
		t.Fatalf("enter activated %d times, want 1", opened)
	}

	// First click on an unselected row selects it and does NOT activate.
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: 2, Y: 3})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: 2, Y: 3})
	c.Frame()
	if sel.Get() != 3 {
		t.Fatalf("click selected %d, want 3", sel.Get())
	}
	if opened != 1 {
		t.Fatalf("first click activated (%d); it should only select", opened)
	}
	// Second click on the same row activates.
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: 2, Y: 3})
	c.HandleMouse(input.MouseEvent{Kind: input.MouseRelease, X: 2, Y: 3})
	if opened != 2 {
		t.Fatalf("second click activated %d times, want 2", opened)
	}
}

func TestWheelMovesTheSelection(t *testing.T) {
	_, sel, v, c := newList(t, numbered(30), 20, 5)
	c.Frame()

	// A single notch moves one row: the base tier is the precision that
	// lets a slow wheel touch every item on the way down.
	v.HandleMouse(input.MouseEvent{Kind: input.WheelDown, X: 2, Y: 1})
	if got := sel.Get(); got != 1 {
		t.Fatalf("wheel down selected %d, want 1", got)
	}
	v.HandleMouse(input.MouseEvent{Kind: input.WheelUp, X: 2, Y: 1})
	if got := sel.Get(); got != 0 {
		t.Fatalf("wheel up selected %d, want 0", got)
	}
}

// The velocity tiers, driven by an injected clock: notches slower than
// wheelFastGap each move ONE row; a sustained fast stream steps up to
// ~5% of the list after wheelFastRun notches and ~15% after
// wheelFlickRun; a pause or a direction change drops straight back to
// the precise tier. This is the fix for "one flick jumps to the end":
// the step now scales with rate and list size instead of being a flat
// three rows for every notch of a hundred-notch flick.
func TestWheelVelocityTiersInSelectionMode(t *testing.T) {
	_, sel, v, c := newList(t, numbered(200), 20, 5)
	c.Frame()

	now := time.Unix(0, 0)
	v.Now = func() time.Time { return now }
	notch := func(dt time.Duration) {
		now = now.Add(dt)
		v.HandleMouse(input.MouseEvent{Kind: input.WheelDown, X: 2, Y: 1})
	}

	// Ten slow notches: every one lands exactly one row further.
	for i := 1; i <= 10; i++ {
		notch(200 * time.Millisecond)
		if got := sel.Get(); got != i {
			t.Fatalf("slow notch %d selected %d, want %d — a slow wheel must touch every row", i, got, i)
		}
	}

	// A fast stream: the first wheelFastRun notches stay at one row, then
	// the step becomes 5% of the 200-item list (10 rows).
	start := sel.Get()
	for i := 0; i < wheelFastRun; i++ {
		notch(50 * time.Millisecond)
	}
	if got := sel.Get(); got != start+wheelFastRun-1+200*5/100 {
		// runs 1,2 step 1 each; run 3 enters the fast tier.
		t.Fatalf("after %d fast notches selection = %d, want %d", wheelFastRun, got, start+wheelFastRun-1+200*5/100)
	}

	// Sustained into a flick: past wheelFlickRun the step is 15% (30 rows).
	// Re-centre the selection first — the run has covered ground, and the
	// step must be measured away from the end-of-list clamp.
	for i := 0; i < wheelFlickRun; i++ {
		notch(10 * time.Millisecond)
	}
	sel.Set(50)
	before := sel.Get()
	notch(10 * time.Millisecond)
	if got := sel.Get(); got != before+200*15/100 {
		t.Fatalf("flick notch moved %d rows, want %d", got-before, 200*15/100)
	}

	// A direction change resets to the precise tier immediately.
	before = sel.Get()
	now = now.Add(10 * time.Millisecond)
	v.HandleMouse(input.MouseEvent{Kind: input.WheelUp, X: 2, Y: 1})
	if got := sel.Get(); got != before-1 {
		t.Fatalf("direction change moved %d rows, want 1", before-got)
	}

	// So does a pause, however fast the previous run was.
	before = sel.Get()
	now = now.Add(500 * time.Millisecond)
	v.HandleMouse(input.MouseEvent{Kind: input.WheelUp, X: 2, Y: 1})
	if got := sel.Get(); got != before-1 {
		t.Fatalf("post-pause notch moved %d rows, want 1", before-got)
	}
}

// The same tiers govern scroll mode — the two modes share wheelStep.
func TestWheelVelocityTiersInScrollMode(t *testing.T) {
	_, scroll, v, c := newScrollList(t, numbered(200), 4)
	c.Frame()

	now := time.Unix(0, 0)
	v.Now = func() time.Time { return now }
	notch := func(dt time.Duration) {
		now = now.Add(dt)
		v.HandleMouse(input.MouseEvent{Kind: input.WheelUp, X: 1, Y: 1})
	}

	for i := 1; i <= 3; i++ {
		notch(200 * time.Millisecond)
		if got := scroll.Get(); got != i {
			t.Fatalf("slow notch %d scrolled to %d, want %d", i, got, i)
		}
	}
	for i := 0; i < wheelFastRun; i++ {
		notch(50 * time.Millisecond)
	}
	if got := scroll.Get(); got != 3+wheelFastRun-1+200*5/100 {
		t.Fatalf("after the fast run scroll = %d, want %d", got, 3+wheelFastRun-1+200*5/100)
	}
}

// The damage pin for a wheel selection move matches the key-move pin:
// the view node and the two row highlights, nothing else. The velocity
// bookkeeping is plain fields, so a notch costs no extra paint.
func TestWheelMoveRepaintsExactlyTheRows(t *testing.T) {
	_, _, _, c := newList(t, numbered(30), 20, 5)
	c.Frame()

	c.HandleMouse(input.MouseEvent{Kind: input.WheelDown, X: 2, Y: 1})
	if _, painted := c.Frame(); painted != 3 {
		t.Fatalf("wheel selection move repainted %d nodes, want 3 (view + two highlights)", painted)
	}
}

func TestClickRoutesThroughTheRealizedTree(t *testing.T) {
	// The rows did not exist when the FocusManager was built. Routing a
	// click to them at all is the input half of the structural re-sync.
	_, sel, v, c := newList(t, numbered(10), 20, 5)
	c.Frame()
	if hit := c.Focus().HitTest(2, 2); hit == nil {
		t.Fatal("hit test found nothing over a realized row")
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: 2, Y: 2})
	if sel.Get() != 2 {
		t.Fatalf("click on row 2 selected %d", sel.Get())
	}
	if c.Focus().Focused() != gooey.Component(v) {
		t.Fatalf("clicking a row did not focus the view")
	}
}

func TestItemsAdapterProjectsTypedSlices(t *testing.T) {
	p := prop.NewSource(stories("a", "b"))
	src := Items(p, projectStory).Get()
	if src.Len() != 2 {
		t.Fatalf("Len = %d, want 2", src.Len())
	}
	if got := src.At(1)["Title"]; got != "b" {
		t.Fatalf("At(1).Title = %v, want b", got)
	}
	if src.At(5) != nil {
		t.Fatal("At past the end must return nil, not panic")
	}
	p.Set(stories("a", "b", "c"))
	if got := Items(p, projectStory).Get().Len(); got != 3 {
		t.Fatalf("Len after Set = %d, want 3", got)
	}
}

func TestReservedRowValuesReachTheTemplate(t *testing.T) {
	var selected *prop.Property[bool]
	v := &ItemsView{
		Items:    Items(prop.NewSource(stories("only")), projectStory),
		Selected: prop.NewSource(0),
		Template: func(values map[string]any) (gooey.Component, error) {
			selected = values[SelectedKey].(*prop.Property[bool])
			if _, ok := values[HoveredKey].(*prop.Property[bool]); !ok {
				return nil, fmt.Errorf("%s missing", HoveredKey)
			}
			return titleTemplate(values)
		},
	}
	c := gooey.NewComposer(v, 20, 3)
	c.Frame()
	if selected == nil || !selected.Get() {
		t.Fatal("the selected row's _selected handle is not true")
	}
}

func TestTemplateErrorIsReportedNotPanicked(t *testing.T) {
	v := &ItemsView{
		Items:    Items(prop.NewSource(stories("a")), projectStory),
		Template: func(map[string]any) (gooey.Component, error) { return nil, fmt.Errorf("boom") },
	}
	if err := v.Validate(); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Validate() = %v, want the template error", err)
	}
	c := gooey.NewComposer(v, 30, 3)
	f, _ := c.Frame()
	if v.Err() == nil {
		t.Fatal("a realization error was swallowed")
	}
	if got := row(f.Cells, 0); !strings.Contains(got, "boom") {
		t.Fatalf("row 0 = %q, want the error painted into the view", got)
	}
}

func TestUnselectableListStillRenders(t *testing.T) {
	v := &ItemsView{
		Items:    Items(prop.NewSource(stories("a", "b")), projectStory),
		Template: titleTemplate,
	}
	c := gooey.NewComposer(v, 20, 3)
	f, _ := c.Frame()
	if got := rowsOf(f.Cells, 2); got[0] != "a" || got[1] != "b" {
		t.Fatalf("rows = %v", got)
	}
	if v.HandleKey(input.Named(input.KeyDown)) {
		t.Fatal("a list with no Selected binding must not consume arrows")
	}
}

// ---- scroll mode: the log-pane shape ----

func newScrollList(t *testing.T, items []story, rows int) (*prop.Property[[]story], *prop.Property[int], *ItemsView, *gooey.Composer) {
	t.Helper()
	src := prop.NewSource(items)
	scroll := prop.NewSource(0)
	v := &ItemsView{Items: Items(src, projectStory), Scroll: scroll, Template: titleTemplate}
	return src, scroll, v, gooey.NewComposer(v, 20, rows)
}

func TestScrollListAnchorsToTheTailAndFollowsAppends(t *testing.T) {
	src, _, v, c := newScrollList(t, numbered(10), 4)
	f, _ := c.Frame()
	want := []string{"item6", "item7", "item8", "item9"}
	if got := rowsOf(f.Cells, 4); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %v, want the tail %v", got, want)
	}

	next := append(numbered(10), story{Title: "item10"})
	src.Set(next)
	f, _ = c.Frame()
	if got := row(f.Cells, 3); got != "item10" {
		t.Fatalf("bottom row = %q after an append at offset 0, want item10", got)
	}
	if v.top != 7 {
		t.Fatalf("top = %d, want 7 — the window must follow the tail", v.top)
	}
}

func TestScrollOffsetHoldsHistoryStillWhileItemsArrive(t *testing.T) {
	src, scroll, _, c := newScrollList(t, numbered(10), 4)
	c.Frame()

	scroll.Set(3) // three rows back from the tail: item3..item6
	f, _ := c.Frame()
	if got := row(f.Cells, 0); got != "item3" {
		t.Fatalf("top row = %q at offset 3, want item3", got)
	}

	// An append while scrolled back: the offset is from the TAIL, so the
	// window slides with it — the same lines-back-from-now a pager shows.
	src.Set(append(numbered(10), story{Title: "item10"}))
	f, _ = c.Frame()
	if got := row(f.Cells, 0); got != "item4" {
		t.Fatalf("top row = %q after an append at offset 3, want item4", got)
	}
}

func TestScrollKeysAndWheelMoveTheWindow(t *testing.T) {
	_, scroll, v, c := newScrollList(t, numbered(20), 4)
	c.Frame()

	cases := []struct {
		ev   input.KeyEvent
		want int
	}{
		{input.Rune('k'), 1},
		{input.Named(input.KeyUp), 2},
		{input.Rune('j'), 1},
		{input.Named(input.KeyDown), 0},
		{input.Named(input.KeyPageUp), 4},
		{input.Named(input.KeyHome), 16}, // 20 items - 4 visible
		{input.Named(input.KeyPageDown), 12},
		{input.Named(input.KeyEnd), 0},
	}
	for _, tc := range cases {
		if !v.HandleKey(tc.ev) {
			t.Fatalf("%v was not consumed", tc.ev)
		}
		if got := scroll.Get(); got != tc.want {
			t.Fatalf("after %v scroll = %d, want %d", tc.ev, got, tc.want)
		}
	}
	if v.HandleKey(input.Rune(' ')) {
		t.Fatal("a scroll list consumed a key it does not use — it must bubble")
	}
	if v.HandleKey(input.Named(input.KeyEnter)) {
		t.Fatal("enter must bubble from a scroll list with no Activate")
	}

	// A single notch moves one row — the base velocity tier.
	v.HandleMouse(input.MouseEvent{Kind: input.WheelUp, X: 1, Y: 1})
	if got := scroll.Get(); got != 1 {
		t.Fatalf("wheel up scrolled to %d, want 1", got)
	}
	v.HandleMouse(input.MouseEvent{Kind: input.WheelDown, X: 1, Y: 1})
	if got := scroll.Get(); got != 0 {
		t.Fatalf("wheel down scrolled to %d, want 0", got)
	}
}

func TestScrollClampIsDamageFree(t *testing.T) {
	_, scroll, v, c := newScrollList(t, numbered(4), 6)
	c.Frame()

	// Four items in six rows: there is nowhere to scroll. The gesture is
	// consumed (it is aimed at the list), but the offset must not move —
	// an uncompared Set here would repaint the list for every key.
	if !v.HandleKey(input.Rune('k')) {
		t.Fatal("k was not consumed")
	}
	if scroll.Get() != 0 {
		t.Fatalf("scroll = %d after scrolling a list that fits, want 0", scroll.Get())
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("a clamped scroll painted %d components, want 0", painted)
	}
}

// The logview contract, pinned at the framework level: a source computed
// that switches branches (live buffer vs. frozen snapshot) must drop the
// live dependency while paused, so appends cost ZERO renders and zero
// evaluations — and resuming re-records it in one frame.
func TestPausedBranchAppendsCostNothing(t *testing.T) {
	lines := prop.NewSource(numbered(6))
	frozen := prop.NewSource([]story{})
	follow := prop.NewSource(true)
	visible := prop.NewComputed(func() []story {
		if follow.Get() {
			return lines.Get()
		}
		return frozen.Get()
	})
	scroll := prop.NewSource(0)
	v := &ItemsView{
		Items: prop.NewComputed(func() ItemSource {
			return ItemsOf(visible.Get(), projectStory)
		}),
		Scroll:   scroll,
		Template: titleTemplate,
	}
	c := gooey.NewComposer(v, 20, 4)
	invalidated := 0
	c.OnInvalidate(func() { invalidated++ })
	c.Frame()

	// Pause: snapshot, switch branch, settle.
	frozen.Set(lines.Get())
	follow.Set(false)
	c.Frame()
	evals, invals := visible.Evals(), invalidated

	// The firehose keeps appending. Nothing may notice.
	for i := 0; i < 5; i++ {
		lines.Set(append(lines.Get(), story{Title: "late"}))
	}
	if invalidated != invals {
		t.Fatalf("appends while paused invalidated the scene %d times, want 0", invalidated-invals)
	}
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("appends while paused painted %d components, want 0", painted)
	}
	if visible.Evals() != evals {
		t.Fatalf("appends while paused evaluated the view %d times, want 0", visible.Evals()-evals)
	}

	// Resume: the live dependency is re-recorded and the view catches up.
	follow.Set(true)
	f, _ := c.Frame()
	if got := row(f.Cells, 3); got != "late" {
		t.Fatalf("bottom row = %q after resume, want the appended tail", got)
	}
}

func TestSelectionChangedFiresOnlyForViewMoves(t *testing.T) {
	_, sel, v, c := newList(t, numbered(5), 20, 5)
	changed := 0
	v.SelectionChanged = gooey.Command(func() { changed++ })
	c.Frame()

	v.HandleKey(input.Named(input.KeyDown))
	if changed != 1 {
		t.Fatalf("a key move fired SelectionChanged %d times, want 1", changed)
	}
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: 2, Y: 3})
	if changed != 2 {
		t.Fatalf("a click fired SelectionChanged %d times total, want 2", changed)
	}
	// A gesture that clamps to the current index reports nothing…
	v.HandleKey(input.Named(input.KeyEnd))
	was := changed
	v.HandleKey(input.Named(input.KeyDown))
	if changed != was {
		t.Fatal("a clamped move fired SelectionChanged; it reports change, not intent")
	}
	// …and neither does the viewmodel setting its own property.
	sel.Set(0)
	if changed != was {
		t.Fatal("a viewmodel Set fired SelectionChanged; the viewmodel already knows")
	}
}

func TestNoFocusTakesTheViewOutOfTheTabOrder(t *testing.T) {
	sel := prop.NewSource(0)
	v := &ItemsView{
		Items:     Items(prop.NewSource(numbered(5)), projectStory),
		Selected:  sel,
		Template:  titleTemplate,
		Highlight: true,
		NoFocus:   true,
	}
	c := gooey.NewComposer(v, 20, 5)
	c.Frame()
	if v.AcceptsFocus() {
		t.Fatal("NoFocus did not take AcceptsFocus false")
	}
	if c.Focus().Focused() == gooey.Component(v) {
		t.Fatal("a NoFocus view was focused anyway")
	}
	// A click still selects by hit-test; it just moves no focus.
	c.HandleMouse(input.MouseEvent{Kind: input.MousePress, X: 2, Y: 2})
	if sel.Get() != 2 {
		t.Fatalf("click on a NoFocus list selected %d, want 2", sel.Get())
	}
	if c.Focus().Focused() == gooey.Component(v) {
		t.Fatal("clicking a NoFocus list moved focus to it")
	}
}

// Slices of positions are live row values: a re-projection with new
// contents must reach the template's handle, and one with equal contents
// must stay damage-free.
func TestIntSliceRowValuesAreLiveAndCompared(t *testing.T) {
	type hit struct {
		Name string
		Idxs []int
	}
	src := prop.NewSource([]hit{{Name: "alpha", Idxs: []int{0, 2}}})
	var handle *prop.Property[[]int]
	v := &ItemsView{
		Items: Items(src, func(h hit) map[string]any {
			return map[string]any{"Name": h.Name, "Idxs": h.Idxs}
		}),
		Template: func(values map[string]any) (gooey.Component, error) {
			p, ok := values["Idxs"].(*prop.Property[[]int])
			if !ok {
				return nil, fmt.Errorf("Idxs is %T, want a live []int handle", values["Idxs"])
			}
			handle = p
			return &Text{Content: prop.NewComputed(func() string {
				return fmt.Sprint(len(p.Get()))
			})}, nil
		},
	}
	c := gooey.NewComposer(v, 10, 2)
	c.Frame()

	src.Set([]hit{{Name: "alpha", Idxs: []int{0, 2}}}) // equal contents
	if _, painted := c.Frame(); painted != 1 {
		// Only the view's observer node repaints (it reads Items); the row
		// must not — the slice compares equal.
		t.Fatalf("an equal re-projection painted %d components, want 1", painted)
	}

	src.Set([]hit{{Name: "alpha", Idxs: []int{0, 2, 4}}})
	f, _ := c.Frame()
	if got := row(f.Cells, 0); got != "3" {
		t.Fatalf("row shows %q after the positions changed, want 3", got)
	}
	if got := handle.Get(); len(got) != 3 {
		t.Fatalf("the row handle holds %v, want the re-projected slice", got)
	}
}

func TestEmptyListRealizesNothing(t *testing.T) {
	src := prop.NewSource([]story{})
	v := &ItemsView{Items: Items(src, projectStory), Selected: prop.NewSource(0), Template: titleTemplate}
	c := gooey.NewComposer(v, 20, 4)
	c.Frame()
	if len(v.rows) != 0 {
		t.Fatalf("realized %d rows for an empty list", len(v.rows))
	}
	src.Set(numbered(2))
	f, _ := c.Frame()
	if len(v.rows) != 2 {
		t.Fatalf("realized %d rows after the list filled, want 2", len(v.rows))
	}
	if got := row(f.Cells, 1); got != "item1" {
		t.Fatalf("row 1 = %q", got)
	}
}

// ---- pictures in reusable rows (#217) ----
//
// Rows are keyed by collection index and reused, so a re-sort re-projects
// row 0 with a different record. Every other kind of row value follows the
// record because rowValue's switch names it; images did not, and the
// failure was silent — one record's title over another record's cover.
//
// `shade` reads a swatch's identity back out as a number, so a row can
// render its picture as text and the assertions can be about pixels
// without decoding any.

type cover struct {
	Title string
	Art   image.Image
}

func shade(img image.Image) int {
	if img == nil {
		return -1
	}
	c, ok := img.At(0, 0).(color.RGBA)
	if !ok {
		return -1
	}
	return int(c.R)
}

// coverList builds a two-row list whose template renders each record's
// shade. proj decides HOW the picture is projected — that is the whole
// axis under test.
func coverList(t *testing.T, items []cover, proj func(cover) map[string]any) (*prop.Property[[]cover], *gooey.Composer) {
	t.Helper()
	src := prop.NewSource(items)
	v := &ItemsView{
		Items: Items(src, proj),
		Template: func(values map[string]any) (gooey.Component, error) {
			p, ok := values["Art"].(*prop.Property[image.Image])
			if !ok {
				return nil, fmt.Errorf("Art is %T, want a live image handle", values["Art"])
			}
			return &Text{Content: prop.NewComputed(func() string {
				return fmt.Sprint(shade(p.Get()))
			})}, nil
		},
	}
	return src, gooey.NewComposer(v, 10, 2)
}

// The bare spelling. Before #217 this did not even reach the assertions:
// a raw image.Image was not a handle, so the template failed to load.
func TestARawImageRowValueFollowsTheRecord(t *testing.T) {
	proj := func(c cover) map[string]any {
		return map[string]any{"Title": c.Title, "Art": c.Art}
	}
	a, b := swatch(10), swatch(20)
	src, c := coverList(t, []cover{{"A", a}, {"B", b}}, proj)

	f, _ := c.Frame()
	if got := rowsOf(f.Cells, 2); got[0] != "10" || got[1] != "20" {
		t.Fatalf("initial rows = %v, want [10 20]", got)
	}

	// A re-sort: the same two records, swapped. Row 0 is REUSED and
	// re-projected with record B.
	src.Set([]cover{{"B", b}, {"A", a}})
	f, _ = c.Frame()
	if got := rowsOf(f.Cells, 2); got[0] != "20" || got[1] != "10" {
		t.Fatalf("after the swap rows = %v, want [20 10] — the picture did not travel with the record", got)
	}
}

// The natural spelling, and the one that made #217 silent: components.Img
// builds a FRESH property on every projection, so the template bound the
// first one and the row showed that picture forever.
func TestAnImgHandleRowValueFollowsTheRecord(t *testing.T) {
	proj := func(c cover) map[string]any {
		return map[string]any{"Title": c.Title, "Art": Img(c.Art)}
	}
	a, b := swatch(10), swatch(20)
	src, c := coverList(t, []cover{{"A", a}, {"B", b}}, proj)

	f, _ := c.Frame()
	if got := rowsOf(f.Cells, 2); got[0] != "10" || got[1] != "20" {
		t.Fatalf("initial rows = %v, want [10 20]", got)
	}

	src.Set([]cover{{"B", b}, {"A", a}})
	f, _ = c.Frame()
	if got := rowsOf(f.Cells, 2); got[0] != "20" || got[1] != "10" {
		t.Fatalf("after the swap rows = %v, want [20 10] — Img(...) is the spelling #217 was about", got)
	}
}

// A fresh property per projection must not cost a repaint when the
// picture is unchanged. This is the pin that stops the fix above from
// buying correctness with the damage guarantee: following a pointer that
// is new every time would repaint every row of every re-sort.
func TestAnEqualImageReprojectionIsDamageFree(t *testing.T) {
	proj := func(c cover) map[string]any {
		return map[string]any{"Title": c.Title, "Art": Img(c.Art)}
	}
	a, b := swatch(10), swatch(20)
	src, c := coverList(t, []cover{{"A", a}, {"B", b}}, proj)
	c.Frame()
	if _, painted := c.Frame(); painted != 0 {
		t.Fatalf("settled frame painted %d, want 0", painted)
	}

	src.Set([]cover{{"A", a}, {"B", b}}) // same pictures, new Img handles
	if _, painted := c.Frame(); painted != 1 {
		t.Fatalf("an equal re-projection painted %d components, want 1 (the view's observer node only)", painted)
	}
}

// The opposite use, which the old pass-through supported by accident and
// which the indirection keeps: a property the APP owns, filled in after
// the row was built. An async thumbnail must reach the row without the
// collection re-projecting at all.
func TestAnAppOwnedImagePropertyStillReachesTheRow(t *testing.T) {
	slot := Img(nil)
	proj := func(c cover) map[string]any {
		return map[string]any{"Title": c.Title, "Art": slot}
	}
	_, c := coverList(t, []cover{{"A", nil}}, proj)

	f, _ := c.Frame()
	if got := row(f.Cells, 0); got != "-1" {
		t.Fatalf("row = %q before the picture arrives, want -1", got)
	}

	slot.Set(swatch(30)) // no Items change: the app fills its own handle
	f, painted := c.Frame()
	if got := row(f.Cells, 0); got != "30" {
		t.Fatalf("row = %q after the app filled its own property, want 30", got)
	}
	if painted != 1 {
		t.Fatalf("an async fill painted %d components, want 1 (the row's Text)", painted)
	}
}

func TestMultiLineTemplateSetsRowHeight(t *testing.T) {
	v := &ItemsView{
		Items:    Items(prop.NewSource(numbered(10)), projectStory),
		Selected: prop.NewSource(0),
		Template: func(values map[string]any) (gooey.Component, error) {
			title := values["Title"].(*prop.Property[string])
			return &VStack{Children: []gooey.Component{
				&Text{Content: title},
				&Text{Content: Str("---")},
			}}, nil
		},
	}
	c := gooey.NewComposer(v, 20, 6)
	f, _ := c.Frame()
	if v.rowH != 2 {
		t.Fatalf("rowH = %d for a two-line template, want 2", v.rowH)
	}
	if len(v.rows) != 3 {
		t.Fatalf("realized %d rows in 6 lines at 2 lines each, want 3", len(v.rows))
	}
	want := []string{"item0", "---", "item1", "---", "item2", "---"}
	if got := rowsOf(f.Cells, 6); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

// TestItemsViewKeyNamesTheRowKey: Key names the record field that
// identifies a row, so a reorder keeps each record's key; with no Key a
// row is keyed by its index; a record missing the field falls back to
// its index.
func TestItemsViewKeyNamesTheRowKey(t *testing.T) {
	recs := prop.NewSource([]map[string]any{
		{"Id": "x", "Title": "one"},
		{"Id": 42, "Title": "two"},
		{"Title": "three"},
	})
	v := &ItemsView{Items: RecordsSource(recs), Key: "Id", Template: func(m map[string]any) (gooey.Component, error) {
		return titleTemplate(m)
	}}
	gooey.NewComposer(v, 20, 5)
	if got := []string{v.RowKey(0), v.RowKey(1), v.RowKey(2)}; got[0] != "x" || got[1] != "42" || got[2] != "2" {
		t.Fatalf("keys = %v, want [x 42 2]", got)
	}
	recs.Set([]map[string]any{{"Id": 42, "Title": "two"}, {"Id": "x", "Title": "one"}})
	if v.RowKey(0) != "42" || v.RowKey(1) != "x" {
		t.Fatalf("after a reorder keys = %q %q, want 42 x", v.RowKey(0), v.RowKey(1))
	}
	if v.RowKey(9) != "9" {
		t.Fatalf("a key past the end = %q, want its index", v.RowKey(9))
	}
	v.Key = ""
	if v.RowKey(0) != "0" || v.RowKey(1) != "1" {
		t.Fatalf("with no Key the keys are %q %q, want the indexes", v.RowKey(0), v.RowKey(1))
	}
}

// TestItemsViewRowKeyOKSaysWhereTheKeyCameFrom: ok is true only for a key
// read from the Key field, so an index that equals a real key is told apart.
func TestItemsViewRowKeyOKSaysWhereTheKeyCameFrom(t *testing.T) {
	recs := prop.NewSource([]map[string]any{{"Id": "1"}, {"Id": "x"}, {"Name": "n"}})
	v := &ItemsView{Items: RecordsSource(recs), Key: "Id"}
	if k, ok := v.RowKeyOK(0); k != "1" || !ok {
		t.Fatalf("RowKeyOK(0) = %q, %v; want 1, true", k, ok)
	}
	if k, ok := v.RowKeyOK(2); k != "" || ok {
		t.Fatalf("a missing field = %q, %v; want empty, false", k, ok)
	}
	if k, ok := v.RowKeyOK(9); k != "" || ok {
		t.Fatalf("past the end = %q, %v; want empty, false", k, ok)
	}
	if v.RowKey(2) != "2" {
		t.Fatalf("RowKey(2) = %q, want the index", v.RowKey(2))
	}
	v.Key = ""
	if k, ok := v.RowKeyOK(0); k != "" || ok {
		t.Fatalf("no Key = %q, %v; want empty, false", k, ok)
	}
}

// TestItemsViewRowKeyOKWritesFloatsAsJavaScriptDoes: a float64 key is
// written as JavaScript's Number toString writes it, so a client that
// reads the same JSON number agrees on the row's id: plain digits from
// 1e-6 up to below 1e21, an exponent outside that. Review of #616 (a
// whole 1e300 was 301 digits).
func TestItemsViewRowKeyOKWritesFloatsAsJavaScriptDoes(t *testing.T) {
	cases := []struct {
		x    float64
		want string
	}{
		{1000000, "1000000"}, {3, "3"}, {2.5, "2.5"}, {-5, "-5"}, {0, "0"}, {math.Copysign(0, -1), "0"},
		{123.456, "123.456"}, {0.1, "0.1"}, {0.000001, "0.000001"}, {1e-7, "1e-7"}, {1.5e-7, "1.5e-7"},
		{1e20, "100000000000000000000"}, {1e21, "1e+21"}, {-1e21, "-1e+21"}, {1.5e21, "1.5e+21"},
		{1e300, "1e+300"}, {123456789012345680000, "123456789012345680000"},
		{math.Inf(1), "Infinity"}, {math.NaN(), "NaN"},
	}
	recs := make([]map[string]any, len(cases))
	for i, c := range cases {
		recs[i] = map[string]any{"Id": c.x}
	}
	v := &ItemsView{Items: RecordsSource(prop.NewSource(recs)), Key: "Id"}
	for i, c := range cases {
		if k, ok := v.RowKeyOK(i); k != c.want || !ok {
			t.Errorf("RowKeyOK of %v = %q, %v; want %q, true", c.x, k, ok, c.want)
		}
	}
}

// TestEveryTemplateInstanceIsRetiredOnce is the contract of Retired: each
// component Template returned is handed back exactly once, when the view
// is done with it, and never while it is a row.
func TestEveryTemplateInstanceIsRetiredOnce(t *testing.T) {
	built, retired := 0, map[gooey.Component]int{}
	recs := prop.NewSource([]map[string]any{{"Title": "a"}, {"Title": "b"}, {"Title": "c"}, {"Title": "d"}})
	v := &ItemsView{
		Items:    RecordsSource(recs),
		Selected: prop.NewSource(0),
		Template: func(vals map[string]any) (gooey.Component, error) {
			w, err := titleTemplate(vals)
			if err == nil {
				built++
			}
			return w, err
		},
		Retired: func(w gooey.Component) { retired[w]++ },
	}
	check := func(when string, wantBuilt int) {
		t.Helper()
		if built != wantBuilt {
			t.Errorf("%s: %d instances built, want %d", when, built, wantBuilt)
		}
		if got, want := len(retired), built-len(v.rows); got != want {
			t.Errorf("%s: %d instances retired, want %d of the %d built", when, got, want, built)
		}
		for w, n := range retired {
			if n != 1 {
				t.Errorf("%s: %v retired %d times", when, w, n)
			}
		}
		for _, r := range v.rows {
			if retired[r.child] != 0 {
				t.Errorf("%s: row %d is on screen and was retired", when, r.index)
			}
		}
	}
	if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	check("validated", 1)
	c := gooey.NewComposer(v, 20, 2)
	c.Frame()
	check("two rows realized", 3)
	v.Selected.Set(2)
	c.Frame()
	check("scrolled by one", 4)
	if _, err := v.BuildItem(0); err != nil {
		t.Fatal(err)
	}
	check("built an item", 5)
	// Row 2's item gains a field, so its template is built again.
	recs.Set([]map[string]any{{"Title": "a"}, {"Title": "b"}, {"Title": "c", "New": 1}, {"Title": "d"}})
	c.Frame()
	check("an item changed shape", 6)
	// Now the template refuses it, and the row that was there is gone.
	recs.Set([]map[string]any{{"Title": "a"}, {"Title": "b"}, {"Other": 1}, {"Title": "d"}})
	c.Frame()
	check("the template failed", 6)
	recs.Set(nil)
	c.Frame()
	check("emptied", 6)
}

// TestAButtonShownOnHoverStaysUnderThePointer: _hovered is of the whole row,
// so what a template shows by it is still there when the pointer gets to it,
// and takes the click. Only the row that the pointer enters or leaves changes.
func TestAButtonShownOnHoverStaysUnderThePointer(t *testing.T) {
	src, sel := prop.NewSource(stories("a", "b", "c")), prop.NewSource(0)
	pressed := ""
	list := &ItemsView{Items: Items(src, projectStory), Selected: sel, Highlight: true,
		Template: func(values map[string]any) (gooey.Component, error) {
			title, hovered := values["Title"].(*prop.Property[string]), values[HoveredKey].(*prop.Property[bool])
			b := &Button{Content: Str("go"), Click: gooey.Command(func() { pressed += title.Get() })}
			b.LayoutProps().BindVisibilityFunc(func() gooey.Visibility {
				if hovered.Get() {
					return gooey.Visible
				}
				return gooey.Hidden
			})
			return &HStack{Children: []gooey.Component{&Text{Content: title}, b}}, nil
		}}
	c := gooey.NewComposer(list, 20, 3)
	at := func(kind input.MouseKind, x, y int) string {
		ev := input.MouseEvent{Kind: kind, X: x, Y: y}
		if kind != input.MouseMove {
			ev.Button = input.ButtonLeft
		}
		c.HandleMouse(ev)
		f, _ := c.Frame()
		return strings.Join(rowsOf(f.Cells, 3), "\n")
	}
	c.Frame()
	for y, title := range []string{"a", "b"} {
		shown := at(input.MouseMove, 0, y)
		if strings.Count(shown, "go") != 1 || !strings.Contains(strings.Split(shown, "\n")[y], "go") {
			t.Fatalf("the pointer is on row %d:\n%s", y, shown)
		}
		for x := 1; x < 6; x++ {
			if now := at(input.MouseMove, x, y); now != shown {
				t.Errorf("the pointer moved to column %d of row %d:\n%s\nand it was\n%s", x, y, now, shown)
			}
		}
		pressed = ""
		at(input.MousePress, 3, y)
		if at(input.MouseRelease, 3, y); pressed != title {
			t.Errorf("a click on the button of row %d pressed %q", y, pressed)
		}
	}
	src.Set(stories("a")) // the row under the pointer is gone
	c.Frame()
	src.Set(stories("a", "b", "c"))
	if f, _ := c.Frame(); strings.Contains(strings.Join(rowsOf(f.Cells, 3), "\n"), "go") {
		t.Errorf("a row that is new is hovered:\n%s", strings.Join(rowsOf(f.Cells, 3), "\n"))
	}
}
