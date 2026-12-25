// Builds with esbuild:
//
//   node build.mjs page   the page the Go package grpc/web embeds. The
//                         output is committed, so that `go get` is all a
//                         host needs; CI builds it again and compares.
//   node build.mjs test   the tests, to dist/test.
//   node build.mjs sample the page of serve/browser/sample, to dist/sample.
//                         It needs Go: the page's engine is in the page.
import { build } from "esbuild";
import { execFileSync } from "node:child_process";
import { cpSync, readdirSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
process.chdir(here);

const targets = {
  page: () => build({
    entryPoints: { app: "page/main.tsx" },
    outdir: "../../../grpc/web/page",
    bundle: true,
    format: "iife",
    minify: true,
    legalComments: "eof",
    target: ["es2022", "chrome123", "firefox120", "safari17.5"],
    define: { "process.env.NODE_ENV": '"production"' },
  }),
  test: () => {
    rmSync("dist/test", { recursive: true, force: true });
    return build({
      entryPoints: readdirSync("test").filter((f) => /\.(test|browser)\.tsx?$/.test(f)).map((f) => join("test", f)),
      outdir: "dist/test",
      bundle: true,
      format: "esm",
      platform: "node",
      target: "node22",
      // The generated client is TypeScript source, which Node does not run
      // from node_modules; everything else stays a package.
      external: ["jsdom", "react", "react/*", "react-dom", "react-dom/*", "playwright-core", "@connectrpc/*", "@bufbuild/*"],
      sourcemap: "inline",
    });
  },
  sample: async () => {
    rmSync("dist/sample", { recursive: true, force: true });
    await build({
      entryPoints: ["sample/main.tsx"],
      outdir: "dist/sample",
      bundle: true,
      format: "esm",
      minify: true,
      target: ["es2022", "chrome123", "firefox120", "safari17.5"],
      define: { "process.env.NODE_ENV": '"production"' },
    });
    for (const f of ["index.html", "note.txt"]) cpSync(join("sample", f), join("dist/sample", f));
    const go = (args, env) => execFileSync("go", args, {
      cwd: "../../..", encoding: "utf8", env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "inherit"],
    });
    go(["build", "-trimpath", "-ldflags=-s -w", "-o", join(here, "dist/sample/sample.wasm"), "./serve/browser/sample"], { GOOS: "js", GOARCH: "wasm" });
    // It has to be of the toolchain that built the program. It is text, and
    // Go's own copy may be read-only.
    cpSync(join(go(["env", "GOROOT"]).trim(), "lib/wasm/wasm_exec.js"), join("dist/sample/wasm_exec.js"));
  },
};

for (const t of process.argv.slice(2)) {
  if (!Object.hasOwn(targets, t)) throw new Error(`build.mjs: no target ${t}; there are ${Object.keys(targets).join(", ")}`);
  await targets[t]();
}
