# Images and drawing

Where a picture comes from, before a component shows it: image files, SVG,
and shapes that a page draws. How pixels reach a terminal is on
[Rendering](rendering.md).

<!-- arch:card -->

| Part | Layer | Folders | May import | May be imported by |
|---|---|---|---|---|
| **imaging** | Foundations | `imaging` | `golang.org/x/image` | components, markup, imagefmt/svg, control, grpc, mcp, hosts/player, programs |
| **imagefmt/svg** | Services | `imagefmt/svg` | imaging, `github.com/srwiley` | programs |
| **paint** | Services | `paint` | render, `github.com/fogleman/gg` | paint/shapes, programs |
| **paint/shapes** | Services | `paint/shapes` | core, graphics, markup, paint, render, `github.com/fogleman/gg` | programs |

<!-- /arch:card -->

<!-- c4:nav -->
**C4 level 4, code**: [Architecture](../architecture.md) › [What runs](containers.md) › [Inside a gooey program](framework.md) › Images and drawing
<!-- /c4:nav -->

```mermaid
%% c4: code
flowchart TB
  subgraph files["Images and drawing [Component: imaging, paint]"]
    load["imaging.Load<br/>[Function]<br/>Reads a file from the page's own fs.FS"]:::code
    format["imaging.Format<br/>[Type]<br/>Says yes or no to the first bytes: png, jpeg, gif, bmp, ico"]:::code
    svg["imagefmt/svg<br/>[Module]<br/>One format more, when the app imports it"]:::code
    shape["shapes.Shape, shapes.Figure<br/>[Types]<br/>Drawn shapes as elements of a page"]:::code
    canvas["paint.Canvas<br/>[Function]<br/>A canvas of fogleman/gg, sized in cells"]:::code
  end

  markup["Markup<br/>[Component: package markup]"]:::component
  components["Built-in components<br/>[Component: package components]<br/>Image, and others that take a picture"]:::component
  rendering["Rendering<br/>[Component: render, graphics]"]:::component

  markup -->|"Loads the file that an attribute names"| load
  markup -->|"Hands them an image.Image"| components
  load -->|"Tries each"| format
  svg -->|"Registers itself as"| format
  shape -->|"Draws on"| canvas
  components -->|"Place it"| rendering
  shape -->|"Places what it drew"| rendering

  click load "https://github.com/WonderForgeLabs/gooey/blob/main/imaging/imaging.go"
  click format "https://github.com/WonderForgeLabs/gooey/blob/main/imaging/imaging.go"
  click svg "https://github.com/WonderForgeLabs/gooey/tree/main/imagefmt/svg"
  click shape "https://github.com/WonderForgeLabs/gooey/blob/main/paint/shapes/shapes.go"
  click canvas "https://github.com/WonderForgeLabs/gooey/blob/main/paint/paint.go"
  click markup "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/markup.md"
  click components "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/components.md"
  click rendering "https://github.com/WonderForgeLabs/gooey/blob/main/docs/architecture/rendering.md"
  class files boundary
  classDef component fill:#85bbf0,stroke:#4a8fd0,color:#000000
  classDef code fill:#dbeafe,stroke:#85bbf0,color:#000000
  classDef boundary fill:none,stroke:#6b7280,stroke-dasharray:5 5
```

<!-- c4:links -->
Click an underlined box, or open it here: [imaging.Load](../../imaging/imaging.go) · [imaging.Format](../../imaging/imaging.go) · [imagefmt/svg](../../imagefmt/svg) · [shapes.Shape, shapes.Figure](../../paint/shapes/shapes.go) · [paint.Canvas](../../paint/paint.go) · [Markup](markup.md) · [Built-in components](components.md) · [Rendering](rendering.md)
<!-- /c4:links -->

## Decoding is a table

A component takes a decoded `image.Image` and never sees a file.
`imaging.Load` reads from an `fs.FS`, the same way a page is loaded, so
pictures ship with the markup.

- **The content decides the format**, not the name. Each format says yes or
  no to the first bytes.
- **A format is one import away.** The core has those whose decoders cost
  nothing. SVG needs a rasterizer, so it is a module that registers itself:
  `import _ "github.com/WonderForgeLabs/gooey/imagefmt/svg"`.
- **An animated GIF gives its first frame.** Playing one is a component's
  work.

**From outside, there is a limit.** A small file can decode to a huge
picture. `imaging.DecodeLimited` looks at the size of the file, then at the
size the header claims, and only then decodes. The control plane and
the player's packs use it. The control plane decodes on the UI goroutine,
where one client's picture would stop everybody.

## SVG at the size it is shown

`imaging.Load` draws an SVG at the size the document names, and the pixel
plane scales it. That is wrong for an icon, which would blur. `svg.Icons`
draws it at the size asked for, puts the color in before drawing, and keeps
the result for each path and color, because it is called while painting.

## Drawing

`paint` does not wrap its 2D library, `fogleman/gg`: an app draws with `gg`
itself. `paint` has only what `gg` can't know:

- a canvas measured in *cells*, in the pixels those cells have;
- colors that are the same in a style and in a brush;
- `Ring`, which cuts a frame into the four sides around its content. A
  picture is drawn over the cells, so a whole frame would hide the text in
  it;
- `Stroke.Fallback`, the color a stroke has where there are no pixels.

`paint/shapes` lets a page draw with no Go: `<Rectangle>`, `<Ellipse>`,
`<Line>` and `<Polyline>` in a `<Figure>`. A figure is one canvas and one
paint node, so its shapes make one picture and repaint together.

Both are modules of their own. The root can't import them, so no built-in
element draws shapes: the app registers them in
`markup.Context.Components`. That also means `markup` does not check their
attributes, and `shapes` checks its own when the page loads.

## How to use them

[Images](../learn/howto/howto-images.md),
[Drawing your own](../learn/howto/howto-custom-draw.md), and
`paint/cmd/plates`, which draws three pages of figures from markup.

## Design records

<!-- arch:records -->

| From | Decided | Status | |
|---|---|---|---|
| 2026-08-10 | [Formats register by their first bytes, and SVG is a module of its own](../specs/2026-08-10-image-formats.md) | Built |  |

<!-- /arch:records -->
