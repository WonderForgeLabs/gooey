// One open surface: the tree, how the connection does, and the acts. It
// has no React in it; gooey.tsx draws it.

import type { CapabilityRequest } from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";
import { actionName, applyDiff, fromProto, ROLE_SET_VERSION, TreeMismatch, unknownRole, type TreeNode } from "./tree.ts";
import type { Act, Notice, Transport, Tree } from "./transport.ts";

/**
 * A device capability the page can run, such as reading an NFC tag. It gets
 * the function the markup called and its arguments, and its answer goes to
 * the server.
 */
export type Capability = (fn: string, args: readonly string[]) => Promise<string>;

export interface SurfaceOptions {
  /** The client's name, for the host's logs. */
  readonly client?: string;
  /** What this page can do for the markup, by name. The server hears the names and refuses markup that needs another. */
  readonly capabilities?: Readonly<Record<string, Capability>>;
}

export interface SurfaceView {
  readonly root: TreeNode | null;
  /** "page", "sheet" or "notification". */
  readonly kind: string;
  readonly link: "opening" | "live" | "lost" | "ended";
  /** Why the link ended. */
  readonly ended: string;
  /** When the server answered last. While the link is "lost", the tree is from then. */
  readonly answered: Date | null;
  /** What the person has to know about their last act; "" when there is nothing. */
  readonly refused: string;
  /** A role this client cannot draw. The surface is then not drawn at all. */
  readonly unknown: { readonly role: string; readonly node: string } | null;
  /** Goes up with each whole tree. An input drops text the server does not hold when it changes. */
  readonly epoch: number;
}

const NOTHING: SurfaceView = {
  root: null, kind: "", link: "opening", ended: "", answered: null, refused: "", unknown: null, epoch: 0,
};

export class Surface {
  readonly #transport: Transport;
  readonly #client: string;
  readonly #capabilities: Readonly<Record<string, Capability>>;
  readonly #listeners = new Set<() => void>();
  readonly #drafts = new Set<() => void>();
  #view: SurfaceView = NOTHING;
  #revision = 0n;
  /** Capability requests already taken up, in this session. */
  #taken = new Set<string>();

  constructor(transport: Transport, options: SurfaceOptions = {}) {
    this.#transport = transport;
    this.#client = options.client ?? "gooey-react";
    this.#capabilities = options.capabilities ?? {};
  }

  open(): void {
    this.#set({ ...NOTHING, epoch: this.#view.epoch });
    this.#transport.open(
      { client: this.#client, roleSetVersion: ROLE_SET_VERSION, capabilities: Object.keys(this.#capabilities) },
      (tree) => this.#tree(tree),
      (notice) => this.#notice(notice),
    );
  }

  close(): void {
    this.#transport.close();
  }

  readonly subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => void this.#listeners.delete(listener);
  };

  readonly view = (): SurfaceView => this.#view;

  /** Runs the node's command. Text a person has just typed is sent first. */
  invoke(node: TreeNode): void {
    const name = actionName(node, "invoke");
    if (name === "") return;
    this.flush();
    this.#act({ nodeId: node.id, action: { case: "invoke", value: name } });
  }

  /** Gives the node's input a value: the text, "true" or "false", or an index. */
  set(node: TreeNode, value: string): void {
    if (actionName(node, "set") === "") return;
    this.#act({ nodeId: node.id, action: { case: "setValue", value } });
  }

  /** Says that the person closed the surface. */
  dismiss(): void {
    this.#act({ action: { case: "dismissed", value: {} } });
    this.close();
    this.#set({ ...this.#view, root: null, link: "ended", ended: "", refused: "" });
  }

  /** Forgets what refused says. */
  readonly acknowledge = (): void => {
    if (this.#view.refused !== "") this.#set({ ...this.#view, refused: "" });
  };

  /** Registers an input's unsent text: send runs before any command does. */
  draft(send: () => void): () => void {
    this.#drafts.add(send);
    return () => void this.#drafts.delete(send);
  }

  flush(): void {
    for (const send of [...this.#drafts]) send();
  }

  #act(act: Act): void {
    this.acknowledge();
    this.#transport.act({ ...act, revisionSeen: this.#revision });
  }

  /** Takes a tree in. It returns false for a diff that does not fit, and keeps the tree it has. */
  #tree(tree: Tree): boolean {
    let root: TreeNode | null;
    if (tree.$typeName === "gooey.serve.v1.Snapshot") {
      root = tree.node === undefined ? null : fromProto(tree.node);
      this.#revision = tree.revision;
      this.#set({ ...this.#view, root, kind: tree.surface?.kind ?? "", unknown: unknownRole(root), epoch: this.#view.epoch + 1 });
    } else {
      try {
        root = applyDiff(this.#view.root, tree);
      } catch (err) {
        if (!(err instanceof TreeMismatch)) throw err;
        console.error("gooey: the diff does not fit the tree:", err.message);
        return false;
      }
      this.#revision = tree.toRevision;
      this.#set({ ...this.#view, root, unknown: unknownRole(root) });
    }
    for (const r of tree.requests) this.#run(r);
    return true;
  }

  #notice(n: Notice): void {
    switch (n.kind) {
      case "opened":
        this.#taken = new Set();
        return;
      case "live":
        this.#set({ ...this.#view, link: "live", answered: new Date() });
        return;
      case "lost":
        this.#set({ ...this.#view, link: "lost" });
        return;
      case "ended":
        this.#set({ ...this.#view, link: "ended", ended: n.message });
        return;
      case "refused":
        this.#set({ ...this.#view, refused: n.message });
        return;
    }
  }

  /** Answers a capability request, once. An answer that comes after its session ended is dropped. */
  #run(r: CapabilityRequest): void {
    const taken = this.#taken;
    const run = Object.hasOwn(this.#capabilities, r.capability) ? this.#capabilities[r.capability] : undefined;
    if (run === undefined || taken.has(r.requestId)) return;
    taken.add(r.requestId);
    run(r.fn, r.args).then(
      (value) => {
        if (taken !== this.#taken) return;
        this.#act({ action: { case: "capabilityResult", value: { requestId: r.requestId, value } } });
      },
      (err: unknown) => {
        if (taken !== this.#taken) return;
        const why = err instanceof Error ? err.message : String(err);
        this.#set({ ...this.#view, refused: `${r.capability} did not work: ${why}` });
      },
    );
  }

  #set(view: SurfaceView): void {
    this.#view = view;
    for (const l of [...this.#listeners]) l();
  }
}
