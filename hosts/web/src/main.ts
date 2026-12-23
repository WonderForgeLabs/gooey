// The Web engine's page: it draws the running app's gooey.view.v0 tree
// and sends the window's input to the host
// (docs/specs/2026-12-21-gooey-web-engine.md, Surfaces 2 and 3).
//
// The page keeps no state of the app's: no editing, no focus, no
// selection. Every key and click goes to the host; the next tree shows
// what Gooey did. It is one module because build.sh inlines only this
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
export interface TreeMessage { v: number; rev: number; cols: number; rows: number; title?: string; root: TreeNode }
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
#app { min-height: 100vh; padding: 20px 24px; outline: none; }
#view { max-width: 720px; display: flex; flex-direction: column; gap: 10px; }
.stack { display: flex; flex-direction: column; gap: 8px; }
.stack.h { flex-direction: row; flex-wrap: wrap; align-items: center; gap: 12px; }
.group { border: 1px solid var(--line); border-radius: 8px; padding: 12px 14px 14px; background: var(--surface); }
.group > .title { font-size: 13px; font-weight: 600; color: var(--muted); margin-bottom: 8px; }
.text { white-space: pre-wrap; }
.btn { align-self: flex-start; padding: 6px 14px; border-radius: 6px; border: 1px solid var(--accent);
  background: var(--accent); color: var(--on-accent); cursor: pointer; user-select: none; font-weight: 500; }
.check { display: inline-flex; gap: 8px; align-items: center; cursor: pointer; user-select: none; }
.box { width: 17px; height: 17px; border: 1.5px solid var(--accent); border-radius: 4px; display: inline-grid;
  place-items: center; font-size: 12px; line-height: 1; color: var(--on-accent); background: var(--surface); }
.check.on .box { background: var(--accent); }
.check.switch .box { width: 30px; border-radius: 9px; justify-items: start; padding: 0 2px; }
.check.switch.on .box { justify-items: end; }
.choice { display: inline-flex; align-self: flex-start; border: 1px solid var(--line); border-radius: 6px; overflow: hidden; background: var(--surface); }
.choice span { padding: 6px 14px; cursor: pointer; user-select: none; }
.choice span + span { border-left: 1px solid var(--line); }
.choice span.inert { cursor: default; opacity: .6; }
.choice span.on { background: var(--accent); color: var(--on-accent); }
.field { padding: 6px 10px; border: 1px solid var(--line); border-radius: 6px; background: var(--surface);
  min-height: 34px; cursor: text; white-space: pre; overflow: hidden; }
.caret { display: inline-block; width: 2px; height: 1.1em; background: var(--ink); vertical-align: text-bottom;
  margin: 0 -1px; animation: blink 1.1s steps(1) infinite; }
