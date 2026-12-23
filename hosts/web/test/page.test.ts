import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createHash } from "node:crypto";
import { spawnSync } from "node:child_process";
import { writeFileSync, mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { runInNewContext } from "node:vm";
import { parseHTML } from "linkedom";
import { keyEvent, mount, type Picture, type Span, type Style, type TreeMessage, type TreeNode } from "../src/main.js";

type Win = Window & typeof globalThis;

function setup() {
  const { window } = parseHTML("<!doctype html><html><head></head><body></body></html>");
  const posted: unknown[] = [];
  (window as unknown as { ipc: object }).ipc = { postMessage: (s: string) => posted.push(JSON.parse(s)) };
  // No size of its own: a test that wants the resize sets one.
  Object.assign(window, { innerWidth: 0, innerHeight: 0 });
  mount(window as unknown as Win);
  const g = (window as unknown as { gooey: { tree(m: TreeMessage): void; picker(r: object): void } }).gooey;
  const doc = window.document;
  const key = (init: Record<string, unknown>) => {
    // linkedom has no KeyboardEvent or MouseEvent: a plain Event carries the fields.
    const e = Object.assign(new window.Event("keydown", { bubbles: true, cancelable: true }), init);
    doc.dispatchEvent(e);
    return e;
  };
  const click = (target: Element, init: Record<string, unknown> = {}) =>
    target.dispatchEvent(Object.assign(new window.Event("click", { bubbles: true }), init));
  // A mouse event at the middle of a cell: the screen is at the window's corner.
  const mouse = (type: string, x: number, y: number, init: Record<string, unknown> = {}) => {
    const e = Object.assign(new window.Event(type, { bubbles: true, cancelable: true }), { button: 0, buttons: 0, clientX: (x + 0.5) * 9, clientY: (y + 0.5) * 18, ...init });
    const screen = doc.querySelector("#screen") as unknown as { getBoundingClientRect(): object } | null;
    if (screen) screen.getBoundingClientRect = () => ({ left: 0, top: 0, width: 720, height: 432 });
    doc.querySelector("#app")!.dispatchEvent(e);
    return e;
  };
  return { window, doc, posted, g, key, click, mouse };
}

const b = (x: number, y: number, w: number, h: number) => ({ x, y, w, h });
interface Drawn { styles?: Style[]; rows?: Span[][]; images?: Picture[] }
const msg = (root: TreeNode, drawn: Drawn = {}): TreeMessage => ({
  v: 0, rev: 1, cols: 80, rows: 24, title: "t", root,
  screen: { styles: [{}, ...(drawn.styles ?? [])], rows: drawn.rows ?? [], ...(drawn.images && { images: drawn.images }) },
});
const at = (x: number, t: string, s?: number): Span => ({ x, w: [...t].length, t, ...(s !== undefined && { s }) });
// The page's cell where nothing can be measured, as in this DOM.
const CW = 9, CH = 18;
const empty: TreeNode = { role: "stack", bounds: b(0, 0, 80, 24) };
const rowText = (doc: Document, y: number) => doc.querySelectorAll(".row")[y]!.textContent;

test("the screen in hello.tree.json is drawn row by row", () => {
  const { g, doc } = setup();
  const fixture = JSON.parse(readFileSync(new URL("../../../fixtures/hello.tree.json", import.meta.url), "utf8")) as TreeMessage;
  g.tree(fixture);
  assert.equal(doc.querySelectorAll(".row").length, fixture.rows);
  fixture.screen.rows.forEach((runs, y) => assert.equal(rowText(doc, y), runs.map((r) => r.t).join("")));
  assert.equal(rowText(doc, 0), "hello, WORLD");
  assert.equal(doc.title, fixture.title);
});

test("a span is at its cell, in its style", () => {
  const { g, doc } = setup();
  g.tree(msg(empty, {
    styles: [{ fg: "#112233", bg: "#445566", bold: true, underline: true }, { fg: "#112233", bg: "#445566", reverse: true }, { reverse: true }],
    rows: [[at(3, "abc", 1)], [at(0, "x", 2), at(7, "y", 3), at(9, "z")]],
  }));
  const span = (y: number, i: number) => doc.querySelectorAll(".row")[y]!.children[i] as HTMLElement;
  const a = span(0, 0);
  assert.equal(a.style.left, `${3 * CW}px`);
  assert.equal(a.style.width, `${3 * CW}px`);
  assert.equal((a.parentElement as HTMLElement).style.top, "0px");
  assert.equal((span(1, 0).parentElement as HTMLElement).style.top, `${CH}px`);
  assert.equal(a.style.color, "#112233");
  assert.equal(a.style.backgroundColor, "#445566");
  assert.equal(a.style.fontWeight, "700");
  assert.equal(a.style.textDecoration, "underline");
  assert.equal(span(1, 0).style.color, "#445566");
  assert.equal(span(1, 0).style.backgroundColor, "#112233");
  assert.equal(span(1, 1).style.color, "var(--term-bg)");
  assert.equal(span(1, 1).style.backgroundColor, "var(--term-ink)");
  assert.equal(span(1, 2).style.color, "var(--term-ink)");
});

test("bold text in no color of its own is brighter, its reverse too", () => {
  const { g, doc } = setup();
  g.tree(msg(empty, { styles: [{ bold: true }, { bold: true, reverse: true }], rows: [[at(0, "a", 1), at(1, "b", 2)]] }));
  const [a, b] = [...doc.querySelectorAll(".row")[0]!.children] as HTMLElement[];
  assert.equal(a!.style.color, "var(--term-bright)");
  assert.equal(b!.style.backgroundColor, "var(--term-bright)");
});

test("a wide glyph keeps its cells and a block fills its own", () => {
  const { g, doc } = setup();
  g.tree(msg(empty, { styles: [{ fg: "#00ff00" }], rows: [[{ x: 0, w: 2, t: "世" }, at(2, "▄▄", 1), at(4, "▌", 1)]] }));
  const [wide, low, left] = [...doc.querySelectorAll(".row")[0]!.children] as HTMLElement[];
  assert.equal(wide!.className, "wide");
  assert.equal(wide!.style.width, `${2 * CW}px`);
  assert.equal(low!.style.color, "transparent");
  assert.match(low!.style.backgroundImage, /#00ff00/);
  assert.equal(low!.style.backgroundSize, "100% 9px");
  assert.match(left!.style.backgroundImage, /50%/);
});

test("only a changed row is drawn again", () => {
  const { g, doc } = setup();
  g.tree(msg(empty, { rows: [[at(0, "same")], [at(0, "one")]] }));
  const kept = doc.querySelectorAll(".row")[0]!.children[0];
  g.tree(msg(empty, { rows: [[at(0, "same")], [at(0, "two")]] }));
  assert.equal(doc.querySelectorAll(".row")[0]!.children[0], kept);
  assert.equal(rowText(doc, 1), "two");
});

test("a picture is over its cells, and only from the message", () => {
  const { g, doc } = setup();
  const src = "data:image/png;base64,AAAA";
  g.tree(msg(empty, { images: [{ bounds: b(2, 1, 6, 3), src }, { bounds: b(0, 0, 1, 1), src: "https://example.com/a.png" }] }));
  const [p, other] = [...doc.querySelectorAll("img")] as unknown as HTMLElement[];
  assert.equal(p!.getAttribute("src"), src);
  assert.equal(p!.style.left, `${2 * CW}px`);
  assert.equal(p!.style.height, `${3 * CH}px`);
  assert.equal(other!.getAttribute("src"), null);
  g.tree(msg(empty));
  assert.equal(doc.querySelectorAll("img").length, 0);
});

test("the parts are there for a screen reader", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "stack", bounds: b(0, 0, 20, 9), children: [
    { id: "r/0", role: "button", label: "Go", focused: true, states: { disabled: true }, bounds: b(0, 0, 9, 1) },
    { role: "check", label: "rush", value: false, states: { checked: true }, hints: { switch: false }, bounds: b(0, 1, 9, 1) },
    { role: "check", label: "on", value: false, hints: { switch: true }, bounds: b(0, 2, 9, 1) },
    { role: "choice", value: 1, hints: { options: ["S", "M", "L"] }, bounds: b(0, 3, 9, 1) },
    { role: "field", name: "Who", value: "ab", bounds: b(0, 4, 9, 1) },
    { role: "progress", value: 40, bounds: b(0, 5, 9, 1) },
    { role: "mystery", bounds: b(0, 6, 9, 1), children: [{ role: "text", label: "inner", bounds: b(0, 6, 9, 1) }] },
    { role: "tab", label: "Settings", bounds: b(0, 7, 9, 1) },
  ] }));
  const parts = doc.querySelector("#parts")!;
  const get = (sel: string) => parts.querySelector(sel)!;
  assert.equal(get("[role=button]").getAttribute("aria-label"), "Go");
  assert.equal(get("[role=button]").getAttribute("aria-disabled"), "true");
  assert.equal(parts.querySelectorAll("[data-focused]").length, 1);
  assert.equal(get("[role=checkbox]").getAttribute("aria-checked"), "true");
  assert.equal(get("[role=switch]").getAttribute("aria-checked"), "false");
  assert.equal(get("[role=radio][aria-checked=true]").textContent, "M");
  assert.equal(get("[role=textbox]").getAttribute("aria-label"), "Who");
  assert.equal(get("[role=textbox]").textContent, "ab");
  assert.equal(get("[role=progressbar]").getAttribute("aria-valuenow"), "40");
  assert.ok(parts.textContent!.includes("inner"));
  assert.ok(parts.textContent!.includes("Settings"));
});

