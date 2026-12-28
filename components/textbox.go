package components

import (
	"strings"
	"unicode"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/input"
	"github.com/WonderForgeLabs/gooey/prop"
	"github.com/WonderForgeLabs/gooey/render"
)

// TextBox is a single-line editor: a focus stop that owns printable
// runes and the editing keys while focused. Text is a shared property
// handle, so the viewmodel and the component edit the same value — the
// same two-way arrangement Checkbox uses for its bool.
//
// Promoted from cmd/finder's query line, which drove editing from the
// app's main loop. The framework version does its own key handling and
// adds a cursor: the caret is a source property, so moving it is
// ordinary paint damage and repaints only this component.
//
// Editing is mid-string, not append-only. The caret moves by character,
// by word (ctrl+arrow) and to either end; shift extends a selection from
// an anchor; typing, backspace and delete apply to the selection when
// there is one. Cut, copy and paste use a process-local kill buffer
// shared by every TextBox in the app — see KillBuffer, and note that
// this is NOT the system clipboard.
//
// The mouse places the caret, drags to select, and selects a word on
// double click. The drag is the pointer-capture machinery's first
// consumer: a press captures, so motion past the field's own bounds
// still arrives here and the selection keeps tracking.
//
// Changed, if set, runs after every edit. It exists because an edit
// usually invalidates something derived — finder resets its selection to
// the top whenever the query changes — and a command is a cheaper way to
// say that than making the caller watch the text property.
type TextBox struct {
	gooey.Base
	gooey.FocusState
	gooey.HoverState
	Text        *prop.Property[string]
	Prompt      *prop.Property[string]       // optional prefix, e.g. "> "
	Style       *prop.Property[render.Style] // the edited text
	AccentStyle *prop.Property[render.Style] // prompt and caret
	Changed     gooey.Action

	// Error is the field's validation state: empty means valid, anything
	// else flips the text into the invalid visual (InvalidStyle, or red +
	// underline) — the MAUI ValidationBehavior arrangement, a style flip
	// on the input itself. Typically a validate.Field computed shared
	// with the error Text (and optionally a ValidationMarker), but any
	// string property works. Render reads it, so an error flip is
	// ordinary paint damage on this one component — and this read is
	// exactly where a future style system's :invalid pseudo-class would
	// look (see the styles-and-resources spec).
	Error        *prop.Property[string]
	InvalidStyle *prop.Property[render.Style] // replaces the default invalid visual

	caret  *prop.Property[int]
	anchor *prop.Property[int] // selection anchor; noAnchor when there is none

	// scroll is the first visible rune index. It is derived state, not a
	// property: Render recomputes it from the caret and the width it is
	// already reading, so anything that can move it has dirtied this
	// paint node anyway and a property here would only add a second way
	// to say the same thing.
	scroll int

	// runes is value()'s memo of the last string it converted, and
	// runesFrom is that string. Derived state like scroll, for the same
	// reason: it is a cache of a pure function of Text, so nothing can
	// change it without changing Text.
	runes     []rune
	runesFrom string
	runesOK   bool
}

// noAnchor is the anchor value meaning "no selection". A real anchor is
// an index into the text, which is never negative.
const noAnchor = -1

// value is the bound text as runes, memoised on the string it came from: one
// motion event asks three times, and each conversion is O(len).
//
// THE Get STILL RUNS ON EVERY CALL. getStr is what subscribes the paint node
// to Text, so the memo may skip the conversion and never the read.
//
// The slice is not copied, because nothing writes through it: every edit
// builds a new slice. A caller that mutates in place edits the memo.
func (t *TextBox) value() []rune {
	s := getStr(t.Text)
	if !t.runesOK || t.runesFrom != s {
		t.runes, t.runesFrom, t.runesOK = []rune(s), s, true
	}
	return t.runes
}

func (t *TextBox) caretProp() *prop.Property[int] {
	if t.caret == nil {
		t.caret = prop.NewSource(0)
	}
	return t.caret
}

func (t *TextBox) anchorProp() *prop.Property[int] {
	if t.anchor == nil {
		t.anchor = prop.NewSource(noAnchor)
	}
	return t.anchor
}

// Caret is the insertion index, clamped on read: the bound text can
// change underneath the component (a viewmodel reset, a hot reload) and the
// caret must never point past the end.
func (t *TextBox) Caret() int { return clamp(t.caretProp().Get(), 0, len(t.value())) }

// SetCaret moves the insertion point and drops any selection.
func (t *TextBox) SetCaret(i int) {
	t.setCaret(i)
	t.clearSelection()
}

// setCaret and setAnchor compare before they Set. prop.Set does not —
// it invalidates every dependent unconditionally — so an unguarded write
// would repaint this component on every keystroke that did not actually
// move anything, left arrow at column zero included.
func (t *TextBox) setCaret(i int) { setInt(t.caretProp(), clamp(i, 0, len(t.value()))) }

func (t *TextBox) setAnchor(i int) { setInt(t.anchorProp(), i) }

func setInt(p *prop.Property[int], v int) {
	if p.Get() != v {
		p.Set(v)
	}
}

