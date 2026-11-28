// Edge markers for remote cursors that are off screen: where on the viewport edge each one sits, how markers on the
// same edge spread apart and step around the floating chrome, which way each arrow points, and how a click glides
// the view to the cursor. Pure apart from `glideView`, which only needs requestAnimationFrame; node:test drives all
// of it.
import type { Point } from "../geom/rect.ts";
import { centerOn, clampZoom, type View } from "../geom/viewport.ts";
import type { Size } from "./model.ts";

export type Edge = "top" | "right" | "bottom" | "left";

/** A screen rectangle, in px from the viewport's top-left. */
export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

/** Distance in px between a marker's centre and the viewport edge. */
export const EDGE_INSET = 32;
/** Room one marker needs along its edge: the arrow plus the initials chip, with a little air. */
export const MARKER_GAP = 34;
/** Clearance kept between a marker's centre and floating chrome (half a marker, plus air). */
export const CHROME_PAD = 20;

/** The rectangle marker centres live on: the viewport shrunk by `inset`, never inverted on a tiny viewport. */
export function insetRect(size: Size, inset = EDGE_INSET): Box {
  const ix = Math.min(inset, Math.max(0, size.w / 2));
  const iy = Math.min(inset, Math.max(0, size.h / 2));
  return { x: ix, y: iy, w: Math.max(0, size.w - 2 * ix), h: Math.max(0, size.h - 2 * iy) };
}

/**
 * Where the ray from the viewport centre toward screen point `p` leaves `r`, and through which edge. A point inside
 * `r` (or at the centre) comes back unchanged with the edge it is nearest to.
 */
export function edgePoint(size: Size, r: Box, p: Point): { x: number; y: number; edge: Edge } {
  const cx = size.w / 2;
  const cy = size.h / 2;
  const dx = p.x - cx;
  const dy = p.y - cy;
  const right = r.x + r.w;
  const bottom = r.y + r.h;
  // Largest t in (0, 1] that keeps centre + t·d inside r, per axis.
  const tx = dx > 0 ? (right - cx) / dx : dx < 0 ? (r.x - cx) / dx : Infinity;
  const ty = dy > 0 ? (bottom - cy) / dy : dy < 0 ? (r.y - cy) / dy : Infinity;
  const t = Math.min(1, Math.max(0, Math.min(tx, ty)));
  const x = Math.min(right, Math.max(r.x, cx + dx * t));
  const y = Math.min(bottom, Math.max(r.y, cy + dy * t));
  let edge: Edge;
  if (tx <= ty) edge = dx >= 0 ? "right" : "left";
  else edge = dy >= 0 ? "bottom" : "top";
  return { x, y, edge };
}

/** Degrees, clockwise from pointing right (screen y grows down), from `from` toward `to`. */
export const pointAngle = (from: Point, to: Point): number => (Math.atan2(to.y - from.y, to.x - from.x) * 180) / Math.PI;

/** How far a point is past the viewport, in viewport diagonals (0 on the edge). */
export function overshoot(size: Size, p: Point): number {
  const ox = p.x < 0 ? -p.x : p.x > size.w ? p.x - size.w : 0;
  const oy = p.y < 0 ? -p.y : p.y > size.h ? p.y - size.h : 0;
  const diag = Math.hypot(size.w, size.h) || 1;
  return Math.hypot(ox, oy) / diag;
}

/** Marker opacity: full just past the edge, settling to 0.65 about ten screens away. Never zero, never a number. */
export const distanceFade = (over: number): number => {
  const k = Math.min(1, Math.log1p(Math.max(0, over)) / Math.log1p(10));
  return Math.round((1 - 0.35 * k) * 100) / 100;
};

/** Which way a screen direction points, in words, for the marker's label. */
export function direction(angle: number): string {
  const a = ((angle % 360) + 360) % 360;
  const i = Math.round(a / 45) % 8;
  return ["off to the right", "off to the lower right", "down below", "off to the lower left", "off to the left", "off to the upper left", "up above", "off to the upper right"][i];
}

/** "Sam is off to the right — click to go there". Only the first word of the name, so it reads like speech. */
export function markerLabel(name: string, angle: number): string {
  const first = name.trim().split(/\s+/)[0] || "Someone";
  return `${first} is ${direction(angle)} — click to go there`;
}

/** The stretches of an edge's line that chrome covers, as [from, to] along the edge (x for top/bottom, y for sides). */
export function blockedOn(edge: Edge, r: Box, chrome: readonly Box[], pad = CHROME_PAD): [number, number][] {
  const out: [number, number][] = [];
  const horizontal = edge === "top" || edge === "bottom";
  const line = edge === "top" ? r.y : edge === "bottom" ? r.y + r.h : edge === "left" ? r.x : r.x + r.w;
  for (const c of chrome) {
    if (c.w <= 0 || c.h <= 0) continue;
    const [lo, hi] = horizontal ? [c.y, c.y + c.h] : [c.x, c.x + c.w];
    if (line < lo - pad || line > hi + pad) continue; // the edge line misses this box
    out.push(horizontal ? [c.x - pad, c.x + c.w + pad] : [c.y - pad, c.y + c.h + pad]);
  }
  return out;
}

/**
 * Spreads markers along one edge: each lands as near its wish as it can, inside [lo, hi], outside every blocked
 * stretch, and at least `gap` from markers already placed. Wishes are placed in order along the edge, so neighbours
 * keep their order. Returns positions in the input order.
 */