test("the mouse is reported at its cell", () => {
  const { g, posted, mouse, doc } = setup();
  mouse("mousedown", 1, 1);
  assert.deepEqual(posted, [], "nothing before the app is there");
  g.tree(msg({ role: "stack", bounds: b(0, 0, 80, 24), children: [{ role: "button", label: "go", bounds: b(10, 4, 8, 3) }] }));
  posted.length = 0;
  assert.ok(mouse("mousedown", 14, 5).defaultPrevented);
  mouse("mouseup", 14, 5);
  mouse("mousemove", 15, 5, { buttons: 1 });
  mouse("mousemove", 15, 5, { buttons: 1 });
  mouse("mousemove", 40, 9, { ctrlKey: true });
  // Off the controls a press may also select text in the page.
  assert.ok(!mouse("mousedown", 40, 9).defaultPrevented);
  mouse("mousedown", 40, 9, { button: 2 });
  assert.deepEqual(posted, [
    { mouse: { kind: "press", x: 14, y: 5, button: "left" } },
    { mouse: { kind: "release", x: 14, y: 5, button: "left" } },
    { mouse: { kind: "move", x: 15, y: 5, button: "left" } },
    { mouse: { kind: "move", x: 40, y: 9, ctrl: true } },
    { mouse: { kind: "press", x: 40, y: 9, button: "left" } },
    { mouse: { kind: "press", x: 40, y: 9, button: "right" } },
  ]);
  mouse("mousemove", 11, 4);
  assert.equal((doc.querySelector("#screen") as HTMLElement).style.cursor, "pointer");
});

