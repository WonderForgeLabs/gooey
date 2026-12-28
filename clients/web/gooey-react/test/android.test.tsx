// The Gooey app's own pages (clients/android): its program, compiled by
// `node build.mjs android`, against a phone made of a few functions. The app
// itself is tested on an emulator (.github/workflows/android.yml).
import { window } from "./dom.ts";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { act } from "react";
import { Gooey, WasmProgram, wasmTransport } from "../src/index.ts";

// dist/test/ -> clients/android
const web = join(dirname(fileURLToPath(import.meta.url)), "../../../../android/app/src/main/assets/web");
const wasm = new Uint8Array(await readFile(join(web, "program.wasm")));
const program = new WasmProgram({ wasm: async () => wasm, exec: () => import(join(web, "wasm_exec.js")) });

async function until(what: string, is: () => boolean): Promise<void> {
  for (let i = 0; i < 400; i++) {
    if (is()) return;
    await act(() => new Promise<void>((r) => setTimeout(r, 25)));
  }
  throw new Error(`it never happened: ${what}\n${window.document.body.textContent}`);
}

async function show(surface: string) {
  const body = window.document.createElement("div");
  window.document.body.append(body);
  // Not a static import: that would run before there is a DOM.
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(body);
  await act(async () => root.render(<Gooey transport={wasmTransport({ surface, program })} />));
  return {
    says: (text: string) => body.textContent!.includes(text),
    press: (label: string, at = 0) => act(async () => {
      [...body.querySelectorAll("button")].filter((b) => b.textContent === label)[at]!.click();
    }),
    type: (label: string, value: string) => act(async () => {
      const field = [...body.querySelectorAll("input")].find((i) =>
        i.getAttribute("aria-labelledby")?.split(" ").some((id) => window.document.getElementById(id)?.textContent === label) ||
        i.labels?.[0]?.textContent === label || i.getAttribute("aria-label") === label)!;
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!.call(field, value);
      field.dispatchEvent(new window.Event("input", { bubbles: true }));
    }),
    close: () => act(async () => root.unmount()),
  };
}

test("the home page adds servers, opens one, and shows a file that arrives", async () => {
  let servers = "";
  const files: { id: string; name: string }[] = [];
  const did: string[] = [];
  Object.assign(globalThis, { gooeyApp: {
    servers: () => servers,
    saveServers: (json: string) => { servers = json; },
    files: () => JSON.stringify(files),
    removeFile: (id: string) => { files.splice(files.findIndex((f) => f.id === id), 1); },
    pickFile: () => { did.push("pick"); },
    openFile: (id: string) => { did.push(`file ${id}`); },
    openServer: (address: string, name: string) => { did.push(`server ${address} ${name}`); },
  } });
  const p = await show("home");
  await until("it opens", () => p.says("None yet."));
  await p.type("Address", "gooey.example/status/");
  await p.press("Add server");
  await until("the first server shows", () => p.says("https://gooey.example/status/"));
  await p.type("Address", "http://192.168.1.20:8080");
  await p.type("Name (optional)", "Workshop");
  await p.press("Add server");
  await until("the second server shows", () => p.says("Workshop"));
  await p.press("Open", 1);
  await until("it is opened", () => did.length === 1);
  assert.deepEqual(did, ["server http://192.168.1.20:8080/ Workshop"]);
  assert.equal((JSON.parse(servers) as unknown[]).length, 2);

  files.push({ id: "f1", name: "hello.gooey" });
  (globalThis as unknown as { gooeyFilesChanged(): void }).gooeyFilesChanged();
  await until("the file shows", () => p.says("hello.gooey"));
  await p.press("Open", 2);
  await until("the file is opened", () => did.at(-1) === "file f1");
  await p.close();
});

test("a file runs on its own properties", async () => {
  const real = globalThis.fetch;
  globalThis.fetch = async (url) => {
    assert.equal(url, "/files/f1");
    return new Response(`<Gooey xmlns="wonderforge.io/gooey/2026" xmlns:x="wonderforge.io/gooey/x">
      <x:Property Name="Who" Type="string" Default="world"/>
      <VStack><Text>Your name</Text><TextBox Text="{{.Who}}"/><Text>Hello {{.Who}}</Text></VStack></Gooey>`);
  };
  try {
    const p = await show("file:f1");
    await until("it opens", () => p.says("Hello world"));
    await p.type("Your name", "Ada");
    await until("it follows", () => p.says("Hello Ada"));
    await p.close();
  } finally {
    globalThis.fetch = real;
  }
});
