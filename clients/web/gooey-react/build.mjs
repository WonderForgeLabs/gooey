// Builds with esbuild:
//
//   node build.mjs page   the page the Go package grpc/web embeds. The
//                         output is committed, so that `go get` is all a
//                         host needs; CI builds it again and compares.
//   node build.mjs test   the tests, to dist/test.
//   node build.mjs sample the page of serve/browser/sample, to dist/sample.
//                         It needs Go: the page's engine is in the page.
//   node build.mjs android the pages of the Gooey app, to its assets
//                         (clients/android). It needs Go too.
//   node build.mjs package the package that a release holds, to dist/package:
//                         JavaScript and types, with the generated client
//                         inside, so that nothing it needs is on a registry
//                         that asks for a login.
import { build } from "esbuild";
import { execFileSync } from "node:child_process";
import { cpSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
process.chdir(here);

const CLIENT = "@wonderforgelabs/gooey-control-connect";

const targets = {
  package: async () => {
    const out = "dist/package";
    rmSync(out, { recursive: true, force: true });
    const pkg = manifest();
    await build({
      entryPoints: ["src/index.ts"],
      outfile: join(out, "index.js"),
      bundle: true,
      format: "esm",
      jsx: "automatic",
      target: ["es2022"],
      external: Object.keys({ ...pkg.dependencies, ...pkg.peerDependencies }).flatMap((d) => [d, `${d}/*`]),
    });
    // The types name the generated client by its package, and that package
    // is not published: its types go along, and are named by their path.
    const types = join(out, "types");
    const tsc = (...args) => execFileSync("node_modules/.bin/tsc", args, { stdio: "inherit" });
    tsc("-p", "tsconfig.package.json", "--rootDir", "src", "--outDir", types);
    const client = join("node_modules", CLIENT, "src");
    tsc("--ignoreConfig", "--declaration", "--emitDeclarationOnly", "--rootDir", client, "--outDir", join(types, "client"),
      "--target", "es2023", "--module", "esnext", "--moduleResolution", "bundler", "--strict", "--skipLibCheck",
      ...["serve/v1/serve_pb.ts", "control/v1/types_pb.ts"].map((f) => join(client, "gooey", f)));
    for (const f of readdirSync(types, { recursive: true }).filter((f) => f.endsWith(".d.ts"))) {
      const up = `./${relative(dirname(join(types, f)), join(types, "client"))}`;
      const text = readFileSync(join(types, f), "utf8");
      writeFileSync(join(types, f), text
        .replaceAll(new RegExp(`(["'])${CLIENT}/src/`, "g"), `$1${up}/`)
        .replaceAll(/(from "\.[^"]*?)(?:\.tsx?|\.js)?"/g, '$1.js"'));
    }
    cpSync("src/gooey.css", join(out, "gooey.css"));
    cpSync("README.md", join(out, "README.md"));
    cpSync("../../../LICENSE", join(out, "LICENSE"));
    writeFileSync(join(out, "package.json"), JSON.stringify(pkg, null, 2) + "\n");
  },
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
  sample: () => program({
    page: "sample", files: ["index.html", "note.txt"], out: "dist/sample", wasm: "sample.wasm", main: "./serve/browser/sample",
  }),
  android: () => program({
    page: "android", files: ["index.html"], out: "../../android/app/src/main/assets/web", wasm: "program.wasm", main: "./clients/android/program",
  }),
};

/** Builds a page whose engine is in the page: files, and the Go program main as WebAssembly. */
async function program({ page, files, out, wasm, main }) {
  rmSync(out, { recursive: true, force: true });
  await build({
    entryPoints: [`${page}/main.tsx`],
    outdir: out,
    bundle: true,
    format: "esm",
    minify: true,
    target: ["es2022", "chrome123", "firefox120", "safari17.5"],
    define: { "process.env.NODE_ENV": '"production"' },
  });
  for (const f of files) cpSync(join(page, f), join(out, f));
  const go = (args, env) => execFileSync("go", args, {
    cwd: "../../..", encoding: "utf8", env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "inherit"],
  });
  go(["build", "-trimpath", "-ldflags=-s -w", "-o", join(here, out, wasm), main], { GOOS: "js", GOARCH: "wasm" });
  // It has to be of the toolchain that built the program. It is text, and
  // Go's own copy may be read-only.
  cpSync(join(go(["env", "GOROOT"]).trim(), "lib/wasm/wasm_exec.js"), join(out, "wasm_exec.js"));
}

/** The package.json of the package that is built: this one's, less what only this directory needs. */
function manifest() {
  const { name, version, description, dependencies } = JSON.parse(readFileSync("package.json", "utf8"));
  const { react, "react-dom": reactDOM, [CLIENT]: _, ...rest } = dependencies;
  return {
    name, version, description,
    license: "Apache-2.0",
    repository: { type: "git", url: "git+https://github.com/WonderForgeLabs/gooey.git", directory: "clients/web/gooey-react" },
    type: "module",
    exports: { ".": { types: "./types/index.d.ts", default: "./index.js" }, "./gooey.css": "./gooey.css" },
    sideEffects: ["./gooey.css"],
    dependencies: rest,
    peerDependencies: { react, "react-dom": reactDOM },
  };
}

for (const t of process.argv.slice(2)) {
  if (!Object.hasOwn(targets, t)) throw new Error(`build.mjs: no target ${t}; there are ${Object.keys(targets).join(", ")}`);
  await targets[t]();
}
