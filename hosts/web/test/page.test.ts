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
  // No size of its own: a test that wants the resize sets one. linkedom's
  // windows share what a test sets, so another's selection goes too.
  Object.assign(window, { innerWidth: 0, innerHeight: 0, getSelection: undefined });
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

// The desktop look: the same cells, with controls over them.
const desk = (root: TreeNode, rows: Span[][], styles: Style[] = []): TreeMessage => ({ ...msg(root, { rows, styles }), render: "desktop" });
const page = (...children: TreeNode[]): TreeNode => ({ role: "stack", bounds: b(0, 0, 80, 24), children });
const over = (doc: Document, cls: string) => [...doc.querySelectorAll(`#desk .${cls}`)] as HTMLElement[];

test("in the desktop look each control lies over its own cells", () => {
  const { g, doc } = setup();
  const rows = [
    [at(2, "[ Go ]"), at(10, "[x] rush"), at(20, "(\u25cf\u00b7\u00b7) wifi")],
    [at(0, " S "), at(3, "\u2502"), at(4, " M ", 1), at(7, "\u2502"), at(8, " L ")],
    [at(0, "name Ann"), at(8, "\u2588")],
    [at(0, "\u2588\u2588\u2588\u2588\u2591\u2591\u2591\u2591\u2591\u2591"), at(11, "40%")],
    [at(0, "\u256d\u2500 Box \u2500\u2500\u256e")],
    [at(0, "\u2502"), at(9, "\u2502")],
    [at(0, "\u2570\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u256f")],
  ];
  g.tree(desk(page(
    { role: "button", label: "Go", focused: true, bounds: b(2, 0, 6, 1) },
    { role: "check", label: "rush", states: { checked: true }, hints: { switch: false }, bounds: b(10, 0, 8, 1) },
    { role: "check", label: "wifi", value: false, hints: { switch: true }, bounds: b(20, 0, 10, 1) },
    { role: "choice", value: 1, hints: { options: ["S", "M", "L"], spans: [[0, 3], [4, 3], [8, 3]] }, bounds: b(0, 1, 11, 1) },
    { role: "field", value: "Ann", focused: true, caret: 3, hints: { kind: "text", prompt: 5 }, bounds: b(0, 2, 14, 1) },
    { role: "progress", value: 40, bounds: b(0, 3, 15, 1) },
    { role: "group", label: "Box", bounds: b(0, 4, 10, 3) },
  ), rows, [{ bold: true, reverse: true }]));
  assert.ok(doc.querySelector("#app")!.classList.contains("desktop"));
  const [button] = over(doc, "face");
  assert.equal(button!.textContent, "Go");
  assert.ok(button!.classList.contains("ring"));
  assert.equal(button!.style.left, `${2 * CW + 1}px`);
  assert.equal(button!.style.width, `${6 * CW - 2}px`);
  assert.equal(button!.style.height, "22px", "a desktop row is a third taller");
  assert.ok(over(doc, "box")[0]!.classList.contains("on"));
  assert.ok(!over(doc, "pill")[0]!.classList.contains("on"));
  assert.deepEqual(over(doc, "opt").map((o) => [o.textContent, o.classList.contains("on")]), [["S", false], ["M", true], ["L", false]]);
  const [field] = over(doc, "field");
  assert.equal(field!.textContent!.trimEnd(), "Ann");
  assert.equal(field!.style.left, `${5 * CW}px`, "the box starts after its prompt");
  assert.equal((field!.querySelector(".caret") as HTMLElement).style.left, `${3 * CW + 1}px`);
  assert.equal((over(doc, "track")[0]!.firstElementChild as HTMLElement).style.width, "40%");
  assert.equal(over(doc, "frame").length, 1);
  assert.deepEqual(over(doc, "t").map((t) => t.textContent), ["Box", "rush", "wifi", "name", "40%"]);
  // Under them the cells are all there, and none of their text is seen.
  rows.forEach((runs, y) => assert.equal(rowText(doc, y), runs.map((r) => r.t).join("")));
  for (const s of doc.querySelectorAll(".row > *")) if (s.textContent!.trim()) assert.equal((s as HTMLElement).style.color, "transparent", s.textContent!);
});

