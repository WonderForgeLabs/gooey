// The package that a release holds (`node build.mjs package`), as another
// repository uses it: its types under that repository's own strictness, and
// its JavaScript.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

// dist/test/ -> the directory of the client
const here = join(dirname(fileURLToPath(import.meta.url)), "../..");
const built = join(here, "dist/package");

test("the package names only what a public registry has", () => {
  const { dependencies, peerDependencies } = JSON.parse(readFileSync(join(built, "package.json"), "utf8"));
  assert.deepEqual(Object.keys({ ...dependencies, ...peerDependencies }).sort(),
    ["@bufbuild/protobuf", "@connectrpc/connect", "@connectrpc/connect-web", "react", "react-dom"]);
  assert.doesNotMatch(readFileSync(join(built, "index.js"), "utf8"), /from "@wonderforgelabs/);
});

/** A project that has the package installed, beside this node_modules, where the package finds what it depends on. */
function project<T>(use: (dir: string) => T): T {
  const dir = mkdtempSync(join(here, "dist/consumer-"));
  try {
    mkdirSync(join(dir, "node_modules/@wonderforgelabs"), { recursive: true });
    symlinkSync(built, join(dir, "node_modules/@wonderforgelabs/gooey-react"));
    writeFileSync(join(dir, "package.json"), '{"type":"module"}');
    return use(dir);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test("its JavaScript loads by the package's name, with all that the source exports, and so does its stylesheet", async () => {
  const names = project((dir) => {
    writeFileSync(join(dir, "use.js"), `
      import * as all from "@wonderforgelabs/gooey-react";
      import { readFileSync } from "node:fs";
      if (!readFileSync(new URL(import.meta.resolve("@wonderforgelabs/gooey-react/gooey.css")), "utf8").includes(".gooey")) throw new Error("no stylesheet");
      console.log(JSON.stringify(Object.keys(all).sort()));
    `);
    return JSON.parse(execFileSync("node", ["use.js"], { cwd: dir, encoding: "utf8" })) as string[];
  });
  assert.deepEqual(names, Object.keys(await import("../src/index.ts")).sort());
});

for (const module of ["bundler", "nodenext"]) {
  test(`its types hold in a strict project with ${module} resolution`, () => {
    project((dir) => {
      writeFileSync(join(dir, "use.tsx"), `
        import { connectTransport, Gooey, WasmProgram, wasmTransport, type Transport, type TreeNode } from "@wonderforgelabs/gooey-react";
        const program = new WasmProgram({ wasm: "/app.wasm", exec: async () => {} });
        const all: Transport[] = [wasmTransport({ surface: "s", program }), connectTransport({ surface: "s", baseUrl: "/" })];
        all[0].act({ nodeId: "a", action: { case: "setValue", value: "x" } });
        // @ts-expect-error a type that fell to any would let this pass
        all[0].act({ nodeId: 1 });
        export const name = (n: TreeNode): string => n.value?.kind.case === "stringValue" ? n.value.kind.value : "";
        export const page = <Gooey transport={all[0]} capabilities={{ nfc: async (fn, args) => fn + args.length }} />;
      `);
      writeFileSync(join(dir, "tsconfig.json"), JSON.stringify({
        compilerOptions: {
          strict: true, noEmit: true, skipLibCheck: false, jsx: "react-jsx", target: "es2022", lib: ["es2023", "dom", "dom.iterable"], types: [],
          module: module === "bundler" ? "esnext" : "nodenext", moduleResolution: module,
        },
        files: ["use.tsx"],
      }));
      try {
        execFileSync(join(here, "node_modules/.bin/tsc"), ["-p", dir], { encoding: "utf8" });
      } catch (err) {
        assert.fail(String((err as { stdout?: string }).stdout ?? err));
      }
    });
  });
}
