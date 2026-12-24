# The overlay layer is ranked, not declaration-ordered

**Issue:** [#439](https://github.com/WonderForgeLabs/gooey/issues/439) — "three overlay hosts did not adopt Overlay, so a popup now paints above toasts and tooltips"
**Date:** 2026-09-05
**Supersedes part of:** `docs/specs/2026-08-30-overlay-layer.md` ([#437](https://github.com/WonderForgeLabs/gooey/pull/437))

## What was wrong

[#437](https://github.com/WonderForgeLabs/gooey/pull/437) lifted overlays
out of document order into a second paint layer, fixing
[#430](https://github.com/WonderForgeLabs/gooey/issues/430). **Only
`popupSurface` adopted the marker.** `ToastHost`, `AdornmentLayer` and
therefore every `Tooltip` stayed in the ordinary layer, which put them
*beneath every open popup*.

That reversed three written claims at once, none of which had a test:

- `components/toast.go` stated as design fact that being the root's last
  child "puts every toast above the page";
- `docs/markup-reference.md` went further — declare the `AdornmentLayer`
  after the `ToastHost` "and tooltips paint above toasts too";
- `components/menu_live_test.go` asserted in a *comment* that "the toast
  layer is topmost".

Three statements of one ordering, in three files, and the suite was green
through the reversal. That is the shape of the defect as much as the
z-order is: **an ordering claim that lives only in prose costs nothing to
break.**

## The decision

The issue offered two options — adopt the marker on all three and leave
ordering *within* the layer to declaration order, or write the reversal
down as the new rule. Neither was taken. The layer carries a **rank**.

```go
type OverlayRanker interface {
	Overlay
	OverlayRank() int
}

const (
	OverlayRankPopup     = 0   // the floor: every pre-rank Overlay lands here
	OverlayRankToast     = 10
	OverlayRankAdornment = 20
)
```

`Composer.orderPaint` orders the lifted set through `appendByRank`, a
bucket pass — one entry per distinct rank, nodes appended in encounter
order. **Not a sort**, for the reason the mutation table below gives.

**Why not declaration order.** It makes the answer an ARBITRARY
AUTHORING CHOICE: whether a toast covers an open menu would depend on
which of the two an app happened to type last — a decision nobody makes
deliberately, with a silent wrong answer one way round. The toast simply
does not appear, on exactly the frames somebody most wanted to read it.
A layering that depends on where someone typed an element is a layering
that will be wrong in some app.

(An earlier draft argued from "the framework tells you to declare the
`MenuBar` last", which was already false when it was written — #437's
lift is global, so the bar's position had stopped mattering for its own
dropdown too. Found in review of #456. The conclusion does not need that
premise: ordering by KIND beats ordering by typing position whether or
not anyone was ever given the rule.)

**Why not document the reversal.** It makes the worst failure mode the
specified behaviour. A toast is a notification the user did not ask for
and cannot re-request; hidden behind a dropdown they opened, it is not
delayed but *lost*, and nothing tells them it happened. A dropdown is
something they are looking at on purpose and can dismiss. The ordering
the three docs already claimed is the right one — the bug was that
nothing enforced it.

**Why these three ranks.** Read the order as the user-facing sentence:
*a popup covers the page, a toast covers the popup, a tooltip covers the
toast.* An adornment is top because it describes something already on
screen and says nothing from underneath it. Spaced by ten so an app can
sit between two without patching the framework — a rank is an `int`, not
an enum, and the list is not exhaustive.

**The floor is 0 and that is load-bearing**, not a default chosen for
tidiness: every `Overlay` written before ranks existed keeps behaving
exactly as it did, and popup surfaces were already at the bottom of the
layer.

It is also **enforced**, which is the half this section shipped without.
`overlayRank` CLAMPS: a rank below `OverlayRankPopup` is read as the
floor. Three doc comments, this heading and a test message all called
the constant "the floor" while `appendByRank` compared plain ints, so
`OverlayRank() int { return -1 }` sorted below every popup with nothing
red anywhere — an ordering claim living only in prose, in the change
whose thesis is that those cost nothing to break. Found in review of
#456.

Clamping rather than DEFINING negative ranks is deliberate. A negative
rank is a plausible spelling for a modal scrim that sits under popups
and over the page, but nothing in the tree wants one, and inventing the
semantics from a hypothetical is how a rule acquires a case nobody can
test. The day something needs a below-popup band it can have one.

## The one clause no behaviour reaches

The rank belongs to the lifted subtree's **root**, not to each node — a
nested `Overlay` inside an already-lifted subtree keeps the *outer* rank.
`overlayOf` (`component.go`) returns the parent's answer *before* testing
the marker for exactly this, and the ordering of those two `if`s is the
whole of it. It was a pair of switch arms in `Composer.orderPaint` when
this spec was written; #438 extracted the rule so `gooey.Compose` could
ask the same question, and the mutation moved with it.

Ranks that varied inside one subtree would let `appendByRank` separate a
container from its children. A rank-2 container holding a rank-0
`Overlay` would land the child in an earlier bucket than its parent, the
parent would paint after it, and a parent that covers its bounds would
erase the very child it lifted. The forward-only forcing pass cannot put
it back — which is the reason the overlay layer exists in the first
place.

No user-facing behaviour reaches this today, so it is pinned directly:
`TestALiftedSubtreeIsNotSplitByItsChildsRank` builds exactly that shape
and goes red when the two arms are swapped. Written because the first
mutation pass found the claim unfalsifiable, which is the same reason a
`clipCols` guard was deleted in the PR beneath this one — an
unfalsifiable claim is not a cheap guard, it is a statement the tests
cannot check.

## What is NOT changed

**Equal ranks still keep document order.** Two popups paint in the order
they were declared rather than the order they were opened. That is
#437's documented limit and the rank does not lift it, because the two
popups are the same *kind* — which is exactly the distinction a rank
draws and the one it does not. An open-order stack is still the machinery
that would answer it, and still worth writing when something needs it.

**The pixel plane follows for free.** `Composer.placementOps` already
iterates `c.paint` rather than `c.nodes` (fixed in #437's review), so
ranking the cell plane ranks the placements with it. Had that still
iterated `c.nodes`, this change would have given the two planes different
answers to "what is on top" — worth stating because nothing in this
change would have revealed it.

**`Overlay` moves paint, not input** — no longer true, see below.
`FocusManager.HitTest` walks document order and knows nothing about
ranks either; an overlay that does not take pointer capture is still
responsible for its own routing. Those are what was true on 2026-09-05
and were superseded by
[#465](https://github.com/WonderForgeLabs/gooey/issues/465), which made
the hit walk ask `overlayOf` — the same membership-and-rank rule this
change gave the paint order. It is lifted and ranked too, and nothing is
left routing its own presses.

**The one-shot path IS ranked now, and this section used to say it was
not.** `gooey.Compose` — which builds no Composer, and is what
`cmd/typeahead --dump` and `cmd/pixels` render through — walked
`renderTree` (`component.go`) in pure document order, so the two public
paint paths disagreed in *two* ways rather than one and a fixture
asserted through `Compose` answered "what is on top" differently from
the same tree under `Composer.Frame`. That was written as deliberate
scope, with the lift named as the thing that had to arrive first — and
it arrived, in [#438](https://github.com/WonderForgeLabs/gooey/issues/438),
which merged down into this branch. `renderTree` now calls `collectPaint`
and the same `appendByRank` bucket pass, through the same `overlayOf`
seam, and `docs/specs/2026-09-05-one-shot-overlay-order.md` is the record
of it.

The paragraph is rewritten rather than deleted because the
divergence it described was real for the length of a stack, and the
sentence it replaced is the reason the two paths share a rule instead of
having two implementations of one. What remains different is
**clipping**, not order: `Composer.Frame` brackets every `Render` with
`Cells.Clip(bounds)` and `paintOne` does not
([#493](https://github.com/WonderForgeLabs/gooey/issues/493)).

Repaired the way the menu-item-icons spec's row was when its name started
resolving here: a section titled "what is NOT changed" that outlives the
change is the exact artifact this whole sweep exists to remove, and it
sat one file away from the spec saying the opposite. Raised in review of
#456.

## How the claims here are checked

| Claim | Test | Mutation that fires it |
|---|---|---|
| A higher rank beats a later declaration | `TestAHigherRankPaintsOverALowerOneDeclaredLater` | reverse the bucket order (M2) |
| Equal ranks keep document order | `TestEqualRanksKeepDocumentOrder` | prepend within a bucket (M3) |
| An unranked `Overlay` is rank 0 | `TestAnUnrankedOverlayIsRankZero` | M2, and M4 (don't rank at all) |
| A lifted subtree is never split | `TestALiftedSubtreeIsNotSplitByItsChildsRank` | reverse the two `if`s in `overlayOf` (`component.go`) so the marker is tested before the parent's answer; M3 |
| The layer still clears the page | `TestTheOverlayLayerStillClearsThePage` | — (guards #437) |
| **A toast is not hidden by an open menu** | `TestAToastIsNotHiddenByAnOpenMenu` | M2, M4 |
| Ranks order PAINT | `TestAnAdornmentIsAboveAToast` | M2, M4 |
| These hosts claim these ranks | `TestTheOverlayHostsClaimTheRanksTheyDocument` | rank `AdornmentLayer` at the floor (M1) |
| Every self-marked host has a rank row | `TestTheOverlayHostsClaimTheRanksTheyDocument` | delete a row from its table |
| The freedom guard's excuse is SENTENCE-scoped | *withdrawn* — [#514](https://github.com/WonderForgeLabs/gooey/issues/514) made the position of both hosts free, so there is no claim left to guard | — |
| A negative rank lands on the floor | `TestANegativeRankLandsOnTheFloor` | drop the clamp in `overlayRank` (`component.go`) |
| Ranks order paint and NOT hit-testing | *withdrawn* — the divergence this row pinned was closed by [#465](https://github.com/WonderForgeLabs/gooey/issues/465); the row is now `TestARankOrdersHitTestingAsWellAsPaint`, asserting the two agree |

**The last two rows were one row, and that was the defect.** A single
test asserting "a tooltip outranks a toast" by comparing two ints proved
nothing about painting — it passed with the ordering reversed or removed,
because it never reached `orderPaint`. Rewriting it to assert on cells
relocated the hole rather than closing it: the cell test goes through a
stub that names `OverlayRankAdornment` itself, so **M1 — ranking the real
`AdornmentLayer` at the popup floor — still passed the whole suite.**
Two claims need two tests: *ranks order paint*, and *these hosts claim
these ranks*. Each now has a mutation that fires only it. Found in review
of #456.

**And the hosts row needed a floor under it.** Which constant a host
should claim is a decision no walk can read out of the tree, so the table
is correctly a literal — but WHICH hosts must appear in it is a property
of the tree, and a hand-written list of those goes stale exactly the way
`TestEveryExportedOverlayHostIsNamed` exists to catch one file over. A
third self-marked host — menus v2's context-menu host
([#104](https://github.com/WonderForgeLabs/gooey/issues/104)) is the
concrete candidate — would have landed with `OverlayRank` returning
whatever it returns and nothing red. The floor derives from
`selfMarkedHosts`, so it inherits that test's derivation rather than
restating it. Round 2 of #456.

**The freedom guard's excuse was scoped to the wrong unit, and the site
it let through was in this PR's own diff.** `unqualifiedFreedom` matched
the claim per SENTENCE and applied the qualification excuse per BLOCK,
and `proseBlocks` splits on a blank line — so a block is a whole Go doc
comment plus its declaration, or a whole bullet list, or a whole table.
`components/adorn.go`'s godoc said the layer goes *anywhere*, with the
`ToastHost` equivalence the rest of this PR had just retired, and was
excused by *"The layer **paints** nothing and declares no background"*
two sentences later and about a different subject entirely.

Measured by disabling only the excuse: **six** sites, of which that one
was the real contradiction and five were the block-level noise the
excuse exists to absorb. Scoped to the sentence, three survive — the
godoc, plus two sentences whose subject genuinely is something else
(`mouse.go` describing the hit-test walk, `07-app-chrome.md` scoped to
`Tooltip`), and both of those now say which question they are answering.
The existing mutation row tested whether the excuse FIRES; nothing
tested where it REACHES, and that is where the one real site walked
through. Round 2 of #456.

**The stability row is gone because the property is now structural.** It
used to read "`sort.Slice` with `<=`", which conflated two different
mutations: `<=` fires `TestEqualRanksKeepDocumentOrder`, and dropping
stability alone — `sort.SliceStable` → `sort.Slice`, nothing else — fired
**nothing**. Verified: the whole root suite plus `./components` stayed
green. Every fixture had at most three lifted nodes, and Go's pdqsort
runs insertion sort below n=12 and short-circuits on sorted input, so no
test in the tree could tell stable from unstable. `appendByRank` is a
bucket pass instead, so equal ranks keep encounter order **by
construction** — and M3, prepending within a bucket, is the mutation that
now fires where none could before.

`TestAToastIsNotHiddenByAnOpenMenu` is the reported bug, and its geometry
is the hard part: toasts stack *downward* from the host's top edge, one
row each, right-aligned, while a dropdown hangs from row 1 down the
*left*. The first version asserted over an empty intersection — the sole
toast sat on row 0 beside the bar and never touched the dropdown — so it
passed against the bug. It now shows three toasts, uses item text wide
enough to reach the right margin, and **asserts the two rects overlap
before asserting which one won**.
