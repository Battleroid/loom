// Edge routing: which side of each node an arrow leaves from, and the path between them. Pure; world units.
//
// A node is an unrotated box turned by `rot` degrees about its centre (see transform.ts), so its four sides turn with
// it: "n" of a box rotated 90° faces east. Anchors are side midpoints, pushed out by GAP so a line never touches the
// paper. "auto" picks, for each end, the side that faces the other node, preferring the shortest pair.
import type { Point, Rect } from "./rect.ts";
import { centerOf, rotatePoint } from "./transform.ts";

export type Side = "n" | "e" | "s" | "w";
export type AnchorSpec = Side | "auto";
export const SIDES: readonly Side[] = ["n", "e", "s", "w"];

export interface Box extends Rect {
  rot?: number;
}

/** Screen px from a node's side midpoint to its connector dot: clear of the resize pills and their hit areas. */
export const CONNECTOR_OUT = 28;

/** World px between a node's edge and the end of a line attached to it. */
export const GAP = 6;

const NORMAL: Record<Side, Point> = { n: { x: 0, y: -1 }, e: { x: 1, y: 0 }, s: { x: 0, y: 1 }, w: { x: -1, y: 0 } };

/** Outward unit normal of a side, rotated with the box. */
export function sideNormal(b: Box, side: Side): Point {
  return rotatePoint(NORMAL[side], b.rot ?? 0);
}

/** Midpoint of a side, `out` world px outside the box along its normal. */
export function sidePoint(b: Box, side: Side, out = 0): Point {
  const c = centerOf(b);
  const n = NORMAL[side];
  const half = { x: n.x * (b.w / 2 + out), y: n.y * (b.h / 2 + out) };
  const r = rotatePoint(half, b.rot ?? 0);
  return { x: c.x + r.x, y: c.y + r.y };
}

const dot = (a: Point, b: Point) => a.x * b.x + a.y * b.y;
const dist = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y);

/**
 * The pair of sides an edge between `a` and `b` uses. Explicit anchors stay; for "auto" ends every side is tried and
 * the pair with the shortest distance wins among pairs whose sides both face the other end (with a small bias towards
 * the side whose normal points most directly at it). If no pair faces (overlapping boxes), the shortest pair wins.
 */
export function chooseSides(a: Box, b: Box, fa: AnchorSpec = "auto", fb: AnchorSpec = "auto"): [Side, Side] {
  const as = fa === "auto" ? SIDES : [fa];
  const bs = fb === "auto" ? SIDES : [fb];
  let best: [Side, Side] = [as[0], bs[0]];
  let bestCost = Infinity;
  let any: [Side, Side] = best;
  let anyCost = Infinity;
  for (const sa of as) {
    const pa = sidePoint(a, sa);
    const na = sideNormal(a, sa);
    for (const sb of bs) {
      const pb = sidePoint(b, sb);
      const nb = sideNormal(b, sb);
      const d = dist(pa, pb);
      const ab = { x: pb.x - pa.x, y: pb.y - pa.y };
      const len = Math.hypot(ab.x, ab.y) || 1;
      const fa2 = dot(na, ab) / len; // how directly a's side faces b's (1 = straight at it)
      const fb2 = -dot(nb, ab) / len;
      if (d < anyCost) {
        anyCost = d;
        any = [sa, sb];
      }
      // Each end may face the other only roughly; the cost nudges towards straight-on sides.
      if ((fa === "auto" ? fa2 > 0.05 : true) && (fb === "auto" ? fb2 > 0.05 : true)) {
        const cost = d * (1 + 0.35 * (1 - fa2) + 0.35 * (1 - fb2));
        if (cost < bestCost) {
          bestCost = cost;
          best = [sa, sb];
        }
      }
    }
  }
  return bestCost < Infinity ? best : any;
}

/** The side of `a` that faces point `p` best (same cost as chooseSides, with one free end). */
export function sideToward(a: Box, p: Point): Side {
  let best: Side = "e";
  let bestCost = Infinity;
  let near: Side = "e";
  let nearD = Infinity;
  for (const s of SIDES) {
    const q = sidePoint(a, s);
    const d = dist(q, p);
    const len = d || 1;
    const facing = dot(sideNormal(a, s), { x: p.x - q.x, y: p.y - q.y }) / len;
    if (d < nearD) {
      nearD = d;
      near = s;
    }
    if (facing > 0.05) {
      const cost = d * (1 + 0.35 * (1 - facing));
      if (cost < bestCost) {
        bestCost = cost;
        best = s;
      }
    }
  }
  return bestCost < Infinity ? best : near;
}

