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

```mermaid
flowchart LR
  file["an image file,<br/>from the page's own fs.FS"] --> sniff["imaging: which format do<br/>the first bytes say?"]
  sniff --> core["png, jpeg, gif, bmp, ico"]
  sniff --> svg["svg, when the app imports imagefmt/svg"]
  core --> img["image.Image"]
  svg --> img
  figure["a Figure in markup"] --> shapes["paint/shapes"]
  shapes --> gg["a canvas of fogleman/gg,<br/>sized in cells"]
  gg --> img
  img --> show["Image, or a component's own placement"]
```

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
