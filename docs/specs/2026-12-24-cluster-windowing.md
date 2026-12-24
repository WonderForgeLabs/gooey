# Clusters of a part of a value live in `render`

**Issue:** [#549](https://github.com/WonderForgeLabs/gooey/issues/549)
**Date:** 2026-12-24
**Builds on:** [`2026-08-27-display-width.md`](2026-08-27-display-width.md)

## The problem

`TextBox` shows a window onto a value that can be long. For that it needs
grapheme clusters of a *part* of the value: from the window, or around the
caret. `render.EachCluster` segments a string from its start, so
[#521](https://github.com/WonderForgeLabs/gooey/pull/521) built the rest inside
`components/textbox.go`.

None of it is about text boxes. The next component that scrolls text sideways
would write it again, or repeat
[#519](https://github.com/WonderForgeLabs/gooey/issues/519), where a `TextBox`
deleted every wide glyph in its own value. That is what happened one level
lower, when six packages wrote the same row reader and each had the same bug.

## The decision

**Segmentation is in `render`. Policy is in the component.**

| `render/cluster.go` | `components/textbox.go` |
|---|---|
| `EachClusterFrom`: the clusters of `runes[from:to]` | `scrollFor`: where the window opens |
| `ClusterStart`, `ClusterEnd`: the cluster around an index | `windowFloor`: the leftmost start that still fits |
| `LongClusterStart`: the start of a cluster too long to walk | `spanForCols`: how many runes fill the field |
| `ClusterSlack`, `ClusterReach`: how far a walk looks | `caretCols`, `snapOut`: what a caret needs, and where it may stand |

The test is this: does the answer depend on Unicode alone, or on what this
field wants to show? The floor of one column for a lone combining mark is on the
policy side. `EachClusterFrom` reports 0, which is right about Unicode, and each
caller that draws applies the floor.

`ClusterReach` and `ClusterSlack` are exported because a caller that walks for
columns needs the same bound. `ClusterStart` returns `known`, so a caller can
tell a boundary from an index inside a cluster that is too long.

## Rules, and what broke without them

Each of these was a defect in a version of
[#521](https://github.com/WonderForgeLabs/gooey/pull/521). The comments in the
source state the rule. This is the evidence.

**A cluster's width is not the sum of its runes' widths.** `"⚠️"` is 2 against a
sum of 1, and a family of four is 2 against a sum of 8. A sum is not a bound in
either direction, so only a walk answers "how many runes fill these columns".

**Cost follows the field, not the value.** The paint path runs in a computed on
the UI goroutine, and a drag runs on each motion event.

| what | value | before |
|---|---|---|
| the scroll loop summed its tail again for each step | 10,000 runes | 1.4 s per paint |
| one paint copied the tail of the value | 100,000 runes | 0.93 ms of a 1.14 ms frame |
| one lookup of a cluster start copied the tail | 100,000 runes | 1.19 ms and 57 KB |
| one motion event of a drag to the left | 100,000 runes | 21.9 ms and 1.6 MB |

To stop the callback early is not enough: the string was copied by then. The
*span* has to be bounded.

**The bound is measured.** It was `(cols+1)*ClusterSlack` at first, on the
argument that a longer cluster is out of scope. But a value of 40 clusters of
101 runes needs more. In a field of 5 columns the window opened at rune 0 where
rune 3535 was right, and the caret was drawn in the wrong place. `ClusterReach`
takes the longest whole cluster that the walk has seen.

**And there must be a bound.** One cluster can be the whole value, for example
`a` with 50,000 combining marks, and a paste can bring it in. It counts as one
column however far the walk goes. Without the cap a paint cost 15 to 30 ms at
50,000 marks and grew with the value. With it, the cost was about 0.7 ms at
every length.

**A run of flags has no local boundary.** Two regional indicators make a flag,
so a boundary depends on how many come before it (UAX #29 GB12 and GB13). In a
value of 40 US flags, a walk that started in the middle paired the wrong halves,
and the field showed flags that the value does not contain. `EachClusterFrom`
goes back to an even offset in the run. To go back to the *start* of the run is
also correct, but then the segmented part is as long as the run: 42.9 ms against
0.42 ms for 100 lookups.

**An answer at the origin of a walk is not an answer.** The first cluster is a
fragment. `ClusterStart(65)` in a cluster of 101 runes said 65. It looks further
until it finds a boundary to the right of its origin.

**A cluster too long to walk still has a start**
([#555](https://github.com/WonderForgeLabs/gooey/issues/555)). A field that ended
in one opened its window at 0 and showed no caret. `LongClusterStart` scans the
marks one by one. It is O(the cluster): 1.3 ms at 50,000 marks, and 10 ms for the
runs that the segmenter must be asked about.

All times are from the reviews of these changes, on different machines. They
show orders of magnitude and are not a budget.

## What the tests hold

- `render`: every walk and lookup is compared with a plain segmentation of the
  whole value, over the shapes where runes, rune widths and columns disagree.
- `render`: a lookup hands at most 2,000 runes to the segmenter, in a value of
  100,000. This replaces a timing ratio, because ratios go red on a loaded
  runner with nothing broken.
- `components`: the window opens on a boundary, is the leftmost that fits, and
  the paint and a click agree about each column.

The counts go through `internal/clusterseam`, which only a test sets. They see
the runes that `EachClusterFrom` segments and nothing else: an O(n) scan that
does not segment passes.

## Left as it is

- A run of regional indicators is scanned back to its start on each lookup. That
  compares runes and segments nothing. In a value of 100,000 flag runes a paint
  cost 1.75 ms against 0.15 ms for ASCII.
- A run of conjoining jamo longer than the reach has no known start, and the
  window opens at 0.
- A long chain of joined emoji can come out a few columns short. The window then
  opens too far to the right, and the caret stays on the screen.
