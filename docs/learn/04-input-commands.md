# Tutorial 4: Handle input with commands and key bindings

In this tutorial you wire buttons to commands, declare keyboard gestures
in markup, and learn the rule that makes a key binding *scoped*: the same
`s` key runs a different command depending on which pane has focus.

**Time:** about 25 minutes.
**Prerequisites:** [Tutorial 3](03-binding-and-state.md).

When you finish, you will have this:

![Two panes side by side; the status line reports which pane handled the s key](media/04-scoped-right.png)

The finished code is in
[`docs/learn/examples/04-input-commands`](examples/04-input-commands).

## Step 1: Bind a button to a command

A `gooey.Command` is just `func()`. Put one in your context and bind it:

```xml
<Button Content="left A" Click="{{.LeftA}}"/>
```

```go
Values: map[string]any{
	"LeftA": gooey.Command(func() { last.Set("left A") }),
}
```

A `Button` runs its command on **enter**, **space**, or a **mouse
click**. It renders as `[ label ]` and restyles itself for three states —
focused, hovered, and pressed — each of which is its own property read
during painting, so a state change repaints just that button.

Event attributes accept two plain forms, and the split matters (a third, the handler expression `Click="{{net:Get .Url | into .Body}}"`, resolves through an xmlns prefix — see [howto-handlers](howto/howto-handlers.md)):

| Form | Resolves against | Use when |
|---|---|---|
| `Click="{{.Save}}"` | `Context.Values` — must hold a `gooey.Action` (`gooey.Command`, or a `*gooey.Cmd` from `gooey.NewCommand`) or a `func()` | The delegate lives in your viewmodel. Works in markup-only controls with **no code-behind at all**. |
| `Click="OnSave"` | `Context.Handlers` — the code-behind registry | You want a named handler registry. An unregistered name is a load-time error. |

An empty event attribute is not an error; the element simply has no
command.