// Selection is the selected range as [lo, hi), and whether there is one.
// An anchor equal to the caret is not a selection — that is what a plain
// click leaves behind, ready for a shift+arrow to extend from.
func (t *TextBox) Selection() (lo, hi int, ok bool) {
	a := t.anchorProp().Get()
	if a == noAnchor {
		return 0, 0, false
	}
	n := len(t.value())
	a, c := clamp(a, 0, n), t.Caret()
	if a == c {
		return 0, 0, false
	}
	if a > c {
		a, c = c, a
	}
	return a, c, true
}

func (t *TextBox) clearSelection() { t.setAnchor(noAnchor) }

// anchorHere starts a selection at the caret if one is not already
// running. Every shift+movement calls it before moving, which is what
// makes the first shifted key define the anchor and the rest extend it.
func (t *TextBox) anchorHere() {
	if t.anchorProp().Get() == noAnchor {
		t.setAnchor(t.Caret())
	}
}

func (t *TextBox) Measure(avail gooey.Size) gooey.Size {
	return gooey.Size{W: avail.W, H: min(1, avail.H)}
}

func (t *TextBox) Render(f *gooey.Frame) {
	// EVERY Get BEFORE ANY EARLY RETURN: the read is what subscribes this
	// paint node, and one behind a bounds check drops out of the dependency
	// set without a sign.
	errMsg := getStr(t.Error)
	textSty := getSty(t.Style)
	if errMsg != "" {
		// The terminal's error convention: red, underlined text. An
		// InvalidStyle handle replaces it wholesale for apps with their
		// own palette — the Style/AccentStyle pattern, one more knob.
		if t.InvalidStyle != nil {
			textSty = t.InvalidStyle.Get()
		} else {
			textSty.Fg = errorRed
			textSty.Underline = true
		}
	}
	b := t.Bounds()
	if b.W <= 0 || b.H <= 0 {
		return
	}
	accent := getSty(t.AccentStyle)
	prompt := clipCols(getStr(t.Prompt), b.W)
	runes := t.value()
	caret := t.Caret()
	lo, hi, selected := t.Selection()

	x := b.X
	if prompt != "" {
		f.Cells.SetString(x, b.Y, prompt, accent)
		x += render.StringWidth(prompt)
	}
	avail := b.X + b.W - x
	if avail <= 0 {
		return
	}
	// Scroll horizontally so the caret stays visible in a field narrower
	// than its content — on both sides, which is what mid-string editing
	// needs: walking left off the window has to pull it back, not just
	// walking right off the end.
	t.scroll = scrollFor(runes, t.scroll, caret, avail)

	// ONE CLUSTER AT A TIME, BY ITS OWN COLUMNS (#519). A cluster's width is
	// not the sum of its runes' widths: "⚠️" is two columns and "⚠" is one.
	// EachClusterFrom gives the cluster and its width from one segmentation,
	// as SetString, ClipCols and StringWidth do, so this loop agrees with them.
	//
	// The walk starts at t.scroll and spanForCols bounds it, so its cost
	// follows the field and not the value. t.scroll must be a cluster
	// boundary, or the paint and indexAt disagree about the first column.
	// scrollFor sees to that, and
	// TestTheScrollWindowAlwaysOpensOnAClusterBoundary pins it.
	//
	// painted is past the last cluster this loop painted. That is not always
	// len(runes): see the caret below.
	painted := t.scroll
	render.EachClusterFrom(runes, t.scroll, spanForCols(runes, t.scroll, avail), func(i, n, w int) bool {
		// A ZERO-WIDTH CLUSTER TAKES A COLUMN, as in SetString. It is a mark
		// with nothing before it, so it can only open the value. Skipped, the
		// character is in the value and not on the screen, and a caret on it
		// is not drawn.
		cols := max(w, 1)
		// The FULL width: half a glyph is not drawable.
		if x+cols > b.X+b.W {
			return false
		}
		st := textSty
		switch {
		case selected && i < hi && i+n > lo:
			// Overlap, and not "contains the first rune": a selection of only
			// a combining mark reverses the glyph it is on, because a cell
			// cannot show half a cluster.
			st.Reverse = true
		case !selected && t.IsFocused() && caret >= i && caret < i+n:
			// The caret belongs to the cluster it is in, also in the middle.
			st.Reverse = true
		}
		// Not render.CellFor, which takes a string: that would allocate one
		// for each cell, and only a cluster of several runes needs it.
		c := render.Cell{Rune: runes[i], Style: st}
		if n > 1 {
			c.Cluster = string(runes[i : i+n])
		}
		f.Cells.SetCell(x, b.Y, c)
		x += cols
		painted = i + n
		return true
	})
	// The caret is past the end, OR its cluster did not fit and the loop
	// stopped before it. painted covers both; caret == len(runes) would leave
	// a narrow field with no caret at all, for example a wide glyph in the one
	// column that a prompt leaves.
	if t.IsFocused() && !selected && caret >= painted && x < b.X+b.W {
		f.Cells.Set(x, b.Y, '█', accent)
	}
}

