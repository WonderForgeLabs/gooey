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
import { keyEvent, mount, type TreeMessage, type TreeNode } from "../src/main.js";

type Win = Window & typeof globalThis;

function setup() {
  const { window } = parseHTML("<!doctype html><html><head></head><body></body></html>");
  const posted: unknown[] = [];
  (window as unknown as { ipc: object }).ipc = { postMessage: (s: string) => posted.push(JSON.parse(s)) };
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
  return { window, doc, posted, g, key, click };
}

const msg = (root: TreeNode): TreeMessage => ({ v: 0, rev: 1, cols: 80, rows: 24, title: "t", root });
const b = (x: number, y: number, w: number, h: number) => ({ x, y, w, h });

test("renders every role in hello.tree.json", () => {
  const { g, doc } = setup();
  const fixture = JSON.parse(readFileSync(new URL("../../../fixtures/hello.tree.json", import.meta.url), "utf8")) as TreeMessage;
  g.tree(fixture);
  assert.ok(doc.querySelector(".field"));
  assert.ok(doc.querySelector(".check"));
  assert.ok(doc.querySelector(".choice"));
  assert.ok(doc.querySelector(".btn"));
  assert.ok(doc.querySelector(".text"));
  assert.equal(doc.title, fixture.title);
});

test("focused node is marked", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "stack", bounds: b(0, 0, 9, 2), children: [
    { id: "r/0", role: "button", label: "a", bounds: b(0, 0, 9, 1) },
    { id: "r/1", role: "button", label: "b", focused: true, hovered: true, bounds: b(0, 1, 9, 1) },
  ] }));
  const focused = doc.querySelectorAll(".focused");
  assert.equal(focused.length, 1);
  assert.equal(focused[0]!.textContent, "b");
  assert.ok(focused[0]!.classList.contains("hovered"));
});

test("caret and selection are drawn in a field", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "field", value: "hello", focused: true, caret: 2, bounds: b(0, 0, 9, 1) }));
  const f = doc.querySelector(".field")!;
  assert.equal(f.textContent, "hello");
  assert.equal(f.querySelectorAll(".caret").length, 1);
  assert.equal(f.children[2]!.className, "caret");
  g.tree(msg({ role: "field", value: "hello", focused: true, caret: 4, selection: [1, 4], bounds: b(0, 0, 9, 1) }));
  const f2 = doc.querySelector(".field")!;
  assert.equal(f2.querySelectorAll(".caret").length, 0);
  assert.equal([...f2.querySelectorAll(".sel")].map((s) => s.textContent).join(""), "ell");
});

test("the app's style is applied", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1), style: { fg: "#112233", bg: "#445566", bold: true, dim: true, underline: true } }));
  const t = doc.querySelector(".text") as HTMLElement;
  assert.equal(t.style.color, "#112233");
  assert.equal(t.style.background, "#445566");
  assert.equal(t.style.fontWeight, "700");
  assert.equal(t.style.opacity, ".65");
  assert.equal(t.style.textDecoration, "underline");
  g.tree(msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1), style: { fg: "#112233", bg: "#445566", reverse: true } }));
  const r = doc.querySelector(".text") as HTMLElement;
  assert.equal(r.style.color, "#445566");
  assert.equal(r.style.background, "#112233");
});

test("check state and choice selection are drawn", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "stack", bounds: b(0, 0, 9, 2), children: [
    { role: "check", label: "rush", value: false, states: { checked: true }, hints: { switch: false }, bounds: b(0, 0, 9, 1) },
    { role: "choice", value: 1, hints: { options: ["S", "M", "L"] }, bounds: b(0, 1, 9, 1) },
  ] }));
  assert.ok(doc.querySelector(".check.on"));
  assert.equal(doc.querySelector(".choice .on")!.textContent, "M");
});

