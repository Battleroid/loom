// Edits that combine the doc store and local UI state, shared by the toolbar, node menu, context menu, pointer and
// keyboard handlers. Every function here is one undo step (store.action), except nudges, which merge while the key
// is held.
import type { NodeStyle, NodeType } from "@loom/docschema";
import { createNodeJSON } from "../nodes/registry.ts";
import { screenToWorld, centerOn } from "../geom/viewport.ts";
import type { Point } from "../geom/rect.ts";
import { boundsOf, fitView } from "../geom/transform.ts";
import { CAPTURE_MS, type BoardStore, type NodeRec } from "./board.ts";
import type { UIState } from "./ui.ts";

export interface Canvas {
  store: BoardStore;
  ui: UIState;
}

/** Offset of a duplicate (and of a paste on the same board) from its original. */
export const DUP_STEP = 24;

export const selectedRecs = ({ store, ui }: Canvas): NodeRec[] =>
  [...ui.selection.get()].map((id) => store.records.get(id)).filter((r): r is NodeRec => !!r);

/** Adds a node centred on a world point, selects it and focuses its editor. */
export function addNodeAt({ store, ui }: Canvas, type: NodeType, at: Point): string | null {
  store.stopCapturing();
  const id = store.addNode(createNodeJSON(type, at.x, at.y, store.maxZ() + 1, store.session.user.get().id));
  store.stopCapturing();
  if (!id) return null;
  ui.select([id]);
  ui.autoFocus.set(id);
  // If the editor never mounts (scrolled away, a type without one), stop waiting for it.
  setTimeout(() => ui.autoFocus.get() === id && ui.autoFocus.set(null), 1500);
  return id;
}

/** Adds a node in the middle of the viewport, stepping aside from anything already exactly there. */
export function addNodeAtCenter(c: Canvas, type: NodeType): string | null {
  const { w, h } = c.ui.size.get();
  const p = screenToWorld(c.ui.view.get(), { x: w / 2, y: h / 2 });
  const step = 28 / c.ui.view.get().zoom;
  for (let i = 0; i < 12; i++) {
    const q = { x: p.x + i * step, y: p.y + i * step };
    const clash = [...c.store.records.values()].some((r) => Math.abs(r.x + r.w / 2 - q.x) < 2 && Math.abs(r.y + r.h / 2 - q.y) < 2);
    if (!clash) return addNodeAt(c, type, q);
  }
  return addNodeAt(c, type, p);
}

export function deleteSelection({ store, ui }: Canvas) {
  const ids = [...ui.selection.get()];
  if (!ids.length || !store.canEdit()) return;
  store.action(() => store.deleteNodes(ids));
  ui.select([]);
}

export function selectAll({ store, ui }: Canvas) {
  ui.select(store.records.keys());
}

/** Duplicates the selection 24 px down-right, on top, and selects the copies. */
export function duplicateSelection({ store, ui }: Canvas): string[] {
  const recs = selectedRecs({ store, ui }).sort((a, b) => a.z - b.z);
  if (!recs.length || !store.canEdit()) return [];
  const ids = new Set(recs.map((r) => r.id));
  const top = store.maxZ();
  const list = recs.map((r, i) => ({ ...store.nodeJSON(r.id)!, x: r.x + DUP_STEP, y: r.y + DUP_STEP, z: top + 1 + i, locked: false, by: store.session.user.get().id, at: Date.now() }));
  const index = new Map(recs.map((r, i) => [r.id, i]));
  const links = edgesAmong(store, ids, index);
  let out: string[] = [];
  store.action(() => (out = store.addNodes(list, links)));
  if (out.length) ui.select(out);
  return out;
}

/** Edges whose two ends are both in `ids`, as ClipEdges indexed by `index`. */
export function edgesAmong(store: BoardStore, ids: ReadonlySet<string>, index: ReadonlyMap<string, number>) {
  const out: import("../interact/clipformat.ts").ClipEdge[] = [];
  store.edges.forEach((m) => {
    const from = m.get("from") as { node: string; anchor: "auto" } | undefined;
    const to = m.get("to") as { node: string; anchor: "auto" } | undefined;
    if (!from || !to || !ids.has(from.node) || !ids.has(to.node)) return;
    const label = m.get("label");
    out.push({
      from: index.get(from.node)!,
      to: index.get(to.node)!,
      edge: {
        fromAnchor: from.anchor ?? "auto",
        toAnchor: to.anchor ?? "auto",
        style: { ...((m.get("style") as object) ?? {}) },
        label: label ? String(label) : "",
        by: store.session.user.get().id,
        at: Date.now(),
      },
    });
  });
  return out;
}

