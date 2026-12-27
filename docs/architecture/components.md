# The built-in components

What ships with gooey, and the few pieces that many of them share. Package
`components` has no privilege: each built-in is an ordinary
`gooey.Component` that embeds `gooey.Base`, as an app's own would be. The
root package never imports it, so it could be deleted and the framework
would still stand.

What a component *is*, and how the tree is laid out and painted, is on
[Components, layout and the Composer](composition.md). Every attribute of
every element is in the [markup reference](../markup-reference.md).

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **components** | Components | `components` | core, graphics, imaging, input, prop, render | markup, control, serve, hosts/player, programs |

<!-- /arch:card -->

```mermaid
flowchart TB
  subgraph tree["the page's tree"]
    owner["an owner, such as MenuBar"]
    list["ItemsView"]
    layer["AdornmentLayer"]
    toasts["ToastHost"]
    field["TextBox"]
    marker["ValidationMarker, Tooltip"]
  end
  owner -->|opens and dismisses| popup["Popup"]
  owner -->|draws| surface["the popup's surface,<br/>a child over the page"]
  list --> scroller["Scroller: offset, clamp, wheel"]
  list -->|one row for each item in view| template["the row's template"]
  marker -.->|attached to| field
  marker -->|adds what floats| layer
  layer -->|places against the field| place["PlacePopup"]
  toasts -->|places a toast near a target| place
```

## What each one takes part in

A component joins in by having the methods that a framework interface asks
for. This table asks each built-in, so it follows the code.

<!-- arch:builtins -->

| Component | What it is for | Focus | Keys | Mouse | Runs by itself | Over the page | Patch a child | Role |
|---|---|---|---|---|---|---|---|---|
| `Text` | Words, with the parts of a line in their own styles |  |  |  |  |  |  | text |
| `Button` | Runs a command; a one-row label or a pill of pixels | yes | yes | yes |  |  |  | button |
| `Checkbox` | A yes or no with a label | yes | yes | yes |  |  |  | check |
| `Toggle` | The same, as a switch | yes | yes | yes |  |  |  | check |
| `Segmented` | One of a few choices, side by side | yes | yes | yes, and drags |  |  |  | choice |
| `TextBox` | One line of text to edit, with its own error | yes | yes | yes, and drags |  |  |  | field |
| `ColorPicker` | A color, picked on a plane of pixels or cells | yes | yes | yes |  |  |  |  |
| `Gauge` | A value against a limit |  |  |  |  |  |  | progress |
| `Sparkline` | A short history as bars |  |  |  |  |  |  |  |
| `ProgressBar` | How far, or that work goes on |  |  |  | yes |  |  | progress |
| `Spinner` | That work goes on, in one cell |  |  |  | yes |  |  | progress |
| `Image` | A picture, in pixels or in half blocks |  |  |  |  |  |  | image |
| `VStack` | Children under each other |  |  |  |  |  | yes | stack |
| `HStack` | Children beside each other |  |  |  |  |  | yes | stack |
| `Grid` | Children in rows and columns |  |  |  |  |  | yes | grid |
| `Canvas` | Children at their own coordinates |  |  |  |  |  | yes |  |
| `Border` | A box with a title around one child |  |  |  |  |  | yes | group |
| `ItemsView` | A row for each item, built from a template | yes | yes | yes |  |  |  | list |
| `Tabs` | One page of several, with a strip to pick it | yes | yes | yes |  |  |  | tabs |
| `ButtonBar` | Buttons in a row, with arrows between them |  | yes |  |  |  | yes |  |
| `StatusBar` | Three sections on one row |  |  |  |  |  |  |  |
| `MenuBar` | Menus that open over the page | yes | yes | yes, and drags |  |  |  |  |
| `Frozen` | Shows its child, which does not act |  |  |  |  |  | yes |  |
| `AdornmentLayer` | Holds what is placed against another component |  |  |  |  | yes |  |  |
| `ToastHost` | Holds the messages that come and go |  |  |  | yes | yes |  |  |
| `Toast` | One such message |  |  |  |  |  |  |  |
| `DragGhost` | What follows the pointer in a drag |  |  |  |  |  |  |  |
| `Timer` | Runs a command at an interval |  |  |  | yes |  |  |  |
| `FileWatcher` | Runs a command when a file changes |  |  |  | yes |  |  |  |
| `Companion` | Runs a program beside the page |  |  |  | yes |  |  |  |
| `Tooltip` | A hint for the component that holds it |  |  |  | yes |  |  |  |
| `ValidationMarker` | A floating error for the input that holds it |  |  |  |  |  |  |  |
| `TypeAhead` | Typing moves the selection of the list that holds it |  | yes |  | yes |  |  |  |

