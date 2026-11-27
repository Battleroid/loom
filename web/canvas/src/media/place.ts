// Placeholder nodes for uploads, and turning them into finished media nodes. Doc edits only (no DOM, no kit),
// so the tests can drive it with a bare Y.Doc.
import type { MediaData, NodeJSON } from "@loom/docschema";
import type { Point } from "../geom/rect.ts";
import type { BoardStore } from "../store/board.ts";
import type { MediaInfo, MediaKind } from "./api.ts";
import { gridCentres, guessKind, nodeSize, PLACEHOLDER_SIZE } from "./layout.ts";

type UndoInternals = { undoStack: unknown[]; lastChange: number };

/** A placeholder this client inserted, and the undo step that inserted it. */
export interface Placed {
  id: string;
  kind: MediaKind;
  step: unknown;
}

/**
 * Runs `fn` as part of the undo step that created the placeholder, when that step is still the newest: undo
 * then removes the finished node in one go instead of first turning it back into an empty placeholder. (Y's
 * UndoManager merges a change into the newest step while `lastChange` is recent.)
 */
export function inPlaceholderStep(store: BoardStore, step: unknown, fn: () => void) {
  const um = store.undo as unknown as UndoInternals;
  store.stopCapturing();
  if (step && um.undoStack[um.undoStack.length - 1] === step) um.lastChange = Date.now();
  store.transact(fn);
  store.stopCapturing();
}

/** Inserts one placeholder per file, laid out in a loose grid around `at`, each its own undo step. */
export function placePlaceholders(store: BoardStore, files: { name: string; type: string }[], at: Point, rand?: () => number): Placed[] {
  if (!files.length || !store.canEdit()) return [];
  const centres = gridCentres(files.length, at, rand);
  const by = store.session.user.get().id;
  const out: Placed[] = [];
  let z = store.maxZ();
  files.forEach((file, i) => {
    const c = centres[i]!;
    const kind = guessKind(file.type);
    const { w, h } = PLACEHOLDER_SIZE;
    const data: MediaData = { mediaId: "", name: file.name || "file", mime: file.type || "" };
    const node: NodeJSON = { type: kind, x: c.x - w / 2, y: c.y - h / 2, w, h, z: ++z, rot: 0, locked: false, style: {}, by, at: Date.now(), data };
    store.stopCapturing();
    const id = store.addNode(node);
    if (!id) return;
    const step = (store.undo as unknown as UndoInternals).undoStack.at(-1);
    store.stopCapturing();
    out.push({ id, kind, step });
  });
  return out;
}

/** Turns a placeholder into the finished node, sized to the media and kept centred where it was. */
export function finishPlaceholder(store: BoardStore, p: Placed, info: MediaInfo, dims: { w: number; h: number } | null = null) {
  const m = store.nodes.get(p.id);
  if (!m) return; // deleted while uploading; GC collects the upload
  const cx = (Number(m.get("x")) || 0) + (Number(m.get("w")) || 0) / 2;
  const cy = (Number(m.get("y")) || 0) + (Number(m.get("h")) || 0) / 2;
  const size = nodeSize(info.kind, info.w || dims?.w || 0, info.h || dims?.h || 0);
  const data: MediaData = { mediaId: info.id, name: info.name, mime: info.mime, size: info.size };
  inPlaceholderStep(store, p.step, () => {
    if (m.get("type") !== info.kind) m.set("type", info.kind);
    m.set("data", data);
    m.set("w", size.w);
    m.set("h", size.h);
    m.set("x", Math.round(cx - size.w / 2));
    m.set("y", Math.round(cy - size.h / 2));
  });
}

/** Removes a placeholder whose upload failed, folded into its own undo step (so undo has nothing to bring back). */
export function discardPlaceholder(store: BoardStore, p: Placed) {
  if (!store.nodes.has(p.id)) return;
  inPlaceholderStep(store, p.step, () => store.nodes.delete(p.id));
}
