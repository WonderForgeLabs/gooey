// The page of serve/browser/sample: files and nothing else, on any server
// that sends files. build.mjs puts them in dist/sample.

import { createRoot } from "react-dom/client";
import { Gooey, WasmProgram, wasmTransport } from "../src/index.ts";
import "../src/gooey.css";
import "../page/page.css";

// The name is not a literal, or the bundler would look for the file.
const runtime = "./wasm_exec.js";
const program = new WasmProgram({ wasm: "sample.wasm", exec: () => import(runtime) });
const transport = wasmTransport({ surface: "sample", program });
createRoot(document.getElementById("gooey")!).render(<Gooey transport={transport} client="gooey-sample" />);