// scrollFor keeps caret inside a window of avail COLUMNS over runes, and
// moves the window as little as possible. The caret can sit one past the last
// rune, so the window must be able to show len(runes) as a position, and on a
// glyph the caret owns that glyph's columns.
//
// It runs on each paint, so its cost must follow avail and not the value. A
// loop that sums the columns between cur and the caret again for each step is
// O(n²), and froze the UI on a long value. windowFloor walks LEFT from the end
// of the span instead. The other calls here are bounded where they are
// declared.
func scrollFor(runes []rune, cur, caret, avail int) int {
	if avail <= 0 {
		return 0
	}
	if caret < cur {
		cur = caret
	}
	if cur < 0 {
		cur = 0
	}
	// ON A CLUSTER BOUNDARY. A caret that moved back into the middle of a
	// cluster takes the window with it, and a window that opens there has no
	// first glyph to draw and no caret. The two clamps below answer with
	// boundaries already.
	cur = clusterStart(runes, cur)
	// Right far enough that the caret's own columns fit. The span ends at the
	// START of the caret's cluster: caretCols reserves the whole cluster, so
	// its front must not be counted again.
	if floor := windowFloor(runes, clusterStart(runes, caret), caretCols(runes, caret), avail); cur < floor {
		cur = floor
	}
	// And no further: show as much of the tail as the window holds. This
	// cannot strand the caret: caret <= len(runes), so a start that keeps
	// the whole tail plus a column inside `avail` keeps the caret's own
	// glyph inside it too.
	if tail := windowFloor(runes, len(runes), 1, avail); cur > tail {
		cur = tail
	}
	return cur
}

// clusterStart is render.ClusterStart for a caller that can use the index
// inside a cluster that it answers with when the cluster is too long.
func clusterStart(runes []rune, i int) int {
	at, _ := render.ClusterStart(runes, i)
	return at
}

// spanForCols is an index to such that runes[start:to] holds at least cols
// columns, or len(runes) if the value has no more.
//
// No sum over rune widths answers that, so this walks, and doubles the span
// until the clusters in it pass the column asked for. Each cluster counts as
// at least one column, as in Render.
//
// It does not return the end of the last cluster it needs. The last cluster of
// a span can be cut, so it asks for ClusterSlack more runes than that.
func spanForCols(runes []rune, start, cols int) int {
	if start >= len(runes) {
		return len(runes)
	}
	// THE DOUBLING IS CAPPED. One cluster can be the whole value: got then
	// stays at 1 however far the span reaches, and without a cap the loop
	// segments a larger part each round, up to all of it. ClusterReach makes
	// the cap follow the field, and grow only with whole clusters that the
	// walk has seen.
	//
	// THE min IS LOAD-BEARING: the doubling steps over maxSpan and does not
	// land on it, so without the min the span == maxSpan exit never runs.
	// TestARepaintDoesNotWalkAZeroWidthRun pins it.
	//
	// This bounds the walk to the RIGHT of the window. windowFloor bounds the
	// one to the left, so a test needs a caret at each end of the value.
	maxSpan := render.ClusterReach(cols, 0)
	for span := cols + render.ClusterSlack; ; span *= 2 {
		span = min(span, maxSpan)
		to := start + span
		if to >= len(runes) {
			return len(runes)
		}
		// widest trails by one: the last cluster of a span can be cut, and
		// must not raise the bound that cut it.
		got, end, widest, prev := 0, start, 0, 0
		render.EachClusterFrom(runes, start, to, func(at, n, w int) bool {
			got += max(w, 1)
			end = at + n
			widest, prev = max(widest, prev), n
			return got <= cols
		})
		if got > cols && end+render.ClusterSlack <= to {
			return to
		}
		if reach := render.ClusterReach(cols, widest); reach > maxSpan {
			maxSpan = reach
			continue
		}
		if span == maxSpan {
			// A cluster too long to segment is open here. The caller gets a
			// boundary inside it.
			return to
		}
	}
}

// caretCols is how many columns the caret needs at index i.
//
// ON a glyph the caret is drawn by reversing its whole CLUSTER (Render), so it
// needs all of the cluster's columns, and not the width of the rune at i.
// Reserve less, and Render's stop drops the glyph that the caret is on. Past
// the last rune the caret is a block of one column.
//
// The floor of one is for a caret on a mark with nothing before it.
func caretCols(runes []rune, i int) int {
	if i < 0 || i >= len(runes) {
		return 1
	}
	got := 1
	render.EachClusterFrom(runes, i, i+render.ClusterSlack, func(at, n, w int) bool {
		if i >= at && i < at+n {
			if w > 1 {
				got = w
			}
			return false
		}
		return true
	})
	return got
}

