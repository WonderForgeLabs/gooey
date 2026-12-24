// What the conformance suite does not say: typing, focus, losing the
// connection, and what a page may do by itself.
import { diff, draw, snapshot } from "./fake.tsx";
import { window } from "./dom.ts";
import assert from "node:assert/strict";
import { test } from "node:test";
import type { JsonObject } from "@bufbuild/protobuf";

const page = (...children: JsonObject[]) => snapshot({
  surface: { id: "s", kind: "page", version: "1" }, revision: "1",
  node: { id: "r", role: "stack", children },
});
const field = (value: string): JsonObject =>
  ({ id: "f", role: "field", value: { stringValue: value }, actions: [{ kind: "set", name: "Text" }] });
const button: JsonObject = { id: "b", role: "button", name: "Go", actions: [{ kind: "invoke", name: "Click" }] };
const set = (from: number, id: string, fields: JsonObject) =>
  diff({ fromRevision: String(from), toRevision: String(from + 1), ops: [{ op: "OP_KIND_UPDATE", id, fields }] });
const acts = (p: Awaited<ReturnType<typeof draw>>) => p.transport.acts.map((a) => [a.nodeId, a.action.case, a.action.value]);

test("typed text is sent on a pause, once, and an echo does not undo what was typed since", async () => {
  const p = await draw(page(field("")));
  const f = p.node("f") as HTMLInputElement;
  await p.type(f, "a");
  await p.type(f, "ab");
  assert.deepEqual(acts(p), [], "it sent before the pause");
  await p.wait(350);
  assert.deepEqual(acts(p), [["f", "setValue", "ab"]]);
  await p.type(f, "abc");
  await p.tree(set(1, "f", { value: { stringValue: "ab" } }));
  assert.equal(f.value, "abc");
  await p.unmount();
});

test("a value that is the server's own replaces what the field shows", async () => {
  const p = await draw(page(field("")));
  const f = p.node("f") as HTMLInputElement;
  await p.type(f, "a");
  await p.wait(350);
  await p.tree(set(1, "f", { value: { stringValue: "A" } }));
  assert.equal(f.value, "A");
  await p.unmount();
});

test("typed text goes before the command of a button", async () => {
  const p = await draw(page(field(""), button));
  await p.type(p.node("f"), "lamp");
  await p.click(p.node("b"));
  assert.deepEqual(acts(p), [["f", "setValue", "lamp"], ["b", "invoke", "Click"]]);
  assert.equal(p.transport.acts[1]!.revisionSeen, 1n);
  await p.unmount();
});

test("a whole new tree drops text the server did not take", async () => {
  const p = await draw(page(field("old")));
  const f = p.node("f") as HTMLInputElement;
  await p.type(f, "new");
  await p.wait(350);
  await p.tree(page(field("old")));
  assert.equal(f.value, "old");
  await p.unmount();
});

test("a diff keeps the elements it does not touch, and the focus", async () => {
  const p = await draw(page({ id: "t", role: "text", name: "one" }, field("x"), button));
  const f = p.node("f");
  f.focus();
  await p.tree(diff({ fromRevision: "1", toRevision: "2", ops: [
    { op: "OP_KIND_INSERT", parent: "r", index: 0, node: { id: "n", role: "text", name: "zero" } },
    { op: "OP_KIND_MOVE", id: "b", parent: "r", index: 0 },
    { op: "OP_KIND_UPDATE", id: "t", fields: { name: "two" } },
  ] }));
  assert.equal(p.node("f"), f);
  assert.equal(window.document.activeElement, f);
  assert.equal(p.node("t").textContent, "two");
  await p.unmount();
});

test("a diff that does not fit the tree is reported, and the page keeps what it shows", async () => {
  const p = await draw(page(button, field("")));
  await p.type(p.node("f"), "typed");
  const error = console.error;
  console.error = () => {};
  try {
    await p.tree(diff({ fromRevision: "1", toRevision: "2", ops: [{ op: "OP_KIND_REMOVE", id: "gone" }] }));
  } finally {
    console.error = error;
  }
  assert.deepEqual(p.transport.fits, [true, false]);
  assert.equal(p.transport.opens, 1);
  assert.equal((p.node("f") as HTMLInputElement).value, "typed");
  assert.equal(p.node("b").textContent, "Go");
  await p.unmount();
});

