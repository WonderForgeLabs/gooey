# Terminal and input

From bytes on the terminal to a component that acts on them. Package `term`
owns the terminal, `input` turns bytes into events, and the core decides
which component gets each event.

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **input** | Foundations | `input` | only the standard library | term, core, components, markup, control, grpc, mcp, hosts/player, programs |
| **term** | Foundations | `term` | input, render, `golang.org/x/term` | core, hosts/player, programs |

<!-- /arch:card -->

```mermaid
flowchart LR
  tty["the terminal"] -->|bytes| decode["input.Decode"]
  decode -->|one channel, in the order of the wire| loop["App's loop"]
  loop --> dispatch["FocusManager"]
  dispatch -->|a key or a paste| focused["the focused component,<br/>then its ancestors"]
  dispatch -->|the mouse| hit["what paints last under the pointer,<br/>then its ancestors"]
  focused -->|nobody took the key| rest["mnemonics, then tab and arrows,<br/>then the app's quit key"]
```

## Capability detection is a handshake, not config

`term.Screen.Detect` decides the protocol at startup by asking the
terminal, exploiting the one query every terminal answers:

```go
// Kitty query (tiny 1×1 RGB transmit, q=1 → responds if supported),
// then cell size, then XTGETTCAP (color), then XTVERSION (tmux
// check), then DA1 terminator.
fmt.Fprint(s.writer(), "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\")
fmt.Fprint(s.writer(), "\x1b[16t")
fmt.Fprint(s.writer(), xtgettcapQuery)
fmt.Fprint(s.writer(), xtversionQuery)
fmt.Fprint(s.writer(), "\x1b[c")
```

The queries go out in one burst: a Kitty graphics probe (a terminal
that supports the protocol echoes an APC response containing `i=31`),
XTWINOPS 16 (cell size in pixels, needed for sixel scaling), XTGETTCAP
for the `RGB`/`Tc` terminfo capability, XTVERSION (the terminal's name
and version), and DA1 (primary device attributes). DA1 is the
terminator: terminals answer it unconditionally, so whatever arrived
before it is the answer set.
Sixel support is DA1 attribute `4`, except inside tmux. tmux sets
attribute `4` when it was built with sixel, whatever the terminal it is
attached to can show, and draws a placeholder for each image a client
without sixel cannot show. The XTVERSION reply names tmux, and
`sixelFrom` then answers no. No query reaches the client's own features,
so the trade-off is that a tmux client that does support sixel loses
sixel detection too; `cmd/pixels --mode=sixel` (or `WithGraphics`)
restores it by naming the protocol outright. iTerm2's protocol has no query, so
it is detected from `TERM_PROGRAM`/`LC_TERMINAL` environment variables.
Color depth is a ladder rather than a single answer —
`colorDepthFrom(osEnv, parseXTGETTCAP(resp))` takes `COLORTERM`, then a
`direct` entry in `TERM`, then the terminal's own XTGETTCAP reply, then
a list of terminals known to be 24-bit, and when none of those decides
falls back to what `TERM` claims — `Color256` if it contains `256color`,
`Color16` otherwise. The result lands in `term.Caps`, and `Caps.Best()`
encodes the protocol preference order: `kitty > sixel > iterm2 >
halfblock`. `cmd/probe` prints exactly what this handshake found for
your terminal.

One wrinkle worth knowing: the probe sets a 500 ms read deadline on the
tty and reads *synchronously* under it — through `SyscallConn().Control`
rather than `Fd()`, which is the whole reason the deadline works at all.
A goroutine plus a `select` is the obvious alternative and is precisely
the shape this package refuses: the abandoned read stays parked on the
tty and swallows the bytes the app's own decoder was waiting for
([specs/2026-08-10-tty-read-lifecycle.md](../specs/2026-08-10-tty-read-lifecycle.md)).
File deadlines don't work on every tty, so an `ErrNoDeadline` degrades
to `readOnceBounded` — one blocking read, on the fact that terminals
answer DA1 unconditionally.

## The input system

### One ordered stream