// windowFloor is the leftmost index a window of avail columns can start at and
// still show runes[:end] with reserve columns to spare. It is exactly the
// leftmost fitting cluster boundary:
// TestTheWindowFloorIsTheLeftmostFittingClusterBoundary checks it against the
// O(len) walk that says so directly.
//
// A GUESS AND A CORRECTION. The first pass sums rune widths left from end,
// which is O(avail) and exact while each cluster is one rune. But a rune sum is
// neither an upper nor a lower bound on the clusters' widths: "⚠️" is 2 against
// a sum of 1, and a family of four is 2 against a sum of 8. So the second pass
// segments, expands to the left until the span overflows the window, and drops
// clusters from the left until it fits.
func windowFloor(runes []rune, end, reserve, avail int) int {
	if end > len(runes) {
		end = len(runes)
	}
	if avail <= 0 || end <= 0 {
		return 0
	}
	// FLOORED AT ONE COLUMN PER RUNE, which is what bounds this loop: a
	// combining mark is 0 columns, so without the floor a run of them takes the
	// loop to index 0. A guess too far to the right is safe, because the second
	// pass expands to the left.
	i := end
	w := reserve
	for i > 0 {
		rw := max(render.RuneWidth(runes[i-1]), 1)
		if w+rw > avail {
			break
		}
		w += rw
		i--
	}

	// Now in clusters. To drop WHOLE clusters is what lands the answer on a
	// boundary, and Render and indexAt agree only about a window that opens on
	// one.
	var segs []seg
	total := 0
	collect := func(from int) {
		segs = segs[:0]
		total = reserve
		render.EachClusterFrom(runes, from, end, func(at, n, cw int) bool {
			// Floored, as Render floors: else a value that opens with a mark
			// is one column wider on the screen than here, and the caret can
			// fall outside the field. seg.w holds the floored width, because
			// the drop loop subtracts it.
			cw = max(cw, 1)
			segs = append(segs, seg{at, n, cw})
			total += cw
			return true
		})
	}
	collect(i)
	// EXPAND LEFT UNTIL THE SPAN OVERFLOWS THE WINDOW. A span that fits proves
	// only that the guess was too far to the right. Doubling keeps the work in
	// proportion to the runes that the window ends up showing.
	//
	// AND STOP AT ClusterReach. A span that is one unfinished cluster counts
	// as one column however far it reaches, so total > avail alone would take
	// the loop to rune 0. Only whole clusters raise the reach: segs[0] starts
	// where the arithmetic landed, so its length says nothing.
	//
	// gaveUp is that second exit. It is not the same as "the span fits", which
	// also happens at the start of the value, nor as "nothing was dropped",
	// which also happens when nothing fits.
	spanned, gaveUp := end-i, false
	for total <= avail && i > 0 {
		reach := render.ClusterReach(avail, widestWhole(segs))
		if spanned >= reach {
			gaveUp = true
			break
		}
		spanned = min(max(2*spanned, render.ClusterSlack), reach)
		i = max(end-spanned, 0)
		collect(i)
	}
	for k := 0; k < len(segs) && total > avail; k++ {
		total -= segs[k].w
		i = segs[k].at + segs[k].n
	}
	// AFTER gaveUp, i IS AN ARITHMETIC INDEX INSIDE A CLUSTER, and a window
	// that opens there paints nothing but the caret. LongClusterStart finds
	// where the cluster starts without segmenting it, and the window then
	// continues to the left of it (#555). 0 is the answer where the start
	// cannot be found.
	//
	// The cluster's width is that of its first ClusterSlack runes. A spacing
	// mark at the far end can add a column, and Render cuts such a cluster
	// before it gets there.
	//
	// The recursion passes one such cluster per level, and each takes at least
	// one column, so avail bounds its depth.
	if gaveUp {
		// last is where the unfinished cluster ends: total already holds
		// everything from there to end.
		last := end
		if len(segs) > 0 {
			last = segs[0].at
		}
		start, ok := render.LongClusterStart(runes, last)
		if !ok {
			return 0
		}
		total += caretCols(runes, start)
		if total > avail {
			return last
		}
		return windowFloor(runes, start, total, avail)
	}
	return i
}

// HandleKey owns text editing while focused. Keys it does not use bubble
// on, so page gestures (enter to accept, esc to quit) keep working from
// inside the field.
func (t *TextBox) HandleKey(ev input.KeyEvent) bool {
	if t.Text == nil {
		return false
	}
	if t.moveKey(ev) {
		return true // a caret move is not an edit
	}
	if !t.editKey(ev) {
		return false
	}
	if gooey.CanExecute(t.Changed) {
		t.Changed.Run()
	}
	return true
}

// moveKey handles everything that only moves the caret or the selection.
// Shift extends from the anchor, ctrl moves by word, and the two compose.
//
// AN ARROW STEPS BY CLUSTER, NOT BY RUNE. A caret between a letter and its
// accent looks the same as one before the letter, and the mouse cannot reach
// it. But typing there moves the accent onto the typed rune, and backspace
// leaves the accent without a letter.
//
// THE COST: a stray mark can no longer be deleted by an arrow step to between
// it and its base. One backspace at the cluster's right edge does that, because
// backspace and delete work on runes on purpose.
//
// Home and End are boundaries already. Word motion snaps through snapOut.
func (t *TextBox) moveKey(ev input.KeyEvent) bool {
	// Anything carrying a modifier the box does not use — alt+left, say —
	// is somebody else's gesture and must keep bubbling.
	if ev.Mods&^(input.ModShift|input.ModCtrl) != 0 {
		return false
	}
	runes := t.value()
	caret := t.Caret()
	shift := ev.Has(input.ModShift)
	word := ev.Has(input.ModCtrl)

	var to int
	switch ev.Key {
	case input.KeyLeft:
		if word {
			to = wordLeft(runes, caret)
		} else if lo, _, ok := t.Selection(); ok && !shift {
			to = lo // an unshifted arrow collapses a selection to its edge
		} else {
			to = clusterStart(runes, caret-1)
		}
	case input.KeyRight:
		if word {
			to = wordRight(runes, caret)
		} else if _, hi, ok := t.Selection(); ok && !shift {
			to = hi
		} else {
			to = render.ClusterEnd(runes, caret)
		}
	case input.KeyHome:
		to = 0
	case input.KeyEnd:
		to = len(runes)
	default:
		return false
	}
	if shift {
		t.anchorHere()
		t.setCaret(to)
	} else {
		t.SetCaret(to)
	}
	return true
}

