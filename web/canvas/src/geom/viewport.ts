// Viewport math. A view maps world to screen as  screen = world * zoom + (x, y),
// where screen coordinates are CSS px relative to the viewport element's top-left corner.
import type { Point, Rect } from "./rect.ts";

export interface View {
  x: number;
  y: number;
  zoom: number;
}

export const MIN_ZOOM = 0.05;
export const MAX_ZOOM = 8;
export const HOME: View = { x: 0, y: 0, zoom: 1 };

export const clampZoom = (z: number) => (Number.isFinite(z) ? Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, z)) : 1);

export const screenToWorld = (v: View, s: Point): Point => ({ x: (s.x - v.x) / v.zoom, y: (s.y - v.y) / v.zoom });
export const worldToScreen = (v: View, w: Point): Point => ({ x: w.x * v.zoom + v.x, y: w.y * v.zoom + v.y });

/** The view at `zoom` (clamped) that keeps the world point under screen point `s` where it is. */
export function zoomAt(v: View, s: Point, zoom: number): View {
  const z = clampZoom(zoom);
  const w = screenToWorld(v, s);
  return { x: s.x - w.x * z, y: s.y - w.y * z, zoom: z };
}

export const panBy = (v: View, dx: number, dy: number): View => ({ x: v.x + dx, y: v.y + dy, zoom: v.zoom });

/** The view that puts world point `w` at the centre of a `width` × `height` viewport. */
export const centerOn = (w: Point, width: number, height: number, zoom: number): View => {
  const z = clampZoom(zoom);
  return { x: width / 2 - w.x * z, y: height / 2 - w.y * z, zoom: z };
};

/** World rectangle covered by a `width` × `height` viewport, grown by `margin` screen px on every side. */
export function visibleWorldRect(v: View, width: number, height: number, margin = 0): Rect {
  const tl = screenToWorld(v, { x: -margin, y: -margin });
  return { x: tl.x, y: tl.y, w: (width + 2 * margin) / v.zoom, h: (height + 2 * margin) / v.zoom };
}

const LINE_PX = 16;

/**
 * Zoom multiplier for one wheel event. Trackpad pinch arrives as ctrl+wheel with small pixel deltas, so it
 * gets a steeper curve; mouse wheels send ~100px (or 1-3 lines) per notch.
 */
export function wheelZoomFactor(deltaY: number, deltaMode: number, ctrlKey: boolean, pageHeight = 800): number {
  const px = deltaMode === 1 ? deltaY * LINE_PX : deltaMode === 2 ? deltaY * pageHeight : deltaY;
  const k = ctrlKey ? 0.01 : 0.0015;
  // Clamp so one huge event cannot jump more than 2x either way.
  return Math.exp(Math.max(-0.7, Math.min(0.7, -px * k)));
}

/** CSS transform for the world layer. */
export const worldTransform = (v: View) => `translate(${v.x}px, ${v.y}px) scale(${v.zoom})`;

/** Dot-grid spacing in screen px for the board background: 24 world px, doubled until it is at least 12 px apart. */
export function gridStep(zoom: number): number {
  let s = 24 * zoom;
  while (s < 12) s *= 2;
  while (s > 96) s /= 2;
  return s;
}
