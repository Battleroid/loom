// Snapping for moves and resizes: the dragged box's edges and centre line up with other nodes' edges and centres,
// within a tolerance (6 screen px, passed in world units), and optionally with the background grid. Pure.
//
// Targets are built once when a gesture starts (from the visible nodes that are not being dragged), as sorted
// lists of lines. Each line remembers the extent of its box along the other axis, so a guide can be drawn from the
// dragged box to every box it lines up with.
import type { Rect } from "./rect.ts";

/** A guide line in world space: vertical at x = at (axis "x") or horizontal at y = at, running from..to. */
export interface Guide {
  axis: "x" | "y";
  at: number;
  from: number;
  to: number;
}

interface Line {
  v: number;
  lo: number;
  hi: number;
}

export interface SnapTargets {
  xs: Line[];
  ys: Line[];
}

export function snapTargets(boxes: Iterable<Rect>): SnapTargets {
  const xs: Line[] = [];
  const ys: Line[] = [];
  for (const b of boxes) {
    for (const v of [b.x, b.x + b.w / 2, b.x + b.w]) xs.push({ v, lo: b.y, hi: b.y + b.h });
    for (const v of [b.y, b.y + b.h / 2, b.y + b.h]) ys.push({ v, lo: b.x, hi: b.x + b.w });
  }
  xs.sort((a, b) => a.v - b.v);
  ys.sort((a, b) => a.v - b.v);
  return { xs, ys };
}

/** Index of the first line with v >= x (binary search). */
function lowerBound(lines: Line[], x: number): number {
  let lo = 0;
  let hi = lines.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (lines[mid].v < x) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** The smallest correction (target - value) over `values`, within tol, or null. */
function bestDiff(lines: Line[], values: readonly number[], tol: number): number | null {
  let best: number | null = null;
  for (const v of values) {
    for (let i = lowerBound(lines, v - tol); i < lines.length && lines[i].v <= v + tol; i++) {
      const d = lines[i].v - v;
      if (best == null || Math.abs(d) < Math.abs(best)) best = d;
    }
  }
  return best;
}

/** Guides for every target line that `values` (already snapped) sit on, spanning the box and the targets. */
function guidesFor(lines: Line[], axis: "x" | "y", values: readonly number[], lo: number, hi: number): Guide[] {
  const out: Guide[] = [];
  for (const v of values) {
    let from = Infinity;
    let to = -Infinity;
    for (let i = lowerBound(lines, v - 0.5); i < lines.length && lines[i].v <= v + 0.5; i++) {
      from = Math.min(from, lines[i].lo);
      to = Math.max(to, lines[i].hi);
    }
    if (from <= to && !out.some((g) => Math.abs(g.at - v) < 0.5)) out.push({ axis, at: v, from: Math.min(from, lo), to: Math.max(to, hi) });
  }
  return out;
}

const gridDiff = (v: number, step: number, tol: number) => {
  const d = Math.round(v / step) * step - v;
  return Math.abs(d) <= tol ? d : null;
};

export interface SnapResult {
  dx: number;
  dy: number;
  guides: Guide[];
}

/**
 * The correction that snaps a box being moved. Object snaps (edges and centres) win; an axis with none falls back
 * to the grid (top-left corner) when `grid` > 0.
 */
export function snapMove(box: Rect, t: SnapTargets, tol: number, grid = 0): SnapResult {
  const xv = [box.x, box.x + box.w / 2, box.x + box.w];
  const yv = [box.y, box.y + box.h / 2, box.y + box.h];
  const ox = bestDiff(t.xs, xv, tol);
  const oy = bestDiff(t.ys, yv, tol);
  const dx = ox ?? (grid > 0 ? (gridDiff(box.x, grid, tol) ?? 0) : 0);
  const dy = oy ?? (grid > 0 ? (gridDiff(box.y, grid, tol) ?? 0) : 0);
  const guides: Guide[] = [];
  const moved = { x: box.x + dx, y: box.y + dy, w: box.w, h: box.h };
  if (ox != null) guides.push(...guidesFor(t.xs, "x", [moved.x, moved.x + moved.w / 2, moved.x + moved.w], moved.y, moved.y + moved.h));
  if (oy != null) guides.push(...guidesFor(t.ys, "y", [moved.y, moved.y + moved.h / 2, moved.y + moved.h], moved.x, moved.x + moved.w));
  return { dx, dy, guides };
}

/**
 * Snaps the edges a resize moves: `ex` is the moving vertical edge ("min" = left, "max" = right), `ey` the
 * moving horizontal one. Sizes never go below `min`.
 */
export function snapResize(box: Rect, ex: "min" | "max" | null, ey: "min" | "max" | null, t: SnapTargets, tol: number, grid = 0, min = { w: 1, h: 1 }): { box: Rect; guides: Guide[] } {
  let { x, y, w, h } = box;
  const guides: Guide[] = [];
  if (ex) {
    const edge = ex === "min" ? x : x + w;
    const o = bestDiff(t.xs, [edge], tol);
    const d = o ?? (grid > 0 ? gridDiff(edge, grid, tol) : null);
    if (d != null && (ex === "max" ? w + d : w - d) >= min.w) {
      if (ex === "min") {
        x += d;
        w -= d;
      } else w += d;
      if (o != null) guides.push(...guidesFor(t.xs, "x", [edge + d], y, y + h));
    }
  }
  if (ey) {
    const edge = ey === "min" ? y : y + h;
    const o = bestDiff(t.ys, [edge], tol);
    const d = o ?? (grid > 0 ? gridDiff(edge, grid, tol) : null);
    if (d != null && (ey === "max" ? h + d : h - d) >= min.h) {
      if (ey === "min") {
        y += d;
        h -= d;
      } else h += d;
      if (o != null) guides.push(...guidesFor(t.ys, "y", [edge + d], x, x + w));
    }
  }
  return { box: { x, y, w, h }, guides };
}