// editKey handles everything that changes the text. Each branch that
// touches a selection deletes it first, so "typing replaces the
// selection" is one rule rather than four.
func (t *TextBox) editKey(ev input.KeyEvent) bool {
	switch {
	case ev.Key == input.KeyRune && ev.Mods == 0:
		t.replace(ev.Rune)
	case ev == input.Named(input.KeyBackspace):
		if _, _, ok := t.Selection(); ok {
			t.deleteSelection(snapLeft)
			break
		}
		caret := t.Caret()
		if caret == 0 {
			return true // consumed: backspace at the start is a no-op, not a page gesture
		}
		runes := t.value()
		// Snapped on the NEW value: the splice can join the runes on its two
		// sides into a cluster that was not there before. Leftward, because
		// backspace travels leftward.
		next := append(append([]rune{}, runes[:caret-1]...), runes[caret:]...)
		t.setText(next, snapOut(next, caret-1, false))
	case ev == input.Named(input.KeyDelete):
		if _, _, ok := t.Selection(); ok {
			t.deleteSelection(snapRight)
			break
		}
		caret, runes := t.Caret(), t.value()
		if caret >= len(runes) {
			return true
		}
		// Snapped as in the backspace arm, but RIGHTWARD, because delete
		// travels rightward. To the left, the caret goes back over a glyph
		// that nothing deleted, and the next press destroys it.
		next := append(append([]rune{}, runes[:caret]...), runes[caret+1:]...)
		t.setText(next, snapOut(next, caret, true))
	case ev == ctrlRune('x'):
		if !t.copySelection() {
			return true
		}
		t.deleteSelection(snapLeft)
	case ev == ctrlRune('c'):
		// Copy only claims the key when there IS something to copy. The
		// framework quit key is ctrl+c and it is checked on what bubbles
		// out of the tree, so an unconditional copy would make a focused
		// TextBox swallow every quit in the house style.
		if !t.copySelection() {
			return false
		}
		return true
	case ev == ctrlRune('v'):
		if !t.insertText(KillBuffer()) {
			return true
		}
	default:
		return false
	}
	return true
}

// insertText replaces the selection with text and puts the caret after
// it. False means nothing was inserted, which is not an error — an empty
// kill buffer and an empty paste are both "no text", and the key is
// still consumed by the caller.
//
// Extracted from the ctrl+v arm rather than restated in HandlePaste. The
// two differ only in where the text came from, and a second copy of the
// splice would be a place for the caret arithmetic to drift.
func (t *TextBox) insertText(text string) bool {
	if text == "" {
		return false
	}
	if _, _, ok := t.Selection(); ok {
		t.deleteSelection(snapNone)
	}
	caret, runes := t.Caret(), t.value()
	ins := []rune(text)
	next := append(append(append([]rune{}, runes[:caret]...), ins...), runes[caret:]...)
	t.setText(next, caret+len(ins))
	return true
}

// HandlePaste inserts a bracketed paste at the caret.
//
// This exists because bracketed paste is ON by default (gooey.App), and
// the mode CHANGES what a paste into a text field looks like: without it
// the payload arrives as keystrokes and lands one rune at a time, with
// it the payload arrives as one event that nothing would otherwise
// consume. Implementing this is what keeps enabling the mode from
// silently breaking every text field in the tree.
//
// The payload's newlines and control bytes are STRIPPED, not inserted.
// A TextBox is one line — it has no way to show a second — so inserting
// a "\n" would put a rune in the value that the box cannot render and
// that a Changed handler would then hand to whatever consumes the text.
// Tabs become a space for the same reason. This is the policy
// PasteHandler's doc says a consumer is forced to have; the alternative
// is not "no policy", it is "insert control characters silently".
func (t *TextBox) HandlePaste(ev input.PasteEvent) bool {
	if t.Text == nil {
		return false
	}
	if !t.insertText(oneLine(ev.Text)) {
		// Consumed anyway. A paste of nothing into a focused text field
		// is not a gesture for an ancestor to reinterpret.
		return true
	}
	if gooey.CanExecute(t.Changed) {
		t.Changed.Run()
	}
	return true
}

// oneLine flattens a payload for a single-line field: line breaks and
// tabs become one space each, every other control character is dropped.
//
// ONE SPACE PER BREAK, AND A CRLF IS ONE BREAK. This ran per rune, and a
// CRLF is two of them, so every line break from a Windows editor, a
// browser textarea or an RDP clipboard came through as two spaces — the
// common case, not the exotic one. Nothing reports it and the user
// cannot see it: doubled spaces in a value read as whitespace they
// typed. Found in the review of #391 (issue #419).
//
// The flag is what makes it "CR LF is one break" rather than "drop CR".
// A lone carriage return is still a break and still one space, so a
// classic-Mac payload and a payload that really contains a bare CR keep
// their separators, and LF-then-CR stays the two breaks it is.
func oneLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevCR := false
	for _, r := range s {
		switch {
		case r == '\n':
			if !prevCR {
				b.WriteRune(' ')
			}
		case r == '\r' || r == '\t':
			b.WriteRune(' ')
		case r < 0x20 || r == 0x7f:
			// Dropped. A NUL or a DEL in a value is invisible on screen
			// and travels into whatever reads the text.
		default:
			b.WriteRune(r)
		}
		prevCR = r == '\r'
	}
	return b.String()
}

