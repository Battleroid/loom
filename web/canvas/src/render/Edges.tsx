// The world-space edge layer: arrows between nodes in .lc-edges (under the nodes), their labels in .lc-edge-labels,
// and the preview of an edge being drawn or reattached.
//
// The lines are painted into one <canvas> in world space that covers the view plus a margin. It sits in its own
// world-transformed layer under .lc-world (Board.tsx): inside .lc-world it would split the nodes painted above it
// into extra compositor layers. SVG was tried first:
// one shared <svg> repainted every path whenever a node under it was culled in or out while panning, and one <svg>
// per edge made each frame's compositing update (layerization) slow with hundreds of paint chunks. The canvas is a
// single chunk that is redrawn only when the drawn set, a drawn edge, the zoom or the covered rect changes. A pan
// keeps the covered rect until the view nears its edge, so a pan frame draws nothing.
//
// Every drawn edge still has a DOM element, [data-edge-id] (display: none), carrying its ends and style as data
// attributes: the stable hook for e2e tests and tools. Hit testing is geometric (interact/controller.ts).
//
// Geometry comes from the store and ui.drag (the live gesture preview), never the DOM. Each edge's path is cached
// against the identities of its record and its two node boxes, so a drag re-routes only the edges attached to the
// dragged nodes.
import { Component, type RefObject } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import * as Y from "yjs";
import { headData, midpoint, pathBounds, pathData, routeEdge, sketchData, type Box, type EdgePath } from "../geom/edges.ts";
import { intersects, type Rect } from "../geom/rect.ts";
import { visibleWorldRect } from "../geom/viewport.ts";
import { bindTextarea } from "../nodes/textbinding.ts";
import type { BoardStore, EdgeRec } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { boxOf, wirePath, type DragMap } from "./edgepath.ts";
import { EDGE_COLORS, edgeColor, inkVar } from "./themes.ts";

const CULL_MARGIN = 520; // screen px beyond each edge of the viewport that is drawn
const CULL_SLACK = 380; // on pan, the covered rect is recomputed once the view comes this close to its edge
const PAD = 16; // world px added to a path's bounds (stroke, head, sketch wobble)
const MAX_PIXELS = 16e6; // backing store cap for the edge canvas (device px)

/** One routed edge, cached until its record or either node box changes. */
export interface EdgeEntry {
  rec: EdgeRec;
  a: Box;
  b: Box;
  path: EdgePath;
  bounds: Rect;
}

export class EdgeCache {
  private map = new Map<string, EdgeEntry>();

  /** The entry for `rec` with the current boxes, reusing the cached one when nothing it depends on changed. */
  entry(store: BoardStore, drag: DragMap, rec: EdgeRec): EdgeEntry | null {
    const a = boxOf(store, drag, rec.from.node);
    const b = boxOf(store, drag, rec.to.node);
    if (!a || !b || rec.from.node === rec.to.node) {
      this.map.delete(rec.id);
      return null;
    }
    const old = this.map.get(rec.id);
    if (old && old.rec === rec && old.a === a && old.b === b) return old;
    const path = routeEdge(a, b, rec.from.anchor, rec.to.anchor, rec.style);
    const e = { rec, a, b, path, bounds: pathBounds(path, PAD) };
    this.map.set(rec.id, e);
    return e;
  }

  prune(store: BoardStore) {
    for (const id of this.map.keys()) if (!store.edgeRecords.has(id)) this.map.delete(id);
  }
}

/** Entries to draw: on (or near) screen, plus the selected and label-edited edge. */
export function visibleEdges(store: BoardStore, ui: UIState, cache: EdgeCache, view = visibleWorldRect(ui.view.get(), ui.size.get().w || innerWidth, ui.size.get().h || innerHeight, CULL_MARGIN)): EdgeEntry[] {
  const drag = ui.drag.get();
  const sel = ui.edgeSel.get();
  const ed = ui.editingEdge.get();
  const out: EdgeEntry[] = [];
  for (const rec of store.edgeRecords.values()) {
    const e = cache.entry(store, drag, rec);
    if (e && (intersects(e.bounds, view) || rec.id === sel || rec.id === ed)) out.push(e);
  }
  return out;
}