test("a disabled button posts nothing", () => {
  const { g, doc, posted, click } = setup();
  g.tree(msg({ role: "button", label: "x", states: { disabled: true }, bounds: b(0, 0, 4, 1) }));
  click(doc.querySelector(".btn")!);
  assert.deepEqual(posted, []);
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

test("a click posts the middle of the node's bounds", () => {
  const { g, doc, posted, click } = setup();
  g.tree(msg({ role: "button", label: "go", bounds: b(10, 4, 8, 3) }));
  click(doc.querySelector(".btn")!);
  assert.deepEqual(posted, [{ click: { x: 14, y: 5 } }]);
});

test("a choice click posts the middle of the option's span", () => {
  const { g, doc, posted, click } = setup();
  // spans are from the App's drawing: a wide option need not follow the text's length
  g.tree(msg({ role: "choice", value: 0, hints: { options: ["Small", "Medium"], spans: [[3, 7], [11, 10]] }, bounds: b(2, 3, 20, 3) }));
  click(doc.querySelectorAll(".choice span")[1]!);
  assert.deepEqual(posted, [{ click: { x: 16, y: 4 } }]);
  click(doc.querySelectorAll(".choice span")[0]!);
  assert.deepEqual(posted[1], { click: { x: 6, y: 4 } });
});

test("a choice without spans posts no click", () => {
  const { g, doc, posted, click } = setup();
  g.tree(msg({ role: "choice", value: 0, hints: { options: ["A"] }, bounds: b(2, 3, 20, 1) }));
  click(doc.querySelector(".choice span")!);
  assert.deepEqual(posted, []);
});

test("a bar click posts the fraction along the bar", () => {
  const { g, doc, posted, click } = setup();
  g.tree(msg({ role: "color", value: "#ff0000", hints: { r: 255, g: 0, b: 0, channel: 0, labelW: 3, barW: 21 }, bounds: b(5, 10, 40, 4) }));
  const bars = doc.querySelectorAll(".pbar");
  (bars[1] as unknown as { getBoundingClientRect(): object }).getBoundingClientRect = () => ({ left: 100, width: 200 });
  click(bars[1]!, { clientX: 200 });
  // half of 21 cells: round(0.5 * 20) = 10; row = channel 1
  assert.deepEqual(posted, [{ click: { x: 5 + 3 + 10, y: 11 } }]);
});

test("an unknown role folds into its children", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "mystery", bounds: b(0, 0, 9, 1), children: [
    { role: "", bounds: b(0, 0, 9, 1), children: [{ role: "text", label: "inner", bounds: b(0, 0, 9, 1) }] },
  ] }));
  assert.equal(doc.querySelector("#view")!.textContent, "inner");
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

test("an unknown role with a label and no children draws the label", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "tab", label: "Settings", bounds: b(0, 0, 9, 1) }));
  assert.equal(doc.querySelector("#view")!.textContent, "Settings");
});

test("a busy progress without a value shows a busy state", () => {
  const { g, doc } = setup();
  g.tree(msg({ role: "progress", states: { busy: true }, bounds: b(0, 0, 9, 1) }));
  const bar = doc.querySelector(".bar")!;
  assert.ok(bar.classList.contains("busy"));
  assert.equal(bar.getAttribute("aria-busy"), "true");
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

test("loading shows before the first message", () => {
  const { doc, g } = setup();
  assert.equal(doc.querySelector("#view")!.textContent, "Loading\u2026");
  g.tree(msg({ role: "text", label: "x", bounds: b(0, 0, 1, 1) }));
  assert.equal(doc.querySelector("#view")!.textContent, "x");
});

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
  const { window, doc, g, key, posted, click } = setup();
  g.tree(msg({ role: "button", label: "go", bounds: b(0, 0, 4, 1) }));
  const btn = doc.querySelector(".btn")!;
  gooeyOf(window).error({ message: "boom" });
  key({ key: "a" });
  key({ key: "Tab" });
  click(btn);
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

test("a choice option with no usable span looks disabled and posts nothing", () => {
  const { g, doc, posted, click } = setup();
  g.tree(msg({ role: "choice", value: 0, hints: { options: ["A", "B", "C", "D"], spans: [[1, 2], [3], ["x", 2], null] }, bounds: b(0, 0, 20, 1) }));
  const spans = doc.querySelectorAll(".choice span");
  assert.ok(!spans[0]!.classList.contains("inert"));
  for (const i of [1, 2, 3]) {
    assert.ok(spans[i]!.classList.contains("inert"), `option ${i} inert`);
    click(spans[i]!);
  }
  assert.deepEqual(posted, []);
});

test("a node with no bounds posts nothing", () => {
  const { g, doc, posted, click } = setup();
  g.tree(msg({ role: "stack", bounds: b(0, 0, 1, 1), children: [
    { role: "button", label: "x" },
    { role: "choice", value: 0, hints: { options: ["A"], spans: [[1, 2]] } },
  ] }));
  click(doc.querySelector(".btn")!);
  click(doc.querySelector(".choice span")!);
  assert.deepEqual(posted, []);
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
