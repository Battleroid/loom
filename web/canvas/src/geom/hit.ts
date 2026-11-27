// Hit testing in world space. Rotation is not handled yet (M0 nodes have rot 0); M2 adds it with resize handles.
import { containsPoint, intersects, type Point, type Rect } from "./rect.ts";

export interface Box extends Rect {
  id: string;
  z: number;
}

/**
 * The topmost box under `p`: highest z wins; on equal z the later one in iteration order wins,
 * matching DOM paint order. `slop` grows every box by that many world units (for touch).
 */
export function hitTest<T extends Box>(p: Point, boxes: Iterable<T>, slop = 0): T | null {
  let best: T | null = null;
  for (const b of boxes) {
    const r = slop ? { x: b.x - slop, y: b.y - slop, w: b.w + 2 * slop, h: b.h + 2 * slop } : b;
    if (containsPoint(r, p) && (!best || b.z >= best.z)) best = b;
  }
  return best;
}

/** Every box that overlaps `r` (marquee selection in M2), in iteration order. */
export function boxesIn<T extends Box>(r: Rect, boxes: Iterable<T>): T[] {
  const out: T[] = [];
  for (const b of boxes) if (intersects(r, b)) out.push(b);
  return out;
}
