// The Web engine's page: it draws the running app's gooey.view.v0 tree
// and sends the window's input to the host
// (docs/specs/2026-12-21-gooey-web-engine.md, Surfaces 2 and 3).
//
// The page draws the cells and pictures the app drew (the message's
// `screen`), so a document looks here as it does in a terminal: its
// layers, its menus, its hidden parts. Over them lies the tree, invisible:
// it gives a screen reader the parts and the pointer its shape.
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
  style?: Style; children?: TreeNode[];
}
// A stretch of one row's cells in one style: text t from column x, w wide.
export interface Span { x: number; w: number; t: string; s?: number }
export interface Picture { bounds: Bounds; src: string }
// What the app has drawn: its cells, and the pictures over them.
export interface Screen { styles: Style[]; rows: Span[][]; images?: Picture[] }
export interface TreeMessage { v: number; rev: number; cols: number; rows: number; title?: string; root: TreeNode; screen: Screen }
export interface PickerRequest { file: string; engines: string[] }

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
#view.wait { padding: 20px 24px; }
#screen { position: relative; font: 15px/normal "Cascadia Mono", "Cascadia Code", Consolas, ui-monospace, "SF Mono", Menlo, "DejaVu Sans Mono", monospace;
  font-variant-ligatures: none; font-kerning: none; cursor: default; }
.row { position: absolute; left: 0; white-space: pre; }
.row span { position: absolute; top: 0; overflow: hidden; white-space: pre; }
.row span.wide { text-align: center; }
.picture { position: absolute; user-select: none; pointer-events: none; }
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

const NAMED: Record<string, string> = {
  Tab: "tab", Enter: "enter", Escape: "esc", Backspace: "backspace", Delete: "delete",
  ArrowUp: "up", ArrowDown: "down", ArrowLeft: "left", ArrowRight: "right",
  Home: "home", End: "end", PageUp: "pageup", PageDown: "pagedown",
};

