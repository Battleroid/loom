// The world-space edge layer: arrows between nodes in svg.lc-edges (under the nodes), their labels in
// .lc-edge-labels, and the preview of an edge being drawn or reattached.
//
// Geometry comes from the store and ui.drag (the live gesture preview), never the DOM. Each edge's path is cached
// against the identities of its record and its two node boxes, so a drag re-routes only the edges attached to the
// dragged nodes and a pan re-routes none. Edges whose bounds are off screen are culled; the visible set is
// recomputed at most once per frame while the view moves, and the layer re-renders only when that set changes.
import { Component } from "preact";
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
import { edgeColor } from "./themes.ts";

const CULL_MARGIN = 300; // screen px beyond each edge of the viewport
const PAD = 16; // world px added to a path's bounds (stroke, head, sketch wobble)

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
    const path = routeEntry(a, b, rec);
    const e = { rec, a, b, path, bounds: pathBounds(path, PAD) };
    this.map.set(rec.id, e);
    return e;
  }

  prune(store: BoardStore) {
    for (const id of this.map.keys()) if (!store.edgeRecords.has(id)) this.map.delete(id);
  }
}

const routeEntry = (a: Box, b: Box, rec: EdgeRec) => routeEdge(a, b, rec.from.anchor, rec.to.anchor, rec.style);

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

function useVisibleEdges(store: BoardStore, ui: UIState): EdgeEntry[] {
  const cache = useRef(new EdgeCache()).current;
  const compute = () => visibleEdges(store, ui, cache);
  const [list, setList] = useState(compute);
  useEffect(() => {
    let prev = list;
    let raf = 0;
    const run = () => {
      raf = 0;
      const next = compute();
      if (next.length !== prev.length || next.some((e, i) => e !== prev[i])) setList((prev = next));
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
  return list;
}

interface EdgeViewProps {
  entry: EdgeEntry;
  selected: boolean;
  /** Hidden while one of its ends is being dragged (the wire preview stands in). */
  ghost: boolean;
}

const r0 = (v: number) => String(Math.round(v));

function EdgeViewImpl({ entry, selected, ghost }: EdgeViewProps) {
  const { rec, path } = entry;
  const st = rec.style;
  const head = st.head !== "none";
  const curve = st.curve === false ? "straight" : st.sketch ? "sketch" : "curve";
  return (
    <g
      class={`lc-edge${selected ? " is-selected" : ""}${ghost ? " is-ghost" : ""}`}
      data-edge-id={rec.id}
      data-from={rec.from.node}
      data-to={rec.to.node}
      data-from-anchor={rec.from.anchor}
      data-to-anchor={rec.to.anchor}
      data-from-side={path.fromSide}
      data-to-side={path.toSide}
      data-color={edgeColor(st.color)}
      data-dash={st.dash ? "" : undefined}
      data-head={head ? "arrow" : "none"}
      data-curve={curve}
      data-x1={r0(path.p0.x)}
      data-y1={r0(path.p0.y)}
      data-x2={r0(path.p3.x)}
      data-y2={r0(path.p3.y)}
    >
      {selected && <path class="lc-edge__halo" d={pathData(path, false)} />}
      {curve === "sketch" && <path class="lc-edge__sketch" d={sketchData(path, rec.id, head)} />}
      <path class="lc-edge__line" d={pathData(path, head)} />
      {head && <path class="lc-edge__head" d={headData(path)} />}
    </g>
  );
}

class EdgeView extends Component<EdgeViewProps> {
  override shouldComponentUpdate(n: EdgeViewProps) {
    const c = this.props;
    return c.entry !== n.entry || c.selected !== n.selected || c.ghost !== n.ghost;
  }
  override render() {
    return <EdgeViewImpl {...this.props} />;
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
  const lines = Math.max(1, (editing ? (ta.current?.value ?? value) : value).split("\n").length);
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

/** The edge being drawn or reattached. */
function WirePreview({ store, ui }: { store: BoardStore; ui: UIState }) {
  const wire = useSignal(ui.wire);
  const drag = useSignal(ui.drag);
  if (!wire) return null;
  const p = wirePath(store, drag, wire);
  if (!p) return null;
  const st = (wire.edge && store.edgeRecords.get(wire.edge)?.style) || {};
  const head = st.head !== "none";
  const free = "point" in wire.to || "point" in wire.from;
  return (
    <g class={`lc-edge lc-edge--wire${free ? " is-free" : ""}`} data-wire="" data-color={edgeColor(st.color)}>
      <path class="lc-edge__line" d={pathData(p, head)} />
      {head && <path class="lc-edge__head" d={headData(p)} />}
    </g>
  );
}

export function EdgeLayer({ store, ui }: { store: BoardStore; ui: UIState }) {
  const list = useVisibleEdges(store, ui);
  const sel = useSignal(ui.edgeSel);
  const editing = useSignal(ui.editingEdge);
  const wire = useSignal(ui.wire);
  const ghost = wire?.edge ?? null;
  return (
    <>
      <svg class="lc-edges" aria-hidden="true" width="1" height="1">
        <g data-edges="">
          {list.map((e) => (
            <EdgeView key={e.rec.id} entry={e} selected={sel === e.rec.id} ghost={ghost === e.rec.id} />
          ))}
        </g>
        <WirePreview store={store} ui={ui} />
      </svg>
      <div class="lc-edge-labels">
        {list.map((e) =>
          e.rec.label ? <EdgeLabel key={e.rec.id} entry={e} editing={editing === e.rec.id} selected={sel === e.rec.id} store={store} ui={ui} /> : null,
        )}
      </div>
    </>
  );
}