test("the wheel is one event for each step", () => {
  const { g, posted, mouse } = setup();
  g.tree(msg(empty));
  posted.length = 0;
  mouse("wheel", 2, 3, { deltaY: 100, deltaMode: 0 });
  mouse("wheel", 2, 3, { deltaY: 20, deltaMode: 0 });
  mouse("wheel", 2, 3, { deltaY: -40, deltaMode: 0 });
  assert.deepEqual(posted.map((p) => (p as { mouse: { kind: string } }).mouse.kind), ["wheeldown", "wheeldown", "wheeldown", "wheelup"]);
});

test("the app is asked to be as large as the window, once for each size", () => {
  const { window, g, posted } = setup();
  const w = window as unknown as { innerWidth: number; innerHeight: number };
  w.innerWidth = 100 * CW + 4;
  w.innerHeight = 30 * CH + 4;
  g.tree(msg(empty));
  g.tree(msg(empty));
  assert.deepEqual(posted, [{ resize: { cols: 100, rows: 30 } }]);
});

test("ctrl+c reaches the app and the browser, and copies the app's selection", () => {
  const { window, doc, g, key, posted } = setup();
  const field = (extra: object): TreeNode => ({ role: "stack", bounds: b(0, 0, 9, 1), children: [{ role: "field", value: "hello", focused: true, bounds: b(0, 0, 9, 1), ...extra }] });
  const copy = () => {
    let text = "";
    const e = Object.assign(new window.Event("copy", { bubbles: true, cancelable: true }), { clipboardData: { setData: (_: string, t: string) => { text = t; } } });
    doc.dispatchEvent(e);
    return text;
  };
  g.tree(msg(field({ selection: [1, 4] })));
  posted.length = 0;
  assert.ok(!key({ key: "c", ctrlKey: true }).defaultPrevented);
  assert.deepEqual(posted, [{ keys: { gestures: ["ctrl+c"] } }]);
  assert.equal(copy(), "ell");
  g.tree(msg(field({ selection: [1, 4], value: "•••••", hints: { kind: "password" } })));
  assert.equal(copy(), "");
  g.tree(msg(field({})));
  assert.equal(copy(), "");
});