> **If you know XAML:** `Click="{{.Save}}"` is `Command="{Binding Save}"`
> without `ICommand`, `RelayCommand`, or a `CommandParameter`.
> `CanExecute` exists too — `gooey.NewCommand(save).When(dirty)` — and
> the property graph stands in for `CanExecuteChanged`, so nothing is
> ever invalidated by hand. See [Beyond the basics](#beyond-the-basics).

## Step 2: Declare gestures in markup

`<KeyBinding>` is a non-visual element. It is never measured and never
painted; it attaches to whichever element encloses it.

```xml
<KeyBinding Gesture="q" Command="{{.Quit}}"/>
<KeyBinding Gesture="ctrl+c" Command="{{.Quit}}"/>
```

`Gesture` is zero or more `+`-separated modifiers followed by a key.
Modifier order does not matter and matching is case-insensitive.

| Part | Accepted spellings |
|---|---|
| Modifiers | `ctrl` / `control` / `c`, `alt` / `meta` / `option`, `shift` |
| Named keys | `enter`, `tab`, `esc`, `backspace`, `delete`, `up`, `down`, `left`, `right`, `home`, `end`, `pageup`, `pagedown`, `space` |
| Characters | any single rune: `j`, `q`, `/` |
| The `+` key | spell it out: `alt++` |

Three normalizations reflect what terminals actually send: `shift` on a
printable character folds into the rune (`shift+j` matches `J`, and the
shift modifier is dropped), `ctrl+<letter>` lowercases the letter
because control bytes decode to the lowercase rune, and `ctrl+@` becomes
`ctrl+space` because `0x00` is the byte for both.

A ctrl gesture the decoder cannot produce is refused at load time rather
than silently never firing: `ctrl` reaches only `@`–`_` and `a`–`z`, and
`ctrl+h`, `ctrl+i`, `ctrl+j`, `ctrl+m` and `ctrl+[` are already
backspace, tab, enter, enter and esc. See
[the keybindings how-to](howto/howto-keybindings.md) for the whole rule.

## Step 3: Scope a binding to a pane

This is the payoff. Give each pane its own `s` binding by declaring it
**inside** that pane:

```xml
<Grid Grid.Row="1" Cols="1*,1*">
  <Border Grid.Col="0" Title="left pane" Style="panel">
    <VStack Gap="1">
      <Button Content="left A" Click="{{.LeftA}}"/>
      <Button Content="left B" Click="{{.LeftB}}"/>
    </VStack>
    <KeyBinding Gesture="s" Command="{{.LeftScoped}}"/>
  </Border>

  <Border Grid.Col="1" Title="right pane" Style="panel">
    <VStack Gap="1">
      <Button Content="right A" Click="{{.RightA}}"/>
      <Checkbox Checked="{{.Loud}}" Label="loud mode" Style="accent"/>
    </VStack>
    <KeyBinding Gesture="s" Command="{{.RightScoped}}"/>
  </Border>
</Grid>
```

Run it and press `s` — focus starts on the first focus stop, `left A`:

![Pressing s with focus in the left pane runs the left pane's command](media/04-scoped-left.png)

Now press `tab` three times to move focus into the right pane, and press
`s` again:

![Pressing s with focus in the right pane runs the right pane's command](media/04-scoped-right.png)

Same key, different command. Nothing arbitrates between them.

### How dispatch decides

A key event walks a single path: start at the **focused component**, then
each ancestor up to the root. At every level, the KeyBindings attached
there are matched first, then any attachment key handlers (type-ahead and
friends), then that component's own key handler. An ancestor's handler
sees the keys its focused descendants did not consume. The first handler
to return true stops the walk. After the walk, mnemonics get the
leftovers, and only then do tab and unclaimed arrows move focus.

Before that walk there is a **tunnelling** pass in the other direction:
every ancestor from the root down to the focused component that
implements `gooey.PreviewKeyHandler` is offered the event, and the first
to take it ends the dispatch entirely. That is the parent-veto phase —
a modal scrim swallowing what is aimed at the layer beneath it — and
nothing uses it unless a component opts in, so it changes nothing about
the pages above.

So a binding fires only while the focused component's path to the root
passes through the element it was declared on. That gives you three
useful tiers for free:

- **Global** — declared on the root element. Every path reaches it.
- **Pane-scoped** — declared on a pane's `Border`, as above.
- **Component-local** — a component's own `HandleKey`, which sees keys while it
  or a descendant has focus (tutorial 6).

> **Remember from tutorial 1:** if a page has *no* focus stops, dispatch
> starts at the root, and only root-attached bindings can ever fire.

## Step 4: Move focus

Focus is framework-owned. The `FocusManager` is built from the same tree
walk that builds the Composer, focuses the first focus stop, and moves on
unconsumed keys:

- `tab` / `shift+tab` cycle through focus stops in tree order, wrapping,
  skipping anything inside a Collapsed subtree.
- Unconsumed **arrow keys** move focus spatially — the nearest focus stop
  whose center lies in that direction, preferring targets roughly in line
  with the current one. When nothing lies that way it falls back to tree
  order, so a direction is never a dead end.
- A **mouse press** focuses the nearest focusable component at or above the
  hit. Failing that it descends, which is what makes clicking a pane's
  border or title focus the pane.

![Tab moving focus between the four focus stops, then an arrow key](media/04-focus.gif)

The order in which these are tried is what makes arrow-driven components
possible: navigation runs only in the **unconsumed tail**. A component that
handles `left`/`right` itself keeps them; the framework never sees them.

### Focus damage is free

Watch the highlight in the GIF: exactly two components change. `FocusState`
keeps the focused flag in a source property, so a component that reads
`IsFocused()` while painting picks up focus changes as ordinary damage.
Moving focus repaints the component losing it and the component gaining it, and
nothing else. There is no focus-specific redraw path in the framework.

## Step 5: Add a checkbox and feel the graph

`Checkbox` is a built-in: a focus stop rendering `[x] label`, toggled by
space, enter, or a click. The example registers nothing for it — the page
supplies a `bool` property and that is the whole wiring.

```xml
<Checkbox Checked="{{.Loud}}" Label="loud mode" Style="accent"/>
```

`Checked` binds the property **two-way**, in the only sense gooey has:
`Render` reads the handle and the toggle `Set`s it, so the viewmodel and
the component are looking at the same property rather than at copies kept
in sync. There is no two-way binding *syntax* — there is one handle, read
by one and written by the other. [Tutorial 6](06-custom-components.md)
builds a component with exactly this shape from scratch.

Make the status line depend on it:

```go
status := prop.NewComputed(func() string {
	s := "last: " + last.Get()
	if loud.Get() {
		return strings.ToUpper(s)
	}
	return s
})
```

Tab to the checkbox and press space. The status line changes case
immediately, and no command anywhere touched it — the checkbox `Set` a
property, the computed that read it went dirty, and the one component bound
to that computed repainted. This is the same mechanism from tutorial 3,
now driven by input.

## Step 6: Use the mouse

Click a button. Hover over one. Both already work: the App turns on
pointer reporting for you — button events, any-motion tracking so hover
works with no button held, and the SGR extended encoding, the only one
that survives past column 223 and distinguishes press from release.
Teardown disables it unconditionally, so not even a crash leaves your
terminal in tracking mode.

A program that would rather not receive motion reports declines them:

```go
app := gooey.NewApp(content, gooey.WithoutMouse())
```

See [how-to: handle mouse input](howto/howto-mouse.md) for hover,
implicit capture, and click synthesis.

## What you learned

- A command is `func()`; event attributes bind one from the viewmodel
  (`{{.Save}}`) or resolve one by name from a handler registry.
- `<KeyBinding>` attaches to its enclosing element, and dispatch walks
  focused-component-to-root — which is what scopes it.
- Focus is framework-owned: tab cycles in tree order, unconsumed arrows
  navigate spatially, and a press focuses what it hit.
- Components that consume a key stop it from reaching navigation.
- Focus and hover are source properties, so focus movement repaints
  exactly two components.
- Mouse support is one call, and it cleans up after itself.

## Beyond the basics

Everything below landed in [PR #86](https://github.com/WonderForgeLabs/gooey/pull/86) (Epic [#31](https://github.com/WonderForgeLabs/gooey/issues/31)).

- **Conditional commands.** `gooey.NewCommand(save).When(dirty)` attaches
  a `CanExecute` condition that is an ordinary bool property. A Button
  bound to it paints dim and refuses activation while the condition is
  false, and a KeyBinding whose command is disabled lets the gesture keep
  bubbling. Markup is unchanged — the binding resolves the richer command
  transparently.
- **Tunnelling.** `PreviewKeyHandler` / `PreviewMouseHandler` see events
  on the way down, root first, and can veto them.
- **Mouse capture.** A press captures automatically for the length of the
  gesture; `FocusManager.CaptureMouse` / `ReleaseCapture` take it
  explicitly for a drag that must outlive one press.
- **Editing.** `TextBox` does mid-string editing: word-wise caret
  movement with ctrl, shift-selection, cut/copy/paste through a
  process-local kill buffer, drag-to-select and double-click-to-select.
  See the [markup reference](../markup-reference.md#textbox) for the full
  key table.

`TextBox` selection is progressive, the convention every text field
shares: a double click selects the word, a triple selects the line.

## Still missing

- Any selection gesture beyond a line — no paragraph or document
  selection, and no rectangular selection.
- System-clipboard integration **inside `TextBox`**: cut and copy stay in
  the process-local kill buffer. The mechanism exists —
  `Screen.SetClipboard` writes OSC 52, and the wysiwyg editor uses it —
  but the text field is not wired to it.

OSC 52 is write-only on purpose rather than by omission:
`term.ClipboardCaveat` explains what a terminal will and will not
acknowledge, and reads are refused by most of them for good reasons.

## Next steps

- **[Tutorial 5: Build reusable controls](05-usercontrols.md)**
- How-to: [key bindings and gestures](howto/howto-keybindings.md) ·
  [mouse input](howto/howto-mouse.md)
- Concept: [input routing](concepts/input-routing.md)
