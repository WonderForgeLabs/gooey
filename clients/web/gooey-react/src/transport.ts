// What a surface needs from whatever carries it: the transport interface of
// docs/specs/2026-12-21-gooey-runner-design.md, section 4.5.

import type { MessageInitShape } from "@bufbuild/protobuf";
import type {
  ActSchema,
  Diff,
  HelloSchema,
  Snapshot,
} from "@wonderforgelabs/gooey-control-connect/src/gooey/serve/v1/serve_pb.ts";

export type Hello = MessageInitShape<typeof HelloSchema>;
export type Act = MessageInitShape<typeof ActSchema>;
export type Tree = Snapshot | Diff;

/**
 * What a transport says besides trees.
 *
 * - "opened": a new session starts, and its snapshot is next. Request ids
 *   count from the start again.
 * - "live": the server answered just now.
 * - "lost": it does not answer. The transport keeps trying.
 * - "ended": it will not try again. The message says why, for the person.
 * - "refused": an act did not do what the person asked, or may not have.
 */
export type Notice =
  | { readonly kind: "opened" | "live" | "lost" }
  | { readonly kind: "ended" | "refused"; readonly message: string };

export interface Transport {
  /**
   * Starts the view. onTree gets the first snapshot, and then every later
   * snapshot or diff in revision order; a diff always starts at the
   * revision delivered last. onTree returns false for a diff that does not
   * fit the tree, and then gets a snapshot next.
   */
  open(hello: Hello, onTree: (tree: Tree) => boolean, onNotice?: (notice: Notice) => void): void;
  /** Sends one act. Its effect arrives through onTree. */
  act(act: Act): void;
  /** Ends the view. */
  close(): void;
}
