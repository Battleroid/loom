// The board document and everything that edits it. All local edits run in transactions with LOCAL_ORIGIN,
// which is what the UndoManager tracks; remote updates arrive with the provider as origin and are not undoable.
import * as Y from "yjs";
import { edgeToY, edges, meta, nodeFromY, nodes, nodeToY, newId, type Anchor, type EdgeJSON, type NodeJSON, type NodeStyle } from "@loom/docschema";
import { GridIndex, type SpatialIndex } from "../geom/grid.ts";
import type { Box } from "../geom/hit.ts";
import type { Point } from "../geom/rect.ts";
import { rotatedAABB, type Geom } from "../geom/transform.ts";
import type { ClipEdge } from "../interact/clipformat.ts";
import type { Session } from "./session.ts";
import { Signal } from "./signal.ts";

/** Origin of every transaction this client makes on purpose. */
export const LOCAL_ORIGIN = { name: "loom-local" } as const;

/** Merge window for consecutive local edits (typing, nudges) into one undo step. */
export const CAPTURE_MS = 500;

/** Read-only snapshot of one node, rebuilt whenever its map changes (not when its text changes). */
export interface NodeRec extends Box {
  type: NodeJSON["type"];
  rot: number;
  locked: boolean;
  style: NodeStyle;
  data?: NodeJSON["data"];
  /** The live Y.Map, for components that bind to nested types (a note's Y.Text). */
  map: Y.Map<unknown>;
}

/** Read-only snapshot of one edge, rebuilt whenever its map changes (not when its label text changes). */
export interface EdgeRec {
  id: string;
  from: Anchor;
  to: Anchor;
  style: EdgeJSON["style"];
  /** The live label, for the inline editor and the rendering. */
  label: Y.Text | null;
  map: Y.Map<unknown>;
}

export type EdgeStyle = EdgeJSON["style"];

const ANCHORS = ["auto", "n", "e", "s", "w"] as const;
const anchorOf = (v: unknown): Anchor | null => {
  const a = v as Partial<Anchor> | undefined;
  if (!a || typeof a !== "object" || typeof a.node !== "string" || !a.node) return null;
  return { node: a.node, anchor: ANCHORS.includes(a.anchor as Anchor["anchor"]) ? (a.anchor as Anchor["anchor"]) : "auto" };
};

export class BoardStore {
  readonly nodes: Y.Map<Y.Map<unknown>>;
  readonly edges: Y.Map<Y.Map<unknown>>;
  readonly meta: Y.Map<unknown>;
  readonly undo: Y.UndoManager;
  /** Bumps whenever a meta key (bg, theme) changes, locally or remotely. */
  readonly metaVersion = new Signal(0);
  private gestures = 0;
  readonly index: SpatialIndex = new GridIndex(512);
  readonly records = new Map<string, NodeRec>();
  /** Bumps whenever a record is added, changed or removed. */
  readonly version = new Signal(0);
  readonly edgeRecords = new Map<string, EdgeRec>();
  /** Edge ids attached to each node id (either end). */
  readonly edgesByNode = new Map<string, Set<string>>();
  /** Bumps whenever an edge is added, changed or removed. */
  readonly edgeVersion = new Signal(0);

  constructor(
    readonly doc: Y.Doc,
    readonly session: Session,
  ) {
    this.nodes = nodes(doc);
    this.edges = edges(doc);
    this.meta = meta(doc);
    this.undo = new Y.UndoManager([this.nodes, this.edges, this.meta], { trackedOrigins: new Set([LOCAL_ORIGIN]), captureTimeout: CAPTURE_MS });
    this.nodes.forEach((_, id) => this.rebuild(id));
    this.nodes.observeDeep(this.onDeep);
    this.meta.observe(this.onMeta);
    this.edges.forEach((_, id) => this.rebuildEdge(id));
    this.edges.observeDeep(this.onEdges);
  }

  private onEdges = (events: Y.YEvent<any>[]) => {
    const touched = new Set<string>();
    for (const e of events) {
      if (e.target === this.edges) for (const k of e.changes.keys.keys()) touched.add(k);
      else if (e.path.length === 1 && typeof e.path[0] === "string") touched.add(e.path[0]);
      // [id, "label"] is label text; the label binds to its Y.Text directly.
    }
    for (const id of touched) this.rebuildEdge(id);
    if (touched.size) this.edgeVersion.update((n) => n + 1);
  };

