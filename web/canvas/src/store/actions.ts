// Edits that combine the doc store and local UI state (used by the toolbar, pointer and keyboard handlers).
import type { NodeType } from "@loom/docschema";
import { createNodeJSON } from "../nodes/registry.ts";
import { screenToWorld } from "../geom/viewport.ts";
import type { Point } from "../geom/rect.ts";
import type { BoardStore } from "./board.ts";
import type { UIState } from "./ui.ts";

export interface Canvas {
  store: BoardStore;
  ui: UIState;
}

/** Adds a node centred on a world point, selects it and focuses its editor. */
export function addNodeAt({ store, ui }: Canvas, type: NodeType, at: Point): string | null {
  const id = store.addNode(createNodeJSON(type, at.x, at.y, store.maxZ() + 1, store.session.user.get().id));
  if (!id) return null;
  ui.select([id]);
  ui.autoFocus.set(id);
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
  store.stopCapturing();
  store.deleteNodes(ids);
  store.stopCapturing();
  ui.select([]);
}
