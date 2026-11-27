// Edge geometry from the store and the live gesture preview, shared by the edge layer, the selection layer (endpoint
// handles) and the controller (hit testing). Never reads the DOM.
import { routeEdge, routeToPoint, reversePath, type Box, type EdgePath } from "../geom/edges.ts";
import type { Geom } from "../geom/transform.ts";
import type { BoardStore, EdgeRec } from "../store/board.ts";
import type { Wire, WireEnd } from "../store/ui.ts";

export type DragMap = ReadonlyMap<string, Geom> | null;

/** A node's displayed box: the gesture preview while one runs, else its record. */
export function boxOf(store: BoardStore, drag: DragMap, id: string): Box | null {
  return drag?.get(id) ?? store.records.get(id) ?? null;
}

/** The routed path of an edge, or null when an end's node is missing (a concurrent delete). */
export function pathOf(store: BoardStore, drag: DragMap, e: EdgeRec): EdgePath | null {
  const a = boxOf(store, drag, e.from.node);
  const b = boxOf(store, drag, e.to.node);
  if (!a || !b || e.from.node === e.to.node) return null;
  return routeEdge(a, b, e.from.anchor, e.to.anchor, e.style);
}

const endBox = (store: BoardStore, drag: DragMap, end: WireEnd) => ("node" in end ? boxOf(store, drag, end.node) : null);

/** The path of an edge being drawn or reattached. */
export function wirePath(store: BoardStore, drag: DragMap, w: Wire): EdgePath | null {
  const style = (w.edge && store.edgeRecords.get(w.edge)?.style) || {};
  const a = endBox(store, drag, w.from);
  const b = endBox(store, drag, w.to);
  if (a && b && "node" in w.from && "node" in w.to) {
    if (w.from.node === w.to.node) return null;
    return routeEdge(a, b, w.from.anchor, w.to.anchor, style);
  }
  if (a && "node" in w.from && "point" in w.to) return routeToPoint(a, w.from.anchor, w.to.point, style);
  if (b && "node" in w.to && "point" in w.from) return reversePath(routeToPoint(b, w.to.anchor, w.from.point, style));
  return null;
}