// ---- paths --------------------------------------------------------------------------------------

export interface EdgeStyleLike {
  curve?: boolean;
  sketch?: boolean;
  head?: "arrow" | "none";
}

/** A routed edge: a cubic from p0 to p3 (straight lines have their control points on the line). */
export interface EdgePath {
  p0: Point;
  p1: Point;
  p2: Point;
  p3: Point;
  fromSide: Side;
  toSide: Side;
  straight: boolean;
}

/** 32-bit FNV-1a of a string: the seed for an edge's sketch jitter. */
export function hashId(s: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

/** mulberry32: a tiny deterministic PRNG in [0, 1). */
export function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * Routes an edge between two boxes. Curves leave each side along its normal with a handle a little over a third of
 * the distance, the two handles slightly unequal (0.42 / 0.36) so the bend leans like a hand-drawn stroke rather than
 * a symmetric S. Straight edges are the chord between the anchors.
 */
export function routeEdge(a: Box, b: Box, fa: AnchorSpec, fb: AnchorSpec, style: EdgeStyleLike = {}): EdgePath {
  const [sa, sb] = chooseSides(a, b, fa, fb);
  const p0 = sidePoint(a, sa, GAP);
  const p3 = sidePoint(b, sb, GAP);
  const straight = style.curve === false;
  if (straight) {
    return { p0, p1: lerp(p0, p3, 1 / 3), p2: lerp(p0, p3, 2 / 3), p3, fromSide: sa, toSide: sb, straight };
  }
  const d = dist(p0, p3);
  const k = Math.min(220, Math.max(28, d * 0.42));
  const k2 = Math.min(200, Math.max(24, d * 0.36));
  const na = sideNormal(a, sa);
  const nb = sideNormal(b, sb);
  return { p0, p1: { x: p0.x + na.x * k, y: p0.y + na.y * k }, p2: { x: p3.x + nb.x * k2, y: p3.y + nb.y * k2 }, p3, fromSide: sa, toSide: sb, straight };
}

/**
 * Routes from a box to a free point (an edge being drawn or reattached). The free end has no side; its handle points
 * back along the chord.
 */
export function routeToPoint(a: Box, fa: AnchorSpec, p: Point, style: EdgeStyleLike = {}): EdgePath {
  const sa = fa === "auto" ? sideToward(a, p) : fa;
  const p0 = sidePoint(a, sa, GAP);
  const straight = style.curve === false;
  const d = dist(p0, p);
  const na = sideNormal(a, sa);
  const k = Math.min(220, Math.max(20, d * 0.42));
  const p1 = straight ? lerp(p0, p, 1 / 3) : { x: p0.x + na.x * k, y: p0.y + na.y * k };
  return { p0, p1, p2: straight ? lerp(p0, p, 2 / 3) : lerp(p1, p, 0.6), p3: { x: p.x, y: p.y }, fromSide: sa, toSide: sa, straight };
}

/** Reverses a path (for an edge whose free end is its `from`). */
export const reversePath = (e: EdgePath): EdgePath => ({ p0: e.p3, p1: e.p2, p2: e.p1, p3: e.p0, fromSide: e.toSide, toSide: e.fromSide, straight: e.straight });

export const lerp = (a: Point, b: Point, t: number): Point => ({ x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t });

/** Point on the cubic at t. */
export function bezierAt(e: EdgePath, t: number): Point {
  const u = 1 - t;
  const a = u * u * u;
  const b = 3 * u * u * t;
  const c = 3 * u * t * t;
  const d = t * t * t;
  return { x: a * e.p0.x + b * e.p1.x + c * e.p2.x + d * e.p3.x, y: a * e.p0.y + b * e.p1.y + c * e.p2.y + d * e.p3.y };
}

/** Unit tangent of the cubic at t (falls back to the chord where the derivative vanishes). */
export function tangentAt(e: EdgePath, t: number): Point {
  const u = 1 - t;
  let x = 3 * u * u * (e.p1.x - e.p0.x) + 6 * u * t * (e.p2.x - e.p1.x) + 3 * t * t * (e.p3.x - e.p2.x);
  let y = 3 * u * u * (e.p1.y - e.p0.y) + 6 * u * t * (e.p2.y - e.p1.y) + 3 * t * t * (e.p3.y - e.p2.y);
  let l = Math.hypot(x, y);
  if (l < 1e-9) {
    x = e.p3.x - e.p0.x;
    y = e.p3.y - e.p0.y;
    l = Math.hypot(x, y) || 1;
  }
  return { x: x / l, y: y / l };
}

/** Where the label sits: the curve's midpoint. */
export const midpoint = (e: EdgePath) => bezierAt(e, 0.5);

/** Conservative bounds: the cubic lies inside its control hull. */
export function pathBounds(e: EdgePath, pad = 0): Rect {
  const xs = [e.p0.x, e.p1.x, e.p2.x, e.p3.x];
  const ys = [e.p0.y, e.p1.y, e.p2.y, e.p3.y];
  const x0 = Math.min(...xs) - pad;
  const y0 = Math.min(...ys) - pad;
  return { x: x0, y: y0, w: Math.max(...xs) + pad - x0, h: Math.max(...ys) + pad - y0 };
}

/** Distance from `p` to the edge, sampled as a polyline of `n` segments. */
export function distanceToPath(e: EdgePath, p: Point, n = 32): number {
  let best = Infinity;
  let prev = e.p0;
  for (let i = 1; i <= n; i++) {
    const cur = bezierAt(e, i / n);
    best = Math.min(best, distToSegment(p, prev, cur));
    prev = cur;
  }
  return best;
}

export function distToSegment(p: Point, a: Point, b: Point): number {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  const l2 = dx * dx + dy * dy;
  const t = l2 ? Math.max(0, Math.min(1, ((p.x - a.x) * dx + (p.y - a.y) * dy) / l2)) : 0;
  return Math.hypot(p.x - (a.x + t * dx), p.y - (a.y + t * dy));
}

const f = (v: number) => (Math.round(v * 10) / 10).toString();
const pt = (p: Point) => `${f(p.x)} ${f(p.y)}`;

/** Length of the arrowhead, world px. The line stops short of the tip by part of it so the stroke does not poke out. */
export const HEAD = 11;

/** SVG path data for the line. With a head, the last stretch is trimmed so the line ends inside the arrowhead. */
export function pathData(e: EdgePath, head: boolean): string {
  let p3 = e.p3;
  let p2 = e.p2;
  if (head) {
    const t = tangentAt(e, 1);
    const back = HEAD * 0.6;
    p3 = { x: e.p3.x - t.x * back, y: e.p3.y - t.y * back };
    if (e.straight) p2 = lerp(e.p0, p3, 2 / 3);
  }
  if (e.straight) return `M${pt(e.p0)}L${pt(p3)}`;
  return `M${pt(e.p0)}C${pt(e.p1)} ${pt(p2)} ${pt(p3)}`;
}

/** A slightly uneven filled arrowhead at the end of the path: a tip and two barbs, the barbs a touch swept back. */
export function headData(e: EdgePath, size = HEAD): string {
  const t = tangentAt(e, 1);
  const n = { x: -t.y, y: t.x };
  const tip = e.p3;
  const base = { x: tip.x - t.x * size, y: tip.y - t.y * size };
  const w = size * 0.5;
  const l = { x: base.x + n.x * w, y: base.y + n.y * w };
  const r = { x: base.x - n.x * w * 0.9, y: base.y - n.y * w * 0.9 };
  const notch = { x: tip.x - t.x * size * 0.72, y: tip.y - t.y * size * 0.72 };
  return `M${pt(tip)}L${pt(l)}L${pt(notch)}L${pt(r)}Z`;
}

/**
 * The second, jittered stroke of the "sketch" style: control points and ends moved by a few px, deterministically
 * from the edge id, so every client draws the same wobble and it does not crawl while the edge stays put.
 */
export function sketchData(e: EdgePath, id: string, head: boolean): string {
  const r = rng(hashId(id));
  const len = Math.hypot(e.p3.x - e.p0.x, e.p3.y - e.p0.y);
  const amp = Math.min(6, 2 + len * 0.015);
  const j = (p: Point, s = 1): Point => ({ x: p.x + (r() * 2 - 1) * amp * s, y: p.y + (r() * 2 - 1) * amp * s });
  const q: EdgePath = { ...e, straight: false, p0: j(e.p0, 0.4), p1: j(e.p1, 1.6), p2: j(e.p2, 1.6), p3: j(e.p3, 0.4) };
  return pathData(q, head);
}
