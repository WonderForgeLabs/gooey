// The transport a browser page uses: gooey.serve.v1 over HTTP, in the
// Connect protocol (the Go side is grpc/web). ServeService has no streaming
// call, so this asks Get for what changed, and nothing outside this file
// knows that it does.

import { Code, ConnectError, createClient, type Client } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import {
  ServeService,
  type Diff,
  type Snapshot,
} from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";
import type { Act, Hello, Notice, Transport, Tree } from "./transport.ts";

export interface ConnectOptions {
  /** The surface to open. */
  readonly surface: string;
  /** Where the calls go: the address above /gooey.serve.v1.ServeService. */
  readonly baseUrl: string;
  /** How long to wait between two questions, in milliseconds. The default is 2000. */
  readonly pollMs?: number;
  /** For tests. */
  readonly fetch?: typeof globalThis.fetch;
}

const CALL_TIMEOUT = 10_000;
const MAX_BACKOFF = 15_000;
/** How soon after an open another one may follow, when the server keeps dropping the session. */
const REOPEN_AFTER = 5_000;

const SIGNED_OUT = "You are signed out, or you may not see this page.";
const BROKEN_ACT = "The connection broke. That may not have gone through.";
const NOT_CONNECTED = "Not connected, so nothing was sent.";

export function connectTransport(options: ConnectOptions): Transport {
  return new ConnectSession(options);
}

/**
 * One loop makes every call, one at a time, so the answers arrive in
 * revision order: an act is sent as soon as the call before it is answered,
 * and a question goes out when nothing happened for pollMs.
 */
class ConnectSession implements Transport {
  readonly #surface: string;
  readonly #pollMs: number;
  readonly #client: Client<typeof ServeService>;
  /** Says goodbye: its request outlives the page. */
  readonly #farewell: Client<typeof ServeService>;
  #hello: Hello = {};
  #onTree: (tree: Tree) => boolean = () => true;
  #onNotice: (notice: Notice) => void = () => {};
  #session: { readonly id: string; revision: bigint } | undefined;
  #acts: Act[] = [];
  #connected = false;
  #resync = false;
  #failures = 0;
  #openedAt = -Infinity;
  /** Which open() the loop runs for; a loop of an earlier one stops. */
  #run = 0;
  #wake: () => void = () => {};

  constructor(o: ConnectOptions) {
    this.#surface = o.surface;
    this.#pollMs = o.pollMs ?? 2000;
    const send = o.fetch ?? ((...a: Parameters<typeof fetch>) => globalThis.fetch(...a));
    const client = (keepalive: boolean) => createClient(ServeService, createConnectTransport({
      baseUrl: o.baseUrl,
      // A login in front of the host answers a signed-out caller with a
      // redirect to its own page, on another origin. Followed, that is a
      // network error like any other; not followed, it is a sign-out.
      fetch: async (input, init) => {
        const r = await send(input, { ...init, redirect: "manual", keepalive });
        if (r.type === "opaqueredirect") throw new ConnectError("redirected", Code.Unauthenticated);
        return r;
      },
    }));
    this.#client = client(false);
    this.#farewell = client(true);
  }

