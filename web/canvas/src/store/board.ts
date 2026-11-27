// The board document and everything that edits it. All local edits run in transactions with LOCAL_ORIGIN,
// which is what the UndoManager tracks; remote updates arrive with the provider as origin and are not undoable.
import * as Y from "yjs";
import { edges, nodeFromY, nodes, nodeToY, newId, type EdgeJSON, type NodeJSON, type NodeStyle } from "@loom/docschema";
import { GridIndex, type SpatialIndex } from "../geom/grid.ts";
import type { Box } from "../geom/hit.ts";
import type { Point } from "../geom/rect.ts";
import type { Session } from "./session.ts";
import { Signal } from "./signal.ts";

/** Origin of every transaction this client makes on purpose. */
export const LOCAL_ORIGIN = { name: "loom-local" } as const;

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

export class BoardStore {
  readonly nodes: Y.Map<Y.Map<unknown>>;
  readonly edges: Y.Map<Y.Map<unknown>>;
  readonly undo: Y.UndoManager;
  readonly index: SpatialIndex = new GridIndex(512);
  readonly records = new Map<string, NodeRec>();
  /** Bumps whenever a record is added, changed or removed. */
  readonly version = new Signal(0);

  constructor(
    readonly doc: Y.Doc,
    readonly session: Session,
  ) {
    this.nodes = nodes(doc);
    this.edges = edges(doc);
    this.undo = new Y.UndoManager([this.nodes, this.edges], { trackedOrigins: new Set([LOCAL_ORIGIN]), captureTimeout: 500 });
    this.nodes.forEach((_, id) => this.rebuild(id));
    this.nodes.observeDeep(this.onDeep);
  }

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
    this.index.upsert(id, rec);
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
    this.undo.destroy();
  }
}
