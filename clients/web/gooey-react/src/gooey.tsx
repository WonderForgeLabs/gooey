// The drawing: one DOM element, or a small group of them, for each role of
// role set v2. Every element that stands for a node carries its id in
// data-gooey-id.

import {
  createContext,
  memo,
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";
import { Surface, type SurfaceOptions } from "./surface.ts";
import { STYLE_TOKENS, actionName, number, plain, strings, text, type TreeNode } from "./tree.ts";
import type { Transport } from "./transport.ts";

/** An image node's value: a name in the host's store, never bytes. */
export interface ImageRef {
  readonly name: string;
  readonly mediaType: string;
}

export interface GooeyProps extends SurfaceOptions {
  /** Carries the surface. Keep it the same object between renders: a new one opens the surface again. */
  readonly transport: Transport;
  /** Turns an image's reference into an address. Without it, or without an answer, the image's name shows. */
  readonly image?: (ref: ImageRef) => string | undefined;
}

interface Drawing {
  readonly surface: Surface;
  readonly image: GooeyProps["image"];
  /** The DOM id of a node, unique on the page. */
  readonly dom: (id: string) => string;
  readonly epoch: number;
}

const Context = createContext<Drawing | null>(null);

function useDrawing(): Drawing {
  const d = useContext(Context);
  if (d === null) throw new Error("gooey: a node is drawn outside <Gooey>");
  return d;
}

/** Opens a surface, draws it with DOM elements and sends back what the person does. */
export function Gooey({ transport, client, capabilities, image }: GooeyProps): ReactNode {
  const prefix = useId();
  // The names go to the server at Open, so a later set would be a lie. The
  // functions behind them are read when a request comes.
  const held = useRef(capabilities);
  held.current = capabilities;
  const surface = useMemo(() => {
    const names = Object.keys(held.current ?? {});
    return new Surface(transport, {
      client,
      capabilities: Object.fromEntries(names.map((n) => [n, async (fn: string, args: readonly string[]) => {
        const run = held.current?.[n];
        if (run === undefined) throw new Error("it is gone from the page");
        return run(fn, args);
      }])),
    });
  }, [transport, client]);
  useEffect(() => {
    surface.open();
    return () => surface.close();
  }, [surface]);
  const view = useSyncExternalStore(surface.subscribe, surface.view, surface.view);
  const drawing = useMemo<Drawing>(() => ({
    surface, image, epoch: view.epoch,
    // An id list, such as aria-labelledby, splits at spaces.
    dom: (id) => prefix + id.replace(/\s/g, "\u00a0"),
  }), [surface, image, prefix, view.epoch]);

  const closed = view.link === "ended" && view.ended === "";
  if (closed) return null;
  let body: ReactNode = null;
  if (view.unknown !== null) {
    body = (
      <p role="alert" className="gooey-refusal">
        This page needs a newer client: it has a “{view.unknown.role}”, which this one cannot draw.
      </p>
    );
  } else if (view.root !== null) {
    body = <Draw node={view.root} />;
  } else if (view.link === "opening") {
    body = <p className="gooey-opening">Opening…</p>;
  }
  const inner = (
    <>
      <Link link={view.link} ended={view.ended} answered={view.answered} />
      {view.refused !== "" && (
        <div role="alert" className="gooey-notice">
          <span>{view.refused}</span>
          <button type="button" onClick={surface.acknowledge}>OK</button>
        </div>
      )}
      <div className="gooey-body" data-stale={view.link === "lost" || view.link === "ended" ? "" : undefined}>{body}</div>
    </>
  );
  return <Context value={drawing}>{frame(view.kind, inner, () => surface.dismiss())}</Context>;
}

/** A page fills its place; a sheet and a notification can be closed. */
function frame(kind: string, inner: ReactNode, dismiss: () => void): ReactNode {
  const close = <button type="button" className="gooey-close" aria-label="Close" onClick={dismiss}>×</button>;
  switch (kind) {
    case "sheet":
      return <section role="dialog" className="gooey gooey-sheet">{close}{inner}</section>;
    case "notification":
      return <section role="status" className="gooey gooey-toast">{close}{inner}</section>;
    default:
      return <div className="gooey gooey-page">{inner}</div>;
  }
}

/** Says when what is shown may be old. It says nothing while all is well. */
function Link({ link, ended, answered }: { link: string; ended: string; answered: Date | null }): ReactNode {
  if (link !== "lost" && link !== "ended") return <div role="status" className="gooey-link" />;
  const from = answered === null ? "" : ` What you see is from ${answered.toLocaleTimeString()}.`;
  return (
    <div role="status" className="gooey-link" data-link={link}>
      <span>{link === "lost" ? "Not connected. Trying again." : ended}{from}</span>
      {link === "ended" && <button type="button" onClick={() => location.reload()}>Reload</button>}
    </div>
  );
}

/** The tokens that say how a thing is doing, each with its word and its sign: a tick, a triangle, a cross. */
const CONDITIONS: Readonly<Record<string, { readonly word: string; readonly sign: ReactNode }>> = {
  success: { word: "Good", sign: <><circle cx="8" cy="8" r="6.75" /><path d="m5 8.25 2.1 2.1L11.2 6" /></> },
  warn: { word: "Warning", sign: <><path d="M8 1.75 14.75 14H1.25Z" /><path d="M8 6.25v3.5M8 11.9v.1" /></> },
  fault: { word: "Fault", sign: <><path className="gooey-mark-solid" d="M5.2 1.25h5.6l3.95 3.95v5.6l-3.95 3.95H5.2L1.25 10.8V5.2Z" /><path className="gooey-mark-cut" d="m5.5 5.5 5 5m0-5-5 5" /></> },
};

/** The word for how the node is doing, or "" when its style says nothing about that. */
function condition(n: TreeNode): string {
  return Object.hasOwn(CONDITIONS, n.style) ? CONDITIONS[n.style]!.word : "";
}

/**
 * Says a node's condition without color: a sign to look at and a word to
 * hear. An element that has a name of its own from labelled hears the word
 * there, and takes silent here.
 */
function Mark({ node, silent }: { node: TreeNode; silent?: boolean }): ReactNode {
  const word = condition(node);
  if (word === "") return null;
  return (
    <span className="gooey-mark" data-gooey-condition={node.style}>
      <svg viewBox="0 0 16 16" aria-hidden="true">{CONDITIONS[node.style]!.sign}</svg>
      {!silent && <span className="gooey-said">{word}: </span>}
    </span>
  );
}

/** What every node's element carries. A style token this client does not know is no token. */
function base(d: Drawing, n: TreeNode, className: string): Record<string, unknown> {
  return {
    id: d.dom(n.id),
    "data-gooey-id": n.id,
    "data-gooey-style": STYLE_TOKENS.has(n.style) ? n.style : undefined,
    "aria-busy": n.states.busy || undefined,
    className,
  };
}

interface DrawProps {
  readonly node: TreeNode;
  /** The DOM id of the text that names this node, when it has no name of its own. */
  readonly label?: string;
  readonly style?: CSSProperties;
}

/** Draws one node. An unchanged node is the same object, so it is not drawn again. */
const Draw = memo(function Draw(p: DrawProps): ReactNode {
  switch (p.node.role) {
    case "stack": return <Stack {...p} />;
    case "grid": return <Grid {...p} />;
    case "group": return <Group {...p} />;
    case "tabs": return <Tabs {...p} />;
    case "text": return <Text {...p} />;
    case "button": return <Button {...p} />;
    case "check": return <Check {...p} />;
    case "choice": return <Choice {...p} />;
    case "field": return <Field {...p} />;
    case "image": return <Picture {...p} />;
    case "progress": return <Progress {...p} />;
    case "list": return <List {...p} />;
    // A tab and an item are drawn by their tabs and list. The server makes
    // them nowhere else.
    default: return <Children of={p.node} />;
  }
});

/**
 * Draws a node's children. An input reports no name of its own, so the text
 * just before it is its label, as it is for a person who looks.
 */
function Children({ of, style }: { of: TreeNode; style?: (n: TreeNode) => CSSProperties | undefined }): ReactNode {
  const d = useDrawing();
  return of.children.map((n, i) => {
    const before = of.children[i - 1];
    const label = n.name === "" && before?.role === "text" ? d.dom(before.id) : undefined;
    return <Draw key={n.id} node={n} label={label} style={style?.(n)} />;
  });
}

function labelled(n: TreeNode, label: string | undefined): Record<string, string | undefined> {
  const word = condition(n);
  if (n.name === "" && label !== undefined) {
    return { "aria-labelledby": label, "aria-description": word || undefined };
  }
  // The markup's Name is better than nothing.
  const own = /\/n:([^/]*)$/.exec(n.id)?.[1]?.replaceAll("%2F", "/").replaceAll("%25", "%");
  const name = n.name || own;
  return { "aria-label": word === "" ? name : name === undefined ? word : `${word}: ${name}` };
}

function Stack({ node, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const gap = { "--gooey-gap": number(node.hints.gap, 0) } as CSSProperties;
  return (
    <div {...base(d, node, "gooey-stack")} data-axis={text(node.hints.axis) === "horizontal" ? "horizontal" : "vertical"}
      style={{ ...gap, ...style }}>
      <Children of={node} />
    </div>
  );
}

function Grid({ node, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const columns = strings(node.hints.columns);
  const star = (c: number): boolean => columns[c]?.endsWith("*") ?? false;
  const stars = columns.filter((_, c) => star(c)).length;
  const cells = columns.reduce((n, c, i) => n + (star(i) ? STAR_CELLS : Number(c) || 0), 0);
  // A place is made once for each child, or a child that did not change would
  // be drawn again for its new style object.
  const [places, hints] = [useRef(new WeakMap<TreeNode, CSSProperties>()), useRef(node.hints)];
  if (hints.current !== node.hints) {
    hints.current = node.hints;
    places.current = new WeakMap();
  }
  const place = (n: TreeNode): CSSProperties | undefined => {
    const cell = plain(n.hints.cell);
    if (!Array.isArray(cell)) return undefined;
    const had = places.current.get(n);
    if (had !== undefined) return had;
    const [r = 0, c = 0, rows = 1, cols = 1] = cell.map(Number);
    const wide = Array.from({ length: cols }, (_, i) => c + i).some(star);
    const made: CSSProperties = {
      gridArea: `${r + 1} / ${c + 1} / span ${rows} / span ${cols}`,
      // Read only where the grid is taken apart, on a phone (gooey.css).
      flex: wide ? "1 1 100%" : "0 1 auto",
    };
    places.current.set(n, made);
    return made;
  };
  return (
    <div {...base(d, node, "gooey-grid")} data-wide={stars > 1 || cells > PHONE_CELLS ? "" : undefined}
      style={{
        gridTemplateColumns: columns.map((c) => column(c, columns.length)).join(" ") || undefined,
        gridTemplateRows: strings(node.hints.rows).map(row).join(" ") || undefined,
        ...style,
      }}>
      <Children of={node} style={place} />
    </div>
  );
}

/** The least a column that shares the width is worth, in cells. */
const STAR_CELLS = 14;
/** How many cells a phone's width holds. A grid that needs more is taken apart there. */
const PHONE_CELLS = 36;

/** A column as markup writes it: Auto, a count of cells, or a weighted star. */
function column(spec: string, of: number): string {
  if (spec.endsWith("*")) return `minmax(min(${STAR_CELLS}ch, ${Math.floor(100 / of)}%), ${weight(spec)}fr)`;
  const cells = Number(spec);
  return Number.isFinite(cells) ? `minmax(0, ${cells}ch)` : "auto";
}

/** A row's height follows its content: a cell is no unit of height for a wrapped line. */
function row(spec: string): string {
  if (spec.endsWith("*")) return `minmax(auto, ${weight(spec)}fr)`;
  const cells = Number(spec);
  return Number.isFinite(cells) ? `minmax(${cells}lh, auto)` : "auto";
}

function weight(spec: string): number {
  return Number(spec.slice(0, -1)) || 1;
}

function Group({ node, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const title = text(node.hints.title) || node.name;
  const word = condition(node);
  return (
    <fieldset {...base(d, node, "gooey-group")} style={style}>
      {(title !== "" || word !== "") && <legend><Mark node={node} />{title}</legend>}
      <Children of={node} />
    </fieldset>
  );
}

function Text({ node, style }: DrawProps): ReactNode {
  const d = useDrawing();
  return <div {...base(d, node, "gooey-text")} style={style}><Mark node={node} />{node.name}</div>;
}

function Button({ node, style }: DrawProps): ReactNode {
  const d = useDrawing();
  return (
    <button type="button" {...base(d, node, "gooey-button")} style={style}
      disabled={node.states.disabled || actionName(node, "invoke") === ""}
      onClick={() => d.surface.invoke(node)}>
      <Mark node={node} />{node.name}
    </button>
  );
}

function Check({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const toggle = plain(node.hints.switch) === true;
  return (
    <label className="gooey-check" style={style} data-switch={toggle ? "" : undefined}>
      <input type="checkbox" role={toggle ? "switch" : undefined} {...base(d, node, "gooey-check-box")}
        {...labelled(node, label)}
        checked={node.states.checked} disabled={node.states.disabled || actionName(node, "set") === ""}
        onChange={() => d.surface.set(node, String(!node.states.checked))} />
      <span><Mark node={node} silent />{node.name}</span>
    </label>
  );
}

function Choice({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const selected = number(node.value, -1);
  return (
    <div role="radiogroup" {...base(d, node, "gooey-choice")} {...labelled(node, label)} style={style}>
      <Mark node={node} silent />
      {strings(node.hints.options).map((o, i) => (
        <label key={i}>
          <input type="radio" name={d.dom(node.id)} value={i} checked={i === selected}
            disabled={node.states.disabled || actionName(node, "set") === ""}
            onChange={() => d.surface.set(node, String(i))} />
          <span>{o}</span>
        </label>
      ))}
    </div>
  );
}

/** How long a pause in typing is before the text is sent, in milliseconds. */
const PAUSE = 300;

/**
 * A field keeps its own text while a person types, because the server's
 * answer is always a little behind, and sends it on a pause, on Enter, when
 * the field loses focus, and before any command.
 */
function Field({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const held = text(node.value);
  const [draft, setDraft] = useState<string | null>(null);
  const live = useRef({ node, unsent: null as string | null, sent: [] as string[], held, epoch: d.epoch });
  const l = live.current;
  l.node = node;

  // The value moved. An echo of something sent changes nothing here: the
  // person may have typed on. Any other value is the server's own, and wins.
  if (l.held !== held || l.epoch !== d.epoch) {
    const echo = l.epoch === d.epoch ? l.sent.lastIndexOf(held) : -1;
    if (echo >= 0) l.sent.splice(0, echo + 1);
    else {
      l.sent = [];
      l.unsent = null;
      if (draft !== null) setDraft(null);
    }
    l.held = held;
    l.epoch = d.epoch;
  }

  const [send] = useState(() => () => {
    if (l.unsent === null) return;
    const value = l.unsent;
    l.unsent = null;
    if (value === (l.sent.at(-1) ?? l.held)) return;
    l.sent.push(value);
    d.surface.set(l.node, value);
  });
  useEffect(() => d.surface.draft(send), [d.surface, send]);
  useEffect(() => {
    if (draft === null) return;
    const timer = setTimeout(send, PAUSE);
    return () => clearTimeout(timer);
  }, [draft, send]);

  const error = node.states.invalid;
  const errorID = `${d.dom(node.id)}\u00a0error`;
  return (
    <div className="gooey-field" style={style}>
      <Mark node={node} silent />
      <input type="text" autoComplete="off" {...base(d, node, "gooey-field-text")} {...labelled(node, label)}
        value={draft ?? held}
        disabled={node.states.disabled} readOnly={actionName(node, "set") === ""}
        aria-required={plain(node.hints.required) === true || undefined}
        aria-invalid={error !== "" || undefined} aria-describedby={error !== "" ? errorID : undefined}
        onChange={(e) => {
          l.unsent = e.target.value;
          setDraft(e.target.value);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") send();
        }}
        onBlur={() => {
          send();
          // With nothing on its way, the server's text is the text.
          if (l.sent.length === 0) setDraft(null);
        }} />
      {error !== "" && <div id={errorID} className="gooey-error">{error}</div>}
    </div>
  );
}

function Picture({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const v = plain(node.value) as Partial<ImageRef> | undefined;
  const ref = { name: String(v?.name ?? ""), mediaType: String(v?.mediaType ?? "") };
  const src = ref.name === "" ? undefined : d.image?.(ref);
  if (src === undefined) {
    return <div role="img" {...base(d, node, "gooey-image")} aria-label={node.name || ref.name || "No image"} style={style}>{ref.name}</div>;
  }
  return <img {...base(d, node, "gooey-image")} {...labelled(node, label)} alt={node.name || ref.name} src={src} style={style} />;
}

function Progress({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const min = number(node.hints.min, 0);
  const max = number(node.hints.max, 100);
  const known = plain(node.hints.determinate) !== false && node.value !== undefined;
  const now = Math.min(max, Math.max(min, number(node.value, min)));
  const share = max > min ? (now - min) / (max - min) : 0;
  const percent = `${Math.round(share * 100)}%`;
  return (
    <div role="progressbar" {...base(d, node, "gooey-progress")} {...labelled(node, label)} style={style}
      aria-valuemin={known ? min : undefined} aria-valuemax={known ? max : undefined}
      aria-valuenow={known ? now : undefined}>
      {(node.name !== "" || condition(node) !== "") && (
        <span className="gooey-progress-name"><Mark node={node} silent />{node.name}</span>
      )}
      {known && <span className="gooey-progress-value">{percent}</span>}
      {(known || node.states.busy) && (
        <span className="gooey-progress-track">
          <span className="gooey-progress-bar" style={known ? { width: percent } : undefined} />
        </span>
      )}
    </div>
  );
}

function Tabs({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const settable = actionName(node, "set") !== "";
  // Tabs that nothing binds: the server has every page in the tree, and no
  // act to turn one, so turning is the page's own business.
  const [own, setOwn] = useState<number | null>(null);
  const given = node.children.findIndex((t) => t.states.selected);
  const selected = settable || own === null ? given : own;
  const row = useRef<HTMLDivElement>(null);
  const pick = (i: number): void => {
    if (settable) d.surface.set(node, String(i));
    else setOwn(i);
  };
  const keys = (e: KeyboardEvent): void => {
    const last = node.children.length - 1;
    const to = { ArrowRight: selected === last ? 0 : selected + 1, ArrowLeft: selected <= 0 ? last : selected - 1, Home: 0, End: last }[e.key];
    if (to === undefined || last < 0) return;
    e.preventDefault();
    pick(to);
    (row.current?.children[to] as HTMLElement | undefined)?.focus();
  };
  return (
    <div {...base(d, node, "gooey-tabs")} style={style}>
      <Mark node={node} silent />
      <div role="tablist" ref={row} onKeyDown={keys} {...labelled(node, label)}>
        {node.children.map((t, i) => (
          <button key={t.id} type="button" role="tab" {...base(d, t, "gooey-tab")}
            aria-selected={i === selected} aria-controls={`${d.dom(t.id)}\u00a0page`}
            tabIndex={i === Math.max(selected, 0) ? 0 : -1} disabled={node.states.disabled}
            onClick={() => pick(i)}>
            {t.name}
          </button>
        ))}
      </div>
      {node.children.map((t, i) => (
        <div key={t.id} role="tabpanel" className="gooey-tab-page" id={`${d.dom(t.id)}\u00a0page`}
          aria-labelledby={d.dom(t.id)} hidden={i !== selected}>
          <Children of={t} />
        </div>
      ))}
    </div>
  );
}

/**
 * A list a person only reads is a list. One whose rows can be picked or run
 * is a grid of one column, because an ARIA listbox may hold no button and a
 * row may.
 */
function List({ node, label, style }: DrawProps): ReactNode {
  const d = useDrawing();
  const settable = actionName(node, "set") !== "";
  const active = settable || node.children.some((i) => actionName(i, "invoke") !== "");
  const rows = useRef<HTMLDivElement>(null);
  // Whether the first click of a double click ran the row already.
  const ran = useRef(false);
  if (!active) {
    return (
      <ul {...base(d, node, "gooey-list")} {...labelled(node, label)} style={style}>
        {node.children.map((i) => (
          <li key={i.id} {...base(d, i, "gooey-item")} aria-current={i.states.selected || undefined}><Item node={i} /></li>
        ))}
      </ul>
    );
  }
  const at = Math.max(0, node.children.findIndex((i) => i.states.selected));
  /** A row that is picked already, or that can only run, runs. Any other is picked. */
  const run = (item: TreeNode, i: number, now: boolean): boolean => {
    const runs = actionName(item, "invoke") !== "" && (now || item.states.selected || !settable);
    if (runs) d.surface.invoke(item);
    else if (settable) d.surface.set(node, String(i));
    return runs;
  };
  const click = (e: MouseEvent, item: TreeNode, i: number): void => {
    if ((e.target as Element).closest("button, input, label") !== null) return;
    if (e.detail > 1 && ran.current) return;
    ran.current = run(item, i, e.detail > 1);
  };
  const keys = (e: KeyboardEvent, item: TreeNode, i: number): void => {
    if (e.target !== e.currentTarget) return;
    const last = node.children.length - 1;
    const to = { ArrowDown: Math.min(last, i + 1), ArrowUp: Math.max(0, i - 1), Home: 0, End: last }[e.key];
    if (to !== undefined) {
      e.preventDefault();
      (rows.current?.children[to] as HTMLElement | undefined)?.focus();
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      run(item, i, e.key === "Enter");
    }
  };
  return (
    <div role="grid" ref={rows} {...base(d, node, "gooey-list")} {...labelled(node, label)} style={style}>
      {node.children.map((it, i) => (
        <div key={it.id} role="row" {...base(d, it, "gooey-item")} data-active=""
          aria-selected={settable ? it.states.selected : undefined} tabIndex={i === at ? 0 : -1}
          onClick={(e) => click(e, it, i)} onKeyDown={(e) => keys(e, it, i)}>
          <div role="gridcell"><Item node={it} /></div>
        </div>
      ))}
    </div>
  );
}

function Item({ node }: { node: TreeNode }): ReactNode {
  return (
    <>
      <Children of={node} />
      {node.states.invalid !== "" && <div className="gooey-error">{node.states.invalid}</div>}
    </>
  );
}