/** The world rect the canvas covers, and the zoom it was drawn at. */
interface Cover {
  r: Rect;
  zoom: number;
}

function useVisibleEdges(store: BoardStore, ui: UIState): { list: EdgeEntry[]; cover: Cover } {
  const cache = useRef(new EdgeCache()).current;
  const covered = useRef<Cover | null>(null);
  const coverage = (): Cover => {
    const v = ui.view.get();
    const { w, h } = ui.size.get();
    const vw = w || innerWidth;
    const vh = h || innerHeight;
    const inner = visibleWorldRect(v, vw, vh, CULL_MARGIN - CULL_SLACK);
    const c = covered.current;
    if (!c || c.zoom !== v.zoom || inner.x < c.r.x || inner.y < c.r.y || inner.x + inner.w > c.r.x + c.r.w || inner.y + inner.h > c.r.y + c.r.h)
      covered.current = { r: visibleWorldRect(v, vw, vh, CULL_MARGIN), zoom: v.zoom };
    return covered.current!;
  };
  const compute = () => {
    const cover = coverage();
    return { list: visibleEdges(store, ui, cache, cover.r), cover };
  };
  const [state, setState] = useState(compute);
  useEffect(() => {
    let prev = state;
    let raf = 0;
    const run = () => {
      raf = 0;
      const next = compute();
      if (next.cover !== prev.cover || next.list.length !== prev.list.length || next.list.some((e, i) => e !== prev.list[i])) setState((prev = next));
    };
    const soon = () => {
      if (!raf) raf = requestAnimationFrame(run);
    };
    const offs = [
      store.edgeVersion.subscribe(() => {
        cache.prune(store);
        run();
      }),
      store.version.subscribe(run),
      ui.drag.subscribe(run),
      ui.view.subscribe(soon),
      ui.size.subscribe(run),
      ui.edgeSel.subscribe(run),
      ui.editingEdge.subscribe(run),
    ];
    run();
    return () => {
      offs.forEach((f) => f());
      if (raf) cancelAnimationFrame(raf);
    };
  }, [store, ui]);
  return state;
}

// ---- canvas drawing ---------------------------------------------------------------------------------

interface Inks {
  ink: Record<string, string>;
  accent: string;
}

/** Resolves the theme's ink custom properties to colours, through a probe element inside the edge layer. */
function readInks(probe: HTMLElement): Inks {
  const ink: Record<string, string> = {};
  for (const name of EDGE_COLORS) {
    probe.style.setProperty("color", `var(${inkVar(name)})`);
    ink[name] = getComputedStyle(probe).color;
  }
  probe.style.setProperty("color", "var(--accent)");
  const accent = getComputedStyle(probe).color;
  probe.style.removeProperty("color");
  return { ink, accent };
}

/** Draws the entries into the canvas covering `cover`. */
function paint(canvas: HTMLCanvasElement, list: readonly EdgeEntry[], cover: Cover, inks: Inks, selected: string | null, ghost: string | null) {
  const dpr = Math.min(2, globalThis.devicePixelRatio || 1);
  let scale = cover.zoom * dpr;
  if (cover.r.w * scale * cover.r.h * scale > MAX_PIXELS) scale = Math.sqrt(MAX_PIXELS / (cover.r.w * cover.r.h));
  const w = Math.max(1, Math.ceil(cover.r.w * scale));
  const h = Math.max(1, Math.ceil(cover.r.h * scale));
  if (canvas.width !== w) canvas.width = w;
  if (canvas.height !== h) canvas.height = h;
  const st = canvas.style;
  st.setProperty("left", `${cover.r.x}px`);
  st.setProperty("top", `${cover.r.y}px`);
  st.setProperty("width", `${cover.r.w}px`);
  st.setProperty("height", `${cover.r.h}px`);
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  ctx.clearRect(0, 0, w, h);
  ctx.setTransform(scale, 0, 0, scale, -cover.r.x * scale, -cover.r.y * scale);
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  for (const e of list) {
    const s = e.rec.style;
    const color = inks.ink[edgeColor(s.color)] ?? inks.ink.ink;
    const head = s.head !== "none";
    const sketch = s.curve !== false && !!s.sketch;
    ctx.globalAlpha = e.rec.id === ghost ? 0.22 : 1;
    if (e.rec.id === selected) {
      ctx.globalAlpha = 0.3;
      ctx.strokeStyle = inks.accent;
      ctx.lineWidth = 10;
      ctx.setLineDash([]);
      ctx.stroke(new Path2D(pathData(e.path, false)));
      ctx.globalAlpha = e.rec.id === ghost ? 0.22 : 1;
    }
    ctx.strokeStyle = color;
    ctx.fillStyle = color;
    if (sketch) {
      ctx.save();
      ctx.globalAlpha *= 0.55;
      ctx.lineWidth = 1.2;
      ctx.setLineDash([]);
      ctx.stroke(new Path2D(sketchData(e.path, e.rec.id, head)));
      ctx.restore();
    }
    ctx.lineWidth = sketch ? 1.8 : 2.2;
    ctx.setLineDash(s.dash ? [8, 7] : []);
    ctx.stroke(new Path2D(pathData(e.path, head)));
    if (head) {
      ctx.setLineDash([]);
      ctx.lineWidth = 1.4;
      const hp = new Path2D(headData(e.path));
      ctx.fill(hp);
      ctx.stroke(hp);
    }
  }
  ctx.globalAlpha = 1;
}