// ctrlRune is the event a terminal sends for ctrl+letter.
func ctrlRune(r rune) input.KeyEvent {
	return input.KeyEvent{Key: input.KeyRune, Rune: r, Mods: input.ModCtrl}
}

func (t *TextBox) replace(r rune) {
	if _, _, ok := t.Selection(); ok {
		t.deleteSelection(snapNone)
	}
	caret, runes := t.Caret(), t.value()
	next := append(append(append([]rune{}, runes[:caret]...), r), runes[caret:]...)
	t.setText(next, caret+1)
}

// deleteSelection splices the selection out and leaves the caret at lo.
// Where that lands inside a cluster, `dir` is the CALLER'S answer, not
// this function's, and the callers genuinely differ.
//
// lo and hi are cluster boundaries in the OLD value, which every
// producer of a selection in this file guarantees. That is not the same
// as lo being a boundary in the NEW one: the splice joins runes[lo-1]
// to runes[hi], and where that join is a grapheme join, lo lands
// mid-cluster. "👩"+ZWJ+"a"+"👨" has boundaries
// [0 2 3 4], so caret 2 and the selection [2,3) are both reachable with
// a right arrow and a shift+right; deleting leaves boundaries [0 3]
// with the caret at 2, and typing Z then gives
// "👩"+ZWJ+"Z"+"👨" — the typed rune INSIDE the emoji
// sequence, which is the harm moveKey's doc enumerates, reached through
// the selection arms rather than the bare keys.
//
// THE INSERTING CALLERS MUST NOT SNAP. replace and paste delete the
// selection and then insert at the caret, so a snap here would pull the
// insertion backwards to the start of the joined cluster — typing over
// that same selection is supposed to give
// "👩"+ZWJ+"Z"+"👨", which is the right answer for an
// INSERTION and is exactly what snapOut's setText exemption protects.
// That is why this is a parameter rather than an unconditional snap.
//
// THE DIRECTION IS THE CALLER'S TOO: see snapDir.
func (t *TextBox) deleteSelection(dir snapDir) {
	lo, hi, ok := t.Selection()
	if !ok {
		return
	}
	runes := t.value()
	next := append(append([]rune{}, runes[:lo]...), runes[hi:]...)
	caret := lo
	switch dir {
	case snapLeft:
		caret = snapOut(next, lo, false)
	case snapRight:
		caret = snapOut(next, lo, true)
	}
	t.setText(next, caret)
}

// snapDir is which way deleteSelection takes the caret out of a cluster
// the splice created, and it is THREE answers rather than two because
// the five callers fall into three groups.
//
// snapNone is replace and paste, for the reason deleteSelection's doc
// gives: they insert at the caret afterwards, and snapOut's setText
// exemption is about exactly that.
//
// snapLeft and snapRight are the direction snapOut's contract asks for
// — "outward in the direction it was travelling" — which backspace and
// delete answer differently and which a single bool got wrong. Snapping
// both arms leftward reintroduced the defect round 13 fixed, in the arm
// round 13's fixture could not see:
//
//	"x" + U+1F469 + ZWJ + "a" + U+1F468, boundaries [0 1 3 4 5]
//	caret 3, shift+right selects [3,4)
//	delete -> "x👩\u200d👨" caret 1   <- back over the 👩 nothing deleted
//	delete -> "x\u200d👨"             <- 👩 destroyed, orphan ZWJ leads
//
// CTRL+X IS snapLeft, and it is the one genuinely ambiguous caller: a
// cut does not travel, so neither direction follows from snapOut's
// contract. It goes left because lo is the left end of the range that
// left, and because a cut ENDS the gesture — the text is in the kill
// buffer and the next key is usually a move or a paste, so there is no
// next press in the same direction to protect from. If cut ever grows a
// repeat idiom, that is what changes the answer.
type snapDir int

const (
	snapNone snapDir = iota
	snapLeft
	snapRight
)

// copySelection puts the selection in the kill buffer and reports
// whether there was one.
func (t *TextBox) copySelection() bool {
	lo, hi, ok := t.Selection()
	if !ok {
		return false
	}
	SetKillBuffer(string(t.value()[lo:hi]))
	return true
}

// setText is the one place the bound property is written: text, then
// caret, then the selection dropped, in that order so the caret clamps
// against the new value rather than the old one.
func (t *TextBox) setText(runes []rune, caret int) {
	t.Text.Set(string(runes))
	t.setCaret(caret)
	t.clearSelection()
}

// ---- kill buffer ----

// killBuffer is the process-local cut/copy target. It is UI-goroutine
// state like every other, so it needs no lock.
//
// It is deliberately not the system clipboard. Reaching the terminal's
// clipboard means OSC 52, which is a write-only channel on most
// terminals (you can set it, you cannot read it back), is disabled by
// default in several, and is a genuine exfiltration vector — so it is a
// decision to make on purpose, not a side effect of adding cut and
// paste. Until then, cut and copy move text between fields of the same
// app and nowhere else.
var killBuffer string

// KillBuffer is the text the last cut or copy put aside.
func KillBuffer() string { return killBuffer }

// SetKillBuffer replaces it. Exported so an app can seed the buffer, and
// so a future clipboard integration has one place to hook.
func SetKillBuffer(s string) { killBuffer = s }

