// The semantic tree a client holds, and the ops that change it. This is
// the client half of serve.Apply (serve/diff.go), which is the reference.

import type { TypedValue } from "@wonderforgelabs/gooey-control-connect/src/gooey/control/v1/types_pb.ts";
import {
  OpKind,
  type Action,
  type Diff,
  type Node,
  type NodeFields,
  type Op,
  type States,
} from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";

/** The version of the role set this client draws in full (docs/specs/2026-12-24-role-set-v2.md). */
export const ROLE_SET_VERSION = 2;

/** Every role of that version. */
export const ROLES: ReadonlySet<string> = new Set([
  "stack", "grid", "group", "tabs", "tab", "text", "button", "check",
  "choice", "field", "image", "progress", "list", "item",
]);

/** Every style token of that version. */
export const STYLE_TOKENS: ReadonlySet<string> = new Set(["accent", "muted", "success", "warn", "fault"]);

export interface NodeStates {
  readonly disabled: boolean;
  readonly checked: boolean;
  readonly selected: boolean;
  readonly busy: boolean;
  readonly invalid: string;
}

/**
 * One node. A node is never changed in place: applyDiff returns a new tree
 * that shares every node the diff did not touch, so an identical object
 * means an unchanged subtree.
 */
export interface TreeNode {
  readonly id: string;
  readonly role: string;
  readonly name: string;
  readonly value: TypedValue | undefined;
  readonly states: NodeStates;
  readonly hints: Readonly<Record<string, TypedValue>>;
  readonly actions: readonly Action[];
  readonly style: string;
  readonly children: readonly TreeNode[];
}

function states(s: States | undefined): NodeStates {
  return {
    disabled: s?.disabled ?? false,
    checked: s?.checked ?? false,
    selected: s?.selected ?? false,
    busy: s?.busy ?? false,
    invalid: s?.invalid ?? "",
  };
}

/** A value with no case set is no value. */
function value(v: TypedValue | undefined): TypedValue | undefined {
  return v?.kind.case === undefined ? undefined : v;
}

export function fromProto(n: Node): TreeNode {
  return {
    id: n.id,
    role: n.role,
    name: n.name,
    value: value(n.value),
    states: states(n.states),
    hints: n.hints,
    actions: n.actions,
    style: n.style,
    children: n.children.map(fromProto),
  };
}

/** The first node, in document order, whose role this client cannot draw. */
export function unknownRole(n: TreeNode | null): { role: string; node: string } | null {
  if (n === null) return null;
  if (!ROLES.has(n.role)) return { role: n.role, node: n.id };
  for (const c of n.children) {
    const found = unknownRole(c);
    if (found !== null) return found;
  }
  return null;
}

/** An op that does not fit the tree: the client and the server hold different trees. */
export class TreeMismatch extends Error {}

/** A node while a diff is applied: its fields, its place, and whether it must be rebuilt. */
interface Slot {
  node: TreeNode;
  parent: string;
  kids: string[];
  changed: boolean;
}

/**
 * Applies the diff's ops, in order, and returns the new tree. Unknown op
 * kinds are ignored, as the contract asks. It throws TreeMismatch when an
 * op names a node or an index that is not there.
 */