export function bringSelectionToFront(c: Canvas) {
  const ids = [...c.ui.selection.get()];
  c.store.action(() => c.store.bringToFront(ids));
}

export function sendSelectionToBack(c: Canvas) {
  const ids = [...c.ui.selection.get()];
  c.store.action(() => c.store.sendToBack(ids));
}

/** Locks the selection, or unlocks it when every selected node is already locked. */
export function toggleLock(c: Canvas) {
  const recs = selectedRecs(c);
  if (!recs.length) return;
  const lock = !recs.every((r) => r.locked);
  c.store.action(() => c.store.setLocked(recs.map((r) => r.id), lock));
}

/** Style patch for the selection (one undo step). Font and size changes ask notes to re-fit their height. */
export function styleSelection(c: Canvas, patch: Partial<NodeStyle>, types: readonly string[] = ["note"]) {
  const ids = selectedRecs(c)
    .filter((r) => types.includes(r.type))
    .map((r) => r.id);
  if (!ids.length) return;
  if ("font" in patch || "size" in patch) {
    // Left open on purpose: the notes re-fit their height a frame later, and that write joins this undo step.
    c.store.stopCapturing();
    c.store.transact(() => c.store.setStyle(ids, patch));
    c.ui.grow.set({ ids: new Set(ids) });
  } else c.store.action(() => c.store.setStyle(ids, patch));
}

let lastNudge = 0;
/** Moves the selection by (dx, dy) world px. A burst of key repeats is one undo step. */
export function nudgeSelection(c: Canvas, dx: number, dy: number) {
  const recs = selectedRecs(c).filter((r) => !r.locked);
  if (!recs.length || !c.store.canEdit()) return;
  const now = performance.now();
  if (now - lastNudge > CAPTURE_MS) c.store.stopCapturing();
  lastNudge = now;
  c.store.moveNodes(new Map(recs.map((r) => [r.id, { x: r.x + dx, y: r.y + dy }])));
}

/** Fits every node (or nothing, on an empty board) into the viewport. */
export function zoomToFit(c: Canvas) {
  const b = boundsOf(c.store.records.values());
  if (!b) return;
  const { w, h } = c.ui.size.get();
  c.ui.view.set(fitView(b, w, h, 72, 1));
}

export function zoomToSelection(c: Canvas) {
  const b = boundsOf(selectedRecs(c));
  if (!b) return;
  const { w, h } = c.ui.size.get();
  c.ui.view.set(fitView(b, w, h, 96, 2));
}

/** 100 % about the viewport centre. */
export function resetZoom(c: Canvas) {
  const { w, h } = c.ui.size.get();
  c.ui.view.set(centerOn(screenToWorld(c.ui.view.get(), { x: w / 2, y: h / 2 }), w, h, 1));
}

// ---- edges ---------------------------------------------------------------------------------------

/** Deletes the selected edge (one undo step). */
export function deleteSelectedEdge({ store, ui }: Canvas) {
  const id = ui.edgeSel.get();
  if (!id || !store.canEdit()) return;
  store.action(() => store.deleteEdges([id]));
  ui.selectEdge(null);
  if (ui.editingEdge.get() === id) ui.editingEdge.set(null);
}

/** Style patch for the selected edge (one undo step). */
export function styleSelectedEdge({ store, ui }: Canvas, patch: Partial<import("./board.ts").EdgeStyle>) {
  const id = ui.edgeSel.get();
  if (id) store.action(() => store.setEdgeStyle([id], patch));
}

export function reverseSelectedEdge({ store, ui }: Canvas) {
  const id = ui.edgeSel.get();
  if (id) store.action(() => store.reverseEdge(id));
}