.sel { background: var(--sel); }
.bar { height: 8px; border-radius: 4px; background: var(--track); overflow: hidden; }
.bar > div { height: 100%; background: var(--accent); }
.bar.busy > div { width: 30%; animation: slide 1.4s ease-in-out infinite alternate; }
@keyframes slide { from { margin-left: 0; } to { margin-left: 70%; } }
.picker { display: flex; flex-direction: column; gap: 6px; }
.prow { display: flex; align-items: center; gap: 10px; }
.plabel { width: 14px; color: var(--muted); }
.psel .plabel { color: var(--ink); font-weight: 700; }
.pbar { position: relative; flex: 1; height: 14px; border-radius: 7px; cursor: pointer; }
.psel .pbar { box-shadow: 0 0 0 2px var(--accent); }
.pmark { position: absolute; top: -3px; width: 4px; height: 20px; margin-left: -2px; background: #fff; border: 1px solid #1d1b26; border-radius: 2px; }
.pval { width: 64px; text-align: right; font-variant-numeric: tabular-nums; color: var(--muted); }
.pswatch { flex: 1; height: 22px; border-radius: 6px; border: 1px solid var(--line); }
.failure { margin-top: 10vh; }
.failure pre { margin: 0 0 14px; padding: 10px 12px; border-radius: 6px; background: var(--bg); border: 1px solid var(--line);
  font: 13px/1.5 ui-monospace, "SF Mono", Menlo, Consolas, monospace; white-space: pre-wrap; word-break: break-word; max-height: 50vh; overflow: auto; }
.failure .hint { margin: 0; color: var(--muted); font-size: 13px; }
.disabled { opacity: .55; cursor: default; }
.focused { outline: 2px solid var(--focus); outline-offset: 2px; border-radius: 6px; }
.hovered { filter: brightness(1.06); }
@keyframes blink { 50% { opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .caret, .bar.busy > div { animation: none; } }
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

  view.append(el("div", "text", "Loading\u2026"));

  const clickAt = (x: number, y: number): void => post({ click: { x, y } });
  const clickNode = (n: TreeNode): void => {
    const b = n.bounds;
    if (b) clickAt(b.x + Math.floor(b.w / 2), b.y + Math.floor(b.h / 2));
  };
  const onClick = (e: HTMLElement, n: TreeNode, f: (ev: MouseEvent) => void): void => {
    if (n.states?.disabled) return;
    e.addEventListener("click", (ev) => { ev.stopPropagation(); f(ev as MouseEvent); });
  };

  // The app's resolved style on top of the theme.
  function applyStyle(e: HTMLElement, n: TreeNode): void {
    const st = n.style;
    if (!st) return;
    let { fg, bg } = st;
    if (st.reverse) [fg, bg] = [bg || "var(--bg)", fg || "var(--ink)"];
    if (fg) e.style.color = fg;
    if (bg) e.style.background = bg;
    if (st.bold) e.style.fontWeight = "700";
    if (st.dim) e.style.opacity = ".65";
    if (st.underline) e.style.textDecoration = "underline";
  }
  function mark<T extends HTMLElement>(e: T, n: TreeNode): T {
    applyStyle(e, n);
    if (n.focused) e.classList.add("focused");
    if (n.hovered) e.classList.add("hovered");
    if (n.states?.disabled) e.classList.add("disabled");
    if (n.states?.invalid) { e.title = n.states.invalid; e.setAttribute("aria-invalid", "true"); }
    if (n.id) e.dataset.id = n.id;
    return e;
  }

  function draw(n: TreeNode): HTMLElement | null {
    const kids = (): HTMLElement[] => (n.children ?? []).map(draw).filter((c): c is HTMLElement => c !== null);
    const h = n.hints ?? {};
    switch (n.role) {
      case "stack":
        return mark(el("div", h.axis === "horizontal" ? "stack h" : "stack", ...kids()), n);
      case "group": {
        const g = el("div", "group");
        if (n.label) g.append(el("div", "title", n.label));
        g.append(el("div", "stack", ...kids()));
        return mark(g, n);
      }
      case "text":
        return mark(el("div", "text", String(n.value ?? n.label ?? "")), n);
      case "button": {
        const b = el("div", "btn", n.label ?? "");
        b.setAttribute("role", "button");
        onClick(b, n, () => clickNode(n));
        return mark(b, n);
      }
      case "check": {
        const on = n.states?.checked ?? n.value === true;
        const c = el("span", "check" + (on ? " on" : "") + (h.switch === true ? " switch" : ""));
        c.append(el("span", "box", on ? "✓" : ""), n.label ?? "");
        c.setAttribute("role", h.switch === true ? "switch" : "checkbox");
        c.setAttribute("aria-checked", String(on));
        onClick(c, n, () => clickNode(n));
        return mark(c, n);
      }
      case "choice": {
        const d = el("div", "choice");
        const opts = Array.isArray(h.options) ? (h.options as unknown[]).map(String) : [];
        // Option i is clicked at the middle of the App's own span for it.
        const spans = Array.isArray(h.spans) ? (h.spans as number[][]) : [];
        const bb = n.bounds;
        opts.forEach((o, i) => {
          const s = el("span", i === n.value ? "on" : "", o);
          const span = spans[i];
          if (bb && Array.isArray(span) && span.length === 2 && span.every((v) => typeof v === "number" && Number.isFinite(v))) {
            onClick(s, n, () => clickAt(span[0]! + Math.floor(span[1]! / 2), bb.y + Math.floor(bb.h / 2)));
          } else s.classList.add("inert");
          d.append(s);
        });
        return mark(d, n);
      }
      case "field": {
        const f = el("div", "field");
        const mask = h.kind === "password";
        const v = [...String(n.value ?? "")].map((ch) => (mask ? "•" : ch));
        const sel = n.selection;
        const at = n.caret ?? v.length;
        v.forEach((ch, i) => {
          if (n.focused && !sel && i === at) f.append(el("span", "caret"));
          f.append(el("span", sel && i >= sel[0] && i < sel[1] ? "sel" : "", ch));
        });
        if (n.focused && !sel && at >= v.length) f.append(el("span", "caret"));
        onClick(f, n, () => clickNode(n));
        return mark(f, n);
      }
      case "color": {
        const rgb = [Number(h.r) || 0, Number(h.g) || 0, Number(h.b) || 0];
        const d = el("div", "picker");
        ["R", "G", "B"].forEach((name, ch) => {
          const lo = rgb.slice(), hi = rgb.slice();
          lo[ch] = 0; hi[ch] = 255;
          const bar = el("div", "pbar");
          bar.style.background = `linear-gradient(90deg, rgb(${lo}), rgb(${hi}))`;
          const m = el("div", "pmark");
          m.style.left = `${(rgb[ch]! / 255) * 100}%`;
          bar.append(m);
          // A click lands on the same fraction along the app's own bar.
          onClick(bar, n, (ev) => {
            if (!n.bounds) return;
            const r = bar.getBoundingClientRect();
            const frac = r.width > 0 ? Math.min(1, Math.max(0, (ev.clientX - r.left) / r.width)) : 0;
            const barW = Number(h.barW) || 1;
            clickAt(n.bounds.x + (Number(h.labelW) || 0) + Math.round(frac * Math.max(0, barW - 1)), n.bounds.y + ch);
          });
          d.append(el("div", "prow" + (ch === h.channel ? " psel" : ""), el("div", "plabel", name), bar, el("div", "pval", String(rgb[ch]))));
        });
        const sw = el("div", "pswatch");
        if (typeof n.value === "string") sw.style.background = n.value;
        d.append(el("div", "prow", sw, el("div", "pval", String(n.value ?? ""))));
        return mark(d, n);
      }
      case "progress": {
        const pct = Math.max(0, Math.min(100, Number(n.value) || 0));
        const b = el("div", "bar");
        const fill = el("div");
        if (n.states?.busy && n.value === undefined) {
          b.classList.add("busy");
          b.setAttribute("aria-busy", "true");
        } else fill.style.width = `${pct}%`;
        b.append(fill);
        return mark(b, n);
      }
      default: {
        // An unknown role (or "") has no look of its own: its children stand in.
        const k = kids();
        if (k.length === 0) return n.label ? mark(el("div", "text", n.label), n) : null;
        return k.length === 1 ? k[0]! : el("div", "stack", ...k);
      }
    }
  }

  function tree(msg: TreeMessage): void {
    if (dead) return;
    mode = "tree";
    if (msg.title) { doc.title = msg.title; file = msg.title; }
    const scroller = doc.scrollingElement;
    const top = scroller?.scrollTop ?? 0;
    const next = draw(msg.root);
    view.replaceChildren(...(next ? [next] : []));
    if (scroller) scroller.scrollTop = top;
    // Gooey owns focus; the page only keeps the window's keyboard on it.
    if (doc.activeElement !== app) app.focus();
  }

  // The document's base name, once the host has named it: the picker's
  // file or a tree's title.
  let file = "";

  function error(e: { message: string }): void {
    view.replaceChildren(el("div", "dialog failure",
      el("h1", "", file ? `Couldn't open ${file}` : "Something went wrong"),
      el("pre", "", String(e.message)),
      el("p", "hint", "Close this window to quit.")));
    dead = true;
  }

  function picker(req: PickerRequest): void {
    if (dead) return;
    mode = "picker";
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
    const ev = keyEvent(e);
    if (ev === null) return;
    e.preventDefault();
    post(ev);
  });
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