Keys and mouse reports arrive interleaved on the same tty, so gooey
keeps them on one ordered stream rather than two channels that could
reorder: `input.Event` is a tagged union of `KeyEvent`, `MouseEvent` and
`PasteEvent` (`EventKey`/`EventMouse`/`EventPaste`, with
`KeyOf`/`MouseOf`/`PasteOf` constructors and
`IsKey`/`IsMouse`/`IsMove`/`IsPaste` predicates). A bracketed paste is
one event carrying the whole payload, and it routes through
`FocusManager.DispatchPaste`: the focused component, then its
ancestors, to the first `PasteHandler` that returns true. Nothing in
the chain implementing it means the paste is dropped — which is why
`TextBox` implements it.

The `input` package is the terminal-independent vocabulary, and it
exists for an import-graph reason spelled out in its doc comment: `term`
reads bytes and produces `input.Event`; `gooey` routes `input.Event`
through the component tree; `input` is the one package both import, so the
graph stays a line rather than a cycle.

`input.Decode` is a pure function over raw bytes — CSI and SS3
sequences, xterm modifier params, shift-tab (`ESC [ Z`), control bytes
normalized to `ctrl+letter`, UTF-8 runes, and SGR mouse reports (which
share the CSI shape but carry a `<` parameter prefix, so they never
reach the key mapping). Both mouse encodings are decoded: SGR
(`CSI < … M`) and the legacy X10 form (`CSI M` plus three bytes) that
terminals fall back to when they ignore the SGR request. The legacy one
is not optional to support — its trailing bytes are printable ASCII, so
an *undecoded* report does not merely lose the event, it injects
phantom keystrokes (a wheel notch arrives as `a`, a click as a space)
that reach the app as real commands. Its tri-state return (`ok`, consumed count)
distinguishes "incomplete, feed me more bytes" from "complete but
unmapped, skip it". The third state is the one whose violation is
silent: under `idle` there are no more bytes to feed, so `Decode`
answers "incomplete" only where a byte could still resolve it — which is
not the same as one arriving, and for the first of the two below it may
never. That list is two entries long and shrinking, not empty. A decoder that
answered it anywhere else would strand its buffer and go permanently
deaf while still painting, which is the failure `App.Run`'s
decoder-death watch cannot see, because the goroutine never returns.
The two are an **open bracketed paste** (payload's end marker not yet
arrived — deliberate, because delivering the prefix truncates the paste
silently) and a **split paste marker** (`ESC [ 2` and its siblings,
which are also three keys a person can type). The second is bounded by
`input.DecodeFinal`, the last-chance pass
([#440](https://github.com/WonderForgeLabs/gooey/issues/440),
[spec](../specs/2026-09-01-paste-marker-grace.md)); the first is not, by
design. `term.DecodeEvents` adds the only two things that
are genuinely I/O: reading the tty in a goroutine, and the 40 ms
`EscTimeout` that settles the classic ambiguity — a lone ESC and the
first byte of an escape sequence are the same byte, and only the absence
of a follow-up within the timeout proves the user meant the Esc key. It
counts those timeouts: the `term.PasteMarkerGrace`'th consecutive one
drains through `DecodeFinal` instead of `Decode`, so the buffer survives
every timeout before that one and is resolved on it — which is what keeps
a typed `ESC [ 2` from deafening the app forever. The constant names
*which* timeout resolves the buffer, not how many the buffer survives.
It is named rather than sampled on purpose; `term.TestPasteMarkerGraceHasAFloor`
pins its FLOOR and not its value — it asserts `PasteMarkerGrace >= 2`, so
raising the constant leaves it green, which is deliberate (the spec argues
raising it is a trade rather than a defect). A number written here would be
a copy nothing checks.
`input.ParseGesture` is the third leg: it parses the markup gesture
syntax (`"ctrl+s"`, `"shift+tab"`, `"j"`, `"esc"`) into a `KeyEvent`,
and because `KeyEvent` is comparable, gesture matching is `==`.

It also REFUSES a gesture the decoder cannot produce, which is a
load-time contract rather than a parsing detail: `ctrl` only reaches
`@`–`_` and `a`–`z`, and five spellings inside that range are already
taken by named keys, so `ctrl+j` and 45 others used to parse cleanly and
then never fire — a binding indistinguishable at runtime from a key
nobody pressed. The producible set is derived by decoding every byte
through `Decode` rather than written down, so the parser cannot drift
from the decoder it answers for
([#427](https://github.com/WonderForgeLabs/gooey/issues/427)).

Mouse reporting is opt-in (`Screen.EnableMouse`, SGR mode 1006 plus
button and any-motion tracking), not part of `Raw` — motion reports are
just bytes on the tty, and an app that treats any byte as a keypress
would exit when the pointer moves. `Restore` disables it
unconditionally; leaving a terminal in tracking mode after exit is the
one unrecoverable mistake.

### Focus is framework-owned, and focus damage is just property damage

A component becomes a focus stop by embedding `FocusState`, which
implements `Focusable` and `FocusTarget` and keeps the framework-set
flag in a source property:

```go
type FocusState struct{ focused *prop.Property[bool] }

func (f *FocusState) SetFocused(v bool)  { f.state().Set(v) }
func (f *FocusState) IsFocused() bool    { return f.state().Get() }
```

This is the pattern to internalize, because it recurs: **framework state
stored in a source property becomes paint damage for free.** A `Render`
that reads `IsFocused()` picks focus up as an ordinary paint dependency,
so moving focus repaints exactly the component that lost it and the one
that gained it — `components/input_test.go` asserts 2-of-4. No focus-changed
event, no invalidate call, no component code beyond reading the flag while
painting.

The `FocusManager` (built by `NewFocusManager` from the same tree walk
the Composer does, owned via `Composer.Focus()`) holds the focus order
(tree order, filtered to focus stops), the parent map, and the
`KeyBinding` lists per component. `FocusNext`/`FocusPrev` move in tree
order with wrapping, skipping anything inside a `Collapsed` subtree.
`ClearFocus` leaves nothing focused; keys then start at the root.

### Routed dispatch

`FocusManager.Dispatch` is WPF-style routing in three phases — tunnel
down, bubble up, then the page-scoped accelerators on whatever the
focused chain declined. Tunnelling, explicit capture and
`CanExecute` are one design and landed together in
[PR #86](https://github.com/WonderForgeLabs/gooey/pull/86) (epic
[#31](https://github.com/WonderForgeLabs/gooey/issues/31)), which is
where the argument for why they could not be separated lives:

```go
// tunnel: root -> focused, first consumer ends the dispatch
for d := m.depth(start); d >= 0; d-- {
    if h, ok := m.ancestor(start, d).(PreviewKeyHandler); ok && h.PreviewKey(ev) {
        return true
    }
}
// then bubble: focused -> root. Three things at each level, in this order:
// the bindings declared there, then the attachments, then the component.
for n := start; n != nil; n = m.parent[n] {
    for _, b := range m.bindings[n] {
        if b.Gesture == ev && CanExecute(b.Command) {
            b.Command.Run()
            return true
        }
    }
    if attachedKey(n, ev) {
        return true
    }
    if h, ok := n.(KeyHandler); ok && h.HandleKey(ev) {
        return true
    }
}
// then the page-scoped accelerators, on what the chain declined
for _, w := range m.mnemonics {
    if h, ok := w.(MnemonicHandler); ok && m.reachable(w) && h.HandleMnemonic(ev) {
        return true
    }
}
```

The event **tunnels** first: every ancestor from the root down to the
focused component implementing `PreviewKeyHandler` is offered it, and the
first to take it ends the dispatch — no target handling, no bubbling, no
bindings. That is the parent-veto mechanism (modal scrims, masked
inputs, an overlay layer), and it is deliberately a separate interface
rather than a flag on `HandleKey`, so a component opts into the
tunnelling phase explicitly. `PreviewMouseHandler` is the same for
pointer events, motion included.

Then the event bubbles: it starts at the focused component and walks up the ancestor chain;
at each level, `KeyBinding`s attached there match first, then the level's
*key-handling attachments* (`attachedKey`), then the component's own
`HandleKey`. The first `true` stops propagation.

Both halves of that middle slot are load-bearing, and neither survives
being swapped. Attachments run **after** the bindings, so a gesture the
page declared out loud outranks a behaviour that would otherwise absorb
it — a `<KeyBinding Gesture="/">` on a list keeps meaning what it says.
They run **before** the host, because a host has usually claimed the
letters already: `ItemsView` takes `j` and `k` for navigation, so an
attachment offered keys after it could never search for a word beginning
with either. Reversing the two lines compiles, and passes almost
everything; `TestAttachmentKeysPrecedeHost` is what fails. This is the
seam a *behaviour* needs and a binding cannot express — one gesture to
one command versus a whole class of keys with state carried between them,
which is how type-ahead search is an attachment rather than a component.

Tab, shift-tab, and the arrow keys navigate focus only in the *unconsumed
tail* of that walk — which means any of them is overridable by simply
handling it, and is what lets a list pane keep its own arrow handling
while buttons and checkboxes let arrows fall through to navigation.
Arrow navigation is spatial (XAML's XYFocus): the nearest focus stop
whose center lies in that direction, preferring stops in line with the
current one, falling back to tree order so a direction is never a dead
end.

Two narrow, opt-in seams extend that routing. `FocusHost` is for a
component that moves focus among its own children — a toolbar whose
arrows walk along it, a menu bar: the `FocusManager` hands itself to
every host it walks past (on the first walk and on every re-sync), and
the only useful thing a host can do with it, `SetFocus`, checks its
argument is a live focus stop, so a stale pointer from a replaced tree
fails safely. A focus host is not a focus trap — tab walks straight
through it in tree order, and declining an arrow hands the key back to
spatial navigation, which is how up and down leave a horizontal bar.
`MnemonicHandler` is the seam for *page-scoped* accelerators — a menu
bar's alt+letter. Key routing never leaves the focused component's
ancestor chain, and a menu bar is a sibling of the content it overlays,
so the dispatcher collects implementers on the same walk that finds
focus stops and offers them only the keys nothing else consumed: every
`PreviewKey`, `KeyBinding`, and `HandleKey` in the focused chain
outranks a mnemonic, and a mnemonic outranks the framework's own
tab/arrow fallbacks.

`KeyBinding` is non-visual: it implements the `NonVisual` marker and
hangs off its parent as an *attachment* (`Base.Attach`), walked for
input but never measured, arranged, or painted. Attachment position is
what scopes it: because dispatch only visits bindings on the focused
component's ancestor chain, a binding declared inside a control fires only
while that control's subtree has focus, and one on the page root is
global. `cmd/reader` shows both halves of that: its four
`<KeyBinding>`s (q, esc, ctrl+c, a) sit on the root `<Grid>` in
`reader.gooey` and are deliberately global, while Enter is scoped
without a binding at all — `storylist.gooey` passes
`Activate="{{.Open}}"` to its `ItemsView`, whose own `HandleKey` takes
Enter, so Enter opens a story only when the list has focus and does
nothing from the reader pane, with no `if` anywhere.

Event fields are typed `gooey.Action`: something that can `Run()` and can
say whether running is legal (`CanExecute()`). `Command` is still just
`func()` and implements it trivially — always executable — so every
existing delegate keeps working. Markup event attributes resolve to an
Action either from the binding context (`Click="{{.Save}}"`, the func
living in the viewmodel) or from the code-behind registry by bare name
(`Click="OnSave"`, from `Context.Handlers`).

The second implementation is `gooey.NewCommand(run).When(cond)`, where
`cond` is an ordinary `*prop.Property[bool]`. **That property is
CanExecuteChanged**, and there is no event to raise, because the call
site decides what a `CanExecute()` call means: asked from `Render` it
records a dependency, so the condition flipping repaints exactly the
components that asked; asked from a key or mouse handler it records
nothing and is only a question. `Button` does both — dim while disabled
(the paint read) and refusing enter, space and clicks (the handler
reads) — and a `KeyBinding` whose command is disabled does not match at
all, so the gesture is not consumed and the key keeps bubbling. `Run()`
is itself a no-op while the condition is false, so "disabled" is
structural rather than a rule every caller has to remember.

### The pointer: hit-testing, hover, capture, click synthesis

Mouse events route the same way keys do — one target, then its
ancestors — but the target comes from hit-testing instead of focus.
`FocusManager.HitTest` returns **the component that paints last** among
those whose arranged `Bounds()` — and every ancestor's `Bounds()` —
contain the cell; `Collapsed` subtrees, `Hidden` components, zero-size
components, and `HitTestTransparent` components are not hit.

The ancestor clause is the one place the two planes still differ, and it
is deliberate rather than an oversight: the hit walk prunes on bounds at
every node, while paint clips each node to *its own* rect. A surface
arranged outside its owner's rectangle therefore paints and cannot be
hit. Nothing shipped is in that position without also holding pointer
capture; `FocusManager.HitTest` carries the measurement and the
alternative resolution, and what each of the two candidate resolutions
would cost is in
[#482](https://github.com/WonderForgeLabs/gooey/issues/482).

**That is one sentence on purpose, and for a while it was two.**
"Deepest component, children before ancestors and later siblings before
earlier ones" is what this walk used to say, and it agreed with paint
only because document order was the whole of both answers.
`gooey.Overlay` ([#437](https://github.com/WonderForgeLabs/gooey/issues/437))
lifted overlay subtrees into a second paint layer and
[#439](https://github.com/WonderForgeLabs/gooey/issues/439) ranked that
layer; paint started answering by layer-then-rank-then-position and this
walk kept answering by position alone. An overlay painted above the page
from anywhere while being hit-tested exactly where it was declared, so
a host declared early painted its contents over a later sibling that
quietly took their presses, with nothing on screen to say so.

[#465](https://github.com/WonderForgeLabs/gooey/issues/465) closed it by
asking the *same* question rather than by writing a second ordering.
`overlayOf` (`component.go`) is the one implementation of overlay
membership and rank — `Composer.orderPaint` and `gooey.Compose`'s
`collectPaint` already called it, which is what
[#438](https://github.com/WonderForgeLabs/gooey/issues/438) extracted it
for — and the hit walk now threads it down the tree the same way,
comparing candidates on exactly what `appendByRank` orders by: the
lifted layer above the ordinary one, a higher rank above a lower one
within it, and position only as the tiebreak. Nothing consults the
Composer; the rule is a function of the tree.

Two consequences worth naming. An **interactive adorner** — `Adornment`
requires only `gooey.Component`, `Anchor` and `Place` — now receives the
presses that land where it paints, which it did not before. And a
`Popup` still never depended on any of this: it takes the pointer
capture while open, so events route to its owner before this walk runs
at all. `ToastHost`, `AdornmentLayer`, `tipPopup`, `markerPopup` and
`DragGhost` are `HitTestTransparent`, and transparency is about a
component's own surface and not its subtree, so the toasts and
adornments inside stay hittable.

`TestARankOrdersHitTestingAsWellAsPaint` (root package) builds two
overlays differing only in rank, declares the higher-ranked one first,
and requires paint and the hit walk to return the same one. It is the
inversion of the guard that pinned the divergence and named the four
files whose caveats came out with it —
TestARankOrdersPaintAndNotHitTesting, spelled here without backticks
because #465 deleted it along with the divergence, and a live citation
to a dead test reads as a check while checking nothing.

The walk still allocates nothing of its own — and **a drag does not run
it at all**. While the pointer is captured, only an unheld press and a
release run the hit test; every other kind — a move, a wheel, a press
arriving while the capture is held — skips it entirely (`DispatchMouse`,
and `TestADragDoesNotWalkTheTreeOnEveryMove`). Naming the move alone was
the defect, twice: the motion reports are where the *cost* lives, but
they are not the rule. The captor is the target by
definition and hover does not move during a drag, so both consumers of
the hit already ignored it. That is where the cost of losing the early
exit actually lands, or rather does not.

For the motion reports that DO walk, it allocates whatever
`ChildComponents` allocates, and
a container should keep the slice it returns rather than build one per
call, as the shipped ones do
([#513](https://github.com/WonderForgeLabs/gooey/issues/513),
[#725](https://github.com/WonderForgeLabs/gooey/issues/725)). What the
walk gave up is the early exit on a hit: an earlier sibling can out-rank
a later one, so every subtree whose bounds contain the point is visited.
Bounds still prune at every node, which is where the work was.

`DispatchMouse` runs three framework behaviors before the app sees
anything — or, during a drag, none of them. A captured event that is not
an unheld press or a release skips the hit test, and with no hit there is
nothing to retarget,
nothing to move focus to and nothing to hover: `frozenHostFor(nil)` is
nil and `target(nil)` hands back the captor verbatim. What routes during
a drag is whatever `m.captor` already holds — for an implicit capture
that is the component the PRESS retargeted, and for an explicit
`CaptureMouse(w)` it is `w` exactly as handed over, never retargeted at
all:

- **The frozen retarget**, once, at the top: a frozen subtree does not
  act, so for every routing purpose the effective hit is the frozen host
  — it takes the event, the implicit capture, the focus a press moves,
  and the click synthesized on release. `HitTest` still answers with the
  component the document put under the pointer (it is a query, not
  dispatch) — since [#465](https://github.com/WonderForgeLabs/gooey/issues/465)
  that is the one that PAINTS last there rather than the deepest one, and
  the bullet's argument turns on the retarget rather than on which
  component the query returns; `MouseTarget` is the query that models
  where an event would actually route.
- **Focus-follows-click**: a press moves focus to the nearest focusable
  component at or above the hit — or, when there is none, the first
  focusable *below* it, so clicking a pane's border or title focuses
  the pane rather than doing nothing.
- **Hover tracking**: `setHover` moves the hover flag to the nearest
  `HoverTarget` at or above the hit — so hover composes upward; a
  `Border` can highlight while the pointer is over the `Text` inside it.
  `HoverState` is the exact twin of `FocusState`: the flag is a source
  property, `IsHovered()` read during `Render` is a paint dependency,
  and crossing between components repaints the one entered and the one
  left, nothing else. A component that has to know of the pointer anywhere
  in its subtree, whoever in it has the hover, is a `HoverWithinTarget`; a
  row of an `ItemsView` is one, for `_hovered`.

Raw motion is deliberately not delivered to components — any-motion
tracking is high-frequency — except to components that opt in via
`MouseMoveHandler` (drag, resize). Everyone else sees enter/leave
through hover.

Focus-follows-click and hover tracking are both skipped while the
pointer is **captured**. The retarget is skipped wherever the WALK is —
a captured move, a captured wheel, and a press arriving while the
capture is held — because with no hit test there is no hit for it to
decide about. A `MouseRelease` while
captured still hit-tests and still retargets — and the answer is
load-bearing there rather than incidental, because `within(captor, hit)`
is asked of the retargeted hit to decide whether a click is synthesized
at all. The retarget's answer is also what usually routes a drag,
because the press that captured ran it — but only for an implicit
capture. A component that took the pointer through `CaptureMouse` holds
it verbatim, so a frozen descendant captured explicitly receives the
events itself.

A press captures the component it landed on, and until the release every
pointer event routes to that captor regardless of what the pointer is
actually over. That is what makes a drag work: motion outside the
component still arrives, so a scrollbar thumb, a splitter or a text
selection keeps tracking a pointer that has left its bounds. Hover
transitions are suppressed for the length of the gesture — otherwise
dragging across the tree would repaint every component the pointer
crossed — and catch up with reality when the capture ends.
`CaptureMouse`/`ReleaseCapture` take it explicitly, for a gesture that
must outlive one press; `Captured()` reports the holder. An implicit
capture is scoped to a single press-release pair, and a fresh press ends
it, which is also the recovery path when a terminal drops a release.

A `MouseClick` is synthesized on release when the pointer is still
inside the captor — the captor itself or anything under it. `MouseClick`
is not a terminal report; it exists only as this synthesis. Keying it to
the captor is what makes a button pressed, dragged off, and dragged back
still fire, while one released elsewhere does not. The click carries a
**count**: a second click on the same component within
`DoubleClickInterval` (400ms) arrives as `Count: 2`, which is what
`ItemsView` activates on and what `TextBox` selects a word on. A third
click in the same run arrives as `Count: 3` and `TextBox` selects the
line; `gooey.MaxClickCount` is the ceiling, so a FOURTH rapid click
starts a new sequence at 1. Read a count with `>=` unless you mean
"exactly a double" — and note that a handler acting once per EVENT
rather than once per gesture (the wysiwyg drill-in is one) sees every
count the ceiling allows.

Putting text on the system clipboard is `Screen.SetClipboard` (OSC 52),
which is write-only by design: reads are refused by most terminals and
`term.ClipboardCaveat` says why. `TextBox` cut and copy still use a
process-local kill buffer rather than the terminal's clipboard.

Wheel events, like everything else, go to the captor while captured and
to the component under the pointer otherwise — never to the focused one,
per terminal convention. `Button` exercises the rest: focused, hovered,
pressed and enabled are four property reads in its `Render`, so each
state change repaints just the button.

### Overlays are built from these pieces

`Popup` (`components/popup.go`) is the shared Go-side primitive under
the `MenuBar` dropdown and the `Tooltip` — extracted once the framework
had grown four hand-rolled copies. An *owner* component stays in the
tree, keeps focus, and decides what the popup shows; the *surface* is a
leaf child returned last from `ChildComponents`, and — since
[#430](https://github.com/WonderForgeLabs/gooey/issues/430) — one that
implements `gooey.Overlay`, which lifts it into the paint layer.
Its opacity is a SEPARATE mechanism and worth keeping apart: `Overlay` is
a marker with an empty method and clears nothing. The popup covers what is
beneath it because BOTH paint paths pre-clear every *leaf* to the nearest
ancestor's background — `Composer.build` on the retained path and
`paintOne` on the one-shot one — and the surface is a leaf. Reading the
occlusion as something the marker does is the mistake that let
`gooey.Compose` ship lifting overlays without clearing behind them —
position without occlusion, and a see-through popup on that path until
[#438](https://github.com/WonderForgeLabs/gooey/issues/438), which is
why naming only the Composer here would re-encode the reading this
paragraph exists to correct. Being last among the owner's children was
the whole story until it turned out not to be one: it buys being above
the owner's *other* children, and nothing else. Forcing runs forward
only, so a component declared after the *owner* painted over an open
popup with
nothing able to put it back — reported as a menu that vanished on a
design canvas, where a `MenuBar` sits among a `Gauge`, an `ItemsView`
and a `Border`. The `Overlay` marker is what actually puts the surface
on top; the `Popup` itself is the lifecycle — an open
property, focus save/restore per the capture-at-open rules, held
pointer capture so a press anywhere outside dismisses, and esc as the
key fall-through. It solves one subscription subtlety once, and it is
worth knowing because it recurs: a `Collapsed` surface never evaluates
its `Render`, so a closed popup would have no dependency edge from its
open property and the first Open would schedule no frame. The surface
therefore stays `Visible` at a zero rect while closed — its node
evaluates on the very first frame, reads the open property, and the
subscription exists before the popup has ever opened. Around it,
`Tooltip` rides the `HoverWatcher` attachment seam, and `ToastHost` and
`AdornmentLayer` are the page-spanning hosts that lean on
`HitTestTransparent` here and on the Composer's `restoreUnder` sweep to
vacate cleanly. Design record:
[specs/2026-08-10-popup.md](../specs/2026-08-10-popup.md).

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-09-09 | [The click finds what paints last](../specs/2026-09-09-ranked-hit-testing.md) | Built |  |
| 2026-09-01 | [Typed keys that look like the start of a paste wait for a moment, and no longer](../specs/2026-09-01-paste-marker-grace.md) | Built |  |
| 2026-08-23 | [A paste is one event, and the clipboard is only written](../specs/2026-08-23-clipboard-and-bracketed-paste.md) | Built |  |
| 2026-08-10 | [Never call Fd() on the terminal, or a waiting read cannot be ended](../specs/2026-08-10-tty-read-lifecycle.md) | Built |  |
| 2026-08-10 | [Capture, tunnelling and CanExecute are one design](../specs/2026-08-10-input-2.md) | Built | [Changed later](../specs/2026-08-23-clipboard-and-bracketed-paste.md). |

<!-- /arch:records -->