<!-- /arch:builtins -->

- **Focus**: it can be a stop in the tab order (`gooey.Focusable`).
- **Runs by itself**: it starts work with the page and ends it with the page
  (`gooey.Startable`).
- **Over the page**: it paints after everything that is not
  (`gooey.Overlay`), and a rank decides among those that are. What a
  `MenuBar`, a `Tooltip` or a `ValidationMarker` opens is such a component of
  its own.
- **Patch a child**: a tool can replace one child in place
  (`gooey.ChildSetter`). The containers without a "yes" build their list of
  children when asked, so an index in that list is no address. The two tests
  of that are named in `components/childset.go`.
- **Role**: what it says it is to an agent and to a browser that draws the
  page (`gooey.Semantic`). A container without one passes its children on.

## How they are made

**Everything that shows is a property.** A text, a style, a selection or a
picture is a `*prop.Property`, and a component reads it while it paints.
That read is the subscription, so a change repaints this component and
nothing beside it. Only what an author picks once, such as a button's
`Chrome`, is a plain field.

**A state is a property too.** Focused, hovered and pressed are read in
`Render` like the content. A command's `CanExecute` is asked in `Render` as
well, which is why a button dims itself when the condition turns false, with
no event for it.

**A container paints only its own marks.** Its bounds hold its children's
cells, and those children may be clean and not paint again. So `Border`
draws a box and a title, and `StatusBar` draws nothing. A fill is
[declared](composition.md), not drawn.

**One built-in was a demo first.** A component starts in a demo and moves
here when its shape has stopped changing. The move is not a copy: here it
also gets layout, bound properties, focus and the mouse.

## Lists

`ItemsView` shows a window on a collection. It builds a row's subtree from
the template only for items in view, and sets the row's handles when
another item takes its place.

- **What a row is made of** comes from the app. Without reflection gooey
  can't read a struct's fields, so `Items` takes a function that turns an
  item into names and values. `RecordsSource` does that for records.
- **What that function reads** must be read in the app's own computed when
  it is more than the item. It runs in layout, where a read subscribes to
  nothing. `ItemsOf` is for that case.
- **Which row is which** comes from `Key`, a field of the record. Without
  one, a row is known by its index, which changes when the list reorders.
- **`_selected` and `_hovered`** are the view's own names in a row, for a
  template that draws those states itself.

Scrolling is split in two. How content at an offset gets on the screen
differs from view to view. Where the offset is, how it is clamped and how
far one notch of the wheel goes do not, and `Scroller` is that half.
`ItemsView` and the reader demo's article share it.

## What opens over the page

Three things paint over the page, and each has its own kind of owner:

| | Owner | Goes away when |
|---|---|---|
| **A popup** (`Popup`): a menu, a picker | A component in the tree that takes the keys and the mouse while it is open | Esc, a press outside it, or its owner says so |
| **A toast** (`ToastHost`) | The host, one for a page | Its time is up, or it is dismissed. The pointer or the focus on it stops the clock |
| **An adornment** (`AdornmentLayer`): a tooltip, a floating error | What added it to the layer | Its owner removes it, or the component it is placed against leaves the page. A tooltip also goes when that component is hidden |

A toast is above a popup, and an adornment is above both, because it
describes something that is already on the screen.

`Popup` is a Go type and no markup element, taken out of four hand-made
ones. It holds what each had to get right by itself: the surface stays visible with no size
while closed, so it has already read the property that opens it; focus goes
back only if it is still on the owner; and an outside press is spent on the
dismissal, so it does not also press what is beneath.