// ---- mouse ----

// HandleMouse places the caret, starts a drag selection, and selects a
// word on double click.
func (t *TextBox) HandleMouse(ev input.MouseEvent) bool {
	switch ev.Kind {
	case input.MousePress:
		// The anchor is dropped at the press even though nothing is
		// selected yet: it costs nothing while the pointer has not moved
		// and it is what a drag extends from.
		i := t.indexAt(ev.X)
		t.setCaret(i)
		t.setAnchor(i)
		return true
	case input.MouseClick:
		// Progressive selection, the convention every text field shares:
		// double selects the word under the caret, triple selects the
		// line. Tested with >= so the ceiling can rise again without
		// this silently falling back to single-click behaviour.
		switch {
		case ev.Count >= 3:
			t.selectLine()
		case ev.Count == 2:
			t.selectWord()
		}
		return true
	}
	return false
}

// HandleMouseMove extends the selection while a button is held. It only
// ever runs for this component because the press captured the pointer,
// which is also why dragging past the field's edge keeps working.
func (t *TextBox) HandleMouseMove(ev input.MouseEvent) bool {
	if ev.Button == input.ButtonNone {
		return false
	}
	t.setCaret(t.indexAt(ev.X))
	return true
}

// indexAt maps a screen column to a rune index, through the prompt and
// the current horizontal scroll.
func (t *TextBox) indexAt(x int) int {
	// COLUMNS, not runes: this offsets the caret past the prompt, so a
	// prompt holding a wide glyph put the caret one cell left of the
	// text it belongs to — the same rune-vs-column confusion clipCols
	// was renamed for, one line further on.
	promptW := render.StringWidth(clipCols(getStr(t.Prompt), t.Bounds().W))
	runes := t.value()
	// Clamped: t.scroll is from the LAST paint, and the value can have shrunk
	// since then. Nothing below indexes with it, but a stale scroll must not
	// choose a cluster outside the value either.
	start := clamp(t.scroll, 0, len(runes))

	// BY CLUSTER, as Render paints: every index this returns is a boundary.
	//
	// THE WALK IS FROM THE WINDOW, not from the start of the value. A drag
	// calls this for each motion event, so the cost must follow the offset.
	//
	// A COLUMN LEFT OF THE TEXT WALKS LEFT, and must not be clamped to the
	// first visible rune: a drag past the left edge is how a selection reaches
	// text that has scrolled off. scrollFor pulls the window onto the caret
	// before the frame is drawn.
	start = clusterStart(runes, start)
	off := x - t.Bounds().X - promptW
	if off < 0 {
		// A column left of the window. Each step is at least one column,
		// so this is bounded by how far past the edge the pointer is.
		i := start
		for need := -off; i > 0 && need > 0; {
			p := clusterStart(runes, i-1)
			need -= caretCols(runes, p)
			i = p
		}
		return i
	}
	// The same walk as spanForCols, with the same cap; it is written out
	// because this one needs the cluster that it stops on.
	//
	// THE BUDGET IS THE FIELD'S, NOT THE CLICKED COLUMN'S. The click walk must
	// not have a smaller reach than the paint walk, or the two can answer with
	// different clusters for one column. max, because a drag can be to the
	// right of the field. No test pins this line, because ClusterReach grows
	// and closes the gap by itself.
	avail := t.Bounds().W - promptW
	budget := max(off, avail)

	col, last := 0, start
	capped := false
	maxSpan := render.ClusterReach(budget, 0)
	for span := off + render.ClusterSlack; ; span *= 2 {
		span = min(span, maxSpan)
		to := start + span
		if to >= len(runes) {
			to = len(runes)
		}
		col, last = 0, start
		widest, prev := 0, 0
		render.EachClusterFrom(runes, start, to, func(at, n, w int) bool {
			if col > off {
				return false
			}
			last = at
			widest, prev = max(widest, prev), n
			// Floored, as Render floors.
			col += max(w, 1)
			return true
		})
		if col > off || to == len(runes) {
			break
		}
		if reach := render.ClusterReach(budget, widest); reach > maxSpan {
			maxSpan = reach
			continue
		}
		if span == maxSpan {
			// A cluster too long to segment is open at last, and the column
			// is somewhere inside it. This is not the end of the value.
			capped = true
			break
		}
	}
	// PAST THE END OF THE TEXT, which is a click in the empty part of the
	// field and puts the caret at the end. Distinguished from "stopped on
	// a cluster" by col: the walk only runs out with col <= off — and
	// from "stopped at the cap" by `capped`, because that walk did not
	// run out of value, only out of span.
	if col <= off && !capped {
		return len(runes)
	}
	return clamp(last, 0, len(runes))
}

// selectWord selects the run of like characters around the caret: a
// word, a stretch of whitespace, or a stretch of punctuation.
func (t *TextBox) selectWord() {
	runes := t.value()
	if len(runes) == 0 {
		return
	}
	i := clamp(t.Caret(), 0, len(runes)-1)
	c := classAt(runes, i)
	lo := i
	for lo > 0 && classAt(runes, lo-1) == c {
		lo--
	}
	hi := i + 1
	for hi < len(runes) && classAt(runes, hi) == c {
		hi++
	}
	// Both edges on cluster boundaries. Render reverses a whole cluster for a
	// selection of half of it, so the screen would hide the difference.
	t.setAnchor(snapOut(runes, lo, false))
	t.setCaret(snapOut(runes, hi, true))
}

