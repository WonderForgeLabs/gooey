// The page whose engine is in the page, in a real browser: dist/sample from
// a server that sends files and does nothing else.
//
//   GOOEY_CHROME   a Chrome or Chromium to run
//   GOOEY_SHOTS    optional: a directory for the pictures
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { dirname, extname, join } from "node:path";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";
import { chromium, type Browser } from "playwright-core";
import type { PageControl } from "../src/index.ts";

const { GOOEY_CHROME: chrome, GOOEY_SHOTS: shots } = process.env;
if (!chrome) throw new Error("set GOOEY_CHROME (see the top of test/wasm.browser.ts)");

const files = join(dirname(fileURLToPath(import.meta.url)), "../sample");
const TYPES: Readonly<Record<string, string>> = {
  ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".txt": "text/plain", ".wasm": "application/wasm",
};
/** All that a page needs to run a program of its own: 'wasm-unsafe-eval' beside its scripts. */
const POLICY = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; connect-src 'self'";

/** The type a file is sent as; a test changes it. */
let wasmType = TYPES[".wasm"]!;
const server = createServer((req, res) => {
  const name = req.url === "/" ? "index.html" : req.url!.slice(1);
  readFile(join(files, name)).then(
    (body) => res.writeHead(200, {
      "Content-Type": name.endsWith(".wasm") ? wasmType : TYPES[extname(name)]!, "Content-Security-Policy": POLICY,
    }).end(body),
    () => res.writeHead(404).end(),
  );
});
let browser: Browser;
before(async () => {
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  browser = await chromium.launch({ executablePath: chrome, args: ["--no-sandbox"] });
});
after(async () => {
  await browser?.close();
  server.close();
});

for (const [at, options] of [
  ["computer", { viewport: { width: 1280, height: 900 } }],
  ["phone", { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true }],
] as const) {
  test(`a page with no server works at ${at} width`, async () => {
    // Off the usual path once: a host that does not know the type of a .wasm.
    wasmType = at === "phone" ? "application/octet-stream" : TYPES[".wasm"]!;
    const page = await (await browser.newContext(options)).newPage();
    page.setDefaultTimeout(15_000);
    const said: string[] = [];
    page.on("console", (m) => said.push(m.text()));
    page.on("pageerror", (e) => said.push(String(e)));
    await page.goto(`http://127.0.0.1:${(server.address() as AddressInfo).port}/`);

    await page.getByText("Nothing yet").waitFor();
    await page.getByRole("textbox", { name: "Your name" }).pressSequentially("Ada", { delay: 20 });
    await page.getByRole("button", { name: "Add one" }).click();
    await page.getByText("1 from Ada").waitFor();
    await page.getByRole("button", { name: "Read the note" }).click();
    await page.getByText("This is the note beside the page.").waitFor();
    await page.getByText(/^Open for [1-9]\d* s$/).waitFor();
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "the page is wider than its window");
    if (shots) await page.screenshot({ path: join(shots, `in-page-${at}.png`), fullPage: true });
    assert.deepEqual(said, []);

    // Its markup changes while it is open: the console's `gooey`.
    await page.evaluate(() => (globalThis as unknown as { gooey: PageControl }).gooey.patchMarkup("Title",
      '<Gooey xmlns="wonderforge.io/gooey/2026"><Text Name="Title">Changed while it is open</Text></Gooey>'));
    await page.getByText("Changed while it is open").waitFor();
    assert.equal(await page.getByRole("textbox", { name: "Your name" }).inputValue(), "Ada");
    if (shots) await page.screenshot({ path: join(shots, `in-page-changed-${at}.png`), fullPage: true });
    assert.deepEqual(said, []);

    await page.getByRole("button", { name: "Crash the program" }).click();
    await page.getByText("This page stopped working.").waitFor();
    await page.getByRole("button", { name: "Reload" }).click();
    await page.getByText("Nothing yet").waitFor();
    await page.getByText("Runs in this page").waitFor(); // as the program made it
    await page.context().close();
  });
}
