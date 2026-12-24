// The client half of the served-UI conformance suite (conformance/README.md),
// run against the drawn page: the diffs change the DOM, and the taps are DOM
// events.
import { draw, snapshot, diff } from "./fake.tsx";
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { create, fromJson, toJson, type JsonObject, type JsonValue } from "@bufbuild/protobuf";
import { TypedValueSchema } from "@wonderforgelabs/gooey-control-connect/src/gooey/control/v1/types_pb.ts";
import { ActSchema, HelloSchema, StatesSchema } from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";
import { applyDiff, fromProto, unknownRole, type TreeNode } from "../src/index.ts";

// dist/test/ -> the repository
const suite = join(dirname(fileURLToPath(import.meta.url)), "../../../../../conformance");
const cases = readdirSync(join(suite, "client"));

function read(...path: string[]): JsonValue {
  return JSON.parse(readFileSync(join(suite, ...path), "utf8"));
}

/** The dump the README defines. An any_json is compared as the JSON it holds. */
function dump(root: TreeNode | null): JsonValue[] {
  const out: JsonValue[] = [];
  const walk = (n: TreeNode): void => {
    out.push({
      id: n.id, role: n.role, name: n.name,
      value: n.value === undefined ? null : toJson(TypedValueSchema, n.value),
      states: toJson(StatesSchema, create(StatesSchema, n.states)),
      ...(n.style === "" ? {} : { style: n.style }),
    });
    n.children.forEach(walk);
  };
  if (root !== null) walk(root);
  return out;
}

function decoded(rows: JsonValue): JsonValue {
  return (rows as JsonObject[]).map((r) => {
    const v = r.value as JsonObject | null;
    if (typeof v?.anyJson !== "string") return r;
    return { ...r, value: { anyJson: JSON.parse(Buffer.from(v.anyJson, "base64").toString("utf8")) } };
  });
}

test("the suite is there", () => assert.ok(cases.length >= 7, `only ${cases.length} client cases`));

for (const name of cases) {
  const has = (file: string): boolean => existsSync(join(suite, "client", name, file));

  if (has("want.refusal.json")) {
    test(`${name}: refuses to draw`, async () => {
      const want = read("client", name, "want.refusal.json") as JsonObject;
      const s = snapshot(read("client", name, "snapshot.json"));
      assert.deepEqual(unknownRole(fromProto(s.node!)), { role: want.role, node: want.node });
      const p = await draw(s);
      assert.equal(p.body.querySelectorAll("[data-gooey-id]").length, 0, "it drew part of the page");
      assert.match(p.body.querySelector("[role=alert]")!.textContent!, new RegExp(String(want.role)));
      await p.unmount();
    });
    continue;
  }

  const want = decoded(read("client", name, "want.dump.json"));
  const first = () => snapshot(read("client", name, "snapshot.json"));
  const diffs = () => (read("client", name, "diffs.json") as JsonValue[]).map(diff);

  test(`${name}: the diffs give the tree`, () => {
    let tree: TreeNode | null = fromProto(first().node!);
    for (const d of diffs()) tree = applyDiff(tree, d);
    assert.deepEqual(decoded(dump(tree)), want);
  });

  test(`${name}: the page shows the tree`, async () => {
    const p = await draw(first());
    await p.tree(...diffs());
    for (const row of want as JsonObject[]) check(p.node(String(row.id)), row);
    assert.deepEqual(
      [...p.body.querySelectorAll<HTMLElement>("[data-gooey-id]")].map((e) => e.dataset.gooeyId).sort(),
      (want as JsonObject[]).map((r) => r.id).sort());
    await p.unmount();
  });

  if (!has("taps.json")) continue;
  test(`${name}: the taps give the acts`, async () => {
    const source = read("client", name, "source.json") as JsonObject;
    const hello = fromJson(HelloSchema, read("server", String(source.server), "hello.json"));
    // Every tap is made on the first snapshot, as the suite's own test sends
    // them all to one fresh session. A capability answers when it is told to.
    const answers = new Map<string, (value: string) => void>();
    const p = await draw(first(), {
      capabilities: Object.fromEntries(hello.capabilities.map((c) => [c, () => new Promise<string>((r) => answers.set("next", r))])),
    });
    assert.deepEqual(p.transport.hello?.capabilities, hello.capabilities);
    for (const tap of read("client", name, "taps.json") as { gesture: string; node: string; value?: string }[]) {
      switch (tap.gesture) {
        case "tap":
          await p.click(p.node(tap.node));
          break;
        case "input": {
          const e = p.node(tap.node);
          if (e.getAttribute("role") === "radiogroup") {
            await p.click(e.querySelectorAll("input")[Number(tap.value)]!);
          } else {
            await p.type(e, tap.value!);
            await p.key(e, "Enter");
          }
          break;
        }
        case "capability": {
          // The act before it made the request, which its diff carries.
          await p.tree(...diffs().filter((d) => d.requests.some((r) => r.requestId === tap.node)));
          answers.get("next")!(tap.value!);
          await p.wait(0);
          break;
        }
        default:
          assert.fail(`unknown gesture ${tap.gesture}`);
      }
    }
    const got = p.transport.acts.map((a) => toJson(ActSchema, create(ActSchema, { ...a, revisionSeen: 0n })));
    // Each act on its own: a fixture's order is its taps', and so is ours.
    assert.deepEqual(got, (read("client", name, "want.acts.json") as JsonObject[]).map(({ revisionSeen: _, ...a }) => a));
    await p.unmount();
  });
}