export function applyDiff(root: TreeNode | null, diff: Diff): TreeNode | null {
  if (diff.ops.length === 0) return root;
  const slots = new Map<string, Slot>();
  let rootID = root === null ? "" : root.id;

  const add = (n: TreeNode, parent: string): void => {
    slots.set(n.id, { node: n, parent, kids: n.children.map((c) => c.id), changed: false });
    for (const c of n.children) add(c, n.id);
  };
  const slot = (id: string): Slot => {
    const s = slots.get(id);
    if (s === undefined) throw new TreeMismatch(`no node ${JSON.stringify(id)}`);
    return s;
  };
  const unlink = (id: string): void => {
    const p = slot(slot(id).parent);
    p.kids.splice(p.kids.indexOf(id), 1);
    p.changed = true;
  };
  const link = (id: string, parent: string, index: number): void => {
    const p = slot(parent);
    if (index < 0 || index > p.kids.length) throw new TreeMismatch(`no index ${index} in ${JSON.stringify(parent)}`);
    p.kids.splice(index, 0, id);
    p.changed = true;
    slot(id).parent = parent;
  };
  const drop = (id: string): void => {
    for (const k of slot(id).kids) drop(k);
    slots.delete(id);
  };
  const within = (id: string, ancestor: string): boolean => {
    for (let at = id; at !== ""; at = slot(at).parent) if (at === ancestor) return true;
    return false;
  };

  const apply = (op: Op): void => {
    switch (op.op) {
      case OpKind.INSERT: {
        if (op.node === undefined) throw new TreeMismatch("an insert has no node");
        const n = fromProto(op.node);
        if (slots.has(n.id)) throw new TreeMismatch(`node ${JSON.stringify(n.id)} is there already`);
        if (op.parent === "") {
          if (rootID !== "") throw new TreeMismatch("an insert of a second root");
          add(n, "");
          rootID = n.id;
          return;
        }
        slot(op.parent);
        add(n, op.parent);
        link(n.id, op.parent, op.index);
        return;
      }
      case OpKind.REMOVE:
        if (op.id === rootID) rootID = "";
        else unlink(op.id);
        drop(op.id);
        return;
      case OpKind.MOVE:
        if (op.id === rootID || within(op.parent, op.id)) {
          throw new TreeMismatch(`node ${JSON.stringify(op.id)} cannot move into itself`);
        }
        unlink(op.id);
        link(op.id, op.parent, op.index);
        return;
      case OpKind.UPDATE: {
        const s = slot(op.id);
        if (op.fields !== undefined) s.node = update(s.node, op.fields);
        s.changed = true;
        return;
      }
    }
  };

  if (root !== null) add(root, "");
  for (const op of diff.ops) apply(op);

  const build = (id: string): TreeNode => {
    const s = slot(id);
    const kids = s.kids.map(build);
    const same = !s.changed && kids.every((k, i) => k === s.node.children[i]);
    return same ? s.node : { ...s.node, children: kids };
  };
  return rootID === "" ? null : build(rootID);
}

/** A field that is present replaces that field whole; one that is absent is unchanged. */
function update(n: TreeNode, f: NodeFields): TreeNode {
  return {
    ...n,
    name: f.name ?? n.name,
    value: f.value === undefined ? n.value : value(f.value),
    states: f.states === undefined ? n.states : states(f.states),
    hints: f.hints === undefined ? n.hints : f.hints.values,
    actions: f.actions === undefined ? n.actions : f.actions.actions,
    style: f.style ?? n.style,
  };
}

/** The name of the node's action of this kind, or "" when it has none. */
export function actionName(n: TreeNode, kind: "invoke" | "set"): string {
  return n.actions.find((a) => a.kind === kind)?.name ?? "";
}

/** The value as plain JSON: a scalar, or what an any_json holds. */
export function plain(v: TypedValue | undefined): unknown {
  switch (v?.kind.case) {
    case "stringValue":
    case "boolValue":
    case "floatValue":
      return v.kind.value;
    case "intValue":
      return Number(v.kind.value);
    case "anyJson":
      try {
        return JSON.parse(new TextDecoder().decode(v.kind.value));
      } catch {
        return undefined;
      }
    default:
      return undefined;
  }
}

export function text(v: TypedValue | undefined): string {
  const p = plain(v);
  return typeof p === "string" ? p : "";
}

export function number(v: TypedValue | undefined, or: number): number {
  const p = plain(v);
  return typeof p === "number" && Number.isFinite(p) ? p : or;
}

export function strings(v: TypedValue | undefined): string[] {
  const p = plain(v);
  return Array.isArray(p) ? p.map(String) : [];
}
