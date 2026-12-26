// The transport, against a server made of a function.
import { window } from "./dom.ts";
import assert from "node:assert/strict";
import { test } from "node:test";
import { toJson, type JsonObject } from "@bufbuild/protobuf";
import { DiffSchema, SnapshotSchema } from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";
import { connectTransport, type Notice, type Tree } from "../src/index.ts";

type Reply = JsonObject | Error | Response;
interface Call { readonly rpc: string; readonly body: JsonObject; readonly init: RequestInit }

const tree = (revision: number) => ({ surface: { id: "s", kind: "page" }, revision: String(revision), node: { id: "r", role: "stack" } });
const step = (from: number, to: number) => ({ surfaceId: "s", fromRevision: String(from), toRevision: String(to) });
const refusal = (code: string, status: number, message = "no") =>
  new Response(JSON.stringify({ code, message }), { status, headers: { "Content-Type": "application/json" } });

/** Runs a transport whose calls get the replies, in order. The last one is given again. */
function run(replies: Reply[], pollMs = 5, fits: (tree: Tree) => boolean = () => true) {
  const calls: Call[] = [];
  const seen: string[] = [];
  const transport = connectTransport({
    surface: "s", baseUrl: "https://host.example/status", pollMs,
    fetch: async (input, init) => {
      const body = JSON.parse(typeof init!.body === "string" ? init!.body : new TextDecoder().decode(init!.body as Uint8Array));
      const rpc = String(input).split("/").at(-1)!;
      calls.push({ rpc, body, init: init! });
      if (body.act?.dismissed) return new Response("{}", { headers: { "Content-Type": "application/json" } });
      const r = await (replies.length > 1 ? replies.shift()! : replies[0]!);
      if (r instanceof Error) throw r;
      if (r instanceof Response) return r.clone() as Response;
      return new Response(JSON.stringify(r), { headers: { "Content-Type": "application/json" } });
    },
  });
  const open = () => transport.open({ client: "t", roleSetVersion: 1 },
    (t: Tree) => {
      seen.push(t.$typeName.endsWith("Snapshot")
        ? `tree ${(toJson(SnapshotSchema, t as never) as JsonObject).revision}`
        : `diff ${(toJson(DiffSchema, t as never) as JsonObject).toRevision}`);
      return fits(t);
    },
    (n: Notice) => {
      const s = "message" in n ? `${n.kind}: ${n.message}` : n.kind;
      if (s !== "live" || seen.at(-1) !== "live") seen.push(s);
    });
  open();
  return { transport, calls, seen, open, until: async (what: () => boolean) => {
    for (let i = 0; i < 400 && !what(); i++) await new Promise((r) => setTimeout(r, 5));
    assert.ok(what(), `it did not happen; seen ${JSON.stringify(seen)}, calls ${calls.map((c) => c.rpc).join()}`);
  } };
}
const opened = { sessionId: "one", snapshot: tree(1) };
const press = { nodeId: "b", action: { case: "invoke", value: "Click" } } as const;

test("it opens, and passes on what the server says changed", async () => {
  const t = run([opened, { diff: step(1, 1) }, { diff: step(1, 2) }, { diff: step(2, 2) }]);
  await t.until(() => t.calls.length > 5);
  t.transport.close();
  assert.deepEqual(t.seen, ["opened", "tree 1", "live", "diff 2", "live"]);
  assert.deepEqual(t.calls[0]!.body, { surfaceId: "s", hello: { client: "t", roleSetVersion: 1 } });
  assert.deepEqual(t.calls[1]!.body, { sessionId: "one", sinceRevision: "1" });
  assert.equal(t.calls[3]!.body.sinceRevision, "2");
});

test("it tells the server when the view closes, in a request that outlives the page", async () => {
  const t = run([opened, { diff: step(1, 1) }]);
  await t.until(() => t.calls.length > 1);
  t.transport.close();
  await t.until(() => t.calls.at(-1)!.rpc === "Act");
  assert.deepEqual(t.calls.at(-1)!.body, { sessionId: "one", act: { dismissed: {} } });
  assert.equal(t.calls.at(-1)!.init.keepalive, true);
  const n = t.calls.length;
  await new Promise((r) => setTimeout(r, 30));
  assert.equal(t.calls.length, n, "it went on after close");
});