A toast host and an adornment layer place against components that are not
their children. They wait for the end of the layout pass
(`gooey.LateArranger`), so where they stand in the page does not matter.
[Overlays](../learn/concepts/overlays.md) explains this for the author of a
page.

## What a page can hold and not see

`Timer`, `FileWatcher`, `Companion`, `Tooltip`, `ValidationMarker` and
`TypeAhead` have no size and paint nothing. They hang on another component
as attachments, live as long as it does, and are the reason a page needs no
Go for an interval, a file, a program beside it or a hint.

The ones that run by themselves start with `Start(post)` and return a stop.
That stop ends the goroutine *and waits for it*, so nothing arrives after
the page has closed. A result comes back only through `post`, on the UI
goroutine. [The jobs](rules.md#goroutines) lists each one.

`Companion` starts a program, so a page from outside needs that granted:
see [Markup](markup.md).

## Pixels, where the terminal has them

`Image`, `ColorPicker` and a `Button` with `ChromePixel` draw in pixels when
the terminal has a graphics protocol and says how large a cell is.
Otherwise they draw the same thing in cells, at the same size, so a page is
laid out alike in both. [Rendering](rendering.md) has the two planes.

## Add one

1. Write it in the app or the demo that needs it, as
   [Write your own component](../learn/06-custom-components.md) shows.
2. Move it here when a second user appears, with `gooey.Base`, a property
   for all that shows, and focus and the mouse if it acts.
3. Give it an element in `markup`, which puts it in the reference.
4. Give it `Semantics()`, or an agent and a served page can't tell what it
   is ([Served pages](serving.md)).
5. Add it to `builtins` in `internal/arch/builtins_test.go`, and run
   `go test ./internal/arch -update`. A test fails until you do.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-21 | [A toast can be a small piece of markup with its own commands](../specs/2026-12-21-actionable-toasts.md) | Built |  |
| 2026-09-05 | [A menu item has a picture where the terminal draws one, and a character elsewhere](../specs/2026-09-05-menu-item-icons.md) | Built |  |
| 2026-09-05 | [A bound Allow that cannot be read allows nothing, and can report why](../specs/2026-09-05-frozen-allow-error.md) | Built |  |
| 2026-08-23 | [The scroll arithmetic is shared, and each pane owns its window](../specs/2026-08-23-scrolling.md) | Built |  |
| 2026-08-23 | [An adornment may follow the pointer in place of a component](../specs/2026-08-23-free-adornments.md) | Built |  |
| 2026-08-23 | [What counts as a change of a file is decided once](../specs/2026-08-23-filewatcher.md) | Built |  |
| 2026-08-11 | [Typing in a list moves to the first match. It is a behavior that a page attaches](../specs/2026-08-11-type-ahead-search.md) | Built |  |
| 2026-08-10 | [MenuBar and toasts, and how they take the keys and the pointer](../specs/2026-08-10-toolkit-wave2.md) | Built | [Changed later](../specs/2026-08-30-overlay-layer.md). [Changed later](../specs/2026-09-05-overlay-ranks.md). |
| 2026-08-10 | [The first six toolkit components, as built](../specs/2026-08-10-toolkit-wave1.md) | Built |  |
| 2026-08-10 | [Tabs builds every page and shows one](../specs/2026-08-10-tabs.md) | Built |  |
| 2026-08-10 | [One primitive places, opens and dismisses what floats](../specs/2026-08-10-popup.md) | Built |  |
| 2026-08-10 | [ItemsView makes a component per visible row from a template, and keeps the ones that stay](../specs/2026-08-10-datatemplates.md) | Built |  |
| 2026-08-10 | [ColorPicker draws real gradients where the terminal has a pixel protocol](../specs/2026-08-10-colorpicker-pixel.md) | Built |  |
| 2026-08-10 | [Decoration of a component is a layer that anchors to it, and Tooltip is its first user](../specs/2026-08-10-adornments.md) | Built | [Changed later](../specs/2026-08-30-overlay-layer.md). [Changed later](../specs/2026-09-05-overlay-ranks.md). |

<!-- /arch:records -->