test("text selected in the page is the browser's to copy", () => {
  const { window, g, key, posted } = setup();
  g.tree(msg(empty));
  posted.length = 0;
  (window as unknown as { getSelection(): object }).getSelection = () => ({ toString: () => "picked" });
  key({ key: "c", ctrlKey: true });
  assert.deepEqual(posted, []);
});

test("loading shows before the first message", () => {
  const { doc, g } = setup();
  assert.equal(doc.querySelector("#view")!.textContent, "Loading\u2026");
  g.tree(msg(empty, { rows: [[at(0, "x")]] }));
  assert.equal(doc.querySelector("#view")!.textContent, "x");
});

test("typing posts keys.text", () => {
  const { key, posted } = setup();
  const e = key({ key: "a" });
  key({ key: "A", shiftKey: true });
  key({ key: " " });
  assert.deepEqual(posted, [{ keys: { text: "a" } }, { keys: { text: "A" } }, { keys: { text: " " } }]);
  assert.ok(e.defaultPrevented);
});

test("tab posts keys.gestures and the browser does not act", () => {
  const { key, posted } = setup();
  const t = key({ key: "Tab" });
  key({ key: "Tab", shiftKey: true });
  key({ key: "Enter" });
  const bs = key({ key: "Backspace" });
  key({ key: "ArrowLeft" });
  key({ key: "n", ctrlKey: true });
  assert.deepEqual(posted, [
    { keys: { gestures: ["tab"] } }, { keys: { gestures: ["shift+tab"] } },
    { keys: { gestures: ["enter"] } }, { keys: { gestures: ["backspace"] } },
    { keys: { gestures: ["left"] } }, { keys: { gestures: ["ctrl+n"] } },
  ]);
  assert.ok(t.defaultPrevented && bs.defaultPrevented);
});

test("a bare modifier posts nothing", () => {
  const { key, posted } = setup();
  key({ key: "Shift", shiftKey: true });
  key({ key: "Control", ctrlKey: true });
  assert.deepEqual(posted, []);
});

test("the picker posts pick with always", () => {
  const { g, doc, posted, click } = setup();
  g.picker({ file: "hello.gooey", engines: ["console", "web"] });
  assert.ok(doc.body.textContent!.includes("hello.gooey"));
  const radios = doc.querySelectorAll<HTMLInputElement>("input[type=radio]");
  assert.equal(radios.length, 2);
  assert.equal(radios[0]!.checked, true);
  radios[0]!.checked = false;
  radios[1]!.checked = true;
  (doc.querySelector("input[type=checkbox]") as HTMLInputElement).checked = true;
  click(doc.querySelector("[data-action=open]")!);
  assert.deepEqual(posted, [{ pick: { engine: "web", always: true } }]);
});

