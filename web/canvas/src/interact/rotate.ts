// Rotation without the knob: the node menu's Rotate group and Ctrl+[ / Ctrl+]. Same rules as a knob drag
// (controller.ts beginXform/moveXform): nothing happens if any selected node is locked, one node turns about its own
// centre, several turn together about the centre of their bounds. Each call is one undo step.
import { boundsOf, centerOf, normDeg, rotateGeom, type Geom } from "../geom/transform.ts";
import type { Canvas } from "../store/actions.ts";
import type { NodeRec } from "../store/board.ts";

/** Degrees per menu click or key press. */
export const ROTATE_STEP = 15;

const geomOf = (r: NodeRec): Geom => ({ x: r.x, y: r.y, w: r.w, h: r.h, rot: r.rot });

/** The selected records when they can be rotated (an editor, nothing locked), else an empty list. */
export function rotatable({ store, ui }: Canvas): NodeRec[] {
  if (!store.canEdit()) return [];
  const recs = [...ui.selection.get()].map((id) => store.records.get(id)).filter((r): r is NodeRec => !!r);
  return recs.some((r) => r.locked) ? [] : recs;
}

/** Turns the selection by `delta` degrees (clockwise on screen). */
export function rotateSelection(c: Canvas, delta: number): boolean {
  const recs = rotatable(c);
  if (!recs.length || !delta) return false;
  const orig = recs.map(geomOf);
  const about = orig.length === 1 ? centerOf(orig[0]) : centerOf(boundsOf(orig)!);
  const out = new Map(recs.map((r, i) => [r.id, rotateGeom(orig[i], about, delta)]));
  return c.store.action(() => c.store.setGeometry(out));
}

/** Sets every selected node to `deg`, each about its own centre (0 straightens them). */
export function setSelectionRotation(c: Canvas, deg: number): boolean {
  const recs = rotatable(c);
  if (!recs.length) return false;
  const rot = normDeg(deg);
  return c.store.action(() => c.store.setGeometry(new Map(recs.map((r) => [r.id, { rot }]))));
}

/** The selection's shared angle, rounded to a degree, or null when the nodes differ. */
export function selectionAngle(recs: readonly NodeRec[]): number | null {
  if (!recs.length) return null;
  const a = Math.round(normDeg(recs[0].rot));
  return recs.every((r) => Math.round(normDeg(r.rot)) === a) ? a : null;
}