  private unlinkEdge(id: string) {
    const old = this.edgeRecords.get(id);
    if (!old) return;
    for (const n of [old.from.node, old.to.node]) {
      const set = this.edgesByNode.get(n);
      set?.delete(id);
      if (set && !set.size) this.edgesByNode.delete(n);
    }
    this.edgeRecords.delete(id);
  }

  private rebuildEdge(id: string) {
    this.unlinkEdge(id);
    const m = this.edges.get(id);
    if (!(m instanceof Y.Map)) return;
    const from = anchorOf(m.get("from"));
    const to = anchorOf(m.get("to"));
    if (!from || !to) return;
    const st = m.get("style");
    const label = m.get("label");
    const rec: EdgeRec = { id, from, to, style: st && typeof st === "object" && !Array.isArray(st) ? (st as EdgeStyle) : {}, label: label instanceof Y.Text ? label : null, map: m };
    this.edgeRecords.set(id, rec);
    for (const n of [from.node, to.node]) {
      let set = this.edgesByNode.get(n);
      if (!set) this.edgesByNode.set(n, (set = new Set()));
      set.add(id);
    }
  }

  // ---- edges -----------------------------------------------------------------------------------

  /**
   * Adds an edge between two existing, different nodes. Returns its id, or null (viewers, a self-loop, a missing node).
   * Callers wrap it in action() for its own undo step.
   */
  addEdge(from: Anchor, to: Anchor, style: EdgeStyle = {}, label = ""): string | null {
    if (from.node === to.node || !this.nodes.has(from.node) || !this.nodes.has(to.node)) return null;
    const id = newId();
    const by = this.session.user.get().id;
    return this.transact(() => this.edges.set(id, edgeToY({ from, to, style, label, by, at: Date.now() }))) ? id : null;
  }

  /** Adds a node and an edge to it from an existing node, in one transaction. */
  addNodeWithEdge(from: Anchor, n: NodeJSON, toAnchor: Anchor["anchor"] = "auto", style: EdgeStyle = {}): { node: string; edge: string } | null {
    if (!this.nodes.has(from.node)) return null;
    const node = newId();
    const edge = newId();
    const by = this.session.user.get().id;
    const ok = this.transact(() => {
      this.nodes.set(node, nodeToY(n));
      this.edges.set(edge, edgeToY({ from, to: { node, anchor: toAnchor }, style, label: "", by, at: Date.now() }));
    });
    return ok ? { node, edge } : null;
  }

  /** Merges a style patch into each edge. */
  setEdgeStyle(ids: Iterable<string>, patch: Partial<EdgeStyle>) {
    this.transact(() => {
      for (const id of ids) {
        const m = this.edges.get(id);
        if (!m) continue;
        const cur = (m.get("style") as EdgeStyle | undefined) ?? {};
        if (!Object.entries(patch).some(([k, v]) => (cur as Record<string, unknown>)[k] !== v)) continue;
        // An undefined value removes the key (the default), rather than storing undefined in the doc.
        const next: Record<string, unknown> = { ...cur, ...patch };
        for (const k of Object.keys(next)) if (next[k] === undefined) delete next[k];
        m.set("style", next);
      }
    });
  }

  /** Moves one end of an edge to another node (never onto the node at its other end). */
  setEdgeEnd(id: string, end: "from" | "to", to: Anchor): boolean {
    const rec = this.edgeRecords.get(id);
    if (!rec || !this.nodes.has(to.node)) return false;
    const other = end === "from" ? rec.to : rec.from;
    if (other.node === to.node) return false;
    const cur = end === "from" ? rec.from : rec.to;
    if (cur.node === to.node && cur.anchor === to.anchor) return false;
    return this.transact(() => rec.map.set(end, { node: to.node, anchor: to.anchor }));
  }

  /** Swaps the two ends (the arrowhead points the other way). */
  reverseEdge(id: string) {
    const rec = this.edgeRecords.get(id);
    if (!rec) return;
    this.transact(() => {
      rec.map.set("from", { ...rec.to });
      rec.map.set("to", { ...rec.from });
    });
  }

