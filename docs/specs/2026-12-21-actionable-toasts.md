# Toasts that take a template and carry actions

**Issue:** [#624](https://github.com/WonderForgeLabs/gooey/issues/624) — "components: toasts that take a template and carry actions"
**Also resolves:** [#481](https://github.com/WonderForgeLabs/gooey/issues/481) — a toast swallowed the press and the hover on whatever it covered
**Date:** 2026-12-21

## Intent

A toast was a one-row string. An app that wanted "3 rows deleted —
Undo" had to build its own overlay, its own timer and its own focus
rules. This change lets a `ToastHost` take a template, so a toast is a
small piece of markup with its own values, and makes the commands in it
behave the way a notification's actions are expected to: run once, then
take the toast down.

## Goals

- `<ToastHost.ToastTemplate>`, with exactly one child, built once per
  toast against that toast's values.
- `ShowWith(values)` and `ShowWithFor(values, d)` in Go. `Show` and
  `ShowFor` keep working. A host with no template paints the same
  one-row bar as before.
- A built-in `_dismiss` command in every toast's values.
- Invoking an element inside a toast (a click, a key binding, a menu
  item, a list's Activate) dismisses that toast after its command runs.
  A change notification or a timer tick does not.
- Placement: corner, inset, stacking direction, and a cap on how many
  are up.
- A toast's empty area is transparent to the pointer; its buttons are
  not.
- The timer pauses while the pointer is on a toast or focus is in it.
- Keyboard access that never steals focus: a gesture jumps in, `esc`
  jumps back.

## Non-goals

- **An opt-out from dismiss-after-run.** The issue asks for none. A
  toast whose action should leave it up is a toast that should be a
  panel.
- **Dismiss on any press** (#481's third option). A press on a toast's
  empty area goes to what is beneath; it does not dismiss the toast.

## Decisions and why

### The template reuses the ItemsView row factory

`buildItemsView`'s factory closure is now `templateFactory` in
`markup/itemsview.go`, and `<ToastHost.ToastTemplate>` calls it. A
toast is built per `Show` the way a row is built per realization, and
the row seam already decides, field by field, what crosses from the
page into the instance (`rowPartition` in
`markup/boundaryfields_test.go`). A second factory would have needed a
second partition, and the two would drift. So dot is the toast's values,
and the page's values are out of reach
(`markup.TestAToastTemplateCannotReachThePagesValues`).

One difference from a row: an `ItemsView` validates its template at
load by building a throwaway row. A toast's values arrive with
`ShowWith`, so there is nothing to build at load. A binding that names a
value the toast lacks fails that toast. The toast then shows the error
as a plain bar and `Toast.Err` returns it, rather than vanishing
(`components.TestAFailingTemplateShowsItsErrorAsABar`).

### Dismiss-after-run is one seam in `Context.InvokeCommand`

`Context` has a new unexported field, `wrapCommand`, and a new resolver,
`Context.InvokeCommand`. It resolves a command attribute exactly as
`Context.Command` does (a bound value, a code-behind handler, a
handler-namespace call) and then applies the wrapper, so a fourth way to
name a command cannot skip it. Only the invocation attributes use it:
Button `Click`, KeyBinding `Command`, MenuItem `Command` and ItemsView
`Activate`. Every other command attribute (a TextBox's or Toggle's
`Changed`, a Timer's `Tick`, a list's `SelectionChanged`) still goes
through `Command` and is not wrapped. Those fire on every keystroke or on
their own, and wrapping them closed a toast on the first character typed
into it or on its first tick. The review of #627 found that; the first
design wrapped every command attribute.
The toast template's instance sets the field to its toast's wrapper.
It crosses the control boundary and the row seam, because a control or
a nested list inside a toast is still inside the toast. Both
partition tables carry the field with that reason, and both behavioural
tests read it.

In Go, `ShowWith` passes the values through unwrapped, and a Go template
applies the `wrap` argument of `ToastFactory` to the actions it binds to
an invocation, the same split markup makes. (The first design wrapped
every `gooey.Action` and `func()` in the values, which had the same
fault.) The wrapper asks `CanExecute` first: a refused action neither
runs nor dismisses. Wrapping is idempotent per toast, and `Dismiss` of a
toast that is already gone does nothing, so an action wrapped twice
dismisses once.

`_dismiss` is set after the caller's values are copied, so a caller
cannot replace it.

### `gooey.PointerSparse`, not a transparent toast

#481 listed three options: keep the cost, make `Toast` hit-test
transparent, or dismiss on press and forward. A transparent toast is
wrong once a toast has a button. `PointerSparse` is the second option
applied per component: inside a `PointerSparse` subtree, the hit walk
returns only a component that takes the pointer (a `MouseHandler`, or a
`Focusable` that accepts focus). Everything else passes the press and
the hover to what is beneath. It is a marker interface in `mouse.go`,
next to `HitTestTransparent`, and the hit walk carries one more bool. A
plain bar has nothing that takes the pointer, so it is transparent
end to end (`components.TestAPlainToastPassesThePointerToWhatItCovers`).

**#481 is resolved for toasts.** Its cost was "a toast nobody means to
click swallows the press and the hover on what it covers". That no
longer happens. The third option is not built and is listed as a
non-goal. An adornment can declare the same marker; none does yet, and
`components/adorn.go` says so.

### `gooey.InputStateWatcher` and `FocusManager.Within`

The timer pauses while the pointer is on a toast. A `PointerSparse`
toast is not the hover target over its own text, so hover state cannot
say "the pointer is on this toast". Focus can also enter a toast by
`tab`, by a click, by `FocusNewest` or by an app's `SetFocus`. So the
host needs one notice for "focus moved or the pointer reached a new
cell", and a way to ask whether a component is under a toast. The core
gets both. `InputStateWatcher` is called at the end of `focusIndex` (the
one place focus moves) and in `notePointer` (when the pointer cell
changes). It is registered by the Resync walk, like `FocusHost`.
`Within` exports the containment test the manager already had.

### The timer pause uses the Tooltip generation pattern

`gooey.Delays` has no cancel for one delay. A pause bumps the toast's
generation and keeps the time that was left; a resume arms a new delay
for that time. The old delay's goroutine still sleeps to its deadline
(or exits at `Composer.Close`, which stops and joins) and posts a
dismissal that finds a stale generation and does nothing. No goroutine
touches the property graph. The time left is measured with a clock the
tests can replace
(`components.TestThePointerPausesTheTimerAndLeavingResumesTheRemainder`,
`components.TestAPausedToastOutlivesItsOriginalDeadline`).

### Focus: jump in first, never taken

- **The host claims no key.** A toast is a component like any other,
  and keys are the page's to assign. An earlier revision of this PR gave
  `ToastHost` a `FocusGesture` attribute that defaulted to `alt+n` and was
  offered through `gooey.MnemonicHandler`. That made the toast a special
  component with a key of its own, which is what review rejected. The
  host now exposes actions, and the page binds them with the
  `KeyBinding` pattern every other command uses:
  - `FocusNewest()` moves focus to the first focus stop of the newest
    toast that has one. A plain bar has none.
  - `FocusCommand()` is that action as a conditional command. Its
    condition is "a toast with a focus stop is up". A `KeyBinding`
    whose command's condition is false does not match, so with no such
    toast up the key is not consumed and keeps any other meaning it has.
    The page binds it to any key:
    `<KeyBinding Gesture="alt+n" Command="{{.FocusToasts}}"/>`.
  - `DismissAll()` and `DismissAllCommand()` (enabled while any toast is
    up) take every toast down.
  - `ReturnFocus()` gives focus back.
  There is no default key and no `f6` question: gooey's input layer
  decodes no function keys, so that choice is the page's, within what
  `input.ParseGesture` accepts
  (`components.TestFocusCommandJumpsInAndUnfocusGivesFocusBack`,
  `components.TestTheHostClaimsNoKeyAndItsCommandsFollowTheToasts`).
- **`esc` follows the same pattern.** The host does not handle `esc`.
  Every toast's values carry `_unfocus`, a command that gives focus back
  and leaves the toast up. A template that wants `esc` to leave the toast
  binds it with a scoped binding,
  `<KeyBinding Gesture="esc" Command="{{._unfocus}}"/>`, which fires
  only while focus is inside that toast. Binding `esc` to
  `{{._dismiss}}` closes the toast instead; the choice is the
  template's. `_unfocus` is the one toast command that does not dismiss
  its toast when it runs
  (`markup.TestEscBoundToUnfocusInATemplateGivesFocusBackAndKeepsTheToast`).
  Focus goes back to the component that had it before it entered the
  toasts, or to the first focus stop outside them if that component has
  left the tree. Dismissing a focused toast gives focus back the same
  way (`components.TestGivingFocusBackFallsBackWhenItsOwnerIsGone`).
- **A toast never takes focus on its own.** Showing a toast does not
  move focus. Focus order is tree order, so a host declared before the
  page has its toasts' buttons first, and the framework's own placement
  (a new input tree's first stop, or the fallback when the focused
  component vanishes) would put focus in a toast. The host treats focus
  entering the layer as a user's move only when `FocusNewest` made it,
  the pointer is on a toast (a click), or it came from the component
  that last had focus (`tab`, an arrow, an app's `SetFocus`). Anything
  else is moved to the first stop outside the layer
  (`components.TestAToastNeverTakesFocusOnItsOwn`).
- **`tab` still reaches a toast's buttons.** It is a user's move.
- **A `Button` mnemonic inside a toast is page-wide**, like every
  `Button` mnemonic. Nothing here scopes it.

### Placement vocabulary

`Corner` takes `TopRight`, `TopLeft`, `BottomRight`, `BottomLeft`
(absent: `TopRight`, today's placement). `Stack` takes `Down` or `Up`
(absent: `Down`, today's order). `Inset` uses `Margin`'s thickness
syntax and parser, because it is the same kind of value, but it is a
separate attribute: `Margin` places the host in its parent, and
overloading it would move the host. `MaxVisible` dismisses the oldest
when one more is shown; 0 (absent) means no cap. When the stack is taller
than the host, the newest toasts that fit are placed and the older ones
are clipped to an empty rectangle: they paint nothing, are no focus
target, keep their timers, and come back when there is room. One that
holds focus gives it back to the page, else to the newest toast on
screen, else nothing is focused. Before the
review of #627 a bottom-corner stack grew above the host, where its
toasts could not be clicked but still took focus. None of the new
attributes declares a `Default` in the vocabulary, because a corner,
stack, inset or cap has no static render effect with no toast up, and
`TestDeclaredDefaultsAreDiscriminating` refuses a default it cannot
discriminate. The reference states each absent value in prose instead.

### Pinned toasts: `Near(target)` (#642)

`Show`, `ShowFor`, `ShowWith` and `ShowWithFor` take `...ToastOption`;
`Near(target)` is the one option. It pins that toast to a component, as
a second placement rule beside the corner one in `ToastHost.Arrange`.

- **The toast stays in the host, not in the `AdornmentLayer`.** Only
  placement differs, so the template, timer, pause, focus, pointer and
  `MaxVisible` rules all still apply, with no second owner to keep in
  step. The host reuses the layer's two questions about an anchor:
  `anchorBounds` (does it have a rect) and `visiblyReachable` (is it in
  the tree and visible). Both are asked every `Arrange`, so a pinned
  toast follows its target as an adornment does.
- **It goes below the target, or above when there is no room below.**
  That is `PlacePopup` with `PopupBelow`, against the host's whole
  rectangle; `Inset` belongs to the corner stack and does not apply.
- **A target that cannot be pinned to puts the toast in the corner
  stack**, in its show order, and the toast pins again when the target
  is back. A toast is a notification: hiding it because its target is
  collapsed would lose it, which is the reason the corner exists.
- **Toasts pinned to one target do not overlap.** Each one placed grows
  that target's anchor by the rows it covers, so the next goes beyond
  it.
- **A pinned toast avoids other toasts by flipping, and only by
  flipping.** The corner stack is placed first, then pinned toasts,
  oldest first. One whose place below its target would cover a toast
  already placed goes above when that side is free. With both sides
  taken it stays below and overlaps: the host does not search the
  screen for a free cell, and paint order is show order, so the later
  toast covers the earlier one.
- **Pinning allocates nothing per frame.** Layout runs every frame, so
  the host keeps its pinning scratch between frames and clears it to
  capacity, so a dismissed toast or a removed target is not kept
  alive.
- **`Near(nil)` is the corner**, so a caller with an optional target
  needs no branch.
- **The host must be declared after the targets it pins to.** It reads
  a target's bounds during its own `Arrange`, and layout walks children
  in document order, so a host declared first reads the previous frame's
  bounds. The toast then follows a move one frame late, and a target
  added in the same frame as the show leaves the toast in the corner for
  one frame. Nothing schedules the correcting frame. The review of #643
  found this. It is the `AdornmentLayer` problem (#514), and a fix for
  both (a pass after layout, in the composer) belongs there rather than
  in the host. Until then the rule is documented and
  `components.TestAHostDeclaredBeforeItsTargetFollowsAMoveOneFrameLate`
  pins the lag, so a change that removes it has to change that test.
- **A pinned toast is never clipped.** `PlacePopup` keeps it inside the
  host, so only the corner stack can overflow (see Placement
  vocabulary). A toast the corner clipped while its target was hidden is
  pinned again, with real bounds, when the target is back.

### Smaller calls

- A templated toast's frame fills its rectangle with the page
  background, so the page does not show through gaps in the template.
- The host's `Style` styles the plain bars only. A template styles its
  own content.

## How the claims here are checked

| Claim | Test |
|---|---|
| A template is built from the toast's own values; `Show` fills `Text` | `components.TestATemplatedToastIsBuiltFromItsOwnValues` |
| `_dismiss` takes its own toast down and is reserved | `components.TestTheDismissValueTakesItsToastDown` |
| An invoked action dismisses after it runs; a refused one does neither; an unwrapped value leaves the toast up | `components.TestRunningAToastActionDismissesItsToast` |
| Markup: a TextBox `Changed` and a Timer `Tick` leave the toast up; a `Click` dismisses it | `markup.TestATextBoxChangedOrTimerTickInAToastLeavesItUp` |
| Markup: a template button bound to a `ShowWith` command, clicked through `DispatchMouse`, runs it and dismisses the toast; so do a code-behind handler and `{{._dismiss}}` | `markup.TestAToastTemplateButtonRunsItsCommandAndDismissesTheToast` |
| The wrapper crosses the control boundary and the row seam | `markup.TestEveryInheritedRegistrationReachesAControl`, `markup.TestEveryInheritedRegistrationReachesATemplateRow` |
| Corner, inset and stack | `components.TestToastPlacement` |
| The cap dismisses the oldest | `components.TestMaxVisibleDismissesTheOldest` |
| An overflowing stack clips its oldest toasts inside the host, at either corner | `components.TestAnOverflowingStackClipsTheOldestToastsInsideTheHost` |
| A clipped toast is no focus target, and gives up the focus it holds | `components.TestAClippedToastIsNoFocusTarget`, `components.TestFocusLeavesAClippedToastWhenNothingElseTakesIt` |
| Empty area passes the pointer; buttons take it | `components.TestATemplatedToastPassesItsEmptyAreaAndKeepsItsButtons`, `components.TestAPlainToastPassesThePointerToWhatItCovers`, `TestAPointerSparseSubtreeIsHitOnlyWhereSomethingTakesThePointer` |
| The watcher is told of focus moves and new pointer cells | `TestAnInputStateWatcherIsToldOfFocusAndPointerMoves` |
| A pinned toast sits below its target, flips above at the edge, follows a move, and leaves the corner stack alone | `components.TestANearToastSitsBelowItsTarget`, `components.TestANearToastFlipsAboveWhenThereIsNoRoomBelow`, `components.TestANearToastFollowsItsTarget`, `components.TestANearToastLeavesTheCornerStackAlone` |
| A hidden or removed target puts it in the corner; a visible one pins it again; two on one target do not overlap | `components.TestANearToastFallsBackToTheCornerWhileItsTargetIsHidden`, `components.TestANearToastFallsBackToTheCornerWhenItsTargetLeavesTheTree`, `components.TestToastsPinnedToOneTargetDoNotOverlap`, `components.TestNearNilIsTheCorner` |
| A pinned toast flips above rather than cover the corner stack or a toast pinned to another target; with both sides taken it stays below | `components.TestAPinnedToastFlipsAboveRatherThanCoverTheCornerStack`, `components.TestToastsPinnedToNeighbouringTargetsDoNotOverlap`, `components.TestAPinnedToastWithBothSidesTakenStaysBelow` |
| Showing a pinned toast repaints only the toast; a target move, hide or show repaints the target and the toast; idle frames repaint nothing | `components.TestANearToastSitsBelowItsTarget`, `components.TestANearToastFollowsItsTarget`, `components.TestANearToastFallsBackToTheCornerWhileItsTargetIsHidden` (damage counts) |
| Arranging a pinned toast allocates nothing | `components.TestArrangingAPinnedToastAllocatesNothing` |
| A host declared before its target follows a move one frame late | `components.TestAHostDeclaredBeforeItsTargetFollowsAMoveOneFrameLate` |
| A toast clipped in the corner is pinned again when its target comes back | `components.TestAToastClippedInTheCornerIsPlacedWhenItsTargetComesBack` |
| Markup attributes reach the host; malformed markup is refused | `markup.TestToastHostAttributesReachTheHost`, `markup.TestToastHostRefusesMalformedMarkup` |

## Deferred

- `PointerSparse` on adornments. The marker is general; no adornment
  declares it yet.
- Scoping a `Button` mnemonic to the toast it sits in.