export function spread(wishes: readonly number[], lo: number, hi: number, blocked: readonly [number, number][], gap = MARKER_GAP): number[] {
  const order = wishes.map((w, i) => ({ w, i })).sort((a, b) => a.w - b.w || a.i - b.i);
  const placed: number[] = [];
  const out = new Array<number>(wishes.length);
  const free = (p: number, strict: boolean) =>
    p >= lo - 1e-6 &&
    p <= hi + 1e-6 &&
    (!strict || blocked.every(([a, b]) => p <= a + 1e-6 || p >= b - 1e-6)) &&
    placed.every((q) => Math.abs(p - q) >= gap - 1e-6);
  for (const { w, i } of order) {
    const want = Math.min(hi, Math.max(lo, w));
    const cands = [want, lo, hi];
    for (const [a, b] of blocked) cands.push(a, b);
    for (const q of placed) cands.push(q - gap, q + gap);
    let best = NaN;
    // Prefer a spot clear of chrome; on an edge too crowded for that, settle for one clear of other markers.
    for (const strict of [true, false]) {
      for (const c of cands) if (free(c, strict) && (Number.isNaN(best) || Math.abs(c - want) < Math.abs(best - want))) best = c;
      if (!Number.isNaN(best)) break;
    }
    if (Number.isNaN(best)) best = want; // more markers than the edge has room for: let them overlap
    placed.push(best);
    out[i] = best;
  }
  return out;
}

export interface MarkerIn {
  /** Screen position of the off-screen cursor. */
  p: Point;
}

export interface MarkerOut {
  x: number;
  y: number;
  edge: Edge;
  /** Degrees from the marker's final position toward the cursor. */
  angle: number;
  /** Opacity for the distance hint. */
  fade: number;
}

/** Lays out every off-screen marker for one frame. */
export function layoutMarkers(size: Size, items: readonly MarkerIn[], chrome: readonly Box[] = [], inset = EDGE_INSET, gap = MARKER_GAP): MarkerOut[] {
  const r = insetRect(size, inset);
  const out: MarkerOut[] = items.map((it) => {
    const e = edgePoint(size, r, it.p);
    return { x: e.x, y: e.y, edge: e.edge, angle: 0, fade: distanceFade(overshoot(size, it.p)) };
  });
  for (const edge of ["top", "right", "bottom", "left"] as const) {
    const idx = out.map((m, i) => (m.edge === edge ? i : -1)).filter((i) => i >= 0);
    if (!idx.length) continue;
    const horizontal = edge === "top" || edge === "bottom";
    const lo = horizontal ? r.x : r.y;
    const hi = horizontal ? r.x + r.w : r.y + r.h;
    const pos = spread(idx.map((i) => (horizontal ? out[i].x : out[i].y)), lo, hi, blockedOn(edge, r, chrome), gap);
    idx.forEach((i, k) => {
      if (horizontal) out[i].x = pos[k];
      else out[i].y = pos[k];
    });
  }
  out.forEach((m, i) => (m.angle = pointAngle(m, items[i].p)));
  return out;
}

// ---- going there ---------------------------------------------------------------------------------------------------

/** How long the glide to a marker's cursor takes. */
export const GLIDE_MS = 420;

const ease = (t: number) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);

/**
 * The view `k` (0..1) of the way from `a` to the view centring world point `to` at `zoom`. The screen centre's world
 * point moves in a straight line and zoom moves geometrically, so a big zoom change does not swing sideways.
 */
export function glideStep(a: View, to: Point, zoom: number, size: Size, k: number): View {
  const z1 = clampZoom(zoom);
  const c0 = { x: (size.w / 2 - a.x) / a.zoom, y: (size.h / 2 - a.y) / a.zoom };
  const e = ease(Math.min(1, Math.max(0, k)));
  const z = a.zoom * Math.pow(z1 / a.zoom, e);
  return centerOn({ x: c0.x + (to.x - c0.x) * e, y: c0.y + (to.y - c0.y) * e }, size.w, size.h, z);
}

export interface ViewCell {
  get(): View;
  set(v: View): void;
}

/**
 * Glides `view` so world point `to` ends centred at `zoom`. Stops early (and stays put) if anything else changes the
 * view meanwhile, so a pan or wheel wins. Instant with `instant` (reduced motion). Returns a cancel.
 */
export function glideView(view: ViewCell, size: () => Size, to: Point, zoom: number, instant = false, dur = GLIDE_MS): () => void {
  const s = size();
  const start = view.get();
  if (instant || dur <= 0 || typeof requestAnimationFrame !== "function") {
    view.set(centerOn(to, s.w, s.h, zoom));
    return () => {};
  }
  let t0 = -1;
  let raf = 0;
  let mine: View = start;
  const tick = (now: number) => {
    raf = 0;
    if (view.get() !== mine) return; // someone else moved the view
    if (t0 < 0) t0 = now;
    const k = Math.min(1, (now - t0) / dur);
    view.set(glideStep(start, to, zoom, size(), k));
    mine = view.get(); // the cell may keep its old value for a step it counts as the same view

    if (k < 1) raf = requestAnimationFrame(tick);
  };
  raf = requestAnimationFrame(tick);
  return () => {
    if (raf) cancelAnimationFrame(raf);
    raf = 0;
  };
}
