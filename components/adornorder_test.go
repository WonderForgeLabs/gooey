package components

import (
	"testing"

	"github.com/WonderForgeLabs/gooey"
	"github.com/WonderForgeLabs/gooey/term"
)

// orderAnchor is an ordinary bounded leaf: the thing an adornment is
// pinned to. It has no behaviour beyond having bounds, which is the only
// property the layer asks it about.
type orderAnchor struct{ gooey.Base }

func (a *orderAnchor) Measure(_ gooey.Size) gooey.Size { return gooey.Size{W: 6, H: 1} }
func (a *orderAnchor) Render(*gooey.Frame)             {}

// orderAdorn is the minimal ordinary adornment — anchored (not a
// PointerFollower, so it is not exempt from the anchor sweep) and
// orphanable, so the drop is observable as a COUNT and not only as a
// vanished rect. Both observables matter below: a zero rect alone would
// also be produced by a persistent adornment being hidden, which is a
// different outcome with a different recovery.
type orderAdorn struct {
	gooey.Base
	anchor  gooey.Component
	orphans int
}

func (p *orderAdorn) Anchor() gooey.Component { return p.anchor }
func (p *orderAdorn) Place(against, _ gooey.Rect) gooey.Rect {
	return gooey.Rect{X: against.X, Y: against.Y + 1, W: 3, H: 1}
}
func (p *orderAdorn) Measure(_ gooey.Size) gooey.Size { return gooey.Size{W: 3, H: 1} }
func (p *orderAdorn) Render(*gooey.Frame)             {}
func (p *orderAdorn) orphaned()                       { p.orphans++ }

// orderPage arranges its children in document order, one row each, and
// gives the layer the whole page. Document order is the variable under
// test, so the page must not reorder anything itself.
type orderPage struct {
	gooey.Base
	kids []gooey.Component
}

func (r *orderPage) ChildComponents() []gooey.Component { return r.kids }
func (r *orderPage) Render(*gooey.Frame)                {}
func (r *orderPage) Measure(a gooey.Size) gooey.Size    { return a }
func (r *orderPage) Arrange(b gooey.Rect) {
	r.Base.Arrange(b)
	y := b.Y
	for _, k := range r.kids {
		if _, isLayer := k.(*AdornmentLayer); isLayer {
			gooey.ArrangeChild(k, b)
			continue
		}
		gooey.ArrangeChild(k, gooey.Rect{X: b.X, Y: y, W: 6, H: 1})
		y++
	}
}

// adornOrderPage builds the page and hands the composer back unframed,
// so a caller that needs an event between frames — the follower arm
// below needs a motion report before the pointer exists — can put one
// there. The adornment is supplied rather than constructed here: the
// two exemptions are the same fixture with one method added.
func adornOrderPage(t *testing.T, layerFirst bool, anchor gooey.Component, ad Adornment) *gooey.Composer {
	t.Helper()
	layer := &AdornmentLayer{}
	layer.Add(ad)
	kids := []gooey.Component{anchor, layer}
	if layerFirst {
		kids = []gooey.Component{layer, anchor}
	}
	c := gooey.NewComposer(&orderPage{kids: kids}, 30, 6)
	t.Cleanup(c.Close)
	return c
}

// persistAdorn is orderAdorn with the layer's second contract added and
// nothing else changed: a PersistentAdornment, the shape
// ValidationMarker's popup has (components/validation.go:129).
type persistAdorn struct{ orderAdorn }

func (p *persistAdorn) AdornmentPersists() bool { return true }

// followAdorn is orderAdorn with the layer's third contract added: a
// PointerFollower, the shape DragGhost has. Its anchor stays nil on
// purpose — Arrange handles a follower BEFORE it consults Anchor, so a
// nil there is the assertion that it never asks.
type followAdorn struct{ orderAdorn }

func (p *followAdorn) FollowsPointer() bool { return true }