/** The word each condition is read out as. The other style tokens say nothing. */
const WORDS: Record<string, string> = { success: "Good", warn: "Warning", fault: "Fault" };

/** What a person, or a screen reader, finds at the node's element. */
function check(e: HTMLElement, row: JsonObject): void {
  const at = `${row.id} (${row.role})`;
  const word = WORDS[String(row.style)];
  // What a text says: the word of its condition, and then its own words.
  const said = word === undefined ? String(row.name) : `${word}: ${row.name}`;
  assert.equal(e.dataset.gooeyStyle, row.style, at);
  const states = row.states as JsonObject;
  const value = row.value as JsonObject | null;
  const label = (): string | null | undefined => e.getAttribute("aria-label") ??
    e.ownerDocument.getElementById(e.getAttribute("aria-labelledby") ?? "")?.textContent;
  switch (row.role) {
    case "text":
    case "button":
      assert.equal(e.textContent, said, at);
      break;
    case "tab":
      assert.equal(e.textContent, row.name, at);
      assert.equal(e.getAttribute("aria-selected"), String(states.selected ?? false), at);
      break;
    case "group":
      assert.equal(e.querySelector(":scope > legend")?.textContent ?? "", said, at);
      break;
    case "check":
      assert.equal((e as HTMLInputElement).checked, states.checked ?? false, at);
      assert.equal(label(), said, at);
      break;
    case "choice":
      assert.equal([...e.querySelectorAll("input")].findIndex((i) => i.checked), Number(value?.intValue), at);
      break;
    case "field":
      assert.equal((e as HTMLInputElement).value, value?.stringValue ?? "", at);
      assert.equal(e.getAttribute("aria-invalid") === "true", (states.invalid ?? "") !== "", at);
      if (states.invalid) {
        assert.equal(e.ownerDocument.getElementById(e.getAttribute("aria-describedby")!)?.textContent, states.invalid, at);
      }
      break;
    case "progress":
      if (row.name !== "") assert.equal(label(), said, at);
      if (value?.intValue !== undefined) assert.equal(e.getAttribute("aria-valuenow"), value.intValue, at);
      break;
    case "item":
      if (e.hasAttribute("aria-selected")) assert.equal(e.getAttribute("aria-selected"), String(states.selected ?? false), at);
      break;
    case "image":
      assert.ok(e.getAttribute("aria-label"), at);
      break;
  }
}