test("cancel posts cancel", () => {
  const { g, doc, posted, click, key } = setup();
  g.picker({ file: "a.gooey", engines: ["console"] });
  click(doc.querySelector("[data-action=cancel]")!);
  key({ key: "Escape" });
  assert.deepEqual(posted, [{ cancel: {} }, { cancel: {} }]);
});

test("in the picker keys are not sent to the app", () => {
  const { g, key, posted } = setup();
  g.picker({ file: "a.gooey", engines: ["console", "web"] });
  key({ key: "a" });
  key({ key: "Tab" });
  assert.deepEqual(posted, []);
});

const k = (key: string, mods: Record<string, unknown> = {}) =>
  keyEvent({ key, ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, ...mods });
const text = (t: string) => ({ keys: { text: t } });
const gest = (g: string) => ({ keys: { gestures: [g] } });

test("AltGr sends the character as text", () => {
  assert.deepEqual(k("@", { ctrlKey: true, altKey: true }), text("@"));
  assert.deepEqual(k("\u20ac", { ctrlKey: true, altKey: true }), text("\u20ac"));
  assert.deepEqual(k("{", { getModifierState: (m: string) => m === "AltGraph" }), text("{"));
});

test("Option on macOS sends the produced character as text", () => {
  assert.deepEqual(k("\u00e5", { altKey: true }), text("\u00e5"));
  assert.deepEqual(k("@", { altKey: true }), text("@"));
});

test("alt with an ASCII letter or digit stays a gesture; shift keeps the case", () => {
  assert.deepEqual(k("x", { altKey: true }), gest("alt+x"));
  assert.deepEqual(k("3", { altKey: true }), gest("alt+3"));
  assert.deepEqual(k("A", { altKey: true, shiftKey: true }), gest("alt+A"));
  assert.deepEqual(k("A", { ctrlKey: true, shiftKey: true }), gest("ctrl+a"));
});

test("insert and function keys are left to the browser", () => {
  assert.equal(k("Insert"), null);
  assert.equal(k("F1"), null);
  assert.equal(k("F11"), null);
});

test("a held key in the picker acts once", () => {
  const { g, key, posted } = setup();
  g.picker({ file: "a.gooey", engines: ["console"] });
  key({ key: "Escape" });
  key({ key: "Escape", repeat: true });
  key({ key: "Enter", repeat: true });
  assert.deepEqual(posted, [{ cancel: {} }]);
});

test("an engine named constructor does not throw", () => {
  const { g, doc } = setup();
  g.picker({ file: "a.gooey", engines: ["constructor", "toString"] });
  assert.ok(doc.body.textContent!.includes("constructor"));
});

test("ctrl+alt with an ASCII letter is a gesture; AltGraph state makes text", () => {
  assert.deepEqual(k("t", { ctrlKey: true, altKey: true }), gest("ctrl+alt+t"));
  assert.deepEqual(k("@", { ctrlKey: true, altKey: true, getModifierState: (m: string) => m === "AltGraph" }), text("@"));
  assert.deepEqual(k("e", { ctrlKey: true, altKey: true, getModifierState: (m: string) => m === "AltGraph" }), text("e"));
});

const gooeyOf = (w: unknown) => (w as { gooey: { error(m: object): void; tree(m: TreeMessage): void; picker(r: object): void } }).gooey;

test("loading shows before the first picker too", () => {
  const { doc, g } = setup();
  g.picker({ file: "a.gooey", engines: ["console"] });
  assert.ok(!doc.querySelector("#view")!.textContent!.includes("Loading"));
});

test("error shows the message as text", () => {
  const { window, doc, g } = setup();
  g.tree(msg({ role: "text", label: "app", bounds: b(0, 0, 1, 1) }));
  gooeyOf(window).error({ message: "<img src=x onerror=1> could not open" });
  const v = doc.querySelector("#view")!;
  assert.equal(v.querySelector("pre")!.textContent, "<img src=x onerror=1> could not open");
  assert.equal(v.querySelector("img"), null);
});

