// The Web engine's page: it draws the running app's gooey.view.v0 tree
// and sends the window's input to the host
// (docs/specs/2026-12-21-gooey-web-engine.md, Surfaces 2 and 3).
//
// The page draws the cells and pictures the app drew (the message's
// `screen`), so a document looks here as it does in a terminal: its
// layers, its menus, its hidden parts. Over them lies the tree, invisible:
// it gives a screen reader the parts and the pointer its shape.
//
// Where the document asks for `Render="desktop"`, the page draws the tree's
// buttons, boxes and frames as a desktop's over their own cells, and the text
// in a desktop's font (`Desk`). The cells stay under them, unseen, and stay
// the truth: a part whose cells are not what it says is left as its cells.
//
// A page with controls also gets a bar at the window's lower edge, with a
// switch between the two. The app runs on: the host answers with the same
// tree, to be drawn the other way.
//
// The page keeps no state of the app's: no editing, no focus. Every key and
// every move of the mouse goes to the host; the next message shows what
// Gooey did. It is one module because build.sh inlines only this
// file's output; the tests import it and call `mount` with a DOM shim.

export interface Bounds { x: number; y: number; w: number; h: number }
export interface Style {
  fg?: string; bg?: string; bold?: boolean; dim?: boolean;
  underline?: boolean; reverse?: boolean;
}
export interface TreeNode {
  id?: string; name?: string; role?: string; label?: string; value?: unknown;
  states?: { disabled?: boolean; checked?: boolean; selected?: boolean; busy?: boolean; invalid?: string };
  hints?: Record<string, unknown>;
  focused?: boolean; hovered?: boolean;
  bounds?: Bounds; caret?: number; selection?: [number, number];
  style?: Style; covered?: boolean; children?: TreeNode[];
}
// A stretch of one row's cells in one style: text t from column x, w wide.
export interface Span { x: number; w: number; t: string; s?: number }
export interface Picture { bounds: Bounds; src: string }
// What the app has drawn: its cells, and the pictures over them.
export interface Screen { styles: Style[]; rows: Span[][]; images?: Picture[] }
export interface TreeMessage {
  v: number; rev: number; cols: number; rows: number; title?: string;
  // "desktop": draw the tree's controls as a desktop's, over the cells.
  render?: string;
  root: TreeNode; screen: Screen;
}
export interface PickerRequest { file: string; engines: string[] }
export interface AskRequest { file: string; lines: string[] }

// The height of the window's own bar, its line included, and the key that
// is its switch's. Gooey has no name for a function key (input/key.go), so
// no document can have bound it.
const BAR = 32, BAR_KEY = "F9";

const CSS = `
:root {
  color-scheme: light dark;
  --bg: #f6f7f9; --surface: #ffffff; --ink: #1f2430; --muted: #646b7a;
  --line: #d8dce4; --accent: #2f6b8f; --on-accent: #ffffff; --focus: #d98b1c;
  --sel: #bcd6e6; --track: #e3e6ec;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #14171d; --surface: #1d2129; --ink: #e4e7ee; --muted: #959cab;
    --line: #333946; --accent: #6fb0d6; --on-accent: #0f1a22; --focus: #f0b04a;
    --sel: #2f4d60; --track: #2a303b;
  }
}
* { box-sizing: border-box; }
html, body { margin: 0; background: var(--bg); color: var(--ink); }
body { font: 15px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif; }
#app { min-height: 100vh; outline: none; }
/* A document is drawn on a terminal's dark ground in either color scheme:
   its colors were chosen on one, and an unset color means the terminal's. */
#app.live { --term-ink: #cccccc; --term-bright: #f2f2f2; --term-bg: #0c0c0c; background: var(--term-bg); color: var(--term-ink); height: 100vh; overflow: hidden; }
#app.live.barred { height: calc(100vh - ${BAR}px); min-height: 0; }
/* The window's own bar, under the app and never over it. */
#bar { display: none; height: ${BAR}px; padding: 0 12px; align-items: center; justify-content: flex-end; user-select: none;
  background: #252a33; border-top: 1px solid #3a4150; font: 13px/1 system-ui, -apple-system, "Segoe UI", sans-serif; }
#app.barred + #bar { display: flex; }
#bar button { display: flex; align-items: center; gap: 8px; height: 24px; padding: 0 6px; border: 0; border-radius: 5px; background: none; color: #d5d9e2; font: inherit; cursor: pointer; }
#bar button:hover { background: #343b48; }
#bar i { position: relative; width: 30px; height: 16px; border-radius: 8px; border: 1.5px solid #8b93a3; }
#bar i::after { content: ""; position: absolute; left: 2px; top: 2px; width: 9px; height: 9px; border-radius: 50%; background: #aab1bf; }
#bar [aria-checked=true] i { border-color: #6cb6e8; background: #6cb6e8; }
#bar [aria-checked=true] i::after { left: auto; right: 2px; background: #0f1a22; }
#bar kbd { font: inherit; font-size: 11px; padding: 2px 5px; border: 1px solid #4a5263; border-radius: 4px; color: #aab1bf; }
#view.wait { padding: 20px 24px; }
#screen { position: relative; font: 15px/normal "Cascadia Mono", "Cascadia Code", Consolas, ui-monospace, "SF Mono", Menlo, "DejaVu Sans Mono", monospace;
  font-variant-ligatures: none; font-kerning: none; cursor: default; }
.row { position: absolute; left: 0; white-space: pre; }
.row span { position: absolute; top: 0; overflow: hidden; white-space: pre; }
.row span.wide { text-align: center; }
/* The desktop look: taller rows, a softer ground, and #desk over the cells. */
#app.live.desktop { --term-ink: #d5d9e2; --term-bright: #ffffff; --term-bg: #1a1d24; --ring: #6cb6e8; }
#app.desktop #screen { margin-left: 8px; }
#desk { position: absolute; inset: 0; pointer-events: none; user-select: none; }
#desk:empty { display: none; }
#desk div { position: absolute; }
#desk .t, #desk .face, #desk .opt { font: 16px "Segoe UI Variable Text", "Segoe UI", system-ui, -apple-system, "Noto Sans", sans-serif; white-space: pre; font-variant-numeric: tabular-nums; }
#desk .t.end { text-align: right; }
#desk .t.end span { position: relative; }
.frame { border: 1px solid var(--fg); border-radius: 8px; }
#desk .title span { background: var(--on); padding: 0 5px; margin-left: -5px; }
.face { display: flex; align-items: center; justify-content: center; color: var(--fg); border-radius: 5px;
  border: 1px solid color-mix(in srgb, var(--fg) 34%, var(--on)); background: var(--face, color-mix(in srgb, var(--fg) 13%, var(--on))); }
#desk .face, #desk .opt { line-height: 18px; padding-bottom: 2px; }
.face.over { background: color-mix(in srgb, var(--fg) 24%, var(--face, var(--on))); }
.pressing .face.over { background: color-mix(in srgb, var(--fg) 7%, var(--face, var(--on))); }
.off { opacity: 0.45; }
.ring { box-shadow: 0 0 0 1px var(--on), 0 0 0 3px var(--ring); }
.box { border: 1.5px solid color-mix(in srgb, var(--fg) 60%, var(--on)); border-radius: 4px; background: color-mix(in srgb, var(--fg) 6%, var(--on)); }
.box.on { border-color: var(--ring); background: var(--ring); }
.box.on::after { content: ""; position: absolute; left: 4.5px; top: 1px; width: 5px; height: 9px; border: solid #0f1a22; border-width: 0 2px 2px 0; transform: rotate(45deg); }
.box.over, .pill.over { border-color: var(--fg); }
.pill { border-radius: 10px; border: 1.5px solid color-mix(in srgb, var(--fg) 60%, var(--on)); background: color-mix(in srgb, var(--fg) 6%, var(--on)); }
.pill::after { content: ""; position: absolute; left: 3px; top: 50%; width: 11px; height: 11px; margin-top: -5.5px; border-radius: 50%; background: color-mix(in srgb, var(--fg) 75%, var(--on)); }
.pill.on { border-color: var(--ring); background: var(--ring); }
.pill.on::after { left: auto; right: 3px; background: #0f1a22; }
.choice { border-radius: 6px; border: 1px solid color-mix(in srgb, var(--fg) 26%, var(--on)); background: color-mix(in srgb, var(--fg) 7%, var(--on)); }
.opt { display: flex; align-items: center; justify-content: center; color: var(--fg); border-radius: 5px; }
.opt.on { background: color-mix(in srgb, var(--ring) 34%, var(--on)); color: var(--term-bright); font-weight: 600 !important; }
.field { border-radius: 4px; border: 1px solid color-mix(in srgb, var(--fg) 34%, var(--on)); overflow: hidden; border-bottom-color: color-mix(in srgb, var(--fg) 65%, var(--on)); background: var(--face, color-mix(in srgb, #000 28%, var(--on))); }
.field.focus { border-color: var(--ring); box-shadow: inset 0 -1px 0 var(--ring); }
.field.wrong { border-color: #f87171; }
.caret { width: 2px; background: var(--term-bright); animation: blink 1.1s steps(1) infinite; }
@keyframes blink { 50% { opacity: 0; } }
.track { border-radius: 5px; overflow: hidden; background: color-mix(in srgb, var(--fg) 20%, var(--on)); }
.track div { left: 0; top: 0; bottom: 0; border-radius: 5px; background: var(--fg); }
.picture { position: absolute; user-select: none; pointer-events: none; }
/* What an input method is composing, over the cells at the caret. */
#ime { position: absolute; width: 1px; margin: 0; padding: 0; border: 0; outline: 0; opacity: 0; pointer-events: none;
  font: inherit; color: var(--term-bright); background: var(--term-bg); }
#ime.composing { opacity: 1; }
/* The parts, for a screen reader: there, and not seen. */
#parts, #parts div { position: absolute; overflow: hidden; white-space: pre; }
#parts { inset: 0; color: transparent; user-select: none; pointer-events: none; }
.failure { margin-top: 10vh; }
.failure pre { margin: 0 0 14px; padding: 10px 12px; border-radius: 6px; background: var(--bg); border: 1px solid var(--line);
  font: 13px/1.5 ui-monospace, "SF Mono", Menlo, Consolas, monospace; white-space: pre-wrap; word-break: break-word; max-height: 50vh; overflow: auto; }
.failure .hint { margin: 0; color: var(--muted); font-size: 13px; }
.dialog { max-width: 440px; margin: 8vh auto 0; background: var(--surface); border: 1px solid var(--line);
  border-radius: 10px; padding: 22px 24px 18px; }
.dialog h1 { font-size: 17px; font-weight: 600; margin: 0 0 14px; word-break: break-all; }
.dialog fieldset { border: 0; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }
.dialog:focus { outline: none; }
.asking { max-width: 560px; }
.asking p { margin: 0 0 10px; }
.asking .hint { margin: 14px 0 0; color: var(--muted); font-size: 13px; }
.wants { margin: 0; padding: 0; list-style: none; max-height: 45vh; overflow: auto; }
.wants li { margin: 0 0 6px; padding: 8px 12px; border-radius: 6px; background: var(--bg); border: 1px solid var(--line);
  white-space: pre-wrap; word-break: break-word; }
.engine { display: flex; gap: 10px; align-items: baseline; padding: 8px 10px; border-radius: 6px; cursor: pointer; }
.engine:hover, .engine:has(input:checked) { background: var(--bg); }
.engine input { accent-color: var(--accent); }
.engine small { color: var(--muted); font-size: 13px; }
.always { display: flex; gap: 10px; align-items: center; margin: 14px 10px 0; color: var(--muted); }
.always input { accent-color: var(--accent); }
.actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 18px; }
.actions button { font: inherit; padding: 6px 16px; border-radius: 6px; border: 1px solid var(--line);
  background: var(--surface); color: var(--ink); cursor: pointer; }
.actions button.primary { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 500; }
button:focus-visible, input:focus-visible { outline: 2px solid var(--focus); outline-offset: 2px; }
`;

