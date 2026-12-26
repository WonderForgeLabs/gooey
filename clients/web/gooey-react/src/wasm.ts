// The transport of a page whose engine is in the page: a Go program that
// was compiled to WebAssembly and calls browser.Serve (the Go side is
// serve/browser). The messages are gooey.serve.v1 in the proto JSON
// mapping, as strings.

import { create, fromJson, toJsonString, type JsonValue } from "@bufbuild/protobuf";
import {
  ActSchema,
  DiffSchema,
  HelloSchema,
  SnapshotSchema,
} from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";
import type { Act, Hello, Notice, Transport, Tree } from "./transport.ts";

export interface WasmProgramOptions {
  /** The program: its address, or what reads its bytes. */
  readonly wasm: string | (() => Promise<BufferSource>);
  /**
   * Runs the wasm_exec.js of the Go release that built the program. It
   * defines the global Go. An import of the file does it:
   * `() => import("./wasm_exec.js")`.
   */
  readonly exec: () => Promise<unknown>;
}

/** What Go's wasm_exec.js defines. */
interface GoRuntime {
  argv: string[];
  readonly importObject: WebAssembly.Imports;
  run(instance: WebAssembly.Instance): Promise<void>;
  /** The timers the program has set, by its own numbers for them. */
  readonly _scheduledTimeouts?: Map<number, ReturnType<typeof setTimeout>>;
}

/** One view of a running program: the object that serve/browser's open returns. */
interface View {
  readonly error?: string;
  act(json: string): { readonly error: string } | null | undefined;
  again(): void;
  control(json: string, answer: (json: string) => void): void;
  close(): void;
}
type OpenView = (surface: string, hello: string, message: (json: string) => void) => View;

interface Running {
  readonly open: OpenView;
  /** Settles when the program ends, which it does only when it crashes. */
  readonly over: Promise<void>;
}

const NOT_LOADED = "This page could not be loaded.";
const CRASHED = "This page stopped working.";
const OTHER_BUILD = "This page is not of the same build as its program.";
const NOT_RUNNING = "This page is not running, so nothing was done.";

let started = 0;

/**
 * A program that serves surfaces. It is loaded when the first surface
 * opens, and then runs for all of them. One that could not be loaded, or
 * that crashed, is loaded again by the next open.
 */
export class WasmProgram {
  readonly #options: WasmProgramOptions;
  #running: Promise<Running> | undefined;

  constructor(options: WasmProgramOptions) {
    this.#options = options;
  }