test("error replaces the picker", () => {
  const { window, doc, g } = setup();
  g.picker({ file: "a.gooey", engines: ["console"] });
  gooeyOf(window).error({ message: "boom" });
  assert.equal(doc.querySelector("#view pre")!.textContent, "boom");
  assert.equal(doc.querySelector("input"), null);
});

test("no input after error", () => {
  const { window, doc, g, key, posted, mouse } = setup();
  g.tree(msg({ role: "button", label: "go", bounds: b(0, 0, 4, 1) }));
  gooeyOf(window).error({ message: "boom" });
  key({ key: "a" });
  key({ key: "Tab" });
  mouse("mousedown", 1, 0);
  mouse("mousemove", 2, 0);
  paste(doc, "x");
  g.tree(msg({ role: "text", label: "late", bounds: b(0, 0, 1, 1) }));
  assert.equal(doc.querySelector("#view pre")!.textContent, "boom");
  assert.deepEqual(posted, []);
});

test("no pick or cancel after error", () => {
  const { window, doc, g, key, posted, click } = setup();
  g.picker({ file: "a.gooey", engines: ["console"] });
  const open = doc.querySelector("[data-action=open]")!;
  const cancel = doc.querySelector("[data-action=cancel]")!;
  gooeyOf(window).error({ message: "boom" });
  click(open);
  click(cancel);
  key({ key: "Escape" });
  assert.deepEqual(posted, []);
});

function paste(doc: Document, t: string) {
  const e = Object.assign(new (doc.defaultView as unknown as { Event: typeof Event }).Event("paste", { bubbles: true, cancelable: true }), {
    clipboardData: { getData: (type: string) => (type === "text/plain" || type === "text" ? t : "") },
  });
  doc.dispatchEvent(e);
  return e;
}

test("a paste posts one paste event and no keys", () => {
  const { doc, posted } = setup();
  const e = paste(doc, "a\nb");
  assert.deepEqual(posted, [{ paste: { text: "a\nb" } }]);
  assert.ok(e.defaultPrevented);
});

// WebKit enables its Paste command (a key binding, or macOS's Edit menu)
// on a page with no editable element only when a beforepaste listener
// cancels the event (WebCore Editor::canDHTMLPaste).
function beforepaste(doc: Document) {
  const e = new (doc.defaultView as unknown as { Event: typeof Event }).Event("beforepaste", { bubbles: true, cancelable: true });
  doc.dispatchEvent(e);
  return e;
}

test("beforepaste is cancelled in the app, so WebKit enables Paste", () => {
  const { doc, g, posted } = setup();
  g.tree(msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1) }));
  assert.ok(beforepaste(doc).defaultPrevented);
  assert.deepEqual(posted, []);
});

test("beforepaste is left alone in the picker and after an error", () => {
  const { window, doc, g } = setup();
  g.picker({ file: "a.gooey", engines: ["console"] });
  assert.ok(!beforepaste(doc).defaultPrevented);
  g.tree(msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1) }));
  gooeyOf(window).error({ message: "boom" });
  assert.ok(!beforepaste(doc).defaultPrevented);
});

test("ctrl+shift+v is left to the browser too", () => {
  const { key, posted } = setup();
  const e = key({ key: "V", ctrlKey: true, shiftKey: true });
  assert.deepEqual(posted, []);
  assert.ok(!e.defaultPrevented);
});

test("ctrl+v is left to the browser so the paste event fires", () => {
  const { key, posted } = setup();
  const e = key({ key: "v", ctrlKey: true });
  assert.deepEqual(posted, []);
  assert.ok(!e.defaultPrevented);
});

test("the page never posts close", () => {
  const { key, posted, doc, g } = setup();
  g.tree(msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1) }));
  key({ key: "w", ctrlKey: true });
  key({ key: "F4", altKey: true });
  doc.dispatchEvent(new (doc.defaultView as unknown as { Event: typeof Event }).Event("beforeunload"));
  assert.ok(!JSON.stringify(posted).includes("close"));
});