  open(hello: Hello, onTree: (tree: Tree) => boolean, onNotice?: (notice: Notice) => void): void {
    this.close();
    this.#hello = hello;
    this.#onTree = onTree;
    this.#onNotice = onNotice ?? (() => {});
    this.#failures = 0;
    this.#openedAt = -Infinity;
    if (typeof window !== "undefined") {
      window.addEventListener("online", this.#nudge);
      window.addEventListener("pagehide", this.#leave);
      window.addEventListener("pageshow", this.#nudge);
      document.addEventListener("visibilitychange", this.#nudge);
    }
    void this.#loop(++this.#run);
  }

  act(act: Act): void {
    if (!this.#connected) {
      this.#resync = true; // as in #failed
      this.#onNotice({ kind: "refused", message: NOT_CONNECTED });
      return;
    }
    // Only the newest text of a field matters: one that still waits is replaced.
    const last = this.#acts.at(-1);
    if (last !== undefined && last.nodeId === act.nodeId &&
        last.action?.case === "setValue" && act.action?.case === "setValue") {
      this.#acts.pop();
    }
    this.#acts.push(act);
    this.#wake();
  }

  close(): void {
    this.#run++;
    this.#leave();
    if (typeof window !== "undefined") {
      window.removeEventListener("online", this.#nudge);
      window.removeEventListener("pagehide", this.#leave);
      window.removeEventListener("pageshow", this.#nudge);
      document.removeEventListener("visibilitychange", this.#nudge);
    }
    this.#wake();
  }

  #nudge = (): void => this.#wake();

  /**
   * Tells the server the view is over, so that it need not hold the session
   * until it times out. A page that the browser brings back opens a new one.
   */
  #leave = (): void => {
    const s = this.#session;
    this.#session = undefined;
    this.#connected = false;
    this.#acts = [];
    if (s === undefined) return;
    this.#farewell.act({ sessionId: s.id, act: { action: { case: "dismissed", value: {} } } }).catch(() => {});
  };

  async #loop(run: number): Promise<void> {
    while (run === this.#run) {
      // Nobody looks at a hidden page, so it asks for nothing.
      if (hidden() && this.#acts.length === 0) {
        await this.#sleep(Infinity);
        continue;
      }
      const act = this.#session === undefined ? undefined : this.#acts.shift();
      let ok: boolean;
      try {
        if (this.#session === undefined) {
          const early = this.#openedAt + REOPEN_AFTER - performance.now();
          if (early > 0) {
            await this.#sleep(early);
            continue;
          }
          await this.#open(run);
        } else if (act !== undefined) {
          await this.#send(run, act);
        } else {
          await this.#ask(run);
        }
        if (run !== this.#run) return;
        ok = true;
        this.#failures = 0;
        this.#connected = this.#session !== undefined;
        this.#onNotice({ kind: "live" });
      } catch (err) {
        if (run !== this.#run) return;
        ok = this.#failed(ConnectError.from(err), act !== undefined);
      }
      if (!ok) await this.#sleep(Math.min(1000 * 2 ** this.#failures++, MAX_BACKOFF));
      else if (this.#session !== undefined && this.#acts.length === 0 && !this.#resync) await this.#sleep(this.#pollMs);
    }
  }

  async #open(run: number): Promise<void> {
    this.#openedAt = performance.now();
    const r = await this.#client.open({ surfaceId: this.#surface, hello: this.#hello }, { timeoutMs: CALL_TIMEOUT });
    if (r.snapshot === undefined) throw new ConnectError("an open with no snapshot", Code.Internal);
    if (run !== this.#run) return;
    this.#session = { id: r.sessionId, revision: r.snapshot.revision };
    this.#resync = false;
    this.#onNotice({ kind: "opened" });
    this.#onTree(r.snapshot);
  }

  async #ask(run: number): Promise<void> {
    const s = this.#session!;
    const whole = this.#resync;
    const r = await this.#client.get(
      { sessionId: s.id, sinceRevision: whole ? undefined : s.revision }, { timeoutMs: CALL_TIMEOUT });
    if (run !== this.#run || s !== this.#session) return;
    if (whole && r.result.case !== "snapshot") throw new ConnectError("no snapshot where one was asked for", Code.Internal);
    this.#deliver(s, r.result.value);
  }

  async #send(run: number, act: Act): Promise<void> {
    const s = this.#session!;
    const r = await this.#client.act({ sessionId: s.id, act }, { timeoutMs: CALL_TIMEOUT });
    if (run !== this.#run || s !== this.#session) return;
    this.#deliver(s, r.result.value);
    if (r.result.case === "staleSnapshot") {
      this.#onNotice({ kind: "refused", message: "The page changed before that arrived. Look again, and try once more." });
    }
  }

  /** Passes a tree on when it follows the one passed on last, and asks for the whole tree when it does not. */
  #deliver(s: { revision: bigint }, tree: Snapshot | Diff | undefined): void {
    if (tree === undefined) return;
    if (tree.$typeName === "gooey.serve.v1.Snapshot") {
      this.#resync = false;
      s.revision = tree.revision;
      this.#onTree(tree);
      return;
    }
    // While the whole tree is due, a step from an act has nothing to add.
    if (this.#resync || tree.fromRevision !== s.revision) {
      this.#resync = true;
      return;
    }
    if (tree.toRevision === tree.fromRevision) return;
    if (this.#onTree(tree)) s.revision = tree.toRevision;
    else this.#resync = true;
  }

  /** Says what a failed call means. It returns whether to go on at once. */
  #failed(err: ConnectError, acting: boolean): boolean {
    // An act that waited behind a question is given up with it.
    const waiting = this.#acts.length > 0;
    const refuse = (message: string): void => this.#onNotice({ kind: "refused", message });
    switch (err.code) {
      case Code.FailedPrecondition:
        // The session is gone: too long unused, or the server restarted.
        this.#session = undefined;
        this.#connected = false;
        this.#acts = [];
        if (acting || waiting) refuse("The page had to open again, so nothing was done. Try once more.");
        return true;
      case Code.Unauthenticated:
      case Code.PermissionDenied:
        this.#end(SIGNED_OUT);
        return true;
      case Code.InvalidArgument:
      case Code.NotFound:
      case Code.Internal:
        if (acting) {
          // The act was answered, so the connection is fine. The message of
          // an INVALID_ARGUMENT is written for the client; the others hold
          // no detail. The whole tree comes next, so that a field shows what
          // the server holds and not what it refused.
          refuse(err.code === Code.InvalidArgument ? `That was refused: ${err.rawMessage}` : "That did not work.");
          this.#resync = true;
          return true;
        }
        if (this.#session !== undefined || err.code === Code.Internal) break;
        this.#end(err.code === Code.NotFound
          ? "There is no such page here."
          : "This page is older than the server it came from.");
        return true;
    }
    this.#connected = false;
    this.#acts = [];
    // A field still shows text that the server may not have, and would not
    // send it again before a command. The whole tree puts the server's there.
    if (acting || waiting) this.#resync = true;
    this.#onNotice({ kind: "lost" });
    if (acting) refuse(BROKEN_ACT);
    else if (waiting) refuse(NOT_CONNECTED);
    return false;
  }

  #end(message: string): void {
    this.#session = undefined;
    this.close();
    this.#onNotice({ kind: "ended", message });
  }

  /** Waits, until an act, a close or a change of the page's state ends the wait. */
  #sleep(ms: number): Promise<void> {
    return new Promise((resolve) => {
      const timer = ms === Infinity ? undefined : setTimeout(() => this.#wake(), ms);
      this.#wake = () => {
        clearTimeout(timer);
        this.#wake = () => {};
        resolve();
      };
    });
  }
}

function hidden(): boolean {
  return typeof document !== "undefined" && document.visibilityState === "hidden";
}
