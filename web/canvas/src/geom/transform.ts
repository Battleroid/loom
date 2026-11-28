// Node geometry: rotation, resize, group scale and rotate, bounds and fit. Pure; world units throughout.
//
// A node is an unrotated rect (x, y, w, h) turned by `rot` degrees (clockwise on screen, since y points down) about
// its centre, matching the CSS `transform-origin: 50% 50%` of .lc-node. The spatial index stores the rotated AABB.
import type { Point, Rect } from "./rect.ts";
import { clampZoom, type View } from "./viewport.ts";

export interface Geom extends Rect {
  rot: number;
}

export type Handle = "nw" | "n" | "ne" | "e" | "se" | "s" | "sw" | "w";
export const HANDLES: readonly Handle[] = ["nw", "n", "ne", "e", "se", "s", "sw", "w"];

/** Unit direction of a handle from the box centre: x and y in {-1, 0, 1}. */
export function handleDir(h: Handle): Point {
  return { x: h.includes("w") ? -1 : h.includes("e") ? 1 : 0, y: h.includes("n") ? -1 : h.includes("s") ? 1 : 0 };
}

const RAD = Math.PI / 180;

export const centerOf = (r: Rect): Point => ({ x: r.x + r.w / 2, y: r.y + r.h / 2 });

/** Rotates `p` by `deg` about the origin. */
export function rotatePoint(p: Point, deg: number): Point {
  if (!deg) return { x: p.x, y: p.y };
  const c = Math.cos(deg * RAD);
  const s = Math.sin(deg * RAD);
  return { x: p.x * c - p.y * s, y: p.x * s + p.y * c };
}

/** Angle in (-180, 180]. */
export function normDeg(a: number): number {
  let d = a % 360;
  if (d > 180) d -= 360;
  if (d <= -180) d += 360;
  return Object.is(d, -0) ? 0 : d;
}

export const snapAngle = (a: number, step = 15) => normDeg(Math.round(a / step) * step);

/** Axis-aligned bounds of a rotated box. */
export function rotatedAABB(g: Rect & { rot?: number }): Rect {
  const rot = g.rot ?? 0;
  if (!rot || rot % 180 === 0) return { x: g.x, y: g.y, w: g.w, h: g.h };
  const c = Math.abs(Math.cos(rot * RAD));
  const s = Math.abs(Math.sin(rot * RAD));
  const ex = (g.w / 2) * c + (g.h / 2) * s;
  const ey = (g.w / 2) * s + (g.h / 2) * c;
  const cx = g.x + g.w / 2;
  const cy = g.y + g.h / 2;
  return { x: cx - ex, y: cy - ey, w: 2 * ex, h: 2 * ey };
}

/** True when `p` is inside the rotated box (edges inclusive), grown by `slop` on every side. */
export function pointInGeom(p: Point, g: Rect & { rot?: number }, slop = 0): boolean {
  const c = centerOf(g);
  const u = rotatePoint({ x: p.x - c.x, y: p.y - c.y }, -(g.rot ?? 0));
  return Math.abs(u.x) <= g.w / 2 + slop && Math.abs(u.y) <= g.h / 2 + slop;
}

/** Union of the rotated AABBs, or null for none. */
export function boundsOf(boxes: Iterable<Rect & { rot?: number }>): Rect | null {
  let x0 = Infinity,
    y0 = Infinity,
    x1 = -Infinity,
    y1 = -Infinity;
  for (const b of boxes) {
    const r = rotatedAABB(b);
    if (r.x < x0) x0 = r.x;
    if (r.y < y0) y0 = r.y;
    if (r.x + r.w > x1) x1 = r.x + r.w;
    if (r.y + r.h > y1) y1 = r.y + r.h;
  }
  return Number.isFinite(x0) ? { x: x0, y: y0, w: x1 - x0, h: y1 - y0 } : null;
}

/** Rectangle spanned by two corner points (a marquee). */
export function rectFrom(a: Point, b: Point): Rect {
  return { x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(a.x - b.x), h: Math.abs(a.y - b.y) };
}

/** `sel` with `id` added, or removed if it was there (shift/ctrl-click). */
export function toggleId(sel: ReadonlySet<string>, id: string): Set<string> {
  const out = new Set(sel);
  if (out.has(id)) out.delete(id);
  else out.add(id);
  return out;
}

export interface ResizeOpts {
  /** Keep the start box's aspect ratio. */
  keepAspect?: boolean;
  /** Resize symmetrically about the centre (alt). */
  fromCenter?: boolean;
  min?: { w: number; h: number };
  /**
   * Height at the bottom of the box outside the aspect lock (a caption under the media): keepAspect keeps the ratio
   * of the box above it, which min also applies to, and the extra height is carried over unchanged.
   */
  extraH?: number;
}

