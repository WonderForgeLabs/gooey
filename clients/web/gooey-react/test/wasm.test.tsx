// The page whose engine is in the page: serve/browser/sample, compiled by
// `node build.mjs sample` and run by the real transport. The browser half is
// wasm.browser.ts.
import { window } from "./dom.ts";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";
import { act } from "react";
import { Gooey, WasmProgram, wasmTransport, type Notice, type Tree } from "../src/index.ts";

// dist/test/ -> dist/sample/
const sample = join(dirname(fileURLToPath(import.meta.url)), "../sample");
const wasm = new Uint8Array(await readFile(join(sample, "sample.wasm")));
const exec = join(sample, "wasm_exec.js");

// The program writes a crash here; a test that makes one reads it.
const said: string[] = [];
const { log, error } = console;
before(() => {
  console.log = (...a: unknown[]) => void said.push(a.join(" "));
  console.error = (...a: unknown[]) => void said.push(a.join(" "));
});
after(() => Object.assign(console, { log, error }));

const program = (bytes: () => Promise<BufferSource> = async () => wasm) => new WasmProgram({ wasm: bytes, exec: () => import(exec) });

async function until(what: string, is: () => boolean): Promise<void> {
  for (let i = 0; i < 400; i++) {
    if (is()) return;
    await act(() => new Promise<void>((r) => setTimeout(r, 25)));
  }
  throw new Error(`it never happened: ${what}\n${window.document.body.textContent}\n${said.join("\n")}`);
}

async function show(p: WasmProgram, surface = "sample") {
  const body = window.document.createElement("div");
  window.document.body.append(body);
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(body);
  const transport = wasmTransport({ surface, program: p });
  await act(async () => root.render(<Gooey transport={transport} />));
  const node = (name: string) => [...body.querySelectorAll<HTMLElement>("[data-gooey-id]")].find((e) => e.dataset.gooeyId!.endsWith(`n:${name}`));
  return {
    body, node, control: transport.control,
    text: (name: string) => node(name)?.textContent ?? "",
    click: (name: string) => act(async () => void node(name)!.dispatchEvent(new window.MouseEvent("click", { bubbles: true }))),
    type: (name: string, value: string) => act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!.call(node(name), value);
      node(name)!.dispatchEvent(new window.Event("input", { bubbles: true }));
    }),
    unmount: () => act(async () => root.unmount()),
  };
}

test("the page opens, takes text and a click, and moves by itself", async () => {
  const p = await show(program());
  await until("it opens", () => p.text("Tally") === "Nothing yet");
  await p.type("Who", "Ada");
  await p.click("Add"); // sends the text first, with no wait for the pause
  await until("the click counts", () => p.text("Tally") === "1 from Ada");
  await until("the clock moves", () => /^Open for [1-9]/.test(p.text("Up")));
  await p.unmount();
});

test("two views of one program are apart, and one that closes leaves the other", async () => {
  const both = program();
  const [a, b] = [await show(both), await show(both)];
  await until("both open", () => a.text("Tally") !== "" && b.text("Tally") !== "");
  await a.click("Add");
  await until("the first counts", () => a.text("Tally") === "1 from nobody");
  assert.equal(b.text("Tally"), "Nothing yet");
  await a.unmount();
  await b.click("Add");
  await until("the second still counts", () => b.text("Tally") === "1 from nobody");
  await b.unmount();
});

test("the program reads through the page's fetch, and says when it cannot", async () => {
  const p = await show(program());
  await until("it opens", () => p.text("Tally") !== "");
  const real = globalThis.fetch;
  const asked: unknown[] = [];
  try {
    globalThis.fetch = async (url, init) => {
      asked.push([url, init?.redirect, init?.credentials]);
      return new Response("hello\n");
    };
    await p.click("Read");
    await until("the note shows", () => p.text("Note") === "hello");
    assert.deepEqual(asked, [["note.txt", "manual", "same-origin"]]);
    globalThis.fetch = async () => new Response("", { status: 404 });
    await p.click("Read");
    await until("the status shows", () => p.text("Note") === "There is no note: 404");
    globalThis.fetch = async () => { throw new TypeError("no network"); };
    await p.click("Read");
    await until("the reason shows", () => /no network/.test(p.text("Note")));
  } finally {
    globalThis.fetch = real;
  }
  await p.unmount();
});

const gooey = (inner: string) =>
  `<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:serve="wonderforge.io/gooey/serve">${inner}</Gooey>`;

