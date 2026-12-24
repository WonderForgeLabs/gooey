// A transport the tests drive by hand, and a page drawn from it.
import { window } from "./dom.ts";
import { create, fromJson, type JsonValue } from "@bufbuild/protobuf";
import { ActSchema, DiffSchema, SnapshotSchema, type Act, type Diff, type Snapshot } from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";
import { act } from "react";
import { Gooey, type GooeyProps, type Hello, type Notice, type Transport, type Tree } from "../src/index.ts";

export class FakeTransport implements Transport {
  readonly acts: Act[] = [];
  hello: Hello | undefined;
  opens = 0;
  closed = false;
  onTree: (tree: Tree) => boolean = () => true;
  /** What onTree said to each tree. */
  readonly fits: boolean[] = [];
  onNotice: (notice: Notice) => void = () => {};
  open(hello: Hello, onTree: (tree: Tree) => boolean, onNotice: (notice: Notice) => void = () => {}): void {
    this.opens++;
    this.closed = false;
    this.hello = hello;
    this.onTree = onTree;
    this.onNotice = onNotice;
  }
  act(a: Parameters<Transport["act"]>[0]): void {
    this.acts.push(create(ActSchema, a));
  }
  close(): void {
    this.closed = true;
  }
}

export interface Drawn {
  readonly transport: FakeTransport;
  readonly body: HTMLElement;
  /** The element that stands for the node. */
  readonly node: (id: string) => HTMLElement;
  readonly tree: (...trees: Tree[]) => Promise<void>;
  readonly notice: (n: Notice) => Promise<void>;
  readonly click: (e: Element, detail?: number) => Promise<void>;
  readonly key: (e: Element, key: string) => Promise<void>;
  readonly type: (e: Element, value: string) => Promise<void>;
  readonly wait: (ms: number) => Promise<void>;
  readonly unmount: () => Promise<void>;
}

export async function draw(first: Snapshot, props: Omit<GooeyProps, "transport"> = {}): Promise<Drawn> {
  const transport = new FakeTransport();
  const body = window.document.createElement("div");
  window.document.body.append(body);
  // Not a static import: those run before dom.ts does, and react-dom looks
  // for a DOM as it loads.
  const { createRoot } = await import("react-dom/client");
  const root = createRoot(body);
  await act(async () => root.render(<Gooey transport={transport} {...props} />));
  const tree = async (...trees: Tree[]): Promise<void> => {
    for (const t of trees) await act(async () => void transport.fits.push(transport.onTree(t)));
  };
  await tree(first);
  return {
    transport, body, tree,
    node: (id) => {
      const found = [...body.querySelectorAll<HTMLElement>("[data-gooey-id]")].filter((e) => e.dataset.gooeyId === id);
      if (found.length !== 1) throw new Error(`${found.length} elements stand for ${id}`);
      return found[0]!;
    },
    notice: (n) => act(async () => transport.onNotice(n)),
    click: (e, detail = 1) => act(async () => {
      e.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true, detail }));
    }),
    key: (e, key) => act(async () => {
      e.dispatchEvent(new window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
    }),
    // React listens to the native setter, as a person's typing uses it.
    type: (e, value) => act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!.call(e, value);
      e.dispatchEvent(new window.Event("input", { bubbles: true }));
    }),
    wait: (ms) => act(() => new Promise<void>((r) => setTimeout(r, ms))),
    unmount: () => act(async () => root.unmount()),
  };
}

export const snapshot = (j: JsonValue): Snapshot => fromJson(SnapshotSchema, j);
export const diff = (j: JsonValue): Diff => fromJson(DiffSchema, j);