test("an act is sent at once, and only the newest text of a field that waits", async () => {
  const t = run([opened, { diff: step(1, 2) }, { diff: step(2, 3) }], 60_000);
  await t.until(() => t.seen.includes("live"));
  for (const value of ["a", "ab", "abc"]) t.transport.act({ nodeId: "f", action: { case: "setValue", value } });
  t.transport.act(press);
  await t.until(() => t.seen.includes("diff 3"));
  assert.deepEqual(t.calls.slice(1).map((c) => c.body.act),
    [{ nodeId: "f", setValue: "abc" }, { nodeId: "b", invoke: "Click" }]);
  t.transport.close();
});

test("a diff from another revision makes it ask for the whole tree", async () => {
  const t = run([opened, { diff: step(4, 5) }, { snapshot: tree(5) }, { diff: step(5, 5) }]);
  await t.until(() => t.seen.includes("tree 5"));
  assert.deepEqual(t.calls[2]!.body, { sessionId: "one" });
  assert.ok(!t.seen.includes("diff 5"));
  t.transport.close();
});

test("a diff the page cannot apply is followed by the whole tree, in the same session", async () => {
  const t = run([opened, { diff: step(1, 2) }, { snapshot: tree(2) }, { diff: step(2, 2) }], 5, (tree) => tree.$typeName.endsWith("Snapshot"));
  await t.until(() => t.seen.includes("tree 2"));
  assert.deepEqual(t.calls.slice(0, 3).map((c) => c.rpc), ["Open", "Get", "Get"]);
  assert.deepEqual(t.calls[2]!.body, { sessionId: "one" });
  t.transport.close();
});

test("a server that never gives the whole tree is asked again later, not in a loop", async () => {
  const t = run([opened, { diff: step(4, 5) }]);
  await t.until(() => t.seen.includes("lost"));
  assert.equal(t.calls.length, 3);
  t.transport.close();
});

test("a session that is gone is opened again, and the act that met it is said to be undone", async () => {
  const t = run([opened, refusal("failed_precondition", 400), { sessionId: "two", snapshot: tree(1) }], 60_000);
  await t.until(() => t.seen.includes("live"));
  t.transport.act(press);
  await t.until(() => t.seen.some((s) => s.startsWith("refused: The page had to open again")));
  // The next open waits, so a server that drops every session is not hammered.
  assert.deepEqual(t.calls.map((c) => c.rpc), ["Open", "Act"]);
  t.transport.close();
});

test("an act whose answer never came is said, not sent twice", async () => {
  const t = run([opened, new TypeError("Failed to fetch")], 60_000);
  await t.until(() => t.seen.includes("live"));
  t.transport.act(press);
  t.transport.act(press);
  await t.until(() => t.seen.some((s) => s.startsWith("refused: The connection broke")));
  t.transport.act(press);
  assert.equal(t.seen.at(-1), "refused: Not connected, so nothing was sent.");
  assert.ok(t.seen.includes("lost"));
  assert.equal(t.calls.filter((c) => c.rpc === "Act").length, 1);
  t.transport.close();
});

/** Runs a transport whose first Get is held open until answer gets its reply. */
async function asking(...rest: Reply[]) {
  let answer!: (r: Response) => void;
  const held = new Promise<Response>((resolve) => { answer = resolve; });
  const t = run([opened, held as unknown as Response, ...rest]);
  await t.until(() => t.calls.length === 2);
  return { ...t, answer };
}