// Box-drawing characters, and the blocks that `block` draws as shapes.
const isLine = (c: number): boolean => c >= 0x2500 && c < 0x2580;
const isBlock = (c: number): boolean => c >= 0x2580 && c < 0x25a0;

// The width and height in the head of a PNG in a data: URL.
function pngSize(src: string): [number, number] | null {
  const head = src.slice("data:image/png;base64,".length, 22 + 32);
  if (head.length < 32) return null;
  const b = atob(head);
  const at = (i: number): number => [0, 1, 2, 3].reduce((n, k) => n * 256 + b.charCodeAt(i + k), 0);
  return at(16) > 0 && at(20) > 0 ? [at(16), at(20)] : null;
}

const NAMED: Record<string, string> = {
  Tab: "tab", Enter: "enter", Escape: "esc", Backspace: "backspace", Delete: "delete",
  ArrowUp: "up", ArrowDown: "down", ArrowLeft: "left", ArrowRight: "right",
  Home: "home", End: "end", PageUp: "pageup", PageDown: "pagedown",
};

// The key of a shortcut. On a layout of another script (Cyrillic, Greek,
// Hebrew) a key's character is no Latin letter, and input.ParseGesture
// refuses ctrl with one. So with ctrl it is the Latin letter of its place on
// the keyboard, as it is to a terminal and to the browser's own paste. With
// alt too it is AltGr's character (keyEvent).
function shortcutKey(e: { key: string; code?: string; ctrlKey: boolean; altKey: boolean }): string {
  const at = /^Key([A-Z])$/.exec(e.code ?? "")?.[1];
  return at && e.ctrlKey && !e.altKey && /^(?!\p{Script=Latin})\p{L}$/u.test(e.key) ? at.toLowerCase() : e.key;
}

// The input event a key press makes, in Gooey gesture syntax, or null for
// a key the page leaves alone: a bare modifier, Meta combinations the
// desktop owns, and every key Gooey has no gesture name for (the browser
// keeps F1-F12 and Insert; input.ParseGesture knows the named keys above).
export function keyEvent(e: {
  key: string; code?: string; ctrlKey: boolean; altKey: boolean; shiftKey: boolean; metaKey: boolean;
  getModifierState?: (m: string) => boolean;
}): object | null {
  const k = shortcutKey(e);
  if (["Shift", "Control", "Alt", "Meta", "AltGraph", "CapsLock", "Dead", "Process"].includes(k)) return null;
  if (e.metaKey) return null;
  const named = NAMED[k];
  if (named !== undefined) {
    const mods = (e.ctrlKey ? "ctrl+" : "") + (e.altKey ? "alt+" : "") + (e.shiftKey ? "shift+" : "");
    return { keys: { gestures: [mods + named] } };
  }
  if ([...k].length !== 1) return null;
  // AltGr (AltGraph state, or ctrl and alt together with a non-ASCII-alphanumeric key, on Windows and Linux) and Option on macOS
  // produce characters: they are text, not gestures. Only alt with an ASCII
  // letter or digit is a gesture.
  const altGr = e.getModifierState?.("AltGraph") === true || (e.ctrlKey && e.altKey && !/^[A-Za-z0-9]$/.test(k));
  if (altGr || (e.altKey && !/^[A-Za-z0-9]$/.test(k))) return { keys: { text: k } };
  if (e.ctrlKey || e.altKey) {
    // With ctrl a letter has no case, so its shift is a modifier of its own.
    // Any other character already is the shifted one.
    const shift = e.ctrlKey && e.shiftKey && /^[A-Za-z]$/.test(k);
    const name = k === " " ? "space" : e.altKey && e.shiftKey && !shift ? k : k.toLowerCase();
    return { keys: { gestures: [(e.ctrlKey ? "ctrl+" : "") + (e.altKey ? "alt+" : "") + (shift ? "shift+" : "") + name] } };
  }
  return { keys: { text: k } };
}