test("a change in a grid draws only the cell it is in", async () => {
  const cell = (r: number) => ({ cell: { anyJson: Buffer.from(JSON.stringify([r, 0, 1, 1])).toString("base64") } });
  let drawn = 0;
  const p = await draw(page({ id: "g", role: "grid", hints: { columns: { anyJson: Buffer.from('["*"]').toString("base64") } }, children: [
    { id: "i", role: "image", value: { anyJson: Buffer.from('{"name":"a.png"}').toString("base64") }, hints: cell(0) },
    { id: "t", role: "text", name: "one", hints: cell(1) },
  ] }), { image: (ref) => {
    drawn++;
    return `/${ref.name}`;
  } });
  const before = drawn;
  await p.tree(set(1, "t", { name: "two" }));
  assert.equal(p.node("t").textContent, "two");
  assert.equal(p.node("t").style.gridArea, "2 / 1 / span 1 / span 1");
  assert.equal(drawn, before, "the picture beside it was drawn again");
  await p.unmount();
});

test("a lost connection is said, with the time of what is shown, and unsaid", async () => {
  const p = await draw(page({ id: "t", role: "text", name: "CPU 34%" }));
  const link = () => p.body.querySelector(".gooey-link")!.textContent;
  await p.notice({ kind: "live" });
  assert.equal(link(), "");
  await p.notice({ kind: "lost" });
  assert.match(link()!, /^Not connected\. Trying again\. What you see is from .+\.$/);
  assert.ok(p.body.querySelector("[data-stale]"));
  assert.equal(p.node("t").textContent, "CPU 34%");
  await p.notice({ kind: "live" });
  assert.equal(link(), "");
  assert.equal(p.body.querySelector("[data-stale]"), null);
  await p.notice({ kind: "ended", message: "You are signed out." });
  assert.match(link()!, /You are signed out\..*Reload/);
  await p.unmount();
});

test("a refused act is said until the person goes on", async () => {
  const p = await draw(page(button));
  await p.notice({ kind: "refused", message: "That did not work." });
  assert.match(p.body.querySelector("[role=alert]")!.textContent!, /That did not work/);
  await p.click(p.node("b"));
  assert.equal(p.body.querySelector("[role=alert]"), null);
  await p.unmount();
});

test("an input with no name of its own takes the text before it", async () => {
  const p = await draw(page({ id: "l", role: "text", name: "Engraving" }, field("")));
  assert.equal(window.document.getElementById(p.node("f").getAttribute("aria-labelledby")!)!.textContent, "Engraving");
  await p.unmount();
});

test("a view-only page has nothing to press", async () => {
  const row = (i: number): JsonObject => ({ id: `l/${i}`, role: "item", children: [{ id: `l/${i}/0`, role: "text", name: `row ${i}` }] });
  const p = await draw(page({ id: "l", role: "list", children: [row(0), row(1)] }));
  assert.equal(p.node("l").tagName, "UL");
  assert.equal(p.body.querySelectorAll("button, input, [tabindex]").length, 0);
  await p.unmount();
});

const rows = (selected: number): JsonObject => ({
  id: "l", role: "list", actions: [{ kind: "set", name: "Selected" }],
  children: [0, 1].map((i) => ({
    id: `l/${i}`, role: "item", states: { selected: i === selected },
    actions: [{ kind: "invoke", name: "Activate" }], children: [{ id: `l/${i}/0`, role: "text", name: `row ${i}` }],
  })),
});

test("a row is picked by a click and run by a second one or by Enter", async () => {
  const p = await draw(page(rows(0)));
  await p.click(p.node("l/1"));
  await p.click(p.node("l/1"), 2);
  assert.deepEqual(acts(p), [["l", "setValue", "1"], ["l/1", "invoke", "Activate"]]);
  p.transport.acts.length = 0;
  // A double click on a row that is picked runs it once.
  await p.click(p.node("l/0"));
  await p.click(p.node("l/0"), 2);
  assert.deepEqual(acts(p), [["l/0", "invoke", "Activate"]]);
  p.transport.acts.length = 0;
  await p.key(p.node("l/0"), "ArrowDown");
  assert.equal(window.document.activeElement, p.node("l/1"));
  await p.key(p.node("l/1"), " ");
  await p.key(p.node("l/1"), "Enter");
  assert.deepEqual(acts(p), [["l", "setValue", "1"], ["l/1", "invoke", "Activate"]]);
  await p.unmount();
});

const tabs = (bound: boolean): JsonObject => ({
  id: "t", role: "tabs", actions: bound ? [{ kind: "set", name: "Selected" }] : [],
  children: ["One", "Two"].map((name, i) => ({ id: `t/${i}`, role: "tab", name, states: { selected: i === 0 } })),
});