  /** Loads the program if it is not running. Call it early to have the first page sooner. */
  start(): Promise<Running> {
    if (this.#running !== undefined) return this.#running;
    const running = this.#start();
    this.#running = running;
    const forget = (): void => {
      if (this.#running === running) this.#running = undefined;
    };
    running.then((r) => r.over.then(forget), forget);
    return running;
  }

  async #start(): Promise<Running> {
    const [bytes] = await Promise.all([this.#bytes(), this.#options.exec()]);
    const runtime = (globalThis as { Go?: new () => GoRuntime }).Go;
    if (runtime === undefined) throw new Error("gooey: exec did not define Go: it has to run Go's wasm_exec.js");
    const go = new runtime();
    const instance = bytes instanceof Response
      ? (await WebAssembly.instantiateStreaming(bytes, go.importObject)).instance
      : (await WebAssembly.instantiate(bytes, go.importObject)).instance;

    // The program calls the global function that its one argument names.
    const name = `__gooey_${++started}`;
    const globals = globalThis as unknown as Record<string, unknown>;
    go.argv = ["gooey", name];
    let ended = (): void => {};
    const over = new Promise<void>((resolve) => { ended = resolve; });
    try {
      return await new Promise<Running>((resolve, reject) => {
        globals[name] = (open: OpenView): void => resolve({ open, over });
        go.run(instance).catch((err: unknown) => console.error("gooey: the program crashed:", err)).finally(() => {
          // A timer that fires for a program that is over throws, on the page.
          go._scheduledTimeouts?.forEach((timer) => clearTimeout(timer));
          ended();
          reject(new Error("gooey: the program ended before it served anything; its console output says why"));
        });
      });
    } finally {
      delete globals[name];
    }
  }

  async #bytes(): Promise<Response | BufferSource> {
    const { wasm } = this.#options;
    if (typeof wasm !== "string") return wasm();
    const r = await fetch(wasm);
    if (!r.ok) throw new Error(`gooey: ${wasm} answered ${r.status}`);
    // Only a Response of this type can be compiled while it arrives.
    return r.headers.get("Content-Type")?.startsWith("application/wasm") ? r : r.arrayBuffer();
  }
}

export interface WasmOptions {
  /** The surface to open. */
  readonly surface: string;
  /** The program that serves it. Several transports may share one. */
  readonly program: WasmProgram;
}

/**
 * Changes a page while it is open: gooey's control plane (gooey.control.v1)
 * for a view whose engine is in the page. The program runs on, and the
 * values stay, with what the person typed. A page that is opened again is
 * the program's own again.
 *
 * Whoever has this can say anything to the person who looks at the page, and
 * can put any of the page's commands on any button. Nobody has it but the
 * code that made the transport, so that code decides who may ask for what.
 *
 * What is refused rejects, says why, and leaves the page as it was.
 */
export interface PageControl {
  /** The markup that the page shows now. */
  getMarkup(): Promise<string>;
  /** The values that the markup can bind, by name. */
  listValues(): Promise<Readonly<Record<string, unknown>>>;
  /**
   * Sets one value: a string, a number or a boolean, as the program made it.
   * The program goes on setting its values, so it may set this one again.
   */
  setProperty(name: string, value: string | number | boolean): Promise<void>;
  /** Rejects if swapMarkup would. */
  validateMarkup(source: string): Promise<void>;
  /** Replaces all that the page shows. */
  swapMarkup(source: string): Promise<void>;
  /**
   * Replaces the element that has this Name. The source is rooted at <Gooey>
   * and has one child, with the same Name.
   */
  patchMarkup(name: string, source: string): Promise<void>;
}

export interface WasmTransport extends Transport {
  readonly control: PageControl;
}

export function wasmTransport(options: WasmOptions): WasmTransport {
  return new WasmSession(options);
}

/** What the program answers: controlAnswer in serve/browser/control.go. */
interface ControlAnswer {
  readonly source?: string;
  readonly values?: Record<string, unknown>;
  readonly error?: string;
}

class WasmSession implements WasmTransport {
  readonly #surface: string;
  readonly #program: WasmProgram;
  #onNotice: (notice: Notice) => void = () => {};
  #view: View | undefined;
  /** Which open() runs; what an earlier one still gets is dropped. */
  #run = 0;
  /** What tells each control request in progress that the view is gone. */
  readonly #asking = new Set<() => void>();
  readonly control: PageControl = {
    getMarkup: async () => (await this.#ask({ method: "GetMarkup" })).source ?? "",
    listValues: async () => (await this.#ask({ method: "ListValues" })).values ?? {},
    setProperty: async (name, value) => void (await this.#ask({ method: "SetProperty", name, value })),
    validateMarkup: async (source) => void (await this.#ask({ method: "ValidateMarkup", source })),
    swapMarkup: async (source) => void (await this.#ask({ method: "SwapMarkup", source })),
    patchMarkup: async (name, source) => void (await this.#ask({ method: "PatchMarkup", name, source })),
  };

  constructor(o: WasmOptions) {
    this.#surface = o.surface;
    this.#program = o.program;
  }

  open(hello: Hello, onTree: (tree: Tree) => boolean, onNotice?: (notice: Notice) => void): void {
    this.close();
    const run = this.#run;
    const notice = this.#onNotice = onNotice ?? (() => {});
    const end = (message: string): void => {
      if (run !== this.#run) return;
      this.close();
      notice({ kind: "ended", message });
    };
    this.#program.start().then(
      (program) => {
        if (run !== this.#run) return;
        void program.over.then(() => {
          // A program that is over takes no more calls, close included.
          if (run === this.#run) {
            this.#view = undefined;
            this.#unanswered();
          }
          end(CRASHED);
        });
        notice({ kind: "opened" });
        const view = program.open(this.#surface, toJsonString(HelloSchema, create(HelloSchema, hello)), (json) => {
          // What is thrown here would crash the program.
          try {
            if (run === this.#run) this.#take(JSON.parse(json) as Message, onTree, notice, end);
          } catch (err) {
            console.error("gooey: a message could not be shown:", err);
          }
        });
        if (view.error !== undefined) {
          console.error("gooey:", view.error);
          end(OTHER_BUILD);
          return;
        }
        // Go runs all that it can before open returns, so the view may have
        // sent messages by now, and one of them may have been its last.
        if (run !== this.#run) {
          view.close();
          return;
        }
        this.#view = view;
      },
      (err: unknown) => {
        console.error(err);
        end(NOT_LOADED);
      },
    );
  }

  act(act: Act): void {
    if (this.#view === undefined) {
      this.#onNotice({ kind: "refused", message: NOT_RUNNING });
      return;
    }
    const answer = this.#view.act(toJsonString(ActSchema, create(ActSchema, act)));
    if (answer?.error !== undefined) {
      console.error("gooey:", answer.error);
      this.#onNotice({ kind: "refused", message: OTHER_BUILD });
    }
  }

  close(): void {
    this.#run++;
    const view = this.#view;
    this.#view = undefined;
    view?.close();
    this.#unanswered();
  }

  #unanswered(): void {
    this.#asking.forEach((gone) => gone());
    this.#asking.clear();
  }

  #ask(request: object): Promise<ControlAnswer> {
    return new Promise((resolve, reject) => {
      const view = this.#view;
      const gone = (): void => reject(new Error(NOT_RUNNING));
      if (view === undefined) {
        gone();
        return;
      }
      this.#asking.add(gone);
      view.control(JSON.stringify(request), (json) => {
        this.#asking.delete(gone);
        const answer = JSON.parse(json) as ControlAnswer;
        if (answer.error === undefined) resolve(answer);
        else reject(new Error(answer.error));
      });
    });
  }

  #take(m: Message, onTree: (tree: Tree) => boolean, notice: (n: Notice) => void, end: (message: string) => void): void {
    if (m.ended !== undefined) {
      end(m.ended);
      return;
    }
    if (m.refused !== undefined) notice({ kind: "refused", message: m.refused });
    else if (m.snapshot !== undefined) onTree(fromJson(SnapshotSchema, m.snapshot));
    else if (m.diff !== undefined && !onTree(fromJson(DiffSchema, m.diff))) {
      // Later, because the view is not here yet for a diff it sent as it opened.
      queueMicrotask(() => this.#view?.again());
    }
    notice({ kind: "live" });
  }
}

/** One message of the program: message in serve/browser/view.go. */
interface Message {
  readonly snapshot?: JsonValue;
  readonly diff?: JsonValue;
  readonly refused?: string;
  readonly ended?: string;
}