// TestALayerPlacesAnAdornmentFromEitherSideOfItsAnchor is #514. The layer
// used to read its anchors' bounds in its own Arrange. Declared first, it
// read bounds that did not exist yet, took the anchor for one that had left
// the tree, and dropped the adornment for good.
//
// ONE FRAME, because nothing schedules a second: an app that is idle after
// its first frame shows what that frame placed. The move is the same
// question for a layer that already holds bounds from an earlier frame.
func TestALayerPlacesAnAdornmentFromEitherSideOfItsAnchor(t *testing.T) {
	for _, layerFirst := range []bool{true, false} {
		anchor := &orderAnchor{}
		ad := &orderAdorn{anchor: anchor}
		c := adornOrderPage(t, layerFirst, anchor, ad)
		c.Frame()
		if got, want := ad.Bounds(), (gooey.Rect{X: 0, Y: 1, W: 3, H: 1}); got != want || ad.orphans != 0 {
			t.Fatalf("layer first=%v: after one frame the adornment is at %+v with %d "+
				"orphanings, want %+v and none", layerFirst, got, ad.orphans, want)
		}
		gooey.LayoutOf(anchor).Margin.L = 2
		c.InvalidateStructure()
		c.Frame()
		if got, want := ad.Bounds(), (gooey.Rect{X: 2, Y: 1, W: 3, H: 1}); got != want {
			t.Errorf("layer first=%v: on the frame its anchor moved the adornment is at "+
				"%+v, want %+v", layerFirst, got, want)
		}
	}
}

// TestALayerDeclaredFirstStillDropsAnAdornmentWhoseAnchorLeft keeps the
// other half: waiting for the whole tree must not turn "gone" into "late".
func TestALayerDeclaredFirstStillDropsAnAdornmentWhoseAnchorLeft(t *testing.T) {
	ad := &orderAdorn{anchor: &orderAnchor{}} // never in the tree
	c := adornOrderPage(t, true, &orderAnchor{}, ad)
	c.Frame()
	if ad.orphans != 1 {
		t.Errorf("an adornment whose anchor is not in the tree was orphaned %d times, want 1", ad.orphans)
	}
}

// TestComposeAlsoPlacesLate: the one-shot path has its own call to layout.
func TestComposeAlsoPlacesLate(t *testing.T) {
	anchor := &orderAnchor{}
	ad := &orderAdorn{anchor: anchor}
	layer := &AdornmentLayer{}
	layer.Add(ad)
	gooey.Compose(&orderPage{kids: []gooey.Component{layer, anchor}}, term.Caps{Cols: 30, Rows: 6}, nil)
	if got, want := ad.Bounds(), (gooey.Rect{X: 0, Y: 1, W: 3, H: 1}); got != want {
		t.Errorf("Compose placed the adornment at %+v, want %+v", got, want)
	}
}

// TestAPersistentAdornmentSurvivesALayerDeclaredFirst is the same page
// with the shape ValidationMarker's popup has.
func TestAPersistentAdornmentSurvivesALayerDeclaredFirst(t *testing.T) {
	anchor := &orderAnchor{}
	ad := &persistAdorn{orderAdorn{anchor: anchor}}
	c := adornOrderPage(t, true, anchor, ad)
	c.Frame()
	c.Frame()
	c.Frame()

	if ad.orphans != 0 {
		t.Errorf("the persistent adornment was orphaned %d times under a "+
			"layer declared first; the persist branch exists so that it is "+
			"not, and ValidationMarker loses its message when it is",
			ad.orphans)
	}
	if got, want := ad.Bounds(), (gooey.Rect{X: 0, Y: 1, W: 3, H: 1}); got != want {
		t.Errorf("the persistent adornment settled at %+v, want %+v", got, want)
	}
}

// TestAPointerFollowerIsUnaffectedByDeclarationOrder: a follower has no
// anchor, so the layer never asks whether it has been arranged.
//
// The motion report is not scenery: without a pointer seen, a follower
// is arranged to a zero rect on every frame, which is the same rect a
// DROPPED adornment leaves behind. Placing it somewhere the pointer
// chose is what distinguishes "the order did not matter" from "the
// order killed it and the harness could not tell".
func TestAPointerFollowerIsUnaffectedByDeclarationOrder(t *testing.T) {
	anchor := &orderAnchor{}
	ad := &followAdorn{}
	c := adornOrderPage(t, true, anchor, ad)
	c.Frame()
	c.HandleMouse(motion(4, 2))
	c.Frame()
	c.Frame()

	if ad.orphans != 0 {
		t.Errorf("the pointer follower was orphaned %d times under a layer "+
			"declared first; it has no anchor to be early for", ad.orphans)
	}
	if got, want := ad.Bounds(), (gooey.Rect{X: 4, Y: 3, W: 3, H: 1}); got != want {
		t.Errorf("the follower settled at %+v, want %+v — the row below the "+
			"pointer's cell, which is what its Place asks for", got, want)
	}
}