// selectLine selects the whole value.
//
// A TextBox is one line by construction — HandlePaste flattens newlines
// to spaces precisely so a second line cannot get into the value — so
// "the line" and "everything" are the same range here, and saying
// selectLine rather than selectAll keeps the name honest about which
// concept it implements. A multi-line editor implementing this
// interface would bound it to the line around the caret and nothing
// above would change.
//
// There is deliberately NO empty-value guard here, unlike selectWord,
// and the difference is worth stating because the symmetry is
// misleading. selectWord's guard prevents a PANIC — it indexes
// runes[clamp(caret, 0, len(runes)-1)], which is runes[-1] on an empty
// value. Nothing here indexes anything: on an empty value this sets the
// anchor and the caret both to 0, and Selection() reports an anchor
// equal to the caret as "no selection" (see its doc), so the result is
// already correct. A guard would be code that cannot change an
// observable outcome, and a mutation run removing it stayed green in
// every test — which is the evidence it was not doing anything, not a
// gap in the tests.
func (t *TextBox) selectLine() {
	t.setAnchor(0)
	t.setCaret(len(t.value()))
}

// ---- word boundaries ----

// runeClass sorts a rune into the three kinds word motion cares about.
// Punctuation is its own class rather than a separator, so ctrl+left
// through "a.b" stops at the dot the way an editor does.
type runeClass uint8

const (
	classSpace runeClass = iota
	classWord
	classPunct
)

func class(r rune) runeClass {
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
		return classWord
	}
	return classPunct
}

// classAt is the class of runes[i] in its text. A combining mark, and a
// joiner (Hindi and Persian write them between two letters), belongs to the
// rune it follows, whatever comes after: on its own it is no letter, and a
// word would end at it.
func classAt(runes []rune, i int) runeClass {
	for i > 0 && (unicode.IsMark(runes[i]) || runes[i] == '\u200c' || runes[i] == '\u200d') {
		i--
	}
	return class(runes[i])
}

// snapOut moves i off the inside of a grapheme cluster, outward in the
// direction it was travelling — left for a leftward walk, right for a
// rightward one. A position already on a boundary is returned unchanged.
//
// IT IS THE CLASS TABLE THAT MAKES THIS NECESSARY. classAt keeps a mark
// with its base, but one cluster can still hold runes of two classes: a
// sign that Unicode calls a prepended mark, such as U+0600 (Arabic number
// sign), is classPunct and joins the digit after it. So a class boundary
// can fall in the middle of one cluster:
//
//	U+0600 + "12"   wordRight(0) = 1   the first cluster is [0,2)
//
// and from there every destructive outcome moveKey's doc enumerates for
// the arrow key is reachable through ctrl+arrow instead.
//
// NOT IN setCaret, which would cover these and selectWord at one choke
// point and is the wrong place: setText sets caret+len(ins), where a
// pasted rune that joins the PRECEDING cluster would be pulled
// backwards by a snap. Quantising at the three producers leaves the
// edit path alone.
func snapOut(runes []rune, i int, rightward bool) int {
	at := clusterStart(runes, i)
	if at == i || !rightward {
		return at
	}
	return render.ClusterEnd(runes, i)
}

// wordLeft is the start of the word at or before i: skip whatever
// separates, then skip the run it lands in. The answer is a cluster
// boundary — see snapOut.
func wordLeft(runes []rune, i int) int {
	i = clamp(i, 0, len(runes))
	for i > 0 && classAt(runes, i-1) == classSpace {
		i--
	}
	if i == 0 {
		return 0
	}
	c := classAt(runes, i-1)
	for i > 0 && classAt(runes, i-1) == c {
		i--
	}
	return snapOut(runes, i, false)
}

// wordRight is the end of the word at or after i. The answer is a
// cluster boundary — see snapOut.
func wordRight(runes []rune, i int) int {
	i = clamp(i, 0, len(runes))
	for i < len(runes) && classAt(runes, i) == classSpace {
		i++
	}
	if i == len(runes) {
		return i
	}
	c := classAt(runes, i)
	for i < len(runes) && classAt(runes, i) == c {
		i++
	}
	return snapOut(runes, i, true)
}

// seg is one cluster of a collected span: where it starts, how many
// runes it holds, and how many columns it takes with the one-column
// floor Render applies already in it.
//
// Package scope, so that widestWhole can take it.
type seg struct{ at, n, w int }

// widestWhole is the longest cluster in segs whose LEFT EDGE is a real
// boundary — every one but the first, which starts wherever the caller
// sliced. Zero when there is no such cluster, which render.ClusterReach reads as
// "no evidence" and floors at render.ClusterSlack.
func widestWhole(segs []seg) int {
	w := 0
	for _, s := range segs[min(1, len(segs)):] {
		w = max(w, s.n)
	}
	return w
}

// Semantics reports a text field. Error becomes States.Invalid. A TextBox
// has no label property, so Name is empty.
func (t *TextBox) Semantics() gooey.Semantics {
	return gooey.Semantics{Role: gooey.RoleField, Value: getStr(t.Text),
		States: gooey.States{Invalid: getStr(t.Error)}, Hints: map[string]any{"kind": "text"}}
}
