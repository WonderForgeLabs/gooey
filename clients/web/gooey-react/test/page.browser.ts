// The page in a real browser, against a real server: grpc/cmd/webdemo.
//
//   GOOEY_CHROME   a Chrome or Chromium to run
//   GOOEY_WEBDEMO  the webdemo binary
//   GOOEY_SHOTS    optional: a directory for the pictures
import assert from "node:assert/strict";
import { spawn, type ChildProcess } from "node:child_process";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { after, before, test } from "node:test";
import { chromium, type Browser, type BrowserContextOptions, type Page } from "playwright-core";

const { GOOEY_CHROME: chrome, GOOEY_WEBDEMO: demo, GOOEY_SHOTS: shots } = process.env;
if (!chrome || !demo) throw new Error("set GOOEY_CHROME and GOOEY_WEBDEMO (see the top of test/page.browser.ts)");

const COMPUTER: BrowserContextOptions = { viewport: { width: 1280, height: 900 } };
const PHONE: BrowserContextOptions = { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true };

class Server {
  readonly log: string[] = [];
  #child: ChildProcess | undefined;
  address = "127.0.0.1:0";
  async start(): Promise<void> {
    const child = this.#child = spawn(demo!, ["-addr", this.address, "-every", "500ms"], { stdio: ["ignore", "pipe", "pipe"] });
    createInterface(child.stderr!).on("line", (l) => this.log.push(l));
    for await (const line of createInterface(child.stdout!)) {
      const at = /http:\/\/([^/]+)\/board/.exec(line)?.[1];
      if (at === undefined) continue;
      this.address = at;
      return;
    }
    throw new Error(`webdemo did not start: ${this.log.join("\n")}`);
  }
  async stop(): Promise<void> {
    const child = this.#child!;
    const gone = new Promise((r) => child.once("exit", r));
    child.kill("SIGKILL");
    await gone;
  }
}

const server = new Server();
let browser: Browser;
before(async () => {
  await server.start();
  browser = await chromium.launch({ executablePath: chrome, args: ["--no-sandbox"] });
});
after(async () => {
  await browser?.close();
  await server.stop();
});

/** Opens a page. What it says on the console, a refused script or style included, fails the test. */
async function visit(surface: string, options: BrowserContextOptions, body: (page: Page) => Promise<void>, quiet = true): Promise<void> {
  const context = await browser.newContext(options);
  const page = await context.newPage();
  page.setDefaultTimeout(5_000);
  const said: string[] = [];
  page.on("console", (m) => said.push(m.text()));
  page.on("pageerror", (e) => said.push(String(e)));
  await page.goto(`http://${server.address}/${surface}/`);
  await page.locator("[data-gooey-id=r]").waitFor();
  await body(page);
  if (quiet) assert.deepEqual(said, []);
  await context.close();
}

async function picture(page: Page, name: string): Promise<void> {
  const [wide, room] = await page.evaluate(() => [document.documentElement.scrollWidth, innerWidth]);
  assert.ok(wide! <= room!, `${name}: the page is ${wide} wide in ${room}`);
  if (shots) await page.screenshot({ path: join(shots, `${name}.png`), fullPage: true });
}

for (const [at, options] of [["computer", COMPUTER], ["phone", PHONE], ["phone-dark", { ...PHONE, colorScheme: "dark" }]] as const) {
  test(`the board draws at ${at} width, with nothing to press`, () => visit("board", options, async (page) => {
    await page.getByRole("progressbar", { name: "CPU" }).waitFor();
    await page.getByText("storefront/mail", { exact: true }).waitFor();
    await page.getByRole("group", { name: "SERVICES" }).waitFor();
    assert.equal(await page.locator("button, input, [tabindex]").count(), 0);
    await picture(page, `board-${at}`);
  }));

  test(`the order form works at ${at} width`, () => visit("order", options, async (page) => {
    const name = page.getByRole("textbox", { name: "Name for the engraving" });
    await page.getByText("required").waitFor();
    await name.pressSequentially("Ada L", { delay: 20 });
    await page.getByText("required").waitFor({ state: "detached" });
    assert.equal(await name.inputValue(), "Ada L");
    await page.getByRole("radiogroup", { name: "Size" }).getByRole("radio", { name: "Large" }).click();
    await page.getByRole("radio", { name: "Large", checked: true }).waitFor();
    await page.getByRole("row", { name: "A stand" }).click();
    await page.getByRole("row", { name: "A stand", selected: true }).waitFor();
    await picture(page, `order-${at}`);
    await page.getByRole("tab", { name: "Delivery" }).click();
    const express = page.getByRole("switch", { name: "Express" });
    assert.equal(await express.isChecked(), true);
    await express.click();
    await page.getByRole("switch", { name: "Express", checked: false }).waitFor();
    await picture(page, `delivery-${at}`);
    const before = server.log.length;
    await page.getByRole("button", { name: "Order" }).click();
    for (let i = 0; i < 100 && server.log.length === before; i++) await page.waitForTimeout(20);
    assert.match(server.log.at(-1) ?? "", /order: command order/);
    assert.equal(await page.getByRole("alert").count(), 0);
  }));
}

test("a value the host changes shows with nobody touching the page", () => visit("board", COMPUTER, async (page) => {
  const read = page.getByText(/^Read at /);
  const cpu = page.getByRole("progressbar", { name: "CPU" });
  const first = [await read.textContent(), await cpu.getAttribute("aria-valuenow")];
  const kept = await cpu.elementHandle();
  // The page asks every 2 seconds.
  await page.waitForFunction((was) => [...document.querySelectorAll(".gooey-text")]
    .some((e) => e.textContent!.startsWith("Read at ") && e.textContent !== was), first[0], { timeout: 5_000 });
  await page.waitForFunction((was) => document.querySelector("[aria-label=CPU]")!.getAttribute("aria-valuenow") !== was, first[1], { timeout: 15_000 });
  assert.ok(await cpu.evaluate((now, was) => now === was, kept), "the bar was drawn anew, not changed");
}));

test("a condition the host changes shows its other sign, with nobody touching the page", () => visit("board", COMPUTER, async (page) => {
  // The board's mail service stops and starts every five readings.
  const summary = page.locator("[data-gooey-id='r/n:Summary']");
  for (const _ of [1, 2]) {
    const down = await summary.getAttribute("data-gooey-style") === "fault";
    await page.locator(`[data-gooey-id='r/n:Summary'][data-gooey-style=${down ? "warn" : "fault"}]`).waitFor({ timeout: 10_000 });
    assert.match((await summary.textContent())!, down ? /^Warning: The archive/ : /^Fault: storefront\/mail/);
    await page.getByRole("group", { name: "SERVICES" }).getByText(down ? "1/1" : "Fault: 0/1", { exact: !down }).first().waitFor();
    await picture(page, `board-${down ? "warn" : "fault"}`);
  }
}));

test("it says when the server is gone, keeps what it had, and comes back by itself", () => visit("board", COMPUTER, async (page) => {
  await server.stop();
  await page.getByText("Not connected. Trying again. What you see is from").waitFor();
  await page.getByText("storefront/mail", { exact: true }).waitFor();
  await picture(page, "board-lost");
  await server.start();
  await page.getByText("Not connected").waitFor({ state: "detached", timeout: 20_000 });
  await page.getByText("storefront/mail", { exact: true }).waitFor();
}, false));
