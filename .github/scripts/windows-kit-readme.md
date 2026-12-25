# gooey on Windows

Keep the files of this folder together. A page refuses a module file whose
checksum isn't the one that the page names.

Double-click a page and pick **Web** or **Console**. In the Web window, the
**Native controls** switch at the bottom, or F9, changes between a page's own
drawing and buttons and boxes like a Windows program's. What you typed and
picked stays. Windows Terminal draws pictures as sixel; an older console
window draws them as blocks.

`stocks` and `folder` want something from this computer, and a page can't
take that by itself. The first time you open one, gooey shows what it wants
and asks. It remembers a yes until the page wants something else or its
module changes. `gooey.exe settings --forget-access` takes every yes back.

| Page | What it shows |
| --- | --- |
| `stocks` | buy low, sell high with play money, real prices from CoinGecko |
| `pictures` | pictures and see-through colors |
| `folder` | what is in this folder, read by a module you allow |
| `quest`, `pizza`, `colors`, `signup`, `files` | a story, a form, color pickers, checks, menus |
| `budget`, `diner`, `trip`, `secret` | pages that use the module files beside them |
| `page`, `sandbox` | what modules can do, and what happens when one misbehaves |
| `hello` | a small page with a few controls |
| `tampered` | refuses to run: its module isn't the one it names |

No page here needs a server. A page that downloads its module isn't in this
folder yet, because gooey's modules aren't published on GitHub yet.