// ---- DOM hooks and labels -----------------------------------------------------------------------------

const r0 = (v: number) => String(Math.round(v));

interface EdgeHookProps {
  entry: EdgeEntry;
  selected: boolean;
}

/** The [data-edge-id] element for one drawn edge: never shown, it carries the edge's state for tests and tools. */
function EdgeHookImpl({ entry, selected }: EdgeHookProps) {
  const { rec, path } = entry;
  const st = rec.style;
  const m = midpoint(path);
  return (
    <span
      class={`lc-edge${selected ? " is-selected" : ""}`}
      hidden
      data-edge-id={rec.id}
      data-from={rec.from.node}
      data-to={rec.to.node}
      data-from-anchor={rec.from.anchor}
      data-to-anchor={rec.to.anchor}
      data-from-side={path.fromSide}
      data-to-side={path.toSide}
      data-color={edgeColor(st.color)}
      data-dash={st.dash ? "" : undefined}
      data-head={st.head !== "none" ? "arrow" : "none"}
      data-curve={st.curve === false ? "straight" : st.sketch ? "sketch" : "curve"}
      data-x1={r0(path.p0.x)}
      data-y1={r0(path.p0.y)}
      data-x2={r0(path.p3.x)}
      data-y2={r0(path.p3.y)}
      data-mx={r0(m.x)}
      data-my={r0(m.y)}
    ></span>
  );
}

class EdgeHook extends Component<EdgeHookProps> {
  override shouldComponentUpdate(n: EdgeHookProps) {
    return this.props.entry !== n.entry || this.props.selected !== n.selected;
  }
  override render() {
    return <EdgeHookImpl {...this.props} />;
  }
}

/** The label at the curve's midpoint. Hidden while empty, unless it is being edited. */
function EdgeLabel({ entry, editing, selected, store, ui }: { entry: EdgeEntry; editing: boolean; selected: boolean; store: BoardStore; ui: UIState }) {
  const text = entry.rec.label;
  const [value, setValue] = useState(() => text?.toString() ?? "");
  const ta = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (!text) return;
    const on = () => setValue(text.toString());
    on();
    text.observe(on);
    return () => text.unobserve(on);
  }, [text]);
  useLayoutEffect(() => {
    const el = ta.current;
    if (!editing || !el || !(text instanceof Y.Text)) return;
    const off = bindTextarea(el, text, store);
    el.focus({ preventScroll: true });
    el.setSelectionRange(el.value.length, el.value.length);
    return off;
  }, [editing, text, store]);
  if (!editing && !value.trim()) return null;
  const m = midpoint(entry.path);
  const lines = Math.max(1, value.split("\n").length);
  const cols = Math.max(4, ...value.split("\n").map((l) => l.length));
  return (
    <div
      class={`lc-edge-label${editing ? " is-editing" : ""}${selected ? " is-selected" : ""}`}
      data-edge-label={entry.rec.id}
      data-color={edgeColor(entry.rec.style.color)}
      style={{ transform: `translate(${m.x}px, ${m.y}px) translate(-50%, -50%)` }}
    >
      {editing ? (
        <textarea
          ref={ta}
          class="lc-edge-label__input"
          data-edge-label-editor=""
          aria-label="Arrow label"
          rows={lines}
          cols={cols + 1}
          spellcheck
          onBlur={() => ui.editingEdge.get() === entry.rec.id && ui.editingEdge.set(null)}
          onInput={(e) => setValue((e.target as HTMLTextAreaElement).value)}
          onKeyDown={(e) => {
            if (e.key === "Escape" || (e.key === "Enter" && !e.shiftKey)) {
              e.preventDefault();
              (e.target as HTMLTextAreaElement).blur();
            }
          }}
        />
      ) : (
        <span class="lc-edge-label__text">{value}</span>
      )}
    </div>
  );
}

