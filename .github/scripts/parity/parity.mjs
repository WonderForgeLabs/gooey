// parity.mjs EXE PAGES CONIO EVIDENCE [--old|--desktop|--switch]: opens every page in a console
// and in the Web window, does the same things to both, and compares what they
// show after each step: every cell of every row, the color behind every blank,
// and what each step names must show and must not. Then ctrl+c must end both.
//
// Both are drawn as cells whatever the page says. With --desktop the window
// has the desktop look: its cells must be the console's all the same, and every
// word in them must be on the page, in a control or a line of text.
//
// With --switch the window changes between the two looks after every step, by
// its switch and by F9 in turn, and each time must show what the console, which
// got the same input and no switch, shows: nothing typed, ticked, chosen or
// scrolled is lost.
//
// --old is for a gooey whose window draws the element tree: it compares the
// words the two show, not the cells.
import { execFileSync, spawn } from "node:child_process";
import { appendFileSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

const [exe, pages, conio, evidence, flag] = process.argv.slice(2);
if (![undefined, "--old", "--desktop", "--switch"].includes(flag) || process.argv.length > 7) throw new Error(`parity.mjs: ${process.argv.slice(6).join(" ")}?`);
const old = flag === "--old", switching = flag === "--switch";
let desktop = flag === "--desktop"; // the look the window has now
const inset = () => (desktop ? 8 : 0); // free pixels on each side of that look
// The pages with no control of a desktop's, whose window has no switch.
const BARE = [];
const COLS = 124, ROWS = 42;
mkdirSync(evidence, { recursive: true });
const log = join(evidence, "log.txt");
const say = (t) => { console.log(t); appendFileSync(log, t + "\n"); };
let passed = 0;
const failed = [];
const check = (what, ok, more = "") => {
  if (ok) passed++; else failed.push(what);
  say(`${ok ? "PASS" : "FAIL"}  ${what}${ok || !more ? "" : "\n" + more}`);
};

const ENDINGS = ["The ticking does not wait", "says the cat, disappointed", "Your pockets are empty", "purrs like a wound spring",
  "too dark to see", "The lamp finds the great clock", "The path leads back"];
const only = (text) => ({ has: [text], lacks: ENDINGS.filter((e) => e !== text) });
const S = (does, wants = {}) => ({ ...does, ...wants });
const click = (label) => ({ click: label }), keys = (...k) => ({ keys: k }), type = (t) => ({ type: t });

// What is done to each page. The first entry is the page as it opens.
const PLANS = {
  quest: [
    S({}, { has: [ENDINGS[0]], lacks: [...ENDINGS.slice(1), "brass cat", "dry well"] }),
    S(click("push the gate"), { has: ["brass cat"], lacks: [...ENDINGS, "dry well"] }),
    S(click("say 'tick'"), only(ENDINGS[1])),
    S(click("offer lunch"), only(ENDINGS[2])),
    S(click("pack a dried fish"), only(ENDINGS[3])),
    S(click("climb the wall"), { has: ["dry well"], lacks: [...ENDINGS, "brass cat"] }),
    S(click("climb down"), only(ENDINGS[4])),
    S(click("pack a lamp"), only(ENDINGS[5])),
    S(click("walk on"), only(ENDINGS[6])),
    S(click("your name"), { has: ["Robin"] }),
    S(keys("end")), S(type("!"), { has: ["Robin! stands"] }),
  ],
  pizza: [
    S({}, { has: ["1 medium, 8 slices", "+ pepperoni", "ready at the counter"], lacks: ["1 small", "1 large", "pan crust", "+ chili", "which street", "just cheese", "a word"] }),
    S(click("Large"), { has: ["1 large, 12 slices"], lacks: ["1 medium"] }),
    S(click("Stuffed"), { has: ["stuffed crust"], lacks: ["pan crust"] }),
    S(click("mushrooms"), { has: ["+ mushrooms"] }),
    S(click("chili"), { has: ["+ chili"], lacks: ["a word"] }),
    S(click("pineapple"), { has: ["+ pineapple", "the kitchen would like a word"] }),
    S(click("Deliver"), { has: ["which street?"], lacks: ["ready at the counter"] }),
    S(click("street  ")), S(type("5 Elm Row"), { has: ["to 5 Elm Row"], lacks: ["which street?"] }),
  ],
  files: [
    S({}, { has: ["Open", "Find", "press find"], lacks: ["Haiku", "All pages"] }),
    S(click("Open"), { has: ["Read me", "Haiku", "ctrl+u"], lacks: ["All pages"] }),
    S(click("Haiku"), { lacks: ["Read me", "pick a file above"] }),
    S(keys("alt+f"), { has: ["All pages", "All text files"], lacks: ["Haiku"] }),
    S(keys("down", "enter"), { lacks: ["All pages", "press find"] }),
    S(keys("ctrl+u"), { has: ["Reads the folder it sits in"] }),
    S(click("details"), { has: ["readme.txt"] }),
  ],
  colors: [
    S({}, { has: ["Paint a poster", "sky #1f4e8c"] }),
    S(keys("tab", "right", "right", "right"), { lacks: ["sky #1f4e8c"] }),
    S(keys("tab", "down", "left"), { lacks: ["sun #d9822b"] }),
    S(click("show the colour codes")),
  ],
  signup: [
    S({}, { has: ["Not ready yet", "no email yet"], lacks: ["Everything checks out"] }),
    S(click("name     ")), S(type("Ada")), S(keys("tab")), S(type("ada@example")), S(keys("tab")),
    S(keys("tab", "tab", "tab")), S(type("ada")), S(keys("tab")), S(type("ad"), { has: ["the two nicknames differ"] }),
    S(type("a"), { lacks: ["the two nicknames differ"] }),
    S(click("I read the house rules")),
    S(click("Studio")),
  ],
  pictures: [
    S({}, { has: ["Pictures and see-through colour", "#80d93a6a"], pictures: 3 }),
    S(click("show the moon"), { pictures: 2 }),
    S(click("show the moon"), { pictures: 3 }),
  ],
  budget: [S({}, { has: ["left over $550.00"] }), S(click("food  $ ")), S(keys("end", "backspace"), { lacks: ["left over $550.00"] })],
  diner: [S({}, { has: ["TABLE 6", "pancake stack  $11.00"], lacks: ["milkshake       $6.50"] }), S(click("milkshake"), { has: ["milkshake       $6.50"] })],
  trip: [S({}, { has: ["nights away: 7"] })],
  secret: [S({}, { has: ["Phhw ph dw qrrq"] })],
  download: [S({}, { has: ["days between: 192", "Sunday, July 4, 2027"] })],
  folder: [
    S({}, { has: ["What is in this folder", "allowed this folder and no other"], lacks: ["bytes"] }),
    S(click("Look"), { has: [/budget\.gooey +\d+ bytes/], lacks: ["ERROR"] }),
  ],
  // Practice's made-up prices are the same each time. The last step is the
  // one live call: each engine makes its own, a moment apart, so there a
  // digit may differ between them.
  stocks: [
    S({}, { has: ["PLAY MONEY, no real trades", "cash $10,000.00", "No prices yet"], pictures: 9 }),
    S(click("Practice"), { has: [/Apple \(AAPLx\) +\$\d/, /SPYx .*\$\d/], lacks: ["No prices yet", "ERROR"], pictures: 9 }),
    S(click("[ Buy ]"), { has: [/Bought 5 AAPLx for \$\d/, /your AAPLx: 5 at/], lacks: ["cash $10,000.00"] }),
    S(click("Practice")),
    S(click("Tesla"), { has: [/Tesla \(TSLAx\) +\$\d/, "your TSLAx: none yet"] }),
    S(click("[ Sell ]"), { has: ["You have no TSLAx to sell"] }),
    S(click("Apple"), { has: ["your AAPLx: 5 at"] }),
    S(click("Sell all"), { has: [/Sold 5 AAPLx for \$\d/, "your AAPLx: none yet"] }),
    S(click("New game"), { has: ["cash $10,000.00", "no sales yet"] }),
    S(click("[ Get prices ]"), { has: [/Prices from/, /Apple \(AAPLx\) +\$\d/, /SPYx .*\$\d/], lacks: ["Couldn't get prices", "ERROR"], pictures: 9, slow: true, digits: true }),
  ],
  // The same page asking the same service for something it does not have.
  "stocks-error": [
    S({}, { has: ["No prices yet"] }),
    S(click("[ Get prices ]"), { has: ["Couldn't get prices", "404"], lacks: ["Prices from"], slow: true }),
    S(click("[ Buy ]"), { has: ["Nothing traded", "cash $10,000.00"] }),
  ],
  hello: [S({}, { has: ["hello"] }), S(click("rush")), S(click("Large")), S(click("read notes.txt"), { has: ["These notes come from notes.txt"], lacks: ["press the button"] }), S(click("name: w")), S(keys("end")), S(type("!"), { has: ["WORLD!"] })],
  // The WASM demo's two pages (hosts/demo).
  page: [
    S({}, { has: ["Upper     WONDERFORGE", "Concat    Focus Alpha Numeric Punct Space Nav Hover"] }),
    S(click("condition for When")),
    S(click("text: wonder")), S(keys("end")), S(type("d ok"), { has: ["WONDERFORGED OK"], lacks: ["Upper     WONDERFORGE "] }),
  ],
  sandbox: [
    S({}, { has: ["STILL HERE", "ERROR: loop:Loop", "ERROR: panic:Panic", "ERROR: hungry:Hungry"], slow: true }),
    S(click("text: still")), S(keys("end")), S(type("!"), { has: ["STILL HERE!"], slow: true }),
  ],
};

// What a page is allowed when it is opened, so that it does not ask:
// windows-ask.ps1 answers the question itself.
const ALLOW = {
  folder: ["--allow", `gooey.dev/packs/fs=fs:${pages}`],
  stocks: ["--allow", "gooey.dev/packs/net=net:https://api.coingecko.com"],
};
ALLOW["stocks-error"] = ALLOW.stocks;

// Gestures as a terminal sends them, and as the window's keys.
const VT = { tab: "\t", "shift+tab": "\x1b[Z", enter: "\r", space: " ", backspace: "\x7f", up: "\x1b[A", down: "\x1b[B", right: "\x1b[C", left: "\x1b[D",
  home: "\x1b[H", end: "\x1b[F", "shift+home": "\x1b[1;2H", esc: "\x1b" };
const KEY = { tab: ["Tab", 9], enter: ["Enter", 13], space: [" ", 32], backspace: ["Backspace", 8], up: ["ArrowUp", 38], down: ["ArrowDown", 40],
  right: ["ArrowRight", 39], left: ["ArrowLeft", 37], home: ["Home", 36], end: ["End", 35], esc: ["Escape", 27] };
const vt = (g) => {
  if (VT[g] !== undefined) return VT[g];
  const m = /^(ctrl|alt)\+([a-z])$/.exec(g);
  if (!m) throw new Error(`no terminal keys for ${g}`);
  return m[1] === "ctrl" ? String.fromCharCode(m[2].charCodeAt(0) - 96) : "\x1b" + m[2];
};

class Console {
  constructor(page, allow) { this.pid = +this.run("launch", COLS, ROWS, exe, "--engine", "console", ...allow, page); }
  run(...a) {
    try { return execFileSync(conio, a.map(String), { encoding: "utf8", maxBuffer: 1 << 26, timeout: 30000 }).replace(/\r/g, ""); }
    catch (e) { throw new Error(`conio ${a[0]}: ${e.stdout?.trim() || e.message}`); }
  }
  read() {
    const [size, ...rows] = this.run("read", this.pid).split("\n");
    const [cols, n, cw, ch] = size.split(" ").map(Number);
    return { cols, rows: n, cw, ch, lines: rows.slice(0, n) };
  }
  send(text) { this.run("send", this.pid, [...Array(text.length).keys()].map((i) => text.charCodeAt(i).toString(16).padStart(4, "0")).join("")); }
  async keys(g) { this.send(vt(g)); }
  async type(t) { this.send(t); }
  async click(x, y) {
    this.send(`\x1b[<0;${x + 1};${y + 1}M\x1b[<0;${x + 1};${y + 1}m`);
    this.send("\x1b[<35;1;1M"); // the pointer leaves
  }
  shot(file) { this.run("shot", this.pid, file); }
  alive() { try { process.kill(this.pid, 0); return true; } catch { return false; } }
  kill() { try { process.kill(this.pid); } catch { /* it ended */ } }
}

// The Web window, through WebView2's own debugging port.
class Web {
  // The runner's scripts run elevated, where WebView2 takes no options from
  // the environment; the workflow gives this port in its machine policy.
  port = 9333;
  constructor(page, allow = []) {
    this.err = "";
    this.child = spawn(exe, ["--engine", "web", ...(old ? [] : ["--render", desktop ? "desktop" : "cells"]), ...allow, page], {
      stdio: ["ignore", "ignore", "pipe"] });
    this.child.stderr.on("data", (d) => { this.err += d; });
    this.ended = new Promise((r) => this.child.on("exit", (code) => { this.code = code; r(code); }));
  }
  async open() {
    for (let i = 0; ; i++) {
      try {
        const list = await (await fetch(`http://127.0.0.1:${this.port}/json`, { signal: AbortSignal.timeout(5000) })).json();
        const t = list.find((p) => p.type === "page" && p.webSocketDebuggerUrl);
        if (t) { this.ws = new WebSocket(t.webSocketDebuggerUrl); break; }
      } catch { /* not up yet */ }
      if (i > 100 || this.code !== undefined) throw new Error(`the window did not open (exit ${this.code}) ${this.err}`);
      await sleep(200);
    }
    this.next = 1;
    this.waiting = new Map();
    this.ws.onmessage = (e) => {
      const m = JSON.parse(e.data);
      if (m.method === "Runtime.exceptionThrown") say(`  page error: ${JSON.stringify(m.params.exceptionDetails).slice(0, 600)}`);
      const w = this.waiting.get(m.id);
      if (w) { this.waiting.delete(m.id); m.error ? w.no(new Error(m.error.message)) : w.ok(m.result); }
    };
    // A window that ends answers nothing more, so what waits on it ends too.
    const gone = () => { this.closed = true; for (const w of this.waiting.values()) w.no(new Error("the window closed")); this.waiting.clear(); };
    await new Promise((ok, no) => { this.ws.onopen = ok; this.ws.onerror = no; });
    this.ws.onclose = this.ws.onerror = gone;
    await this.cdp("Runtime.enable");
  }
  cdp(method, params = {}) {
    const id = this.next++;
    if (this.closed) return Promise.reject(new Error(`${method}: the window closed`));
    return new Promise((ok, no) => {
      const late = setTimeout(() => { this.waiting.delete(id); no(new Error(`${method}: no answer in 20 seconds`)); }, 20000);
      this.waiting.set(id, { ok: (v) => { clearTimeout(late); ok(v); }, no: (e) => { clearTimeout(late); no(e); } });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }
  async eval(js) {
    const r = await this.cdp("Runtime.evaluate", { expression: js, returnByValue: true });
    if (r.exceptionDetails) throw new Error(JSON.stringify(r.exceptionDetails).slice(0, 500));
    return r.result.value;
  }
  async fit(cols, rows) {
    if (old) return;
    const [cw, ch] = await this.cell();
    const bar = await this.eval(`document.querySelector("#app.barred") ? document.querySelector("#bar").offsetHeight : 0`);
    await this.cdp("Emulation.setDeviceMetricsOverride", { width: Math.ceil(cols * cw + 1) + 2 * inset(), height: rows * ch + 1 + bar, deviceScaleFactor: 1, mobile: false });
  }
  // What the switch shows, and the part of the page that has the keyboard.
  look() {
    return this.eval(`(() => {
      const app = document.querySelector("#app"), sw = document.querySelector("#bar [role=switch]"), r = sw?.getBoundingClientRect();
      const s = document.querySelector("#screen").getBoundingClientRect();
      return { bar: app.classList.contains("barred"), desktop: app.classList.contains("desktop"), on: sw?.getAttribute("aria-checked") === "true",
        focus: document.querySelector("#parts [data-focused]")?.dataset.id ?? "", at: r ? [r.left + r.width / 2, r.top + r.height / 2] : [0, 0],
        over: !!r && r.width > 0 && s.bottom > document.querySelector("#bar").getBoundingClientRect().top + 0.5 };
    })()`);
  }
  // Presses the switch, and waits for the other look.
  async flip(byKey) {
    const was = await this.look();
    if (byKey) await this.key("F9", 120); else await this.mouse(...was.at);
    let now;
    for (let i = 0; i < 50; i++) { now = await this.look(); if (now.desktop !== was.desktop && now.on === now.desktop) break; await sleep(100); }
    if (now.desktop === was.desktop) throw new Error(`${byKey ? "F9" : "the switch"} did not change the look`);
    desktop = now.desktop;
    return { was, now };
  }
  cell() { return this.eval(`(() => { const s = document.querySelector("#screen"), r = document.querySelectorAll(".row"); return s && r.length ? [s.dataset.cw, s.dataset.ch].map(Number) : [0, 0]; })()`); }
  async read() {
    if (old) return { lines: (await this.eval("document.body.innerText")).split("\n"), pictures: [] };
    return this.eval(`(() => {
      const s = document.querySelector("#screen");
      if (!s) return { lines: document.body.innerText.split("\\n"), pictures: [], cols: 0, rows: 0 };
      const cw = +s.dataset.cw, ch = +s.dataset.ch;
      const cols = Math.round(s.offsetWidth / cw);
      const lines = [...document.querySelectorAll(".row")].map((row) => {
        const line = Array(cols).fill(" ");
        for (const e of row.children) {
          const x = Math.round(parseFloat(e.style.left) / cw), w = Math.round(parseFloat(e.style.width) / cw), t = [...e.textContent];
          for (let i = 0; i < w; i++) line[x + i] = t.length === w ? t[i] : i ? "" : e.textContent;
        }
        return line.join("");
      });
      const pictures = [...document.querySelectorAll("img")].map((i) => ({ x: Math.round(parseFloat(i.style.left) / cw), y: Math.round(parseFloat(i.style.top) / ch),
        w: Math.round(parseFloat(i.style.width) / cw), h: Math.round(parseFloat(i.style.height) / ch), ok: i.complete && i.naturalWidth > 0,
        // What a module's picture that failed is drawn as: a red cross, 64 by 32.
        cross: i.naturalWidth === 64 && i.naturalHeight === 32 }));
      // Text in the very color behind it is there and cannot be read. A
      // block, like the caret, is a shape and its text is transparent.
      const unseen = [...document.querySelectorAll(".row > *")].filter((e) => { const c = getComputedStyle(e); return e.textContent.trim() && c.color !== "rgba(0, 0, 0, 0)" && c.color === c.backgroundColor; }).map((e) => e.textContent);
      // Spans that meet must meet in whole pixels, or a line shows between them.
      let gaps = 0;
      for (const row of document.querySelectorAll(".row")) for (let e = row.firstElementChild; e; e = e.nextElementSibling) {
        const n = e.nextElementSibling, end = e.getBoundingClientRect().right;
        if (end % 1 || n && Math.abs(n.getBoundingClientRect().left - end) > 0 && Math.abs(n.getBoundingClientRect().left - end) < cw / 2) gaps++;
      }
      // What can be read of the desktop look: its own text, and the cells it leaves.
      const desk = [...document.querySelectorAll("#desk > *")];
      const seen = [...document.querySelectorAll(".row > *")].filter((e) => e.style.color !== "transparent").concat(desk).map((e) => e.textContent.replace(/\\s/g, "")).join("\\n");
      const drawn = {};
      for (const e of desk) { const c = e.className.split(" ")[0]; drawn[c] = (drawn[c] ?? 0) + 1; }
      // Text over the edge of its control, or of the window.
      const cut = [...document.querySelectorAll("#desk .fit")].filter((e) => {
        const r = e.getBoundingClientRect(), p = e.parentElement.getBoundingClientRect(), text = e.parentElement.classList.contains("t");
        return r.right > innerWidth + 1 || r.left < 0 || !text && (r.right > p.right + 1 || r.left < p.left - 1);
      }).map((e) => e.textContent);
      return { cols, rows: lines.length, cw, ch, lines, pictures, unseen, gaps, seen, drawn, cut };
    })()`);
  }
  async key(name, code, mods = 0, text) {
    const p = { key: name, windowsVirtualKeyCode: code, nativeVirtualKeyCode: code, modifiers: mods, ...(text && { text }) };
    await this.cdp("Input.dispatchKeyEvent", { type: text ? "keyDown" : "rawKeyDown", ...p });
    await this.cdp("Input.dispatchKeyEvent", { type: "keyUp", ...p, text: undefined });
  }
  async keys(g) {
    const parts = g.split("+"), last = parts.pop();
    const mods = parts.reduce((m, p) => m | { alt: 1, ctrl: 2, shift: 8 }[p], 0);
    const [name, code] = KEY[last] ?? [last, last.toUpperCase().charCodeAt(0)];
    await this.key(name, code, mods);
  }
  async type(t) { for (const c of t) await this.key(c, c.toUpperCase().charCodeAt(0), 0, c); }
  async mouse(px, py) {
    const at = { x: px, y: py, button: "left", clickCount: 1 };
    await this.cdp("Input.dispatchMouseEvent", { ...at, type: "mouseMoved", button: "none" });
    await this.cdp("Input.dispatchMouseEvent", { ...at, type: "mousePressed" });
    await this.cdp("Input.dispatchMouseEvent", { ...at, type: "mouseReleased" });
    await this.cdp("Input.dispatchMouseEvent", { x: 2, y: 2, type: "mouseMoved", button: "none" });
  }
  async click(x, y, label) {
    if (old) {
      const at = await this.eval(`(() => {
        const want = ${JSON.stringify(label.trim())}, all = [...document.querySelectorAll("#view *")].filter((e) => e.textContent.trim() === want || (e.classList.contains("check") && e.textContent.includes(want)));
        const e = all.at(-1); if (!e) return null; const r = e.getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; })()`);
      if (!at) return false;
      await this.mouse(...at);
      return true;
    }
    const [cw, ch] = await this.cell();
    await this.mouse((x + 0.5) * cw + inset(), (y + 0.5) * ch);
    return true;
  }
  async shot(file) {
    const r = await this.cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(file, Buffer.from(r.data, "base64"));
  }
  alive() { return this.code === undefined; }
  kill() { if (this.alive()) this.child.kill(); }
}

// A glyph a console may keep as something else (outside the plane it stores
// in one unit) is compared as a mark.
// A closed window's browser lets go of the port a moment later.
async function portFree() {
  for (let i = 0; i < 60; i++) {
    try { await fetch("http://127.0.0.1:9333/json", { signal: AbortSignal.timeout(5000) }); await sleep(250); } catch { return; }
  }
  throw new Error("the last window still holds the debugging port");
}
let opened = false;

const plain = (s, digits) => { const t = s.replace(/[\u{10000}-\u{10ffff}]/gu, "\u25a1").trimEnd(); return digits ? t.replace(/\d/g, "0") : t; };
const words = (lines) => new Set(lines.join(" ").match(/[A-Za-z][A-Za-z']{3,}/g) ?? []);

// The first rows where the two differ, cells under a picture left out: the
// console draws those as blocks.
function differ(con, web, digits) {
  const out = [];
  for (let y = 0; y < Math.max(con.rows, web.rows); y++) {
    const blot = (line) => {
      const cells = [...(line ?? "")];
      for (const p of web.pictures) if (y >= p.y && y < p.y + p.h) for (let x = p.x; x < p.x + p.w; x++) cells[x] = " ";
      return plain(cells.map((c) => c ?? " ").join(""), digits);
    };
    const a = blot(con.lines[y]), b = blot(web.lines[y]);
    if (a !== b) out.push(`      row ${y}\n        console |${a}|\n        web     |${b}|`);
  }
  return out;
}
const holds = (text, want) => (want instanceof RegExp ? want.test(text) : text.includes(want));
const flat = (r) => r.lines.map((l) => l.trimEnd()).join("\n");

async function settle(con, web, step) {
  let c, w, diff, wants;
  for (const end = Date.now() + (step.slow ? 40000 : 9000); ;) {
    c = con.read();
    w = await web.read();
    if (old) {
      const a = words(c.lines), b = words(w.lines);
      const missing = [...a].filter((x) => !b.has(x)), extra = [...b].filter((x) => !a.has(x));
      diff = missing.length || extra.length ? [`      only in the console: ${missing.join(" ") || "-"}`, `      only in the window: ${extra.join(" ") || "-"}`] : [];
    } else diff = differ(c, w, step.digits);
    wants = [];
    // The window takes the console's size a moment after it opens.
    if (!old && (c.cols !== w.cols || c.rows !== w.rows)) wants.push(`      the window is ${w.cols}x${w.rows} cells, the console ${c.cols}x${c.rows}`);
    for (const [name, text] of [["console", flat(c)], ["web", flat(w)]]) {
      for (const h of step.has ?? []) if (!holds(text, h)) wants.push(`      ${name} does not show "${h}"`);
      if (step.some && !step.some.some((t) => text.includes(t))) wants.push(`      ${name} shows none of ${step.some.join(", ")}`);
      for (const l of step.lacks ?? []) if (holds(text, l)) wants.push(`      ${name} shows "${l}"`);
    }
    if (step.pictures !== undefined && !old && w.pictures.filter((p) => p.ok).length !== step.pictures) wants.push(`      the window shows ${w.pictures.filter((p) => p.ok).length} pictures, not ${step.pictures}`);
    if (w.unseen?.length) wants.push(`      text in the color behind it: ${w.unseen.slice(0, 5).map((t) => JSON.stringify(t)).join(" ")}`);
    if (desktop && w.seen !== undefined) {
      const lost = [...new Set(w.lines.join("\n").match(/[\p{L}\p{N}]{2,}/gu) ?? [])].filter((t) => !w.seen.includes(t));
      if (lost.length) wants.push(`      not on the page: ${lost.join(" ")}`);
      if (w.cut.length) wants.push(`      over the edge: ${w.cut.map((t) => JSON.stringify(t)).join(" ")}`);
    }
    if (w.gaps) wants.push(`      ${w.gaps} spans leave a gap beside them`);
    if (w.pictures.some((p) => p.cross)) wants.push("      a picture is the red cross of a call that failed");
    if (!diff.length && !wants.length || Date.now() > end) return { c, w, diff, wants };
    await sleep(250);
  }
}

// The color behind every blank cell of both pictures.
function colors(name, c, w) {
  const read = (engine, r) => execFileSync(conio, ["pixels", join(evidence, `${name}-${engine}.png`), r.cw, r.ch, c.cols, c.rows].map(String), { encoding: "utf8", maxBuffer: 1 << 26 }).replace(/\r/g, "").split("\n");
  const a = read("console", c), b = read("web", w);
  let seen = 0;
  const off = [];
  for (let y = 0; y < c.rows; y++) {
    const line = [...w.lines[y]];
    if (line.length !== c.cols) continue; // a wide glyph moves the count
    for (let x = 0; x < c.cols; x++) {
      if (line[x] !== " " || w.pictures.some((p) => x >= p.x && x < p.x + p.w && y >= p.y && y < p.y + p.h)) continue;
      const at = (r) => [0, 2, 4].map((i) => parseInt(r[y].slice(x * 6 + i, x * 6 + i + 2), 16));
      const p = at(a), q = at(b);
      seen++;
      if (p.some((v, i) => Math.abs(v - q[i]) > 4)) off.push(`(${x},${y}) console ${a[y].slice(x * 6, x * 6 + 6)}, web ${b[y].slice(x * 6, x * 6 + 6)}`);
    }
  }
  return { seen, off };
}

async function page(name, plan) {
  const file = join(pages, `${name}.gooey`);
  if (name === "stocks-error") writeFileSync(file, readFileSync(join(pages, "stocks.gooey"), "utf8").replace("/api/v3/coins/markets", "/api/v3/no-such-list"));
  const from = Date.now();
  if (switching) desktop = false;
  await portFree();
  const allow = ALLOW[name] ?? [];
  const con = new Console(file, allow), web = new Web(file, allow);
  try {
    await web.open();
    opened = true;
    if (!old) {
      for (let i = 0; i < 100 && !(await web.cell())[0]; i++) await sleep(150);
      for (let i = 0; i < 40 && !con.read().lines.some((l) => l.trim()); i++) await sleep(250);
      const c = con.read();
      await web.fit(c.cols, c.rows);
    } else await sleep(4000);
    let n = 0;
    for (const step of plan) {
      const what = step.click ? `click "${step.click.trim()}"` : step.type ? `type "${step.type}"` : step.keys ? `keys ${step.keys.join(" ")}` : "opens";
      let did = true;
      if (step.click) {
        const { lines } = con.read();
        const y = lines.findIndex((l) => l.includes(step.click));
        if (y < 0) { check(`${name}: ${what}: the console shows it`, false); continue; }
        const x = [...lines[y].slice(0, lines[y].indexOf(step.click))].length + Math.floor(step.click.length / 2);
        await con.click(x, y);
        did = await web.click(x, y, step.click);
      } else if (step.type) { await con.type(step.type); await web.type(step.type); }
      else for (const k of step.keys ?? []) { await con.keys(k); await web.keys(k); await sleep(60); }
      const r = await settle(con, web, step);
      if (!did) r.wants.push(`      the window has nothing to click for "${step.click}"`);
      const ok = !r.diff.length && !r.wants.length;
      check(`${name}: ${what}: the window shows what the console shows`, ok, [...r.wants, ...r.diff.slice(0, 6)].join("\n"));
      if (n === 0 || n === plan.length - 1 || !ok || name === "quest" || name === "files" || name.startsWith("stocks")) {
        const pic = `${name}-${n}`;
        if (!desktop) con.shot(join(evidence, `${pic}-console.png`));
        await web.shot(join(evidence, `${pic}-${desktop ? "desktop" : "web"}.png`));
        if (desktop) say(`      drawn: ${Object.entries(r.w.drawn).map(([k, v]) => `${v} ${k}`).join(", ")}`);
        if (!old && !desktop && !switching && (n === 0 || n === plan.length - 1)) {
          const k = colors(pic, r.c, r.w);
          check(`${name}: ${what}: the ground is the same color in all ${k.seen} blank cells`, k.seen > 200 && k.off.length === 0, `      ${k.off.length} differ: ${k.off.slice(0, 6).join("; ")}`);
        }
      }
      if (switching) {
        const { bar } = await web.look();
        if (n === 0) check(`${name}: the window ${BARE.includes(name) ? "has no switch" : "has the switch"}`, bar !== BARE.includes(name));
        if (bar) {
          const byKey = n % 2 === 1;
          const { was, now } = await web.flip(byKey);
          const c = con.read();
          await web.fit(c.cols, c.rows);
          const again = await settle(con, web, step);
          const to = `${what}, then ${byKey ? "F9" : "the switch"} to ${desktop ? "native controls" : "cells"}`;
          if (was.focus !== now.focus) again.wants.push(`      the keyboard went from part ${was.focus} to ${now.focus}`);
          if ((await web.look()).over) again.wants.push("      the bar lies over the page");
          const kept = !again.diff.length && !again.wants.length;
          check(`${name}: ${to}: nothing is lost`, kept, [...again.wants, ...again.diff.slice(0, 6)].join("\n"));
          await web.shot(join(evidence, `${name}-${n}-then-${desktop ? "native" : "cells"}.png`));
          if (desktop) say(`      drawn: ${Object.entries(again.w.drawn).map(([k, v]) => `${v} ${k}`).join(", ")}`);
        }
      }
      n++;
    }
    await con.keys("ctrl+c");
    await web.keys("ctrl+c").catch(() => {}); // it may end before it answers
    for (let i = 0; i < 40 && (con.alive() || web.alive()); i++) await sleep(250);
    check(`${name}: ctrl+c ends it in the console`, !con.alive());
    check(`${name}: ctrl+c ends it in the window`, !web.alive() && web.code === 0, `      ${web.alive() ? "still open" : `exit ${web.code}`}`);
  } catch (e) {
    check(`${name}: runs`, false, `      ${e.stack}`);
  } finally {
    con.kill(); web.kill();
    if (name === "stocks-error") rmSync(file);
    say(`      ${name}: ${Math.round((Date.now() - from) / 1000)} s`);
  }
}

// ctrl+c with text selected copies it and leaves the window open.
async function copies() {
  await portFree();
  const web = new Web(join(pages, "signup.gooey"));
  try {
    await web.open();
    await sleep(3000);
    await web.type("Grace");
    await web.keys("shift+home");
    await sleep(500);
    execFileSync("powershell", ["-NoProfile", "-Command", "Set-Clipboard 'before'"]);
    await web.keys("ctrl+c");
    await web.eval(`document.execCommand("copy")`); // a synthetic key runs no browser command of its own
    await sleep(700);
    const got = execFileSync("powershell", ["-NoProfile", "-Command", "Get-Clipboard"], { encoding: "utf8" }).trim();
    check("ctrl+c copies the selected text to the clipboard and leaves the window open", got === "Grace" && web.alive(), `      the clipboard holds "${got}"`);
  } catch (e) { check("ctrl+c copies", false, `      ${e.stack}`); } finally { web.kill(); }
}

say(`node ${process.version}, ${exe}, ${old ? "the element tree" : switching ? "switching between the looks" : desktop ? "the desktop look" : "cells"}`);
const names = (process.env.PARITY_PAGES ?? "").split(",").filter(Boolean);
for (const [name, plan] of Object.entries(PLANS)) if (!names.length || names.includes(name)) {
  await page(name, plan);
  if (!opened) { say("no window can be read: the rest is not run"); process.exit(1); }
}
if (!desktop && !switching && (!names.length || names.includes("signup"))) await copies();
say(failed.length ? `${failed.length} of ${passed + failed.length} checks failed:\n  ${failed.join("\n  ")}` : `every check passed (${passed})`);
process.exit(failed.length ? 1 : 0);