test("tabs that nothing binds turn in the page, and bound ones ask the server", async () => {
  let p = await draw(page(tabs(false)));
  await p.click(p.node("t/1"));
  assert.deepEqual(acts(p), []);
  assert.equal(p.node("t/1").getAttribute("aria-selected"), "true");
  await p.unmount();
  p = await draw(page(tabs(true)));
  await p.key(p.node("t/0"), "ArrowRight");
  assert.deepEqual(acts(p), [["t", "setValue", "1"]]);
  assert.equal(p.node("t/1").getAttribute("aria-selected"), "false", "it turned before the server said so");
  await p.unmount();
});

test("a sheet and a notification can be closed", async () => {
  for (const kind of ["sheet", "notification"]) {
    const s = page(button);
    s.surface!.kind = kind;
    const p = await draw(s);
    await p.click(p.body.querySelector("[aria-label=Close]")!);
    assert.deepEqual(acts(p), [["", "dismissed", p.transport.acts[0]!.action.value]]);
    assert.ok(p.transport.closed);
    assert.equal(p.body.textContent, "");
    await p.unmount();
  }
});

test("a capability runs once for a request, and again in a new session that counts anew", async () => {
  const calls: string[] = [];
  const p = await draw(page(button), { capabilities: { nfc: async (fn, args) => {
    calls.push(`${fn} ${args.join()}`);
    return "tag";
  } } });
  const asking = page(button);
  asking.requests.push(...snapshot({ requests: [{ requestId: "1", capability: "nfc", fn: "Read", args: ["ntag"] }] }).requests);
  await p.tree(asking, asking);
  assert.deepEqual(calls, ["Read ntag"]);
  assert.equal(p.transport.acts.length, 1);
  await p.notice({ kind: "opened" });
  await p.tree(asking);
  assert.deepEqual(calls, ["Read ntag", "Read ntag"]);
  await p.unmount();
});

test("an unknown style token is no token, and one that is no condition has no sign", async () => {
  const p = await draw(page(
    { id: "a", role: "text", name: "a", style: "muted" },
    { id: "b", role: "text", name: "b", style: "sparkly" },
    { id: "c", role: "text", name: "c", style: "constructor" }));
  assert.equal(p.node("a").dataset.gooeyStyle, "muted");
  for (const id of ["b", "c"]) assert.equal(p.node(id).dataset.gooeyStyle, undefined);
  assert.equal(p.body.querySelectorAll(".gooey-mark").length, 0);
  await p.unmount();
});

test("a condition has a sign to see and a word to hear, on every role", async () => {
  const bound = { style: "fault", actions: [{ kind: "set", name: "Value" }] };
  const p = await draw(page(
    { id: "text", role: "text", name: "Mail", style: "fault" },
    { id: "blank", role: "text", style: "success" },
    { id: "button", role: "button", name: "Erase", style: "fault" },
    { id: "group", role: "group", name: "Disks", style: "warn", children: [{ id: "in", role: "text", name: "in" }] },
    { id: "bare", role: "group", style: "warn" },
    { id: "check", role: "check", name: "On", ...bound },
    { id: "bar", role: "progress", name: "CPU", value: { intValue: "90" }, style: "fault" },
    { id: "n:field", role: "field", ...bound },
    { id: "r/n:own", role: "field", ...bound },
    { id: "label", role: "text", name: "Size" },
    { id: "choice", role: "choice", ...bound },
    { id: "tabs", role: "tabs", style: "fault" }));
  const heard = (id: string): string | null | undefined => {
    const e = p.node(id);
    return e.getAttribute("aria-label") ?? (id === "group" || id === "bare" ? e.querySelector("legend") : e)!.textContent;
  };
  assert.equal(heard("text"), "Fault: Mail");
  assert.equal(heard("blank"), "Good: ");
  assert.equal(heard("button"), "Fault: Erase");
  assert.equal(heard("group"), "Warning: Disks");
  assert.equal(heard("bare"), "Warning: ");
  assert.equal(heard("in"), "in");
  assert.equal(heard("check"), "Fault: On");
  assert.equal(heard("bar"), "Fault: CPU");
  assert.equal(heard("r/n:own"), "Fault: own");
  // One named by the text before it keeps that name, and has the word beside it.
  assert.equal(p.node("choice").getAttribute("aria-labelledby"), p.node("label").id);
  assert.equal(p.node("choice").getAttribute("aria-description"), "Fault");
  assert.equal(p.body.querySelectorAll(".gooey-mark > svg[aria-hidden=true]").length, 11);
  await p.unmount();
});