test("in the desktop look a part that is not what its cells say stays cells", () => {
  const { g, doc } = setup();
  g.tree(desk(page(
    { role: "button", label: "Go", bounds: b(0, 0, 6, 1) },
    { role: "button", label: "Go", covered: true, bounds: b(0, 1, 6, 1) },
    { role: "check", label: "rush", states: { checked: true }, bounds: b(0, 2, 8, 1) },
    { role: "progress", value: 90, bounds: b(0, 3, 10, 1) },
    { role: "group", label: "Box", bounds: b(0, 4, 5, 2) },
    { role: "field", value: "abc", bounds: b(0, 6, 9, 1) },
  ), [
    [at(0, "[ Stop ]")], [at(0, "[ Go ]")], [at(0, "[ ] rush")], [at(0, "\u2588\u2588\u2591\u2591\u2591\u2591\u2591\u2591\u2591\u2591")],
    [at(0, "\u256d\u2500\u2500\u2500\u256e")], [at(0, "\u2570\u2500men")], [at(0, "a menu")],
  ]));
  for (const cls of ["face", "box", "track", "frame", "field"]) assert.equal(over(doc, cls).length, 0, cls);
  assert.deepEqual(over(doc, "t").map((t) => t.textContent), ["[ Stop", "[ Go ]", "[ ] rush", "men", "a menu"]);
  // A frame's line that is left is as tall as its row.
  assert.match((doc.querySelectorAll(".row")[4]!.children[0] as HTMLElement).style.transform, /^scaleY\(1\.33/);
});

// A plain blank has no cell in the message, and a wide glyph has fewer cells
// than characters.
test("in the desktop look a label may start with a blank or a wide glyph", () => {
  const { g, doc } = setup();
  const wide = (x: number, t: string) => [...t].map((c, i) => ({ x: x + 2 * i, w: 2, t: c }));
  const family = "\u{1f468}\u200d\u{1f469}\u200d\u{1f467}";
  g.tree(desk(page(
    { role: "button", label: " OK", bounds: b(0, 0, 7, 1) },
    { role: "group", label: " Box", bounds: b(0, 1, 12, 2) },
    { role: "progress", value: 50, label: family, bounds: b(0, 3, 9, 1) },
    { role: "button", label: `${family} us`, bounds: b(0, 4, 9, 1) },
    { role: "text", label: "next", bounds: b(10, 4, 4, 1) },
    { role: "button", label: "\u4fdd\u5b58 OK", bounds: b(0, 5, 11, 1) },
    { role: "button", label: "\u8a2d\u5b9a", bounds: b(0, 6, 8, 1) },
    { role: "group", label: "\u8a2d\u5b9a", bounds: b(0, 7, 12, 2) },
    { role: "check", label: "\u4fdd\u5b58", states: { checked: true }, bounds: b(0, 9, 8, 1) },
  ), [
    [at(0, "["), at(3, "OK", 1), at(6, "]")],
    [at(0, "\u256d\u2500"), at(4, "Box"), at(8, "\u2500\u2500\u2500\u256e")],
    [at(0, "\u2570\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u256f")],
    [{ x: 0, w: 2, t: family }, at(3, "\u2588\u2588\u2588\u2591\u2591\u2591")],
    [at(0, "["), { x: 2, w: 2, t: family }, at(5, "us"), at(8, "]"), at(10, "next")],
    [at(0, "["), ...wide(2, "\u4fdd\u5b58"), at(7, "O", 2), at(8, "K"), at(10, "]")],
    [at(0, "["), ...wide(2, "\u8a2d\u5b9a"), at(7, "]")],
    [at(0, "\u256d\u2500"), ...wide(3, "\u8a2d\u5b9a"), at(8, "\u2500\u2500\u2500\u256e")],
    [at(0, "\u2570\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\u256f")],
    [at(0, "[x]"), ...wide(4, "\u4fdd\u5b58")],
  ], [{ fg: "#ff0000" }, { underline: true }]));
  const [ok, us, save, settings] = over(doc, "face");
  assert.equal(ok!.textContent!.trim(), "OK");
  assert.equal(ok!.style.getPropertyValue("--fg"), "#ff0000");
  assert.equal(us!.style.width, `${9 * CW - 2}px`, "nine cells, however many characters");
  assert.equal(us!.textContent, `${family} us`);
  assert.equal(save!.textContent, "\u4fdd\u5b58 OK", "a wide glyph is not followed by a blank");
  assert.equal(save!.querySelectorAll("span span")[0]!.textContent, "O", "the key is the letter underlined in the cells");
  assert.equal(settings!.textContent, "\u8a2d\u5b9a");
  assert.deepEqual(over(doc, "title").map((e) => [e.textContent, e.style.width]), [["Box", `${5 * CW}px`], ["\u8a2d\u5b9a", `${5 * CW}px`]]);
  assert.equal(over(doc, "box").length, 1);
  assert.equal(over(doc, "track")[0]!.style.left, `${3 * CW}px`);
  assert.ok(over(doc, "t").some((e) => e.textContent === "next"));
});

test("in the desktop look words keep their columns", () => {
  const { g, doc } = setup();
  g.tree(desk(page(
    { role: "text", label: "milk    $6.50", bounds: b(0, 0, 13, 1) },
    { role: "text", label: "a", bounds: b(0, 1, 2, 1) }, { role: "text", label: "b", bounds: b(2, 1, 2, 1) },
    { role: "text", label: "$5 now", bounds: b(0, 2, 6, 1) },
  ), [[at(0, "milk    $6.50")], [at(0, "a b")], [at(0, "$5"), at(3, "now", 1)]], [{ fg: "#ff0000", bold: true }]));
  const t = over(doc, "t");
  assert.deepEqual(t.map((e) => e.textContent), ["milk", "$6.50", "a", "b", "$5 now"]);
  // The number ends where its cells end, so prices line up.
  assert.ok(t[1]!.classList.contains("end"));
  assert.equal(parseFloat(t[1]!.style.left) + parseFloat(t[1]!.style.width), 13 * CW);
  assert.ok(!t[4]!.classList.contains("end"));
  assert.equal(t[3]!.style.left, `${2 * CW}px`);
  const red = t[4]!.querySelector(".fit")!.lastElementChild as HTMLElement;
  assert.equal(red.style.color, "#ff0000");
  assert.equal(red.textContent, "now");
});

test("in the desktop look dots that lead to a word stay cells", () => {
  const { g, doc } = setup();
  g.tree(desk(page({ role: "text", label: "", bounds: b(0, 0, 40, 1) }), [[at(0, "tea \u00b7\u00b7\u00b7\u00b7 2 \u00b7 hot --- x")]]));
  assert.deepEqual(over(doc, "t").map((e) => [e.textContent, e.style.left]), [["tea", "0px"], ["2 \u00b7 hot", `${9 * CW}px`], ["x", `${21 * CW}px`]]);
});

test("in the desktop look a picture in the shape of its cells keeps it", () => {
  const { g, doc } = setup();
  const png = (w: number, h: number) => {
    const head = Buffer.alloc(33);
    head.writeUInt32BE(w, 16);
    head.writeUInt32BE(h, 20);
    return `data:image/png;base64,${head.toString("base64")}`;
  };
  const images = [{ bounds: b(0, 0, 16, 8), src: png(320, 320) }, { bounds: b(0, 9, 60, 10), src: png(710, 260) }];
  g.tree({ ...msg(empty, { images }), render: "desktop" });
  const fit = () => [...doc.querySelectorAll("img")].map((i) => (i as unknown as HTMLElement).style.objectFit);
  assert.deepEqual(fit(), ["contain", ""]);
  g.tree(msg(empty, { images }));
  assert.deepEqual(fit(), ["", ""]);
});

test("in the desktop look a word stays whole where its ground changes", () => {
  const { g, doc } = setup();
  g.tree(desk(page({ role: "stack", bounds: b(4, 0, 5, 1) }, { role: "text", label: "a line of tabs", bounds: b(0, 0, 14, 1) }),
    [[at(0, "a li", 1), at(4, "ne of", 2), at(9, " tabs", 3)]], [{ bg: "#000080" }, { bg: "#808080" }, { bg: "#008000" }]));
  assert.deepEqual(over(doc, "t").map((e) => [e.textContent, e.style.left]), [["a line", "0px"], ["of", `${7 * CW}px`], ["tabs", `${10 * CW}px`]]);
});

// Taken out of the page and put back, a caret starts its blink again.
test("in the desktop look a field that did not change stays where it is", () => {
  const { window, g, doc } = setup();
  const draw = (clock: string) => g.tree(desk(page(
    { role: "text", label: clock, bounds: b(0, 0, 5, 1) },
    { role: "field", value: "Ann", focused: true, caret: 3, hints: { kind: "text" }, bounds: b(0, 1, 9, 1) },
    { role: "text", label: clock, bounds: b(0, 2, 5, 1) },
  ), [[at(0, clock)], [at(0, "Ann"), at(3, "\u2588")], [at(0, clock)]]));
  draw("10:01");
  const [field] = over(doc, "field");
  assert.ok(field!.querySelector(".caret"));
  const seen = new window.MutationObserver(() => {});
  seen.observe(doc.querySelector("#desk")!, { childList: true });
  draw("10:02");
  const moved = seen.takeRecords().flatMap((r) => [...r.addedNodes, ...r.removedNodes]);
  assert.ok(moved.length > 0, "the clock was drawn again");
  assert.ok(!moved.includes(field as never));
  assert.deepEqual([...doc.querySelectorAll("#desk > *")].map((e) => e.className + ":" + e.textContent!.trimEnd()), ["field focus:Ann", "t:10:02", "t:10:02"]);
});

test("the desktop look keeps what did not change, and can be left", () => {
  const { window, g, doc, posted, mouse } = setup();
  const root = (label: string) => page({ role: "button", label: "Go", bounds: b(0, 0, 6, 1) }, { role: "text", label, bounds: b(0, 1, 5, 1) });
  g.tree(desk(root("one"), [[at(0, "[ Go ]")], [at(0, "one")]]));
  const kept = over(doc, "face")[0];
  g.tree(desk(root("two"), [[at(0, "[ Go ]")], [at(0, "two")]]));
  assert.equal(over(doc, "face")[0], kept);
  assert.equal(over(doc, "t")[0]!.textContent, "two");
  // A click is at the cell the app has there: the rows are 24 pixels high.
  posted.length = 0;
  mouse("mousedown", 1, 0, { clientY: 30 });
  assert.deepEqual(posted, [{ mouse: { kind: "press", x: 1, y: 1, button: "left" } }]);
  Object.assign(window, { innerWidth: 100 * CW + 16, innerHeight: 720 + 32 }); // the bar is 32 high
  g.tree(desk(root("two"), [[at(0, "[ Go ]")], [at(0, "two")]]));
  assert.deepEqual(posted.at(-1), { resize: { cols: 100, rows: 30 } });
  g.tree(msg(root("two"), { rows: [[at(0, "[ Go ]")], [at(0, "two")]] }));
  assert.equal(doc.querySelector("#desk")!.children.length, 0);
  assert.equal((doc.querySelectorAll(".row")[0]!.children[0] as HTMLElement).style.color, "var(--term-ink)");
});

// The switch between the two looks, on the window's own bar.
test("a page with controls has a switch for the desktop look, and only such a page", () => {
  const { window, g, doc, posted, key, click } = setup();
  const app = doc.querySelector("#app")!;
  const sw = doc.querySelector("#bar [role=switch]") as HTMLElement;
  const text = page({ role: "group", label: "Box", bounds: b(0, 0, 9, 3) }, { role: "text", label: "hi", bounds: b(0, 0, 2, 1) });
  const form = page({ role: "stack", bounds: b(0, 0, 9, 9), children: [{ role: "check", label: "rush", bounds: b(0, 0, 8, 1) }] });
  Object.assign(window, { innerWidth: 80 * CW, innerHeight: 720 });
  g.tree(msg(text));
  assert.ok(!app.classList.contains("barred"));
  assert.deepEqual(posted, [{ resize: { cols: 80, rows: 40 } }]);
  posted.length = 0;
  assert.ok(!key({ key: "F9" }).defaultPrevented);
  click(sw);
  assert.deepEqual(posted, [], "no switch, by key or mouse");

  // The bar takes its height from the app, and is not over it.
  g.tree(msg(form));
  assert.ok(app.classList.contains("barred"));
  assert.deepEqual(posted, [{ resize: { cols: 80, rows: 38 } }]);
  assert.equal(sw.getAttribute("aria-checked"), "false");
  posted.length = 0;
  assert.ok(key({ key: "F9" }).defaultPrevented);
  assert.deepEqual(posted, [{ render: "desktop" }]);
  assert.equal(sw.getAttribute("aria-checked"), "true");
  assert.ok(!app.classList.contains("desktop"), "the look is the host's to give");
  key({ key: "F9", repeat: true });
  // A second press before the answer takes the first back.
  click(sw);
  click(sw);
  assert.deepEqual(posted.slice(1), [{ render: "cells" }, { render: "desktop" }]);
  posted.length = 0;
  g.tree({ ...msg(form), render: "desktop" });
  assert.ok(app.classList.contains("desktop"));
  assert.deepEqual(posted, [{ resize: { cols: 78, rows: 28 } }]);
  click(sw);
  g.tree(msg(form));
  assert.equal(sw.getAttribute("aria-checked"), "false");
  // Modified, the key is not the switch's, and it is still not the app's.
  posted.length = 0;
  key({ key: "F9", ctrlKey: true });
  assert.deepEqual(posted, []);
  g.tree(msg(text));
  assert.ok(app.classList.contains("barred"), "a page keeps its size when its controls go");
  (window as unknown as { gooey: { error(e: object): void } }).gooey.error({ message: "x" });
  assert.ok(!app.classList.contains("barred"));
});

test("the mouse on the bar is not the app's, but for a drag that began there", () => {
  const { window, g, doc, posted, mouse } = setup();
  g.tree(msg(page({ role: "button", label: "Go", bounds: b(0, 0, 6, 1) })));
  posted.length = 0;
  const onBar = (type: string, init: object = {}) => {
    const e = Object.assign(new window.Event(type, { bubbles: true, cancelable: true }), { button: 0, buttons: 0, clientX: 90, clientY: 500, ...init });
    doc.querySelector("#bar button")!.dispatchEvent(e);
    return e;
  };
  onBar("mousemove");
  assert.ok(onBar("mousedown").defaultPrevented, "the app keeps the keyboard");
  onBar("mouseup");
  assert.deepEqual(posted, []);
  mouse("mousedown", 1, 0);
  onBar("mousemove", { buttons: 1 });
  onBar("mouseup");
  assert.deepEqual(posted.map((p) => (p as { mouse: { kind: string } }).mouse.kind), ["press", "move", "release"]);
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

test("a mouse's back and forward buttons press nothing", () => {
  const { g, doc, posted, mouse } = setup();
  g.tree(msg(page({ role: "button", label: "Erase", bounds: b(0, 0, 9, 1) })));
  posted.length = 0;
  for (const button of [3, 4]) {
    assert.ok(mouse("mousedown", 2, 0, { button }).defaultPrevented);
    mouse("mouseup", 2, 0, { button });
  }
  assert.deepEqual(posted, []);
  // One let go of during a drag does not end the drag.
  mouse("mousedown", 2, 0);
  const up = mouse("mouseup", 2, 0, { button: 3, buttons: 1 });
  assert.ok(up.defaultPrevented, "nor do they go back in the window's history");
  assert.ok(doc.querySelector("#screen")!.classList.contains("pressing"));
  assert.equal(posted.length, 1);
});

// A browser that drags text sends no mouse event until it is dropped, and
// then no mouseup: the app would get a press with no move and no release.
test("a drag that starts on selected text is the app's, not the browser's", () => {
  const { window, g, doc, mouse, posted } = setup();
  const drag = () => {
    const e = new window.Event("dragstart", { bubbles: true, cancelable: true });
    doc.querySelector("#view")!.firstElementChild!.dispatchEvent(e);
    return e.defaultPrevented;
  };
  g.tree(msg(empty, { rows: [[at(0, "selected")]] }));
  mouse("mousedown", 2, 0);
  assert.ok(drag());
  posted.length = 0;
  mouse("mouseup", 5, 0);
  assert.equal((posted[0] as { mouse: { kind: string } }).mouse.kind, "release");
  gooeyOf(window).error({ message: "boom" });
  assert.ok(!drag(), "an error's text can be dragged out");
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

const WANTS = { file: "trip.gooey", lines: ["read the files in /home/zoë/docs", "run the command `git status` in /home/zoë"] };
const asked = () => {
  const s = setup();
  (s.g as unknown as { ask(r: object): void }).ask(WANTS);
  return s;
};

test("the question lists what the document wants, and only a button answers it", () => {
  const { doc, posted, click, key } = asked();
  assert.ok(doc.body.textContent!.includes("trip.gooey"));
  assert.deepEqual([...doc.querySelectorAll(".wants li")].map((li) => li.textContent), WANTS.lines);
  for (const k of ["Enter", "y", " ", "Tab", "a"]) key({ key: k });
  assert.deepEqual(posted, []);
  click(doc.querySelector("[data-action=allow]")!);
  click(doc.querySelector("[data-action=refuse]")!);
  key({ key: "Escape" });
  assert.deepEqual(posted, [{ allow: {} }, { cancel: {} }, { cancel: {} }]);
});

test("a key held since the picker answers no question", () => {
  const { posted, key } = asked();
  const held = ["Enter", " ", "Escape"].map((k) => key({ key: k, repeat: true }));
  assert.ok(held.every((e) => e.defaultPrevented));
  assert.deepEqual(posted, []);
});

test("what a document wants is shown as text", () => {
  const { g, doc } = setup();
  (g as unknown as { ask(r: object): void }).ask({ file: "<b>a</b>.gooey", lines: ["run the command `<button>x</button>` in /"] });
  assert.equal(doc.querySelectorAll(".dialog button").length, 2);
  assert.equal(doc.querySelectorAll(".dialog b").length, 0);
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
});

// ctrl leaves a letter no case, so the shift is said; a character that is
// the shifted one already says it.
test("ctrl+shift with a letter keeps the shift", () => {
  assert.deepEqual(k("A", { ctrlKey: true, shiftKey: true }), gest("ctrl+shift+a"));
  assert.deepEqual(k("a", { ctrlKey: true, shiftKey: true }), gest("ctrl+shift+a"), "with caps lock");
  assert.deepEqual(k("T", { ctrlKey: true, altKey: true, shiftKey: true }), gest("ctrl+alt+shift+t"));
  assert.deepEqual(k("_", { ctrlKey: true, shiftKey: true }), gest("ctrl+_"));
  assert.deepEqual(k("A", { ctrlKey: true }), gest("ctrl+a"), "caps lock alone is no shift");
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

// An input method's text. linkedom has no focus of its own: here it is where
// focus() was last called.
function composer() {
  const s = setup();
  let active: unknown = null;
  Object.defineProperty(s.doc, "activeElement", { get: () => active });
  const field = (extra: object = {}): TreeNode => page({ role: "field", name: "Who", value: "ab", caret: 2, focused: true, bounds: b(4, 2, 20, 1), ...extra });
  const show = (root: TreeNode = field()) => s.g.tree(msg(root, { styles: [{ reverse: true }], rows: [[], [], [at(0, "Who "), at(4, "ab"), at(6, "\u2588")]] }));
  show();
  const app = s.doc.querySelector("#app") as HTMLElement, ime = s.doc.querySelector("#ime") as HTMLInputElement;
  for (const e of [app, ime]) e.focus = () => { active = e; };
  show();
  s.posted.length = 0;
  const fire = (type: string, value?: string) => {
    if (value !== undefined) ime.value = value;
    ime.dispatchEvent(new s.window.Event(type, { bubbles: true }));
  };
  return { ...s, app, ime, field, show, fire, active: () => active };
}

test("composed text is sent once, when it is committed", () => {
  const { posted, key, fire, ime } = composer();
  // Chromium: the input event of the last text comes before compositionend.
  key({ key: "Process", keyCode: 229 });
  fire("compositionstart");
  assert.equal(ime.className, "composing");
  fire("input", "\u306b\u307b");
  key({ key: "Enter", keyCode: 229, isComposing: true });
  key({ key: "ArrowDown", isComposing: true });
  assert.deepEqual(posted, []);
  fire("input", "\u65e5\u672c");
  fire("compositionend");
  assert.deepEqual(posted, [text("\u65e5\u672c")]);
  assert.equal(ime.value, "");
  assert.equal(ime.className, "");
  // The next syllable starts from nothing.
  fire("compositionstart");
  fire("input", "\ud55c");
  fire("compositionend");
  assert.deepEqual(posted.slice(1), [text("\ud55c")]);
});

test("in WebKit the key that ends a composition comes after it, and is no key", () => {
  const { posted, key, fire } = composer();
  fire("compositionstart");
  fire("input", "\u4f60");
  fire("compositionend");
  const e = key({ key: "Enter", keyCode: 229, isComposing: false });
  assert.deepEqual(posted, [text("\u4f60")]);
  assert.ok(!e.defaultPrevented);
  key({ key: "Enter", keyCode: 13 });
  assert.deepEqual(posted.slice(1), [gest("enter")]);
});

test("text with no composition is sent at its input, and once", () => {
  const { posted, fire } = composer();
  fire("input", "\u{1f600}");
  assert.deepEqual(posted, [text("\u{1f600}")]);
  fire("compositionend"); // WebKit's, for a commit with nothing composed
  assert.deepEqual(posted, [text("\u{1f600}")]);
});

test("a composition taken back sends nothing", () => {
  const { posted, fire } = composer();
  fire("compositionstart");
  fire("input", "n");
  fire("input", "");
  fire("compositionend");
  assert.deepEqual(posted, []);
});

test("the input method's element is at the caret the app draws", () => {
  const { ime, show, field, g } = composer();
  assert.deepEqual([ime.style.left, ime.style.top], [`${6 * CW}px`, `${2 * CH}px`]);
  assert.equal(ime.getAttribute("aria-label"), "Who");
  // On a glyph the caret is that glyph reversed; a style outside the field is not it.
  g.tree(msg(field(), { styles: [{ reverse: true }], rows: [[], [], [at(0, "Who ", 1), at(4, "a"), at(5, "b", 1)]] }));
  assert.equal(ime.style.left, `${5 * CW}px`);
  g.tree(msg(field(), { rows: [] }));
  assert.equal(ime.style.left, `${4 * CW}px`, "no caret to be seen: the field's own start");
  show();
});

test("the keyboard is on the input method's element only for a field", () => {
  const { window, app, ime, show, field, active, mouse } = composer();
  assert.ok(active() === ime);
  show(page({ role: "button", label: "Go", focused: true, bounds: b(0, 0, 6, 1) }));
  assert.ok(active() === app, "a page's letter keys are not composed");
  show(field({ hints: { kind: "password" } }));
  assert.ok(active() === app);
  show();
  assert.ok(active() === ime);
  // Focus in it would end the selecting of text in the page, or drop it.
  mouse("mousedown", 40, 9);
  show();
  assert.ok(active() === app);
  mouse("mouseup", 40, 9);
  assert.ok(active() === ime);
  let picked = "picked";
  (window as unknown as { getSelection(): object }).getSelection = () => ({ toString: () => picked, removeAllRanges: () => { picked = ""; } });
  mouse("mousedown", 40, 9);
  mouse("mouseup", 44, 9);
  show();
  assert.ok(active() === app);
  // A press on a field drops the selection, so that one can compose in it.
  mouse("mousedown", 5, 2);
  mouse("mouseup", 5, 2);
  show();
  assert.equal(picked, "");
  assert.ok(active() === ime);
});

// The app's focus moves while a word is half composed. ends says when the
// browser reports the end of the composition: at the change of the element's
// value, at its blur with the text put back, later, or never.
for (const ends of ["value", "blur", "later", "never"]) test(`text half composed is dropped with the field it is in (${ends})`, () => {
  const { window, posted, app, ime, show, fire, active } = composer();
  const word = "\u306b\u307b";
  let value = "", focus = app.focus;
  Object.defineProperty(ime, "value", {
    get: () => value,
    set: (v: string) => { if (ends === "value" && value && !v && ime.className) fire("compositionend"); value = v; },
  });
  app.focus = () => { focus(); if (ends === "blur" && ime.className) { value = word; fire("compositionend"); } };
  const half = () => { fire("compositionstart"); fire("input", word); };
  const composing = () => ime.className === "composing";
  const button = { id: "r/0", role: "button", label: "Go", bounds: b(0, 0, 6, 1) };
  const first: TreeNode = { id: "r/0", role: "field", name: "First", focused: true, bounds: b(0, 0, 9, 1) };
  const second: TreeNode = { ...first, id: "r/1", name: "Second", bounds: b(0, 1, 9, 1) };

  show(page(first));
  half();
  show(page({ ...first, value: "abc" }));
  assert.ok(composing(), "the same field, drawn again");
  show(page({ id: "r/0", role: "text", label: "connecting", bounds: b(0, 0, 9, 1) }, { ...first, id: "r/1" }));
  assert.ok(composing(), "the same field, with a line before it now");

  show(page({ ...button, focused: true }));
  assert.ok(!composing() && active() === app, "a button has the focus");
  if (ends === "later") { value = word; fire("compositionend"); }

  show(page(first, { ...second, focused: false }));
  half();
  show(page({ ...first, focused: false }, second));
  assert.ok(!composing(), "the next field has the focus");
  assert.ok(active() === ime, "and can compose");

  half();
  show(page(button, { ...second, name: "Third" }));
  assert.ok(!composing(), "another field is in its place");

  const plain = { ...second, name: undefined };
  show(page({ ...plain, id: "r/0" }, { ...plain, focused: false }));
  half();
  show(page({ ...plain, id: "r/0", focused: false }, plain));
  assert.ok(!composing(), "two fields with no names");
  if (ends === "later") {
    // Its last text comes first: Chromium's event, then WebKit's.
    for (const e of [{ inputType: "insertCompositionText", isComposing: true }, { inputType: "insertFromComposition" }]) {
      value = word;
      ime.dispatchEvent(Object.assign(new window.Event("input", { bubbles: true }), e));
      assert.equal(value, "");
    }
  }
  if (ends === "later") {
    // Or its last text comes after its end.
    fire("compositionend");
    value = word;
    ime.dispatchEvent(Object.assign(new window.Event("input", { bubbles: true }), { inputType: "insertFromComposition" }));
  }
  assert.deepEqual(posted, []);
  fire("input", "\u{1f600}");
  assert.deepEqual(posted, [text("\u{1f600}")], "an emoji panel's text is the field's");
});

test("undo in the input method's element does not send its text again", () => {
  const { window, ime } = composer();
  const undone = (inputType: string) => {
    const e = new window.Event("beforeinput", { bubbles: true, cancelable: true });
    Object.defineProperty(e, "inputType", { value: inputType });
    ime.dispatchEvent(e);
    return e.defaultPrevented;
  };
  assert.deepEqual(["historyUndo", "historyRedo", "insertText", "insertCompositionText"].map(undone), [true, true, false, false]);
});

test("a press ends a composition before it is sent", () => {
  const { posted, app, fire, mouse } = composer();
  const focus = app.focus;
  app.focus = () => { focus(); fire("compositionend"); }; // as the browser does
  fire("compositionstart");
  fire("input", "\u3042");
  mouse("mousedown", 40, 9);
  assert.deepEqual(posted, [text("\u3042"), { mouse: { kind: "press", x: 40, y: 9, button: "left" } }]);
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
// with no editable element focused only when a beforepaste listener cancels
// the event (WebCore Editor::canDHTMLPaste).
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

// On a layout of another script a key's character is no Latin letter, and
// its place on the keyboard says which one it stands for.
test("ctrl with a letter of another script is the Latin letter of that key", () => {
  assert.deepEqual(k("\u0441", { ctrlKey: true, code: "KeyC" }), gest("ctrl+c"));
  assert.deepEqual(k("\u0424", { ctrlKey: true, shiftKey: true, code: "KeyA" }), gest("ctrl+shift+a"));
  assert.deepEqual(k("\u03c3", { ctrlKey: true, code: "KeyS" }), gest("ctrl+s"));
  // A Latin letter is the layout's own, wherever its key is.
  assert.deepEqual(k("a", { ctrlKey: true, code: "KeyQ" }), gest("ctrl+a"));
  assert.deepEqual(k("\u0441", { code: "KeyC" }), text("\u0441"), "typed, it is itself");
  const { key, posted } = setup();
  assert.ok(!key({ key: "\u043c", ctrlKey: true, code: "KeyV" }).defaultPrevented, "the browser pastes");
  assert.ok(!key({ key: "\u0441", ctrlKey: true, code: "KeyC" }).defaultPrevented, "the browser copies");
  assert.deepEqual(posted, [gest("ctrl+c")]);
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
  // The hash lets no inline event handler run, so the page has none.
  assert.doesNotMatch(html.replace(m[0], ""), /\son\w+\s*=|javascript:/i);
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
