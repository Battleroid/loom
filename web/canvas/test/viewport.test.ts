import { test } from "node:test";
import assert from "node:assert/strict";
import {
  MAX_ZOOM,
  MIN_ZOOM,
  centerOn,
  clampZoom,
  gridStep,
  panBy,
  screenToWorld,
  visibleWorldRect,
  wheelZoomFactor,
  worldToScreen,
  worldTransform,
  zoomAt,
  type View,
} from "../src/geom/viewport.ts";

const close = (a: number, b: number, eps = 1e-9) => assert.ok(Math.abs(a - b) < eps, `${a} != ${b}`);

test("screen <-> world round trip", () => {
  const v: View = { x: 120, y: -40, zoom: 2.5 };
  for (const p of [{ x: 0, y: 0 }, { x: 13.5, y: -900 }, { x: 1e5, y: 3 }]) {
    const w = screenToWorld(v, worldToScreen(v, p));
    close(w.x, p.x);
    close(w.y, p.y);
  }
  assert.deepEqual(worldToScreen({ x: 10, y: 20, zoom: 2 }, { x: 5, y: 5 }), { x: 20, y: 30 });
});

test("zoomAt keeps the world point under the cursor fixed", () => {
  const v: View = { x: 37, y: 91, zoom: 0.8 };
  const s = { x: 400, y: 250 };
  const before = screenToWorld(v, s);
  for (const z of [0.1, 1, 3.3, 7.9]) {
    const n = zoomAt(v, s, z);
    close(n.zoom, z);
    const after = screenToWorld(n, s);
    close(after.x, before.x, 1e-7);
    close(after.y, before.y, 1e-7);
  }
});

test("zoom clamps to 0.05..8 and still pivots on the cursor", () => {
  assert.equal(clampZoom(0.001), MIN_ZOOM);
  assert.equal(clampZoom(100), MAX_ZOOM);
  assert.equal(clampZoom(NaN), 1);
  assert.equal(zoomAt({ x: 0, y: 0, zoom: 1 }, { x: 0, y: 0 }, 50).zoom, 8);
  assert.equal(zoomAt({ x: 0, y: 0, zoom: 1 }, { x: 0, y: 0 }, 0).zoom, 0.05);
  const v0: View = { x: 10, y: 10, zoom: 4 };
  const w = screenToWorld(v0, { x: 300, y: 200 });
  const v = zoomAt(v0, { x: 300, y: 200 }, 1000);
  close(screenToWorld(v, { x: 300, y: 200 }).x, w.x);
  close(screenToWorld(v, { x: 300, y: 200 }).y, w.y);
});

test("wheel factor: down zooms out, up zooms in, pinch is steeper, big deltas are capped", () => {
  assert.ok(wheelZoomFactor(100, 0, false) < 1);
  assert.ok(wheelZoomFactor(-100, 0, false) > 1);
  assert.ok(wheelZoomFactor(-10, 0, true) > wheelZoomFactor(-10, 0, false));
  close(wheelZoomFactor(3, 1, false), wheelZoomFactor(48, 0, false)); // lines -> px
  close(wheelZoomFactor(1, 2, false, 500), wheelZoomFactor(500, 0, false)); // pages -> px
  assert.ok(wheelZoomFactor(-1e6, 0, true) <= Math.exp(0.7) + 1e-12);
  close(wheelZoomFactor(-40, 0, true) * wheelZoomFactor(40, 0, true), 1);
});

test("visible rect, pan, centre and transform", () => {
  const v: View = { x: -100, y: 50, zoom: 2 };
  assert.deepEqual(visibleWorldRect(v, 800, 600), { x: 50, y: -25, w: 400, h: 300 });
  assert.deepEqual(visibleWorldRect(v, 800, 600, 100), { x: 0, y: -75, w: 500, h: 400 });
  assert.deepEqual(panBy(v, 5, -5), { x: -95, y: 45, zoom: 2 });
  const c = centerOn({ x: 10, y: 20 }, 800, 600, 1);
  assert.deepEqual(worldToScreen(c, { x: 10, y: 20 }), { x: 400, y: 300 });
  assert.equal(worldTransform({ x: 1.5, y: -2, zoom: 0.5 }), "translate(1.5px, -2px) scale(0.5)");
});

test("grid step stays between 12 and 96 screen px", () => {
  for (let z = MIN_ZOOM; z <= MAX_ZOOM; z *= 1.13) {
    const s = gridStep(z);
    assert.ok(s >= 12 && s <= 96, `zoom ${z}: ${s}`);
  }
  assert.equal(gridStep(1), 24);
});