/** The edge being drawn or reattached (one small svg, only during the gesture). */
function WirePreview({ store, ui }: { store: BoardStore; ui: UIState }) {
  const wire = useSignal(ui.wire);
  const drag = useSignal(ui.drag);
  if (!wire) return null;
  const p = wirePath(store, drag, wire);
  if (!p) return null;
  const st = (wire.edge && store.edgeRecords.get(wire.edge)?.style) || {};
  const head = st.head !== "none";
  const free = "point" in wire.to || "point" in wire.from;
  const b = pathBounds(p, PAD);
  return (
    <svg
      class={`lc-wire${free ? " is-free" : ""}`}
      data-wire=""
      aria-hidden="true"
      viewBox={`${b.x} ${b.y} ${b.w} ${b.h}`}
      width={String(Math.ceil(b.w))}
      height={String(Math.ceil(b.h))}
      style={{ left: `${b.x}px`, top: `${b.y}px`, width: `${b.w}px`, height: `${b.h}px` }}
    >
      <path class="lc-wire__line" d={pathData(p, head)} />
      {head && <path class="lc-wire__head" d={headData(p)} />}
    </svg>
  );
}

/** `canvas` is the edge canvas Board mounts in its own world layer, under .lc-world, so the nodes above it stay one layer. */
export function EdgeLayer({ store, ui, canvas }: { store: BoardStore; ui: UIState; canvas: RefObject<HTMLCanvasElement | null> }) {
  const { list, cover } = useVisibleEdges(store, ui);
  const sel = useSignal(ui.edgeSel);
  const editing = useSignal(ui.editingEdge);
  const wire = useSignal(ui.wire);
  const metaV = useSignal(store.metaVersion);
  const ghost = wire?.edge ?? null;
  const probe = useRef<HTMLSpanElement>(null);
  const inks = useRef<{ key: string; inks: Inks } | null>(null);
  // Kit light/dark mode changes the inks too: watch <html data-theme>.
  const [mode, setMode] = useState(() => document.documentElement.getAttribute("data-theme") ?? "");
  useEffect(() => {
    const mo = new MutationObserver(() => setMode(document.documentElement.getAttribute("data-theme") ?? ""));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    const mq = globalThis.matchMedia?.("(prefers-color-scheme: dark)");
    const onMq = () => setMode((m) => m + " ");
    mq?.addEventListener?.("change", onMq);
    return () => {
      mo.disconnect();
      mq?.removeEventListener?.("change", onMq);
    };
  }, []);

  useLayoutEffect(() => {
    const c = canvas.current;
    const p = probe.current;
    if (!c || !p) return;
    const key = `${metaV}|${mode}`;
    if (!inks.current || inks.current.key !== key) inks.current = { key, inks: readInks(p) };
    paint(c, list, cover, inks.current.inks, sel, ghost);
  }, [list, cover, sel, ghost, metaV, mode]);

  return (
    <>
      <div class="lc-edges" data-edges="">
        <span ref={probe} class="lc-edgeprobe" aria-hidden="true"></span>
        {list.map((e) => (
          <EdgeHook key={e.rec.id} entry={e} selected={sel === e.rec.id} />
        ))}
        <WirePreview store={store} ui={ui} />
      </div>
      <div class="lc-edge-labels">
        {list.map((e) =>
          e.rec.label ? <EdgeLabel key={e.rec.id} entry={e} editing={editing === e.rec.id} selected={sel === e.rec.id} store={store} ui={ui} /> : null,
        )}
      </div>
    </>
  );
}
