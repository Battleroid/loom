// Hit testing in world space. Boxes may be rotated (rot degrees about their centre); the spatial index holds their
// rotated AABBs, and hitTest checks the exact rotated rect.
import { intersects, type Point, type Rect } from "./rect.ts";
import { pointInGeom, rotatedAABB } from "./transform.ts";

export interface Box extends Rect {
  id: string;
  z: number;
  rot?: number;
}

/**
 * The topmost box under `p`: highest z wins; on equal z the later one in iteration order wins,
 * matching DOM paint order. `slop` grows every box by that many world units (for touch).
 */
export function hitTest<T extends Box>(p: Point, boxes: Iterable<T>, slop = 0): T | null {
  let best: T | null = null;
  for (const b of boxes) {
    if (pointInGeom(p, b, slop) && (!best || b.z >= best.z)) best = b;
  }
  return best;
}

/** Every box whose rotated AABB overlaps `r` (marquee selection), in iteration order. */
export function boxesIn<T extends Box>(r: Rect, boxes: Iterable<T>): T[] {
  const out: T[] = [];
  for (const b of boxes) if (intersects(r, b.rot ? rotatedAABB(b) : b)) out.push(b);
  return out;
}