  deleteEdges(ids: Iterable<string>) {
    this.transact(() => {
      for (const id of ids) if (this.edges.has(id)) this.edges.delete(id);
    });
  }

  /** The edge's label text, or "". */
  edgeLabel(id: string): string {
    return this.edgeRecords.get(id)?.label?.toString() ?? "";
  }

  private onMeta = () => this.metaVersion.update((n) => n + 1);

  private onDeep = (events: Y.YEvent<any>[]) => {
    const touched = new Set<string>();
    for (const e of events) {
      if (e.target === this.nodes) for (const k of e.changes.keys.keys()) touched.add(k);
      else if (e.path.length === 1 && typeof e.path[0] === "string") touched.add(e.path[0]);
      // Deeper paths ([id, "text"]) are text edits; the note binds to its Y.Text directly.
    }
    for (const id of touched) this.rebuild(id);
    if (touched.size) this.version.update((n) => n + 1);
  };

  private rebuild(id: string) {
    const m = this.nodes.get(id);
    if (!(m instanceof Y.Map)) {
      this.records.delete(id);
      this.index.remove(id);
      return;
    }
    const n = nodeFromY(m);
    const rec: NodeRec = { id, type: n.type, x: n.x, y: n.y, w: n.w, h: n.h, z: n.z, rot: n.rot, locked: n.locked, style: n.style, data: n.data, map: m };
    this.records.set(id, rec);
    this.index.upsert(id, rotatedAABB(rec));
  }

  canEdit() {
    return this.session.canEdit();
  }

  /** Runs `fn` as one local, undoable transaction. Does nothing for viewers (the sidecar would kick us). */
  transact(fn: () => void): boolean {
    if (!this.canEdit()) return false;
    this.doc.transact(fn, LOCAL_ORIGIN);
    return true;
  }

  maxZ() {
    let z = 0;
    for (const r of this.records.values()) if (r.z > z) z = r.z;
    return z;
  }

  addNode(n: NodeJSON): string | null {
    const id = newId();
    return this.transact(() => this.nodes.set(id, nodeToY(n))) ? id : null;
  }

  /**
   * Adds nodes (and edges between them, by index into `list`) in one transaction. Returns the new ids in order,
   * or [] for viewers.
   */
  addNodes(list: readonly NodeJSON[], links: readonly ClipEdge[] = []): string[] {
    const ids = list.map(() => newId());
    const ok = this.transact(() => {
      list.forEach((n, i) => this.nodes.set(ids[i], nodeToY(n)));
      for (const l of links) {
        const from = ids[l.from];
        const to = ids[l.to];
        if (!from || !to) continue;
        const { fromAnchor, toAnchor, ...rest } = l.edge;
        this.edges.set(newId(), edgeToY({ ...rest, from: { node: from, anchor: fromAnchor }, to: { node: to, anchor: toAnchor } }));
      }
    });
    return ok ? ids : [];
  }

  /** The full JSON of one node (with its text), or null. */
  nodeJSON(id: string): NodeJSON | null {
    const m = this.nodes.get(id);
    return m instanceof Y.Map ? nodeFromY(m) : null;
  }

  /** Writes position, size and rotation. Locked nodes are skipped. Values are rounded to 1/100 px and 1/100 degree. */
  setGeometry(to: ReadonlyMap<string, Partial<Geom>>, style?: ReadonlyMap<string, Partial<NodeStyle>>) {
    const r2 = (v: number) => Math.round(v * 100) / 100;
    this.transact(() => {
      for (const [id, g] of to) {
        const m = this.nodes.get(id);
        if (!m || m.get("locked") === true) continue;
        for (const k of ["x", "y", "w", "h", "rot"] as const) {
          const v = g[k];
          if (v == null || !Number.isFinite(v)) continue;
          const nv = r2(v);
          if (m.get(k) !== nv) m.set(k, nv);
        }
        const st = style?.get(id);
        if (st) {
          const cur = (m.get("style") as NodeStyle | undefined) ?? {};
          if (Object.entries(st).some(([k, v]) => (cur as Record<string, unknown>)[k] !== v)) m.set("style", { ...cur, ...st });
        }
      }
    });
  }

  setLocked(ids: Iterable<string>, locked: boolean) {
    this.transact(() => {
      for (const id of ids) {
        const m = this.nodes.get(id);
        if (m && m.get("locked") !== locked) m.set("locked", locked);
      }
    });
  }

