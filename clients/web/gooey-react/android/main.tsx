// The Gooey app's own pages, for its web view (clients/android): the home
// page, or with ?file=<id> the page of a file the person opened. The engine
// is clients/android/program, in the page.

import { createRoot } from "react-dom/client";
import { Gooey, WasmProgram, wasmTransport } from "../src/index.ts";
import "../src/gooey.css";
import "../page/page.css";

/** What HomeActivity puts on the home page, and only there. */
interface Bridge {
  servers(): string;
  saveServers(json: string): void;
  files(): string;
  removeFile(id: string): void;
  pickFile(): void;
  openFile(id: string): void;
  openServer(address: string, name: string): void;
}

const bridge = (globalThis as { gooeyPhone?: Bridge }).gooeyPhone;
if (bridge !== undefined) {
  // The web view's object takes a call only as a method of its own, and the
  // program calls through JavaScript's Reflect.
  const gooeyApp: Bridge = {
    servers: () => bridge.servers(),
    saveServers: (json) => bridge.saveServers(json),
    files: () => bridge.files(),
    removeFile: (id) => bridge.removeFile(id),
    pickFile: () => bridge.pickFile(),
    openFile: (id) => bridge.openFile(id),
    openServer: (address, name) => bridge.openServer(address, name),
  };
  Object.assign(globalThis, { gooeyApp });
}

const file = new URLSearchParams(location.search).get("file");
// The name is not a literal, or the bundler would look for the file.
const runtime = "/wasm_exec.js";
const program = new WasmProgram({ wasm: "/program.wasm", exec: () => import(runtime) });
const transport = wasmTransport({ surface: file === null ? "home" : `file:${file}`, program });
createRoot(document.getElementById("gooey")!).render(<Gooey transport={transport} client="gooey-android" />);