test("the meta policy pins the inlined script", () => {
  const html = readFileSync(new URL("../../../dist/page.html", import.meta.url), "utf8");
  const head = html.slice(html.indexOf("<head>") + 6);
  assert.match(head.trimStart(), /^<meta http-equiv="Content-Security-Policy"/);
  const m = /<script>([\s\S]*)<\/script>/.exec(html);
  assert.ok(m);
  const hash = createHash("sha256").update(m[1]!, "utf8").digest("base64");
  const policy = `default-src 'none'; script-src 'sha256-${hash}'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; frame-src 'none'; form-action 'none'; base-uri 'none'`;
  assert.ok(head.trimStart().startsWith(`<meta http-equiv="Content-Security-Policy" content="${policy}">`), "meta policy");
  assert.equal(html.match(/<script/g)!.length, 1);
});

// The host calls the page after the load finishes, and WebKitGTK can say so
// before an inline module has run (build.sh), so the page's script is a
// classic one: run as the parser reaches it, it defines window.gooey there
// and then, and the picker it is given shows.
test("the inlined script is a classic script that defines window.gooey as it runs", () => {
  const html = readFileSync(new URL("../../../dist/page.html", import.meta.url), "utf8");
  assert.ok(!html.includes('type="module"'));
  const script = /<script>([\s\S]*)<\/script>/.exec(html)![1]!;
  const { window } = parseHTML("<!doctype html><html><head></head><body></body></html>");
  (window as unknown as { ipc: object }).ipc = { postMessage: () => {} };
  runInNewContext(script, { window });
  const g = (window as unknown as { gooey?: { picker(r: object): void } }).gooey;
  assert.ok(g, "window.gooey after the script ran");
  g.picker({ file: "hello.gooey", engines: ["console", "web"] });
  assert.equal(window.document.querySelector("h1")!.textContent, "Open hello.gooey with");
  assert.equal(window.document.querySelectorAll("input[name=engine]").length, 2);
});

test("the error view has a heading, the message as preformatted text and a way out", () => {
  const { window, doc, g } = setup();
  g.picker({ file: "hello.gooey", engines: ["console"] });
  gooeyOf(window).error({ message: "line one\n<b>two</b>" });
  const v = doc.querySelector("#view")!;
  assert.equal(v.querySelector("h1")!.textContent, "Couldn't open hello.gooey");
  const pre = v.querySelector("pre")!;
  assert.equal(pre.textContent, "line one\n<b>two</b>");
  assert.equal(pre.querySelector("b"), null);
  assert.ok(v.textContent!.includes("Close this window to quit."));
});

test("the error view without a known file says something went wrong", () => {
  const { window, doc } = setup();
  gooeyOf(window).error({ message: "boom" });
  assert.equal(doc.querySelector("#view h1")!.textContent, "Something went wrong");
});

test("the error view names the file a tree's title gives", () => {
  const { window, doc, g } = setup();
  g.tree({ ...msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1) }), title: "notes.gooey" });
  gooeyOf(window).error({ message: "boom" });
  assert.equal(doc.querySelector("#view h1")!.textContent, "Couldn't open notes.gooey");
});

test("build.sh refuses a script with a carriage return or an HTML comment opener", () => {
  const dir = mkdtempSync(join(tmpdir(), "gooey-web-"));
  const run = (body: string) => {
    const f = join(dir, "x.js");
    writeFileSync(f, body);
    return spawnSync("sh", [fileURLToPath(new URL("../../../build.sh", import.meta.url))], { env: { ...process.env, GOOEY_WEB_CHECK_JS: f } });
  };
  assert.equal(run("a\nb\n").status, 0);
  assert.notEqual(run("a\r\nb").status, 0);
  assert.notEqual(run("var x = 1 <!-- 2").status, 0);
  assert.notEqual(run("'</script>'").status, 0);
});