/**
 * The box after dragging `handle` to world point `p`. Works in the box's own (rotated) frame: the opposite edge or
 * corner stays put (or the centre, with fromCenter). Boxes never flip; they stop at `min`.
 */
export function resizeGeom(start: Geom, handle: Handle, p: Point, opts: ResizeOpts = {}): Geom {
  const d = handleDir(handle);
  const c = centerOf(start);
  const u = rotatePoint({ x: p.x - c.x, y: p.y - c.y }, -start.rot);
  const min = opts.min ?? { w: 1, h: 1 };
  // Distance from the anchor (opposite edge, or centre) to the pointer, along each handled axis.
  let w = d.x ? (opts.fromCenter ? 2 * d.x * u.x : d.x * u.x + start.w / 2) : start.w;
  let h = d.y ? (opts.fromCenter ? 2 * d.y * u.y : d.y * u.y + start.h / 2) : start.h;
  // The aspect-locked box is the part above the extra height.
  const e = Math.max(0, Math.min(opts.extraH ?? 0, start.h - 1));
  const bh = start.h - e;
  if (opts.keepAspect && start.w > 0 && bh > 0) {
    let s: number;
    if (d.x && d.y) s = Math.max(w / start.w, (h - e) / bh);
    else if (d.x) s = w / start.w;
    else s = (h - e) / bh;
    s = Math.max(s, min.w / start.w, min.h / bh);
    w = start.w * s;
    h = bh * s + e;
  } else {
    w = Math.max(w, min.w);
    h = Math.max(h, min.h + e);
  }
  // New centre in the box frame: the anchor plus half the new size towards the handle.
  const lc = {
    x: opts.fromCenter || !d.x ? 0 : -d.x * (start.w / 2) + d.x * (w / 2),
    y: opts.fromCenter || !d.y ? 0 : -d.y * (start.h / 2) + d.y * (h / 2),
  };
  const wc = rotatePoint(lc, start.rot);
  const nc = { x: c.x + wc.x, y: c.y + wc.y };
  return { x: nc.x - w / 2, y: nc.y - h / 2, w, h, rot: start.rot };
}

/**
 * Proportional group scale: every box keeps its place relative to `from` as it maps onto `to`. Rotated boxes scale
 * along their own axes by the stretch the group applies in that direction. Sizes stop at each box's `min`.
 */
export function scaleGeom(g: Geom, from: Rect, to: Rect, min: { w: number; h: number } = { w: 1, h: 1 }): Geom {
  const sx = from.w > 0 ? to.w / from.w : 1;
  const sy = from.h > 0 ? to.h / from.h : 1;
  const c = centerOf(g);
  const nc = { x: to.x + (c.x - from.x) * sx, y: to.y + (c.y - from.y) * sy };
  const co = Math.cos(g.rot * RAD);
  const si = Math.sin(g.rot * RAD);
  const sw = Math.hypot(sx * co, sy * si);
  const sh = Math.hypot(sx * si, sy * co);
  const w = Math.max(min.w, g.w * sw);
  const h = Math.max(min.h, g.h * sh);
  return { x: nc.x - w / 2, y: nc.y - h / 2, w, h, rot: g.rot };
}

/** Turns a box by `delta` degrees about `about` (its own centre for a single node, the group centre otherwise). */
export function rotateGeom(g: Geom, about: Point, delta: number): Geom {
  const c = centerOf(g);
  const r = rotatePoint({ x: c.x - about.x, y: c.y - about.y }, delta);
  const nc = { x: about.x + r.x, y: about.y + r.y };
  return { x: nc.x - g.w / 2, y: nc.y - g.h / 2, w: g.w, h: g.h, rot: normDeg(g.rot + delta) };
}

/** Screen angle (degrees, 0 = +x, clockwise) from `c` to `p`. */
export const angleTo = (c: Point, p: Point) => Math.atan2(p.y - c.y, p.x - c.x) / RAD;

/** The view that fits `r` into a `vw` × `vh` viewport with `pad` screen px around it, zoom at most `maxZoom`. */
export function fitView(r: Rect, vw: number, vh: number, pad = 64, maxZoom = 1): View {
  const aw = Math.max(1, vw - 2 * pad);
  const ah = Math.max(1, vh - 2 * pad);
  const z = clampZoom(Math.min(maxZoom, aw / Math.max(1, r.w), ah / Math.max(1, r.h)));
  const c = centerOf(r);
  return { x: vw / 2 - c.x * z, y: vh / 2 - c.y * z, zoom: z };
}