export function mount(win: Window & typeof globalThis): void {
  const doc = win.document;
  // After an error the page posts nothing; only closing the window ends it.
  let dead = false;
  const post = (msg: object): void => {
    if (dead) return;
    (win as unknown as { ipc: { postMessage(s: string): void } }).ipc.postMessage(JSON.stringify(msg));
  };

  const style = doc.createElement("style");
  style.textContent = CSS;
  doc.head.append(style);
  const app = doc.createElement("main");
  app.id = "app";
  app.tabIndex = 0;
  const view = doc.createElement("div");
  view.id = "view";
  app.append(view);
  const bar = doc.createElement("div");
  bar.id = "bar";
  doc.body.append(app, bar);
  app.focus();

  let mode: "tree" | "picker" | "ask" = "tree";

  const el = <K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string, ...kids: (Node | string)[]): HTMLElementTagNameMap[K] => {
    const e = doc.createElement(tag);
    if (cls) e.className = cls;
    e.append(...kids);
    return e;
  };

  view.className = "wait";
  view.append(el("div", "text", "Loading\u2026"));

  // The screen and its parts, made when the first tree comes.
  const screen = el("div");
  screen.id = "screen";
  const cells = el("div", "cells");
  cells.setAttribute("aria-hidden", "true");
  const pictures = el("div");
  pictures.setAttribute("aria-hidden", "true");
  const desk = el("div");
  desk.id = "desk";
  desk.setAttribute("aria-hidden", "true");
  const parts = el("div");
  parts.id = "parts";
  // An input method composes only in an element that can be edited, and puts
  // its candidates at that element's caret. This is that element: it has the
  // browser's focus while a field has the app's (`keyboard`), and holds
  // nothing but text that is not the app's yet.
  const ime = el("input");
  ime.id = "ime";
  ime.type = "text";
  for (const a of ["autocomplete", "autocapitalize", "autocorrect"]) ime.setAttribute(a, "off");
  ime.setAttribute("spellcheck", "false");
  screen.append(cells, desk, pictures, parts, ime);

  // One cell in CSS pixels, measured once the screen is in the page, and the
  // height of the font's own line, which a desktop row is a third more than.
  let cw = 0, ch = 0, line = 0;
  let desktop = false;
  // Whether the page has had a control to draw, and so has the bar; and the
  // look asked for, until a tree comes in it.
  let barred = false;
  let asking: boolean | null = null;
  const px = (v: number): string => `${Math.round(v * 1000) / 1000}px`;
  // From cell a to cell b, in whole pixels. A cell's width is a fraction of
  // a pixel off one, and two colors that meet there would leave a line of
  // the window's own color between them.
  const edge = (a: number, size: number): string => `${Math.round(a * size)}px`;
  const across = (a: number, n: number, size: number): string => `${Math.round((a + n) * size) - Math.round(a * size)}px`;
  function measure(): void {
    const probe = el("span", "", "M".repeat(100));
    probe.style.position = "absolute";
    probe.style.visibility = "hidden";
    screen.append(probe);
    const r = probe.getBoundingClientRect?.();
    probe.remove();
    cw = r && r.width > 0 ? r.width / 100 : 9;
    line = r && r.height > 0 ? Math.round(r.height) : 18;
    ch = desktop ? Math.round((line * 4) / 3) : line;
    // For a test that reads the screen back.
    screen.dataset.cw = String(cw);
    screen.dataset.ch = String(ch);
  }
  const place = (e: HTMLElement, b: Bounds): void => {
    e.style.left = edge(b.x, cw);
    e.style.top = edge(b.y, ch);
    e.style.width = across(b.x, b.w, cw);
    e.style.height = across(b.y, b.h, ch);
  };

  // The colors a style draws in. Dim is the foreground part way to the
  // ground, as a terminal shows it.
  function colors(st: Style): { fg: string; bg: string } {
    // Bold text in no color of its own is brighter, as Windows' consoles draw it.
    let fg = st.fg || (st.bold ? "var(--term-bright)" : "var(--term-ink)"), bg = st.bg || "";
    if (st.reverse) [fg, bg] = [bg || "var(--term-bg)", fg];
    if (st.dim) fg = `color-mix(in srgb, ${fg} 60%, ${bg || "var(--term-bg)"})`;
    return { fg, bg };
  }

  // The block characters as shapes that fill the cell: a font leaves gaps
  // between them. [from the left, from the top, right edge, bottom edge],
  // in eighths of the cell.
  function block(code: number): [number, number, number, number] | null {
    if (code === 0x2580) return [0, 0, 8, 4];
    if (code >= 0x2581 && code <= 0x2588) return [0, 8 - (code - 0x2580), 8, 8];
    if (code >= 0x2589 && code <= 0x258f) return [0, 0, 0x2590 - code, 8];
    if (code === 0x2590) return [4, 0, 8, 8];
    if (code === 0x2594) return [0, 0, 8, 1];
    if (code === 0x2595) return [7, 0, 8, 8];
    return null;
  }

  // hide leaves a span's text in the page and unseen: the desk draws it.
  function span(r: Span, st: Style, hide = false): HTMLElement {
    const e = el("span", [...r.t].length === r.w ? "" : "wide", r.t);
    e.style.left = edge(r.x, cw);
    e.style.width = across(r.x, r.w, cw);
    e.style.height = "100%";
    const { fg, bg } = colors(st);
    if (bg) e.style.backgroundColor = bg;
    if (hide) { e.style.color = "transparent"; return e; }
    const code = r.t.codePointAt(0) ?? 0;
    if (desktop) {
      e.style.lineHeight = px(ch);
      // A frame's lines are drawn as tall as the font's own line.
      if (isLine(code) && !bg) { e.style.lineHeight = e.style.height = px(line); e.style.transformOrigin = "0 0"; e.style.transform = `scaleY(${ch / line})`; }
    }
    const shape = block(code);
    if (shape) {
      const [x0, y0, x1, y1] = shape;
      e.style.color = "transparent";
      e.style.backgroundImage = `linear-gradient(${fg}, ${fg})`;
      if (x1 - x0 === 8) {
        e.style.backgroundSize = `100% ${px(((y1 - y0) * ch) / 8)}`;
        e.style.backgroundPosition = `0 ${px((y0 * ch) / 8)}`;
        e.style.backgroundRepeat = "no-repeat";
      } else {
        // One bar in each cell of the span.
        const at = (v: number): string => `${(v * 100) / 8}%`;
        e.style.backgroundImage = `linear-gradient(90deg, transparent ${at(x0)}, ${fg} ${at(x0)}, ${fg} ${at(x1)}, transparent ${at(x1)})`;
        e.style.backgroundSize = `${px(cw)} 100%`;
      }
      return e;
    }
    e.style.color = fg;
    if (st.bold) e.style.fontWeight = "700";
    if (st.underline) e.style.textDecoration = "underline";
    return e;
  }

  // Only what changed is made again, so the text a user has selected stays
  // selected while another row moves.
  let drawn: string[] = [];
  let sized = "";
  // A stretch of a row, its style, and whether its text is not to be seen.
  type Run = [Span, Style, boolean?];
  function drawCells(msg: TreeMessage, under?: Run[][]): void {
    const s = msg.screen;
    const size = `${msg.cols}x${msg.rows}x${cw}x${ch}`;
    if (size !== sized) {
      sized = size;
      drawn = [];
      screen.style.width = edge(msg.cols, cw);
      screen.style.height = edge(msg.rows, ch);
      cells.replaceChildren(...s.rows.map((_, y) => {
        const row = el("div", "row");
        row.style.top = edge(y, ch);
        row.style.width = edge(msg.cols, cw);
        row.style.height = across(y, 1, ch);
        return row;
      }));
    }
    s.rows.forEach((runs, y) => {
      const styled = under?.[y] ?? runs.map((r): Run => [{ x: r.x, w: r.w, t: r.t }, s.styles[r.s ?? 0] ?? {}]);
      const key = JSON.stringify(styled);
      if (drawn[y] === key) return;
      drawn[y] = key;
      cells.children[y]?.replaceChildren(...styled.map(([r, st, hide]) => span(r, st, hide)));
    });
  }
  function drawPictures(images: Picture[]): void {
    while (pictures.children.length > images.length) pictures.lastElementChild!.remove();
    images.forEach((p, i) => {
      let e = pictures.children[i] as HTMLImageElement | undefined;
      if (!e) {
        e = el("img", "picture");
        e.alt = "";
        e.draggable = false;
        pictures.append(e);
      }
      // The page loads nothing: a picture is in the message.
      if (e.getAttribute("src") !== p.src && p.src.startsWith("data:image/png;base64,")) e.setAttribute("src", p.src);
      place(e, p.bounds);
      // Desktop rows are taller. A picture that was the shape of its cells
      // keeps its shape in them; any other fills them, as it does in cells.
      const size = desktop ? pngSize(p.src) : null;
      const shape = size ? size[0] / size[1] / ((p.bounds.w * 10) / (p.bounds.h * 20)) : 0;
      e.style.objectFit = Math.abs(shape - 1) < 0.08 ? "contain" : "";
    });
  }

  // ---- The desktop look -------------------------------------------------
  //
  // One cell as the message has it, and what the desk makes of it: `as` is
  // the style it is drawn in instead, `hide` that its text is not seen.
  interface Cell { t: string; w: number; st: Style; as?: Style; hide?: boolean; mine?: boolean }
  type Grid = (Cell | undefined)[][];
  // What lies over the cells: a key that says it is the same as last time,
  // and how to make it.
  interface Over { key: string; make: () => HTMLElement }

  function gridOf(s: Screen): Grid {
    return s.rows.map((runs) => {
      const row: (Cell | undefined)[] = [];
      for (const r of runs) {
        const st = s.styles[r.s ?? 0] ?? {};
        const t = [...r.t];
        if (t.length === r.w) t.forEach((c, i) => { row[r.x + i] = { t: c, w: 1, st }; });
        else row[r.x] = { t: r.t, w: r.w, st };
      }
      return row;
    });
  }
  // The glyphs in w cells from x on, each with its own column. One that is
  // two cells wide is one glyph, and a cell with nothing in it is a blank.
  const glyphs = (g: Grid, x: number, y: number, w: number): { t: string; x: number; st: Style }[] => {
    const all = [];
    for (let i = x; i < x + w;) {
      const c = g[y]?.[i];
      all.push({ t: c?.t ?? " ", x: i, st: c?.st ?? {} });
      i += Math.max(1, c?.w ?? 1);
    }
    return all;
  };
  const textAt = (g: Grid, x: number, y: number, w: number): string => glyphs(g, x, y, w).map((c) => c.t).join("");
  const same = (a: string, b: string): boolean => a.replace(/\s+/g, "") === b.replace(/\s+/g, "");

  // The color round a rectangle: what the app has beside it.
  function ground(g: Grid, cols: number, b: Bounds): string {
    for (const [x, y] of [[b.x - 1, b.y], [b.x + b.w, b.y], [b.x, b.y - 1], [b.x, b.y + b.h]] as const) {
      if (x < 0 || y < 0 || x >= cols || y >= g.length) continue;
      const c = g[y]![x];
      if (c?.st.reverse) continue;
      return c?.st.bg ?? "";
    }
    return "";
  }

  function deskOf(g: Grid, msg: TreeMessage): Over[] {
    const over: Over[] = [];
    const inks = (st: Style, on: string): Record<string, string> =>
      ({ "--fg": st.fg || (st.bold ? "var(--term-bright)" : "var(--term-ink)"), "--on": on || "var(--term-bg)" });
    // A part of class cls at left, top, wide, high in pixels.
    const add = (cls: string, at: number[], vars: Record<string, string>, text = "", more?: (e: HTMLElement) => void, key = ""): void => {
      over.push({ key: JSON.stringify([cls, at, vars, text, key]), make: () => {
        const e = el("div", cls, text);
        ["left", "top", "width", "height"].forEach((p, i) => { e.style.setProperty(p, px(at[i]!)); });
        for (const [k, v] of Object.entries(vars)) e.style.setProperty(k, v);
        more?.(e);
        return e;
      } });
    };
    const box = (b: Bounds, dx = 0, dy = 0): number[] => {
      const l = Math.round(b.x * cw), t = Math.round(b.y * ch);
      return [l + dx, t + dy, Math.round((b.x + b.w) * cw) - l - 2 * dx, Math.round((b.y + b.h) * ch) - t - 2 * dy];
    };
    // The desk draws these cells itself: their text is not seen, and behind
    // them is what is round them.
    const take = (x: number, y: number, w: number, on: string): void => {
      for (let i = x; i < x + w; i++) {
        const c = g[y]?.[i];
        if (c) Object.assign(c, { as: on ? { bg: on } : {}, hide: true, mine: true });
      }
    };
    // These cells keep their text, without the marks of focus and hover.
    const plainly = (x: number, y: number, w: number, on: string): void => {
      for (let i = x; i < x + w; i++) {
        const c = g[y]?.[i];
        if (c) c.as = { ...c.st, reverse: false, underline: false, bg: c.st.reverse || !c.st.bg ? on : c.st.bg };
      }
    };
    const flags = (n: TreeNode): string =>
      (n.hovered ? " over" : "") + (n.states?.disabled ? " off" : "");

    function button(n: TreeNode, b: Bounds): void {
      const all = glyphs(g, b.x, b.y, b.w), end = all.findLastIndex((c) => c.t === "]");
      const face = all.slice(2, Math.max(2, end - 1)), t = face.map((c) => c.t), label = t.join("");
      if (!/^\[ .*\S \](?: |$)/.test(textAt(g, b.x, b.y, b.w)) || !same(label, n.label ?? "")) return;
      const at = { x: b.x, y: b.y, w: all[end]!.x - b.x + 1, h: 1 };
      const on = ground(g, msg.cols, at);
      const st = face.find((c) => c.t !== " ")?.st ?? {};
      // A letter underlined alone is the button's key.
      const lines = face.map((c) => c.st.underline === true);
      const key = lines.filter(Boolean).length === 1 && lines.length > 1 ? lines.indexOf(true) : -1;
      add("face" + flags(n) + (n.focused ? " ring" : ""), box(at, 1, 1), { ...inks(st, on), ...(st.bg && st.bg !== on && { "--face": st.bg }) }, "", (e) => {
        const s = el("span", "fit", t.slice(0, key < 0 ? t.length : key).join(""));
        if (key >= 0) { const u = el("span", "", t[key]!); u.style.textDecoration = "underline"; s.append(u, t.slice(key + 1).join("")); }
        if (st.bold) s.style.fontWeight = "600";
        e.append(s);
      }, label + key + (st.bold ? "b" : ""));
      take(at.x, at.y, at.w, on);
    }

    function check(n: TreeNode, b: Bounds): void {
      const t = textAt(g, b.x, b.y, b.w);
      const sw = n.hints?.switch === true;
      const wide = sw ? 5 : 3;
      const on = n.states?.checked ?? n.value === true;
      if (!t.startsWith(sw ? (on ? "(\u00b7\u00b7\u25cf)" : "(\u25cf\u00b7\u00b7)") : on ? "[x]" : "[ ]")) return;
      if (!same(t.slice(wide), n.label ?? "")) return;
      const around = ground(g, msg.cols, b);
      const label = g[b.y]![b.x + wide + 1];
      const cls = (sw ? "pill" : "box") + (on ? " on" : "") + flags(n) + (n.focused ? " ring" : "");
      const x = Math.round(b.x * cw), y = Math.round(b.y * ch), high = sw ? 19 : 17, w = sw ? 36 : 17;
      add(cls, [x + (sw ? 3 : 4), y + Math.floor((ch - high) / 2), w, high], inks(label?.st ?? {}, around));
      take(b.x, b.y, wide, around);
      plainly(b.x + wide, b.y, b.w - wide, around);
    }

    function choice(n: TreeNode, b: Bounds): void {
      const opts = Array.isArray(n.hints?.options) ? (n.hints.options as unknown[]).map(String) : [];
      const spans = n.hints?.spans as [number, number][] | undefined;
      const at: Bounds[] = spans ? spans.map(([x, w]) => ({ x, y: b.y, w, h: 1 })) : opts.map((_, i) => ({ x: b.x, y: b.y + i, w: b.w, h: 1 }));
      if (!opts.length || at.length !== opts.length || (!spans && b.h !== opts.length)) return;
      const seen = at.map((a) => textAt(g, a.x, a.y, a.w).replace(/[\u25b8\u25c2]/g, " ").trim());
      if (!seen.every((t, i) => at[i]!.w === 0 || (t !== "" && opts[i]!.replace(/\s+/g, "").startsWith(t.replace(/\s+/g, ""))))) return;
      const last = at.filter((a) => a.w > 0).at(-1);
      if (!last) return;
      const whole = { x: b.x, y: b.y, w: last.x + last.w - b.x, h: spans ? 1 : b.h };
      const on = ground(g, msg.cols, whole);
      add("choice" + (n.states?.disabled ? " off" : "") + (n.focused ? " ring" : ""), box(whole, 0, 1), inks(g[at[0]!.y]![at[0]!.x + 1]?.st ?? {}, on));
      at.forEach((a, i) => {
        if (!a.w) return;
        const st = g[a.y]![a.x + 1]?.st ?? {};
        add("opt" + (i === n.value ? " on" : "") + flags(n), box(a, 1, 2), inks({ ...st, bold: false }, on), "", (e) => { e.append(el("span", "fit", seen[i]!)); }, seen[i]!);
      });
      for (let y = whole.y; y < whole.y + whole.h; y++) take(whole.x, y, whole.w, on);
    }

    function field(n: TreeNode, b: Bounds): void {
      const prompt = typeof n.hints?.prompt === "number" ? n.hints.prompt : 0;
      const at = { x: b.x + prompt, y: b.y, w: b.w - prompt, h: 1 };
      if (at.w < 2) return;
      // What the box shows is a piece of the value, or it is not this field.
      const shown = textAt(g, at.x, at.y, at.w).replace(/\u2588/g, " ").trimEnd();
      if (!String(n.value ?? "").replace(/\s/g, " ").includes(shown)) return;
      const on = ground(g, msg.cols, { ...b, h: 1 });
      const row = g[at.y] ?? [];
      const first = row[at.x]?.st ?? {};
      const own = row.slice(at.x, at.x + at.w).find((c) => c && !c.st.reverse && c.t !== "\u2588")?.st.bg;
      const chosen = n.selection !== undefined;
      // Runs of one look, as the cells have them: the caret counts cells.
      const runs: [Span, Style, boolean][] = [];
      let caret = -1;
      for (let i = 0; i < at.w; i++) {
        const c = row[at.x + i];
        if (!c) continue;
        const bar = c.t === "\u2588";
        const marked = c.st.reverse === true && chosen;
        if (bar || (c.st.reverse && !chosen)) caret = i;
        const st: Style = { ...(c.st.fg && { fg: c.st.fg }), ...(c.st.bold && { bold: true }), ...(c.st.dim && { dim: true }) };
        const prev = runs.at(-1);
        if (prev && prev[0].x + prev[0].w === i && c.w === 1 && [...prev[0].t].length === prev[0].w && prev[2] === marked && JSON.stringify(prev[1]) === JSON.stringify(st)) { prev[0].t += bar ? " " : c.t; prev[0].w++; }
        else runs.push([{ x: i, w: c.w, t: bar ? " " : c.t }, st, marked]);
      }
      const invalid = n.states?.invalid;
      add("field" + (n.focused ? " focus" : "") + (invalid ? " wrong" : "") + flags(n), box(at, 0, 1), { ...inks({ ...first, bold: false }, on), ...(own && own !== on && { "--face": own }) }, "", (e) => {
        for (const [r, st, marked] of runs) {
          const s = span(r, st);
          s.className = "mono";
          s.style.position = "absolute";
          s.style.top = "-2px"; // the box is a pixel down, with a border of one
          s.style.left = px(r.x * cw + 3);
          s.style.lineHeight = px(ch);
          s.style.whiteSpace = "pre";
          if (marked) s.style.backgroundColor = "color-mix(in srgb, var(--ring) 45%, transparent)";
          e.append(s);
        }
        if (caret >= 0 && n.focused) {
          const c = el("div", "caret");
          c.style.left = px(caret * cw + 1);
          c.style.top = "3px";
          c.style.height = px(ch - 10);
          e.append(c);
        }
      }, JSON.stringify([runs, caret]));
      take(at.x, at.y, at.w, on);
    }

    function progress(n: TreeNode, b: Bounds): void {
      const m = /[\u2588\u2591]{3,}/.exec(textAt(g, b.x, b.y, b.w));
      if (!m || typeof n.value !== "number") return;
      const full = [...m[0]].lastIndexOf("\u2588") + 1, w = m[0].length;
      if (Math.abs(full - (n.value * w) / 100) > 1 || m[0].slice(0, full).includes("\u2591")) return;
      // The bar's own first cell, since a wide glyph before it is not one
      // character for each of its cells.
      const from = (g[b.y] ?? []).findIndex((c, x) => x >= b.x && (c?.t === "\u2588" || c?.t === "\u2591"));
      if (!same(textAt(g, from, b.y, w), m[0])) return;
      const at = { x: from, y: b.y, w, h: 1 };
      const on = ground(g, msg.cols, at);
      const value = Math.max(0, Math.min(100, n.value));
      add("track", box(at, 0, Math.round((ch - 10) / 2)), inks(g[at.y]![at.x]?.st ?? {}, on), "", (e) => {
        const bar = el("div");
        bar.style.width = `${value}%`;
        e.append(bar);
      }, String(value));
      take(at.x, at.y, at.w, on);
    }

    // A frame: its corners, and only lines and its title between them.
    function group(n: TreeNode, b: Bounds): void {
      if (b.w < 3 || b.h < 2) return;
      const at = (x: number, y: number): string => g[y]?.[x]?.t ?? " ";
      const r = b.x + b.w - 1, low = b.y + b.h - 1;
      if (at(b.x, b.y) !== "\u256d" || at(r, b.y) !== "\u256e" || at(b.x, low) !== "\u2570" || at(r, low) !== "\u256f") return;
      const top = textAt(g, b.x + 1, b.y, b.w - 2), title = top.replace(/^\u2500+|\u2500+$/g, "");
      if (title && !(title.startsWith(" ") && title.endsWith(" ") && same((n.label ?? "").slice(0, title.length - 2), title.trim()))) return;
      if (/[^\u2500]/.test(textAt(g, b.x + 1, low, b.w - 2))) return;
      for (let y = b.y + 1; y < low; y++) if (at(b.x, y) !== "\u2502" || at(r, y) !== "\u2502") return;
      const on = ground(g, msg.cols, b);
      const st = g[b.y]![b.x]!.st;
      const vars = inks(st, on);
      const [l, t, w, h] = box(b) as [number, number, number, number];
      const x = Math.round(cw / 2), y = Math.round(ch / 2);
      add("frame", [l + x, t + y, w - 2 * x, h - 2 * y], { ...vars, ...(st.bg && { background: st.bg }) });
      if (title) {
        // Only lines are before and after it, one cell each.
        const from = b.x + 1 + top.indexOf(title), end = r - (top.length - top.indexOf(title) - title.length);
        const ink = glyphs(g, from, b.y, end - from).find((c) => c.t !== " ")?.st ?? {};
        const [gl, , gw] = box({ x: from + 1, y: b.y, w: end - from - 1, h: 1 }) as [number, number, number, number];
        add("t title", [gl, t, gw, ch], { ...inks(ink, st.bg || on), "line-height": px(ch), color: colors({ ...ink, bg: "" }).fg }, "", (e) => { e.append(el("span", "fit", title.trim())); }, title);
      }
      for (let i = b.x; i <= r; i++) {
        take(i, b.y, 1, on);
        take(i, low, 1, on);
      }
      for (let i = b.y + 1; i < low; i++) { take(b.x, i, 1, on); take(r, i, 1, on); }
    }

    const draw: Record<string, (n: TreeNode, b: Bounds) => void> = { button, check, choice, field, progress, group };
    // Where an element starts and ends, a word group does too. An empty
    // stack or grid is only a ground.
    const edges = new Set<number>();
    const lefts = new Map<number, number>();
    const id = (x: number, y: number): number => y * 4096 + x;
    (function walk(n: TreeNode): void {
      const b = n.bounds;
      if (b && b.w > 0 && b.h > 0) {
        if (!n.children?.length && n.role !== "stack" && n.role !== "grid") for (let y = b.y; y < b.y + b.h; y++) {
          edges.add(id(b.x, y)).add(id(b.x + b.w, y));
          for (let x = b.x; x < b.x + b.w; x++) lefts.set(id(x, y), b.x);
        }
        if (!n.covered && b.y >= 0 && b.x >= 0) draw[n.role ?? ""]?.(n, b);
      }
      n.children?.forEach(walk);
    })(msg.root);

    // The rest of the text: groups of words, each from its own column on.
    g.forEach((row, y) => {
      // How long the marks from x on are where they are a leader or a rule,
      // the same one over and over: they fill their cells, so they stay
      // cells. Else 0.
      const marks = (x: number): number => {
        let n = 0;
        for (let c = row[x]; c && words(c); c = row[x + ++n]) if (/[\p{L}\p{N}]/u.test(c.t)) return 0;
        return /(.)\1\1/u.test(textAt(g, x, y, n)) ? n : 0;
      };
      for (let x = 0; x < msg.cols; x++) {
        const c = row[x];
        if (!c || !words(c)) continue;
        const rule = marks(x);
        if (rule) { x += rule - 1; continue; }
        let bg = colors(c.as ?? c.st).bg;
        let end = x + 1;
        // A new ground starts a new group, but inside a word only after it.
        let turned = false;
        for (let i = x + 1; i < msg.cols && !edges.has(id(i, y)); i++) {
          const next = row[i];
          const on = next ? colors(next.as ?? next.st).bg : "";
          if (on !== bg) {
            if (!next || !words(next) || end !== i) break;
            bg = on;
            turned = true;
          }
          if (turned && !(next && words(next))) break;
          if (next && words(next)) {
            if (end < i && marks(i)) break;
            end = i + 1;
            continue;
          }
          if (next && next.t !== " " || i > end) break;
        }
        // Marks with no letter or digit among them are a drawing or a rule:
        // they stay where they are.
        if (!/[\p{L}\p{N}]/u.test(textAt(g, x, y, end - x))) { x = end - 1; continue; }
        const runs: [string, Style][] = [];
        for (let i = x; i < end; i++) {
          const k = row[i];
          const st = k ? k.as ?? k.st : runs.at(-1)![1];
          const prev = runs.at(-1);
          if (prev && JSON.stringify(prev[1]) === JSON.stringify(st)) prev[0] += k?.t ?? " ";
          else runs.push([k?.t ?? " ", st]);
          if (k) k.hide = true;
        }
        // It may be as wide as the blank cells after it let it.
        let free = end;
        while (free < msg.cols && !(row[free] && row[free]!.t !== " ")) free++;
        const text = runs.map((r) => r[0]).join("");
        // A number alone, set off from the left of its element, ends where its
        // cells do.
        const number = /^[-+$\u20ac\u00a3(]*\d\S*$/.test(text) && (lefts.get(id(x, y)) ?? x) < x;
        let before = x;
        while (number && before > 0 && !(row[before - 1] && row[before - 1]!.t !== " ")) before--;
        const room = number ? (end - before) * cw - (before < x ? 6 : 0) : (free - x) * cw - (free > end && free < msg.cols ? 6 : 0);
        const at = number ? [Math.round(end * cw - room), Math.round(y * ch), room, ch] : [Math.round(x * cw), Math.round(y * ch), room, ch];
        add("t" + (number ? " end" : ""), at, {}, "", (e) => {
          e.style.lineHeight = px(ch);
          e.append(el("span", "fit", ...runs.map(([t, st]) => {
            const s = el("span", "", t);
            s.style.color = colors(st).fg;
            if (st.bold) s.style.fontWeight = "600";
            if (st.underline) s.style.textDecoration = "underline";
            return s;
          })));
        }, JSON.stringify(runs));
        x = end - 1;
      }
    });
    return over;
  }
  // A cell whose text the desk sets in its own font: not a line, a block or
  // a glyph two cells wide, whose places are the point of them.
  function words(c: Cell): boolean {
    const code = c.t.codePointAt(0) ?? 32;
    return !c.mine && c.w === 1 && c.t !== " " && !isLine(code) && !isBlock(code);
  }

  // The rows' runs with what the desk made of them.
  function underOf(g: Grid): Run[][] {
    return g.map((row) => {
      const runs: Run[] = [];
      let last = "";
      row.forEach((c, x) => {
        if (!c) return;
        const st = c.as ?? c.st, code = c.t.codePointAt(0) ?? 32;
        const key = JSON.stringify([st, c.hide === true, !c.hide && isBlock(code) ? c.t : !c.hide && isLine(code)]);
        const prev = runs.at(-1);
        if (prev && key === last && c.w === 1 && prev[0].x + prev[0].w === x && [...prev[0].t].length === prev[0].w) { prev[0].t += c.t; prev[0].w++; }
        else runs.push([{ x, w: c.w, t: c.t }, st, c.hide === true]);
        last = key;
      });
      return runs;
    });
  }

  let kept = new Map<string, HTMLElement[]>();
  function drawOver(over: Over[]): void {
    const next = new Map<string, HTMLElement[]>(), made: HTMLElement[] = [];
    const list = over.map((o) => {
      let e = kept.get(o.key)?.shift();
      if (!e) made.push(e = o.make());
      next.set(o.key, [...(next.get(o.key) ?? []), e]);
      return e;
    });
    kept = next;
    // What stays is not taken out and put back: that would start a caret's
    // blink again.
    const stay = new Set(list);
    for (const e of [...desk.children] as HTMLElement[]) if (!stay.has(e)) e.remove();
    let at = desk.firstChild;
    for (const e of list) {
      if (e === at) at = at.nextSibling;
      else desk.insertBefore(e, at);
    }
    // Text wider than its place is set smaller. All are measured, then all
    // are set, so the page is laid out once.
    const wide = made.flatMap((e): [HTMLElement, number][] => {
      const s = e.querySelector<HTMLElement>(".fit");
      const w = s?.getBoundingClientRect?.().width ?? 0;
      const room = e.className.startsWith("t") ? parseFloat(e.style.width) : e.clientWidth - 6;
      return s && w > room && room > 0 ? [[s, room / w]] : [];
    });
    for (const [s, by] of wide) s.style.fontSize = `${Math.max(0.6, by) * 100}%`;
  }
  function drawDesk(msg: TreeMessage): void {
    const g = gridOf(msg.screen);
    const over = deskOf(g, msg);
    drawCells(msg, underOf(g));
    drawOver(over);
  }

  function part(n: TreeNode): HTMLElement[] {
    const kids = (n.children ?? []).flatMap(part);
    const h = n.hints ?? {};
    const make = (role: string, label: string, ...inner: (Node | string)[]): HTMLElement[] => {
      const e = el("div", "", ...inner);
      if (role) e.setAttribute("role", role);
      if (label && role) e.setAttribute("aria-label", label);
      if (n.states?.disabled) e.setAttribute("aria-disabled", "true");
      if (n.states?.invalid) { e.setAttribute("aria-invalid", "true"); e.setAttribute("aria-description", n.states.invalid); }
      if (n.id) e.dataset.id = n.id;
      if (n.focused) e.dataset.focused = "";
      if (n.bounds) place(e, n.bounds);
      return [e, ...kids];
    };
    const label = n.label ?? n.name ?? "";
    switch (n.role) {
      case "text": return make("", "", String(n.value ?? n.label ?? ""));
      case "button": return make("button", label, label);
      case "check": {
        const on = n.states?.checked ?? n.value === true;
        const made = make(h.switch === true ? "switch" : "checkbox", label, label);
        made[0]!.setAttribute("aria-checked", String(on));
        return made;
      }
      case "choice": {
        const opts = Array.isArray(h.options) ? (h.options as unknown[]).map(String) : [];
        const made = make("radiogroup", label, ...opts.map((o, i) => {
          const r = el("span", "", o);
          r.setAttribute("role", "radio");
          r.setAttribute("aria-label", o);
          r.setAttribute("aria-checked", String(i === n.value));
          return r;
        }));
        return made;
      }
      case "field": {
        const made = make("textbox", label, String(n.value ?? ""));
        return made;
      }
      case "progress": {
        const made = make("progressbar", label);
        if (typeof n.value === "number") made[0]!.setAttribute("aria-valuenow", String(n.value));
        return made;
      }
      case "color": return make("group", label || "Color", String(n.value ?? ""));
      case "image": return make("img", label || "Picture");
      case "group": return n.label ? make("", "", n.label) : kids;
      default: return n.label ? make("", "", n.label) : kids;
    }
  }

  // The deepest node at a cell that the pointer acts on.
  let root: TreeNode | null = null;
  const ACTS = new Set(["button", "check", "choice", "field", "color"]);
  function acts(n: TreeNode | null, x: number, y: number): TreeNode | null {
    if (!n) return null;
    let hit: TreeNode | null = null;
    for (const c of n.children ?? []) hit = acts(c, x, y) ?? hit;
    const b = n.bounds;
    if (hit) return hit;
    return b && ACTS.has(n.role ?? "") && !n.states?.disabled && x >= b.x && y >= b.y && x < b.x + b.w && y < b.y + b.h ? n : null;
  }
  const focusedField = (n: TreeNode | null): TreeNode | null => {
    if (!n) return null;
    if (n.focused && n.role === "field") return n;
    for (const c of n.children ?? []) { const f = focusedField(c); if (f) return f; }
    return null;
  };

  const nodeAt = (n: TreeNode | null, id: string | undefined): TreeNode | null => {
    if (!n || n.id === id) return n;
    for (const c of n.children ?? []) { const at = nodeAt(c, id); if (at) return at; }
    return null;
  };

  // The cell of a field's caret: the block the app draws there, or the glyph
  // it reverses.
  function caretCell(b: Bounds, s: Screen): [number, number] {
    for (let y = b.y; y < b.y + b.h; y++) {
      const r = s.rows[y]?.find((r) => r.x >= b.x && r.x < b.x + b.w && (r.t.startsWith("\u2588") || s.styles[r.s ?? 0]?.reverse));
      if (r) return [r.x, y];
    }
    return [b.x, b.y];
  }
  // Gooey owns focus; the page only keeps the window's keyboard on it: on the
  // input method's element for a field, else on the app, where no input
  // method takes a page's letter keys. Focus in that element would drop text
  // that is, or is being, selected in the page, and no password is composed.
  function keyboard(): void {
    const f = live() ? focusedField(root) : null;
    const typed = f && f.hints?.kind !== "password" && !screen.classList.contains("pressing") && !selectedText();
    const to = typed ? ime : app;
    // The app took its focus off the field that is composed in. Half a word
    // is nobody's text, least of all the next element's: it is dropped, and
    // leaving the element ends its composition.
    if (composing && !(f && isComposedIn(f))) {
      dropped = true;
      ime.value = "";
      app.focus({ preventScroll: true });
      composed();
    }
    if (doc.activeElement !== to) to.focus({ preventScroll: true });
  }
  function placeIme(msg: TreeMessage): void {
    const f = focusedField(msg.root);
    if (!f?.bounds) return;
    const [x, y] = caretCell(f.bounds, msg.screen);
    ime.setAttribute("aria-label", f.label ?? f.name ?? "");
    ime.style.left = edge(x, cw);
    ime.style.top = edge(y, ch);
    ime.style.height = px(ch);
    ime.style.maxWidth = across(x, msg.cols - x, cw);
  }
  // What an input method commits is in the element, by the end of a
  // composition or, with none (an emoji panel, dictation), at the input event.
  // WebKit sends both for one commit, so the element is emptied as it is read.
  let composing = false;
  let composedIn: TreeNode | null = null;
  // Set from when keyboard() drops a composition until the next one starts or
  // other text comes. The browser can report the dropped one's end when the
  // element is emptied, when it loses the focus or, where the input method is
  // a program of its own, later, and with its text before or after that.
  let dropped = false;
  // Whether the focused field f is the one that is composed in. A node's id is
  // its place in the tree, so the field has another one when something comes
  // before it. Then it is the same field unless the old place still holds one
  // like it.
  function isComposedIn(f: TreeNode): boolean {
    const was = composedIn;
    const like = (n: TreeNode | null): boolean => n?.role === "field" && n.name === was?.name && n.label === was?.label;
    return was !== null && like(f) && (f.id === was.id || !like(nodeAt(root, was.id)));
  }
  // Ends the page's side of a composition: it empties the element and
  // returns what was in it.
  function composed(): string {
    composing = false;
    ime.className = "";
    ime.style.width = "";
    const t = ime.value;
    ime.value = "";
    return t;
  }
  function commit(): void {
    const t = composed();
    if (t && live() && !dropped) post({ keys: { text: t } });
  }
  ime.addEventListener("compositionstart", () => {
    composing = true;
    dropped = false;
    composedIn = focusedField(root);
    ime.className = "composing";
  });
  ime.addEventListener("compositionend", () => { commit(); dropped = false; });
  // The element's own history is of text the app has had already.
  ime.addEventListener("beforeinput", (e) => { if (e.inputType?.startsWith("history")) e.preventDefault(); });
  ime.addEventListener("input", (ev) => {
    const e = ev as InputEvent;
    if (!composing) {
      // Text of the dropped composition says so. Anything else, such as an
      // emoji panel's, is new, and the field's that has the focus now.
      if (dropped && (e.isComposing || e.inputType?.includes("Composition"))) { ime.value = ""; return; }
      dropped = false;
      commit();
      return;
    }
    ime.style.width = "0";
    ime.style.width = px(ime.scrollWidth + 2); // and its caret
  });

  // The app is as large as the window, as it is as large as its terminal.
  let asked = "";
  function fit(): void {
    if (dead || mode !== "tree" || !root || !(win.innerWidth > 0) || !(win.innerHeight > 0)) return;
    // The desktop look keeps 8 pixels free on each side.
    const cols = Math.max(20, Math.min(1000, Math.floor((win.innerWidth - (desktop ? 16 : 0)) / cw)));
    const rows = Math.max(5, Math.min(500, Math.floor((win.innerHeight - (barred ? BAR : 0)) / ch)));
    if (asked === `${cols}x${rows}`) return;
    asked = `${cols}x${rows}`;
    post({ resize: { cols, rows } });
  }
  win.addEventListener("resize", () => {
    if (mode !== "tree" || !root) return;
    measure(); // another monitor can have another scale
    fit();
  });

  // ---- The switch between the two looks ---------------------------------
  const native = el("button", "", el("i"), "Native controls", el("kbd", "", BAR_KEY));
  native.type = "button";
  native.tabIndex = -1; // Tab is the app's
  native.setAttribute("role", "switch");
  native.setAttribute("aria-label", "Native controls");
  native.setAttribute("aria-keyshortcuts", BAR_KEY);
  bar.append(native);
  const showLook = (): void => native.setAttribute("aria-checked", String(asking ?? desktop));
  function switchLook(): void {
    if (!live() || !barred) return;
    asking = !(asking ?? desktop);
    showLook();
    post({ render: asking ? "desktop" : "cells" });
  }
  native.addEventListener("click", switchLook);
  // The app keeps the window's keyboard.
  bar.addEventListener("mousedown", (e) => e.preventDefault());
  bar.addEventListener("contextmenu", (e) => e.preventDefault());

  // The roles whose controls the desktop look draws. A frame is not one: it
  // is round something else.
  const NATIVE = new Set(["button", "check", "choice", "field", "progress"]);
  const hasControls = (n: TreeNode): boolean => NATIVE.has(n.role ?? "") || (n.children ?? []).some(hasControls);

  let parted = "";
  function tree(msg: TreeMessage): void {
    if (dead) return;
    mode = "tree";
    if (msg.title) { doc.title = msg.title; file = msg.title; }
    if (screen.parentNode !== view) {
      app.classList.add("live");
      view.className = "";
      view.replaceChildren(screen);
      measure();
    }
    const wants = msg.render === "desktop";
    if (wants !== desktop) {
      desktop = wants;
      app.classList.toggle("desktop", desktop);
      measure();
    }
    if (asking === desktop) asking = null;
    // Once there it stays: a page whose controls come and go, on tabs, does
    // not change its size with them.
    barred ||= hasControls(msg.root);
    app.classList.toggle("barred", barred);
    showLook();
    root = msg.root;
    if (desktop) drawDesk(msg);
    else { drawCells(msg); if (desk.firstChild) drawOver([]); }
    drawPictures(msg.screen.images ?? []);
    const key = `${cw}x${ch}` + JSON.stringify(msg.root);
    if (key !== parted) {
      parted = key;
      parts.replaceChildren(...part(msg.root));
    }
    placeIme(msg);
    fit();
    keyboard();
  }

  // The mouse, as a terminal reports it: presses, releases, moves between
  // cells and the wheel, each at a cell.
  let lastMove = "";
  const BUTTONS = ["left", "middle", "right"];
  function mouse(kind: string, e: MouseEvent, button = ""): TreeNode | null {
    const r = screen.getBoundingClientRect();
    const x = Math.max(0, Math.floor((e.clientX - r.left) / cw)), y = Math.floor((e.clientY - r.top) / ch);
    const at = acts(root, x, y);
    if (kind === "move") {
      const key = `${x},${y},${button}`;
      if (key === lastMove) return at;
      lastMove = key;
      screen.style.cursor = at ? (at.role === "field" ? "text" : "pointer") : "";
    }
    const mods = { ...(e.ctrlKey && { ctrl: true }), ...(e.altKey && { alt: true }), ...(e.shiftKey && { shift: true }) };
    post({ mouse: { kind, x, y, ...(button && { button }), ...mods } });
    return at;
  }
  const live = (): boolean => !dead && mode === "tree" && root !== null;
  app.addEventListener("mousedown", (e) => {
    if (!live()) return;
    // A mouse's back and forward buttons are not the app's, and the page has
    // no history to go through.
    const button = BUTTONS[e.button];
    if (!button) { e.preventDefault(); return; }
    // Before the press: it ends a composition, whose text is the field's that
    // was typed in.
    screen.classList.add("pressing");
    app.focus();
    const at = mouse("press", e, button);
    // A press on a control is the app's alone; elsewhere it can also start
    // selecting text, for the browser's own copy.
    if (at || e.button !== 0) e.preventDefault();
    // That also keeps the browser from dropping what is selected in the page,
    // and with a selection a field gets no input method (`keyboard`). Whoever
    // presses a field means to type.
    if (at?.role === "field") win.getSelection?.()?.removeAllRanges();
  });
  // What the mouse does on the bar is not the app's, but for a drag that
  // began in the app and its end.
  const onBar = (e: MouseEvent): boolean => bar.contains(e.target as Node | null) && !screen.classList.contains("pressing");
  doc.addEventListener("mouseup", (e) => {
    const button = BUTTONS[e.button], bars = onBar(e);
    if (!button) { e.preventDefault(); return; }
    screen.classList.remove("pressing");
    if (!live()) return;
    if (!bars) mouse("release", e, button);
    keyboard();
  });
  doc.addEventListener("mousemove", (e) => {
    if (live() && !onBar(e)) mouse("move", e, e.buttons & 1 ? "left" : e.buttons & 4 ? "middle" : e.buttons & 2 ? "right" : "");
  });
  app.addEventListener("contextmenu", (e) => { if (live()) e.preventDefault(); });
  // A press on text that is selected in the page starts the browser's own drag
  // of it, in which no mouse event comes, not even the release: the app
  // would hold the press until the next click.
  app.addEventListener("dragstart", (e) => { if (live()) e.preventDefault(); });
  // One wheel event for each row's worth of scrolling: a touchpad sends many
  // small ones.
  let wheeled = 0;
  app.addEventListener("wheel", (e) => {
    if (!live()) return;
    e.preventDefault();
    const row = 40;
    wheeled += e.deltaMode === 1 ? e.deltaY * row / 3 : e.deltaMode === 2 ? Math.sign(e.deltaY) * row * 3 : e.deltaY;
    for (; Math.abs(wheeled) >= row; wheeled -= Math.sign(wheeled) * row) mouse(wheeled > 0 ? "wheeldown" : "wheelup", e);
  }, { passive: false });

  // The document's base name, once the host has named it: the picker's
  // file or a tree's title.
  let file = "";

  // The dialogs are the page's own, in the desktop's colors.
  const dialog = (): void => { app.classList.remove("live", "barred"); view.className = "wait"; };

  function error(e: { message: string }): void {
    dialog();
    view.replaceChildren(el("div", "dialog failure",
      el("h1", "", file ? `Couldn't open ${file}` : "Something went wrong"),
      el("pre", "", String(e.message)),
      el("p", "hint", "Close this window to quit.")));
    dead = true;
  }

  function picker(req: PickerRequest): void {
    if (dead) return;
    mode = "picker";
    dialog();
    file = req.file;
    const labels = new Map<string, [string, string]>([
      ["console", ["Console", "in a terminal window"]],
      ["web", ["Web", "a window on this desktop"]],
    ]);
    doc.title = `Open ${req.file}`;
    const set = el("fieldset");
    req.engines.forEach((eng, i) => {
      const [name, how] = labels.get(eng) ?? [eng, ""];
      const input = el("input");
      input.type = "radio";
      input.name = "engine";
      input.value = eng;
      input.checked = i === 0;
      set.append(el("label", "engine", input, name, el("small", "", how)));
    });
    const always = el("input");
    always.type = "checkbox";
    always.name = "always";
    const cancel = el("button", "", "Cancel");
    cancel.type = "button";
    cancel.dataset.action = "cancel";
    const open = el("button", "primary", "Open");
    open.type = "button";
    open.dataset.action = "open";
    open.addEventListener("click", () => {
      const chosen = [...set.querySelectorAll("input")].find((i) => i.checked);
      if (chosen) post({ pick: { engine: chosen.value, always: always.checked } });
    });
    cancel.addEventListener("click", () => post({ cancel: {} }));
    view.replaceChildren(el("div", "dialog",
      el("h1", "", `Open ${req.file} with`), set,
      el("label", "always", always, "Always use this for .gooey files"),
      el("div", "actions", cancel, open)));
    [...set.querySelectorAll("input")].find((i) => i.checked)?.focus();
  }

  // What the document wants of this computer, asked before it runs. The host
  // words the lines, and nothing here is the document's.
  function ask(req: AskRequest): void {
    if (dead) return;
    mode = "ask";
    dialog();
    file = req.file;
    doc.title = req.file;
    const list = el("ul", "wants");
    list.append(...req.lines.map((line) => el("li", "", line)));
    const no = el("button", "", "Don't allow");
    no.type = "button";
    no.dataset.action = "refuse";
    no.addEventListener("click", () => post({ cancel: {} }));
    const yes = el("button", "primary", "Allow");
    yes.type = "button";
    yes.dataset.action = "allow";
    yes.addEventListener("click", () => post({ allow: {} }));
    const box = el("div", "dialog asking",
      el("h1", "", `Let ${req.file} use this computer?`),
      el("p", "", "Nothing of it has run yet. It wants to:"), list,
      el("p", "hint", "gooey remembers a yes for this page, until what it wants, or a pack in it, changes."),
      el("div", "actions", no, yes));
    // The box and not a button: a key still held from the picker, or typed
    // for another window, answers nothing.
    box.tabIndex = -1;
    view.replaceChildren(box);
    box.focus();
  }

  doc.addEventListener("keydown", (e: KeyboardEvent) => {
    if (dead) return;
    if (mode === "ask") {
      // The buttons keep Tab, Enter and Space; Escape is a no.
      if (e.key === "Escape") { e.preventDefault(); if (!e.repeat) post({ cancel: {} }); }
      else if (e.repeat && e.key !== "Tab") e.preventDefault();
      return;
    }
    if (mode === "picker") {
      if (e.repeat) return;
      // Radios and buttons keep their own keys; Enter opens, Escape cancels.
      if (e.key === "Escape") { e.preventDefault(); post({ cancel: {} }); }
      else if (e.key === "Enter" && (e.target as HTMLElement | null)?.tagName !== "BUTTON") {
        e.preventDefault();
        view.querySelector<HTMLElement>("[data-action=open]")?.click();
      }
      return;
    }
    // A key the input method took. WebKit sends the one that ends a
    // composition after compositionend, so only its code still says so.
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === BAR_KEY && barred && !e.ctrlKey && !e.altKey && !e.shiftKey && !e.metaKey) {
      e.preventDefault();
      if (!e.repeat) switchLook();
      return;
    }
    // ctrl+v is the browser's paste: the paste event below sends the text.
    const letter = shortcutKey(e).toLowerCase();
    if (e.ctrlKey && !e.altKey && letter === "v") return;
    // ctrl+c and ctrl+x: the browser copies text selected in the page, and
    // the app's own selection goes to the clipboard in the copy event that
    // follows. The app gets the key too, for its own copy, or as its quit key.
    const c = e.ctrlKey && !e.altKey && !e.shiftKey ? letter : "";
    if (c === "c" && selectedText()) return;
    const ev = keyEvent(e);
    if (ev === null) return;
    if (!(c === "c" || c === "x")) e.preventDefault();
    post(ev);
  });
  const selectedText = (): string => win.getSelection?.()?.toString() ?? "";
  for (const kind of ["copy", "cut"]) {
    doc.addEventListener(kind, (e: Event) => {
      if (!live() || selectedText()) return;
      const f = focusedField(root);
      // A password's value is bullets here, never its text.
      if (!f?.selection || f.hints?.kind === "password") return;
      const t = [...String(f.value ?? "")].slice(f.selection[0], f.selection[1]).join("");
      if (!t) return;
      (e as ClipboardEvent).clipboardData?.setData("text/plain", t);
      e.preventDefault();
    });
  }
  // Outside a field the page has no editable element with the focus, so
  // WebKit enables its Paste command (Ctrl+V's key binding, the macOS Edit
  // menu's Paste) only when this event is cancelled (WebCore
  // Editor::canDHTMLPaste). The text still arrives only through the paste
  // event below.
  doc.addEventListener("beforepaste", (e: Event) => {
    if (dead || mode !== "tree") return;
    e.preventDefault();
  });
  doc.addEventListener("paste", (e: Event) => {
    if (dead || mode !== "tree") return;
    const t = (e as ClipboardEvent).clipboardData?.getData("text/plain");
    e.preventDefault();
    if (t) post({ paste: { text: t } });
  });

  (win as unknown as { gooey: object }).gooey = { tree, picker, ask, error };
}

if (typeof window !== "undefined") mount(window);