// The input event a key press makes, in Gooey gesture syntax, or null for
// a key the page leaves alone: a bare modifier, Meta combinations the
// desktop owns, and every key Gooey has no gesture name for (the browser
// keeps F1-F12 and Insert; input.ParseGesture knows the named keys above).
export function keyEvent(e: {
  key: string; ctrlKey: boolean; altKey: boolean; shiftKey: boolean; metaKey: boolean;
  getModifierState?: (m: string) => boolean;
}): object | null {
  const k = e.key;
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
    const name = k === " " ? "space" : e.altKey && e.shiftKey ? k : k.toLowerCase();
    return { keys: { gestures: [(e.ctrlKey ? "ctrl+" : "") + (e.altKey ? "alt+" : "") + name] } };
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
  doc.body.append(app);
  app.focus();

  let mode: "tree" | "picker" = "tree";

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
  const parts = el("div");
  parts.id = "parts";
  screen.append(cells, pictures, parts);

  // One cell in CSS pixels, measured once the screen is in the page.
  let cw = 0, ch = 0;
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
    ch = r && r.height > 0 ? Math.round(r.height) : 18;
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

  function span(r: Span, st: Style): HTMLElement {
    const e = el("span", [...r.t].length === r.w ? "" : "wide", r.t);
    e.style.left = edge(r.x, cw);
    e.style.width = across(r.x, r.w, cw);
    e.style.height = "100%";
    const { fg, bg } = colors(st);
    if (bg) e.style.backgroundColor = bg;
    const shape = block(r.t.codePointAt(0) ?? 0);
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
  function drawCells(msg: TreeMessage): void {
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
      const styled = runs.map((r): [Span, Style] => [{ x: r.x, w: r.w, t: r.t }, s.styles[r.s ?? 0] ?? {}]);
      const key = JSON.stringify(styled);
      if (drawn[y] === key) return;
      drawn[y] = key;
      cells.children[y]?.replaceChildren(...styled.map(([r, st]) => span(r, st)));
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
    });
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
  function under(n: TreeNode | null, x: number, y: number): TreeNode | null {
    if (!n) return null;
    let hit: TreeNode | null = null;
    for (const c of n.children ?? []) hit = under(c, x, y) ?? hit;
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

  // The app is as large as the window, as it is as large as its terminal.
  let asked = "";
  function fit(): void {
    if (dead || mode !== "tree" || !root || !(win.innerWidth > 0) || !(win.innerHeight > 0)) return;
    const cols = Math.max(20, Math.min(1000, Math.floor(win.innerWidth / cw)));
    const rows = Math.max(5, Math.min(500, Math.floor(win.innerHeight / ch)));
    if (asked === `${cols}x${rows}`) return;
    asked = `${cols}x${rows}`;
    post({ resize: { cols, rows } });
  }
  win.addEventListener("resize", () => {
    if (mode !== "tree" || !root) return;
    measure(); // another monitor can have another scale
    fit();
  });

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
    root = msg.root;
    drawCells(msg);
    drawPictures(msg.screen.images ?? []);
    const key = `${cw}x${ch}` + JSON.stringify(msg.root);
    if (key !== parted) {
      parted = key;
      parts.replaceChildren(...part(msg.root));
    }
    fit();
    // Gooey owns focus; the page only keeps the window's keyboard on it.
    if (doc.activeElement !== app) app.focus();
  }

  // The mouse, as a terminal reports it: presses, releases, moves between
  // cells and the wheel, each at a cell.
  let lastMove = "";
  const BUTTONS = ["left", "middle", "right"];
  function mouse(kind: string, e: MouseEvent, button = ""): TreeNode | null {
    const r = screen.getBoundingClientRect();
    const x = Math.floor((e.clientX - r.left) / cw), y = Math.floor((e.clientY - r.top) / ch);
    const at = under(root, x, y);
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
    const at = mouse("press", e, BUTTONS[e.button] ?? "left");
    // A press on a control is the app's alone; elsewhere it can also start
    // selecting text, for the browser's own copy.
    if (at || e.button !== 0) e.preventDefault();
    app.focus();
  });
  doc.addEventListener("mouseup", (e) => { if (live()) mouse("release", e, BUTTONS[e.button] ?? "left"); });
  doc.addEventListener("mousemove", (e) => {
    if (live()) mouse("move", e, e.buttons & 1 ? "left" : e.buttons & 4 ? "middle" : e.buttons & 2 ? "right" : "");
  });
  app.addEventListener("contextmenu", (e) => { if (live()) e.preventDefault(); });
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
  const dialog = (): void => { app.classList.remove("live"); view.className = "wait"; };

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

  doc.addEventListener("keydown", (e: KeyboardEvent) => {
    if (dead) return;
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
    // ctrl+v is the browser's paste: the paste event below sends the text.
    if (e.ctrlKey && !e.altKey && e.key.toLowerCase() === "v") return;
    // ctrl+c and ctrl+x: the browser copies text selected in the page, and
    // the app's own selection goes to the clipboard in the copy event that
    // follows. The app gets the key too, for its own copy, or as its quit key.
    const c = e.ctrlKey && !e.altKey && !e.shiftKey ? e.key.toLowerCase() : "";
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
  // The page has no editable element, so WebKit enables its Paste command
  // (Ctrl+V's key binding, the macOS Edit menu's Paste) only when this
  // event is cancelled (WebCore Editor::canDHTMLPaste). The text still
  // arrives only through the paste event below.
  doc.addEventListener("beforepaste", (e: Event) => {
    if (dead || mode === "picker") return;
    e.preventDefault();
  });
  doc.addEventListener("paste", (e: Event) => {
    if (dead || mode === "picker") return;
    const t = (e as ClipboardEvent).clipboardData?.getData("text/plain");
    e.preventDefault();
    if (t) post({ paste: { text: t } });
  });

  (win as unknown as { gooey: object }).gooey = { tree, picker, error };
}

if (typeof window !== "undefined") mount(window);
