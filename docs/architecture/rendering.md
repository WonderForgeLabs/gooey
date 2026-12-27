# Rendering

How a frame becomes bytes on the terminal: cells and their styles, the ANSI
that shows them, and pictures. It knows nothing of components. What a frame
holds is decided one layer up, by [the Composer](composition.md#the-composer).

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **render** | Foundations | `render`, `internal/clusterseam` | `github.com/rivo/uniseg` | graphics, term, core, components, markup, pack logic, paint, paint/shapes, control, serve, grpc, mcp, hosts/player, programs |
| **graphics** | Foundations | `graphics`, `graphics/internal/encoderfixture` | render, `golang.org/x/image` | core, components, paint/shapes, hosts/player, programs |

<!-- /arch:card -->

<!-- c4:nav -->
**C4 level 4, code**: [Architecture](../architecture.md) › [What runs](containers.md) › [Inside a gooey program](framework.md) › Rendering
<!-- /c4:nav -->

```mermaid
%% c4: code
flowchart LR
  composition["Layout and the Composer<br/>[Component: package gooey]<br/>Calls each dirty component's Render"]:::component

  subgraph rendering["Rendering [Component: render, graphics]"]
    cells["render.Buffer<br/>[Type]<br/>The cell plane"]:::code
    places["graphics.Placement<br/>[Type]<br/>The pixel plane: a picture, and where"]:::code
    half["graphics.DrawHalfblock<br/>[Function]<br/>A picture in cells"]:::code
    flusher["render.Flusher<br/>[Type]<br/>Sends the cells that differ"]:::code
    encoder["graphics.Encoder<br/>[Interface]<br/>kitty, sixel or iTerm2"]:::code
  end

  tty["Terminal<br/>[Software System]"]:::external

  composition -->|"Text, borders, colors"| cells
  composition -->|"Frame.Place, a picture"| places
  composition -->|"With no pixel protocol"| half
  half -->|"Two pixels to a cell"| cells
  cells -->|"The finished frame"| flusher
  places -->|"New, moved or gone"| encoder
  flusher -->|"Writes [ANSI]"| tty
  encoder -->|"Writes [its protocol]"| tty

  click composition "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/composition.md"
  click cells "https://github.com/WonderForgeLabs/gooey/blob/main/render/cell.go"
  click places "https://github.com/WonderForgeLabs/gooey/blob/main/graphics/graphics.go"
  click half "https://github.com/WonderForgeLabs/gooey/blob/main/graphics/halfblock.go"
  click flusher "https://github.com/WonderForgeLabs/gooey/blob/main/render/flush.go"
  click encoder "https://github.com/WonderForgeLabs/gooey/blob/main/graphics/graphics.go"
  class rendering boundary
  classDef external fill:#6b7280,stroke:#4b5563,color:#ffffff
  classDef component fill:#85bbf0,stroke:#4a8fd0,color:#000000
  classDef code fill:#dbeafe,stroke:#85bbf0,color:#000000
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [Layout and the Composer](composition.md) · [render.Buffer](../../render/cell.go) · [graphics.Placement](../../graphics/graphics.go) · [graphics.DrawHalfblock](../../graphics/halfblock.go) · [render.Flusher](../../render/flush.go) · [graphics.Encoder](../../graphics/graphics.go)
<!-- /c4:links -->

## The two rendering planes

The founding question of the POC was "are there N rendering modes —
ansi, sixel, kitty, ...?" The answer, now baked into the package layout,
is no: **there is one cell renderer and N graphics protocols**, and they
are different planes, not alternative backends.

### The cell plane

Everything a component tree normally is — text, borders, stacks, styling —
renders into the cell plane: `render.Buffer`, a W×H grid of styled
character cells.

```go
type Cell struct {
    Rune    rune
    Cluster string // the whole grapheme cluster when it is more than one rune; usually empty
    Style   Style
}

// Buffer is a W×H grid of cells — one frame of the cell plane.
type Buffer struct {
    W, H  int
    Cells []Cell

    cx0, cy0, cx1, cy1 int // the clip: what Set will accept
}
```

**Writes are clipped to the painting component.** The Composer brackets
every `Render` with `Buffer.Clip`/`Unclip` — the same place it installs
the graphics sink, and for the same reason: both answer "which component
is painting right now". A write outside that rect is dropped.

This is not a rendering nicety, it is a correctness rule, because of how
damage tracking works. Cells beyond a component's rect belong to
neighbours whose paint nodes did not invalidate, so those cells are
*clean* and nothing will ever repaint over a stray write. It survives
until something unrelated dirties the victim — seen from the far end as
"stray characters in a pane that never fixes itself".

It covers every `Render`, on the Composer's path (and so every `App`'s)
and on the one-shot `gooey.Compose` path
([#493](https://github.com/WonderForgeLabs/gooey/issues/493)). It is
unconditional rather than opt-in because it is free: the clip is
kept inside the buffer by `Clip`, so `Set` tests the clip *instead of*
the buffer rather than as well as it — the same four comparisons that
already bounded every write. `Clip` intersects rather than replaces, so
nesting can only narrow and a component cannot widen its way out.

`Frame.Place` clips the pixel plane against the same rect, cropping a
partly-visible image rather than dropping it. Clipping text but not
pictures would be worse than no clipping at all: a sixel or kitty image
is composited by the terminal, so no cell-plane check can catch one that
overhangs, and the gap would only show up once a component with an image
overflowed. See `docs/specs/2026-08-25-clipping.md`.

`render.Style` carries 24-bit `Fg`/`Bg` colors (zero value means
"terminal default") plus bold/dim/underline/reverse. `render.Flush` walks
the buffer and emits ANSI: a cursor-home, then rows of runes with an SGR
sequence emitted only when the style changes between cells. This path is
universal — every terminal that can run a TUI can run it.

Color *depth* is a property of the wire, not of the buffer. The buffer
always holds 24-bit colors; quantization happens once, on the way out,
so every flush entry point takes a `render.ColorDepth` — `Flush(w, b,
depth)`, `FlushCells`, `Flusher.Encode`, and `Frame.Depth()` for the
rare component that wants to preview the answer itself (ColorPicker).
`TrueColor` emits `38;2;r;g;b`, `Color256` maps to the xterm-256 palette,
`Color16` to the eight ANSI colors and their bright variants. `TrueColor`
is the zero value, so an undetected terminal behaves exactly as it did
before depth existed.

### Damage reaches the wire: `render.Flusher`

`render.Flush` writes every cell, every time. That is right for a
screenshot and wrong for an interactive app, so the run loop uses
`render.Flusher` instead: it remembers the buffer the terminal is
currently showing and emits only the spans where the next buffer differs.

Per row it finds runs of changed cells, extends a run across gaps of up
to four unchanged cells (jumping the cursor costs six to nine bytes;
crossing a cell costs one), emits a cursor-position escape and the run,
and carries SGR state across the whole flush — style survives a cursor
move, so a diff that jumps around the screen pays for a style change only
when the style actually changes. A frame where nothing changed emits
**nothing at all**, not even the synchronized-output bracket.

The diff is *cell-level truth*, not a replay of the paint-node damage.
Components overpaint each other, containers deliberately do not clear
their bounds, and a leaf's pre-clear touches cells no damage counter
knows about — comparing buffers catches all of it. Correctness therefore
never depends on the damage count; the count only has to be right for the
byte total to be small.

Three things force a full frame, because in each the terminal is showing
something the Flusher did not put there: the first frame, a resize (the
previous buffer describes a screen that no longer exists), and an
explicit `Invalidate` — which `App` calls after re-acquiring the terminal,
since the alternate screen comes back blank.

What it buys, on an 80×24 screen (`Composer.FlushBytes`):

| frame | components repainted | bytes written | full repaint would be |
|---|---|---|---|
| first | 19 | 2784 | 2784 |
| idle | 0 | **0** | 2784 |
| a gauge ticks | 1 | 49 | 2784 |
| a keystroke in a text box | 1 | 34 | 2784 |
| focus moves | 2 | 53 | 2792 |

Because the wire now holds *differences*, it no longer holds the screen:
changing `n=2` to `n=3` puts a single `3` on it. Anything that used to
grep the byte stream for what the app is showing has to reconstruct the
screen first, which is what `render.Screen` is for — a terminal model you
can hand to `Flush` or feed from a pty, and the audit that replaying the
emitted bytes reproduces the buffer. The flush and the per-node
placement damage below landed as one change
([PR #85](https://github.com/WonderForgeLabs/gooey/pull/85), epic
[#21](https://github.com/WonderForgeLabs/gooey/issues/21)), which is
where the argument for cell-level truth over replayed damage lives.

### The pixel plane

Pixel content — the `Image` component, a future canvas or chart — is the
only thing that varies by terminal, and it does not go through the cell
buffer at all. It rides a second plane that the terminal itself
composites over the cells, spoken through one of three protocols, each a
small implementation of `graphics.Encoder`:

```go
// Encoder emits a pixel image at the current cursor position, sized to
// cols×rows terminal cells (cellW×cellH is the cell size in pixels).
type Encoder interface {
    Name() string
    Encode(out *[]byte, img image.Image, cols, rows, cellW, cellH int) error
}
```

- `graphics.Kitty` — Kitty graphics protocol: PNG, base64, chunked APC
  `_G` sequences (kitty, Ghostty, WezTerm).
- `graphics.Sixel` — DEC sixel (DCS `q`), 256 color registers chosen
  from the image rather than from a fixed grid: lossless for anything
  with ≤256 distinct sixel-space colors (which is every piece of
  interface chrome ever drawn), a median cut above that. "Distinct" is
  counted in sixel's own 101-level space, not in 24-bit RGB (xterm,
  foot, Windows Terminal ≥1.22, VTE ≥0.76, Konsole, mlterm).
- `graphics.ITerm2` — OSC 1337 inline images (iTerm2, WezTerm, mintty).

An encoder that names a cell rectangle and lets the terminal scale is a
few dozen lines — kitty is 53, iTerm2 21 — and adding a future protocol
of that shape means adding one more. Sixel is the exception at 260,
because carrying actual pixels means owning quantization too. Kitty
additionally implements `graphics.IDEncoder`,
which is how the incremental flush asks "can this protocol address a
placement after the fact?" — a type assertion, like every other
capability question here. Sixel implements the other one,
`graphics.OpaqueEncoder`: its wire carries no alpha, so it discards a
translucent pixel rather than dimming it, and a caller that wants a
faint line has to draw a DIFFERENT PICTURE for it rather than trust the
wire. `apps/wysiwyg`'s panel hairline is the consumer
([#254](https://github.com/WonderForgeLabs/gooey/issues/254)); the
decision record, including what a drawing owes the caller once it
branches on this, is `docs/specs/2026-09-09-alpha-less-encoders.md`.

The fourth mode, halfblock, is deliberately *not* an `Encoder`. It is
the universal fallback that degrades pixel content back into the cell
plane: `graphics.DrawHalfblock` scales the image to `cols × rows*2`
pixels and writes each cell as `▀` with the top pixel as 24-bit
foreground and the bottom pixel as background — two pixels per cell,
works everywhere. Nothing is emitted beside the cells; the image simply
becomes cells. This asymmetry is why `Frame.Graphics == nil` means
"degrade during the render walk" rather than "skip images".

### How the planes meet: the Frame

The component tree never knows which protocol is active. `gooey.Frame`
holds both planes, and a component records pixel content the same way it
writes runes — during `Render`:

```go
func (im *Image) Render(f *gooey.Frame) {
    r := im.Bounds()
    if f.Graphics != nil && f.CellW > 0 && f.CellH > 0 {
        f.Place(graphics.Placement{Img: src, Col: r.X, Row: r.Y, Cols: r.W, Rows: r.H})
        return
    }
    graphics.DrawHalfblock(f.Cells, src, r.X, r.Y, r.W, r.H)
}
```

All three conditions are load-bearing, and the third is the one that
looks redundant. An encoder scales to `cols*CellW × rows*CellH`, so a
zero in either metric asks it for an image of zero pixels — over cells
that halfblock never got to paint, because the placement branch already
returned. The region goes blank with no error on any surface. `CellW`
and `CellH` are independently fatal for the same reason, which is why
the guard names both rather than standing in one for the other. This is
also the rule `buttonchrome.go`, `colorpicker.go` and the wysiwyg
`panel` follow ([#251](https://github.com/WonderForgeLabs/gooey/issues/251),
applied in [PR #257](https://github.com/WonderForgeLabs/gooey/pull/257)).

`Place` is a method rather than an appendable field because a placement
has an **owner**. Under the Composer only dirty components re-render, so
a list rebuilt from scratch each frame would lose the images of every
component that did not repaint. The Composer installs a sink around each
paint node, so each placement is filed under the component that recorded
it — and the pixel plane gets the same per-component damage rule as the
cell plane.

### Damage on the pixel plane

Cells have it easy: the buffer is retained, so the flush compares what is
against what was. Placements have no such buffer, so the Composer *is*
the retained store for them, keyed by paint node. Everything else is a
diff between two lists per node:

| what changed | the frame does |
|---|---|
| same image, same rectangle | nothing goes on the wire |
| same image, new rectangle | a **move** |
| different image, or a new slot | a **transmission** |
| the slot is gone — turned `Hidden`, painted fewer images, or left the tree in a `Dynamic` re-sync | a **removal** |

Removal is where the protocols stop agreeing, and the split is the
`graphics.IDEncoder` interface:

- **Kitty** has placement identity. An image transmitted with `i=ID`
  stays in the terminal's store, so a move costs one control sequence
  (`a=d,d=i` then `a=p`) instead of a PNG, and a removal is `a=d,d=I`.
  The two delete forms are a case distinction, not a spelling: lowercase
  `d=i` drops the placements and keeps the pixels (right for a move),
  uppercase `d=I` frees the data too (right for something that vanished,
  or the terminal accumulates every picture the session ever showed).
- **Sixel and iTerm2** write pixels into the cell grid and then forget
  them. There is no delete, so a vanished image is erased by repainting
  the cells it covered — `render.Flusher.Damage` forces exactly those
  cells back onto the wire from the retained buffer, which has held the
  correct content all along. The rule runs the other way too: any cell
  the flush re-sends erases part of an image sitting on it, so a
  surviving placement intersecting the flush's touched spans is re-sent.

A full frame re-sends every placement for every protocol: after a resize
or a terminal hand-off, nothing on screen survived, images included.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-12-24 | [Cutting text between whole characters is one place's job](../specs/2026-12-24-cluster-windowing.md) | Built |  |
| 2026-09-09 | [An encoder says that it has no transparency, and the drawing is then another one](../specs/2026-09-09-alpha-less-encoders.md) | Built |  |
| 2026-08-27 | [A column of the buffer is a column of the terminal](../specs/2026-08-27-display-width.md) | Built | [Changed later](../specs/2026-12-24-cluster-windowing.md). |
| 2026-08-25 | [A component cannot paint outside its own rectangle](../specs/2026-08-25-clipping.md) | Built |  |
| 2026-08-10 | [The flush sends the cells that differ, and the Composer owns each picture's place](../specs/2026-08-10-rendering-2.md) | Built |  |

<!-- /arch:records -->