test("an act that waits while the connection breaks, or the session ends, is said to be undone", async () => {
  for (const [reply, said] of [
    [refusal("unavailable", 503), "refused: Not connected, so nothing was sent."],
    [refusal("failed_precondition", 400), "refused: The page had to open again, so nothing was done. Try once more."],
  ] as const) {
    const t = await asking({ diff: step(1, 1) });
    t.transport.act(press);
    t.answer(reply);
    await t.until(() => t.seen.some((s) => s.startsWith("refused")));
    assert.ok(t.seen.includes(said), JSON.stringify(t.seen));
    assert.equal(t.calls.filter((c) => c.rpc === "Act").length, 0);
    t.transport.close();
  }
});

// A field shows what was typed. Text that did not reach the server has to go
// from it, or a command sent later runs without the text the person sees.
test("after an act that was not sent, or may not have been, the whole tree follows", async () => {
  const typed = { nodeId: "f", action: { case: "setValue", value: "lamp" } } as const;
  const online = () => window.dispatchEvent(new window.Event("online"));
  const broke = run([opened, new TypeError("Failed to fetch"), { snapshot: tree(1) }], 60_000);
  await broke.until(() => broke.seen.includes("live"));
  broke.transport.act(typed);
  await broke.until(() => broke.seen.includes("lost"));
  online();
  await broke.until(() => broke.calls.length === 3);
  assert.deepEqual(broke.calls[2]!.body, { sessionId: "one" });
  broke.transport.close();

  const away = run([opened, refusal("unavailable", 503), { snapshot: tree(1) }], 50);
  await away.until(() => away.seen.includes("lost"));
  away.transport.act(typed);
  online();
  await away.until(() => away.calls.length === 3);
  assert.deepEqual(away.calls[2]!.body, { sessionId: "one" });
  away.transport.close();
});

test("a refused act shows the server's words, and the whole tree follows", async () => {
  const t = run([opened, refusal("invalid_argument", 400, "that is no size"), { snapshot: tree(1) }], 60_000);
  await t.until(() => t.seen.includes("live"));
  t.transport.act(press);
  await t.until(() => t.seen.filter((s) => s === "tree 1").length === 2);
  assert.ok(t.seen.includes("refused: That was refused: that is no size"));
  t.transport.close();
});

test("a stale act brings the new tree and says so", async () => {
  const t = run([opened, { staleSnapshot: tree(3) }], 60_000);
  await t.until(() => t.seen.includes("live"));
  t.transport.act(press);
  await t.until(() => t.seen.some((s) => s.startsWith("refused: The page changed")));
  assert.ok(t.seen.includes("tree 3"));
  t.transport.close();
});

test("it stops for a caller who is signed out, by a refusal or by a redirect to a login", async () => {
  const redirect = Object.defineProperty(new Response(null, { status: 200 }), "type", { value: "opaqueredirect" });
  redirect.clone = () => redirect;
  for (const reply of [refusal("unauthenticated", 401), refusal("permission_denied", 403), redirect]) {
    const t = run([opened, reply]);
    await t.until(() => t.seen.some((s) => s.startsWith("ended: You are signed out")));
    const n = t.calls.length;
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(t.calls.length, n);
  }
});

test("it stops where there is no such page, and tries again where the server is away", async () => {
  const none = run([refusal("not_found", 404)]);
  await none.until(() => none.seen.includes("ended: There is no such page here."));
  const away = run([refusal("unavailable", 503), opened, { diff: step(1, 1) }]);
  await away.until(() => away.seen.includes("lost"));
  window.dispatchEvent(new window.Event("online"));
  away.transport.close();
});

test("a hidden page asks nothing, and asks as soon as it shows", async () => {
  let state = "visible";
  Object.defineProperty(window.document, "visibilityState", { get: () => state, configurable: true });
  const t = run([opened, { diff: step(1, 1) }]);
  await t.until(() => t.calls.length > 3);
  state = "hidden";
  await new Promise((r) => setTimeout(r, 30));
  const n = t.calls.length;
  await new Promise((r) => setTimeout(r, 40));
  assert.equal(t.calls.length, n);
  state = "visible";
  window.document.dispatchEvent(new window.Event("visibilitychange"));
  await t.until(() => t.calls.length > n);
  t.transport.close();
});