test("the page's code changes the page while it is open", async () => {
  const p = await show(program());
  await until("it opens", () => p.text("Tally") !== "");
  await p.type("Who", "Ada");
  await p.click("Add");
  await until("the click counts", () => p.text("Tally") === "1 from Ada");

  const { control } = p;
  assert.match(await control.getMarkup(), /Runs in this page/);
  assert.equal((await control.listValues()).Who, "Ada");
  await control.setProperty("Note", "Set from outside");
  await until("the value shows", () => p.text("Note") === "Set from outside");
  await control.patchMarkup("Title", gooey('<Text Name="Title">Changed while it is open</Text>'));
  await until("the patch shows", () => p.text("Title") === "Changed while it is open");
  assert.equal((p.node("Who") as HTMLInputElement).value, "Ada");
  await p.click("Add");
  await until("the program runs on", () => p.text("Tally") === "2 from Ada");

  const refused = gooey("<Canvas/>");
  await assert.rejects(control.validateMarkup(refused), /Canvas/);
  await assert.rejects(control.swapMarkup(refused), /Canvas/);
  await assert.rejects(control.setProperty("Note", 1), /a string/);
  assert.equal(p.text("Title"), "Changed while it is open");

  const all = gooey('<VStack><Text Name="All">{{.Tally}}</Text><Button Name="Add" Content="More" Click="{{serve:Command `add` .Who}}"/></VStack>');
  await control.validateMarkup(all);
  await control.swapMarkup(all);
  await until("the swap shows", () => p.text("All") === "2 from Ada" && p.node("Title") === undefined);
  await p.click("Add");
  await until("the new button works", () => p.text("All") === "3 from Ada");
  await p.unmount();
  await assert.rejects(control.getMarkup(), /not running/);

  const again = await show(program());
  await until("it opens as the program made it", () => again.text("Title") === "Runs in this page");
  await again.unmount();
});

test("a surface the program does not have is said to be one", async () => {
  const p = await show(program(), "other");
  await until("it says so", () => /could not be opened/.test(p.body.textContent!));
  assert.match(said.join("\n"), /there is only the surface sample/);
  await p.unmount();
});

test("a view that ended as it opened takes no act", async () => {
  const t = wasmTransport({ surface: "other", program: program() });
  const notices: Notice[] = [];
  t.open({ roleSetVersion: 2 }, () => true, (n) => void notices.push(n));
  await until("it ends", () => notices.at(-1)?.kind === "ended");
  t.act({ nodeId: "r", action: { case: "invoke", value: "Click" } });
  assert.deepEqual(notices.at(-1), { kind: "refused", message: "This page is not running, so nothing was done." });
});

test("a crash ends every view, and the next open starts the program again", async () => {
  const shared = program();
  const [a, b] = [await show(shared), await show(shared)];
  await until("both open", () => a.text("Tally") !== "" && b.text("Tally") !== "");
  await a.click("Crash");
  for (const p of [a, b]) await until("it says so", () => /stopped working/.test(p.body.textContent!));
  assert.match(said.join("\n"), /the button asked for it/);
  await b.click("Add");
  await until("a click says that nothing was done", () => /not running/.test(b.body.textContent!));
  await assert.rejects(b.control.getMarkup(), /not running/);
  await a.unmount();
  await b.unmount();
  const c = await show(shared);
  await until("it opens again", () => c.text("Tally") === "Nothing yet");
  await c.unmount();
});

test("a program that does not load is said not to, and is tried again", async () => {
  let there = false;
  const late = program(async () => {
    if (!there) throw new Error("offline");
    return wasm;
  });
  const a = await show(late);
  await until("it says so", () => /could not be loaded/.test(a.body.textContent!));
  await a.unmount();
  there = true;
  const b = await show(late);
  await until("it opens", () => b.text("Tally") !== "");
  await b.unmount();
});

test("a page that cannot use a diff gets the whole tree", async () => {
  const t = wasmTransport({ surface: "sample", program: program() });
  const trees: Tree[] = [];
  const notices: Notice[] = [];
  t.open({ roleSetVersion: 2 }, (tree) => {
    trees.push(tree);
    return tree.$typeName !== "gooey.serve.v1.Diff";
  }, (n) => void notices.push(n));
  await until("a diff, then a snapshot", () => trees[1]?.$typeName === "gooey.serve.v1.Diff" && trees[2]?.$typeName === "gooey.serve.v1.Snapshot");
  t.close();
  const had = trees.length;
  await act(() => new Promise<void>((r) => setTimeout(r, 1200)));
  assert.equal(trees.length, had, "a closed view was sent a tree");
  assert.deepEqual(notices[0], { kind: "opened" });
});