  /** Lowers the nodes below everything else, keeping their order among themselves. */
  sendToBack(ids: Iterable<string>) {
    const list = [...ids].map((id) => this.records.get(id)).filter((r): r is NodeRec => !!r);
    if (!list.length) return;
    let low = Infinity;
    for (const r of this.records.values()) if (!list.includes(r) && r.z < low) low = r.z;
    if (!Number.isFinite(low)) low = 0;
    const highest = Math.max(...list.map((r) => r.z));
    if (highest < low) return; // already at the back
    list.sort((a, b) => a.z - b.z);
    this.transact(() => list.forEach((r, i) => r.map.set("z", low - list.length + i)));
  }

  getMeta<T = unknown>(key: string): T | undefined {
    return this.meta.get(key) as T | undefined;
  }

  setMeta(key: string, value: unknown) {
    if (this.meta.get(key) === value) return;
    this.action(() => this.meta.set(key, value));
  }

  /** One discrete edit = one undo step: never merged with the edit before or after it. */
  action(fn: () => void): boolean {
    if (this.gestures === 0) this.undo.stopCapturing();
    const ok = this.transact(fn);
    if (this.gestures === 0) this.undo.stopCapturing();
    return ok;
  }

  /**
   * Starts a gesture (drag, resize, rotate): every write until endGesture is one undo step, however long the
   * pointer pauses in between.
   */
  beginGesture() {
    if (this.gestures++ === 0) {
      this.undo.stopCapturing();
      this.undo.captureTimeout = Number.MAX_SAFE_INTEGER;
    }
  }

  endGesture() {
    if (this.gestures === 0) return;
    if (--this.gestures === 0) {
      this.undo.captureTimeout = CAPTURE_MS;
      this.undo.stopCapturing();
    }
  }

  moveNodes(to: ReadonlyMap<string, Point>) {
    this.transact(() => {
      for (const [id, p] of to) {
        const m = this.nodes.get(id);
        if (!m || m.get("locked") === true) continue;
        const x = Math.round(p.x * 100) / 100;
        const y = Math.round(p.y * 100) / 100;
        if (m.get("x") !== x) m.set("x", x);
        if (m.get("y") !== y) m.set("y", y);
      }
    });
  }

  /** Deletes nodes and every edge attached to them. */
  deleteNodes(ids: Iterable<string>) {
    const set = new Set(ids);
    if (!set.size) return;
    this.transact(() => {
      for (const id of set) this.nodes.delete(id);
      this.edges.forEach((m, eid) => {
        const from = m.get("from") as EdgeJSON["from"] | undefined;
        const to = m.get("to") as EdgeJSON["to"] | undefined;
        if ((from && set.has(from.node)) || (to && set.has(to.node))) this.edges.delete(eid);
      });
    });
  }

  /** Raises the nodes above everything else, keeping their order among themselves. */
  bringToFront(ids: Iterable<string>) {
    const list = [...ids].map((id) => this.records.get(id)).filter((r): r is NodeRec => !!r);
    if (!list.length) return;
    const others = [...this.records.values()].filter((r) => !list.includes(r));
    const lowest = Math.min(...list.map((r) => r.z));
    if (others.every((r) => r.z < lowest)) return; // already on top
    const top = this.maxZ();
    list.sort((a, b) => a.z - b.z);
    this.transact(() => list.forEach((r, i) => r.map.set("z", top + 1 + i)));
  }

  setStyle(ids: Iterable<string>, patch: Partial<NodeStyle>) {
    this.transact(() => {
      for (const id of ids) {
        const m = this.nodes.get(id);
        if (m) m.set("style", { ...((m.get("style") as NodeStyle | undefined) ?? {}), ...patch });
      }
    });
  }

  /** Ends the current undo step, so the next edit starts a new one. */
  stopCapturing() {
    this.undo.stopCapturing();
  }

  undoLast() {
    if (this.canEdit()) this.undo.undo();
  }

  redoLast() {
    if (this.canEdit()) this.undo.redo();
  }

  destroy() {
    this.nodes.unobserveDeep(this.onDeep);
    this.edges.unobserveDeep(this.onEdges);
    this.meta.unobserve(this.onMeta);
    this.undo.destroy();
  }
}
