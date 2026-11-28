import { test } from "node:test";
import assert from "node:assert/strict";
import { blockedOn, direction, distanceFade, edgePoint, glideStep, glideView, insetRect, layoutMarkers, markerLabel, overshoot, pointAngle, spread } from "../src/presence/offscreen.ts";

const size = { w: 800, h: 600 };
const near = (a: number, b: number, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${a} ≈ ${b}`);

test("insetRect shrinks the viewport and never inverts on a tiny one", () => {
  assert.deepEqual(insetRect(size, 20), { x: 20, y: 20, w: 760, h: 560 });
  const tiny = insetRect({ w: 30, h: 10 }, 20);
  assert.ok(tiny.w >= 0 && tiny.h >= 0);
  near(tiny.x + tiny.w / 2, 15);
  near(tiny.y + tiny.h / 2, 5);
});

test("edgePoint clips the centre-to-cursor ray to the inset rect", () => {
  const r = insetRect(size, 20);
  // Straight right: same height as the centre, on the right inset line.
  assert.deepEqual(edgePoint(size, r, { x: 5000, y: 300 }), { x: 780, y: 300, edge: "right" });
  // Straight up.
  assert.deepEqual(edgePoint(size, r, { x: 400, y: -900 }), { x: 400, y: 20, edge: "top" });
  // Down and to the left, steep enough to leave through the bottom: the point stays on the ray.
  const p = { x: 300, y: 2000 };
  const e = edgePoint(size, r, p);
  assert.equal(e.edge, "bottom");
  near(e.y, 580);
  const t = (e.y - 300) / (p.y - 300);
  near(e.x, 400 + (p.x - 400) * t);
  // Shallow: leaves through the left side.
  const l = edgePoint(size, r, { x: -3000, y: 900 });
  assert.equal(l.edge, "left");
  near(l.x, 20);
  assert.ok(l.y > 300 && l.y < 580);
  // An exact corner direction lands on the corner.
  const c = edgePoint(size, r, { x: 400 + 3800, y: 300 + 2800 });
  near(c.x, 780);
  near(c.y, 580);
});

test("pointAngle is clockwise from pointing right, and direction names it", () => {
  near(pointAngle({ x: 0, y: 0 }, { x: 10, y: 0 }), 0);
  near(pointAngle({ x: 0, y: 0 }, { x: 0, y: 10 }), 90); // screen y grows down
  near(pointAngle({ x: 0, y: 0 }, { x: -10, y: 0 }), 180);
  near(pointAngle({ x: 0, y: 0 }, { x: 0, y: -10 }), -90);
  assert.equal(direction(0), "off to the right");
  assert.equal(direction(-90), "up above");
  assert.equal(direction(90), "down below");
  assert.equal(direction(180), "off to the left");
  assert.equal(direction(-135), "off to the upper left");
  assert.equal(direction(30), "off to the lower right");
  assert.equal(markerLabel("Sam Okafor", 3), "Sam is off to the right — click to go there");
  assert.equal(markerLabel("Collaborator", 180), "Collaborator is off to the left — click to go there");
});

test("distance fades the marker, but never out", () => {
  assert.equal(overshoot(size, { x: 400, y: 300 }), 0);
  near(overshoot(size, { x: 1800, y: 300 }), 1);
  assert.equal(distanceFade(0), 1);
  assert.equal(distanceFade(0.8), 1); // the nearest markers are fully visible
  assert.ok(distanceFade(2) < 1 && distanceFade(2) > distanceFade(5));
  assert.equal(distanceFade(1e9), 0.7);
});

test("spread keeps neighbours apart, inside the edge, and out of blocked stretches", () => {
  assert.deepEqual(spread([100, 300], 0, 500, []), [100, 300]);
  // Two wishes on the same spot step apart by the gap, in order.
  const [a, b] = spread([200, 200], 0, 500, [], 30);
  assert.ok(Math.abs(a - b) >= 30);
  // Order along the edge is kept for different wishes.
  const [x, y] = spread([210, 200], 0, 500, [], 30);
  assert.ok(x > y);
  // Crowded against the end: still within bounds and apart.
  const ends = spread([495, 499, 500], 0, 500, [], 30);
  for (const p of ends) assert.ok(p >= 0 && p <= 500);
  const sorted = [...ends].sort((m, n) => m - n);
  assert.ok(sorted[1] - sorted[0] >= 30 - 1e-6 && sorted[2] - sorted[1] >= 30 - 1e-6);
  // A blocked stretch (the toolbar) pushes a marker to its nearer end.
  assert.deepEqual(spread([260], 0, 500, [[200, 400]]), [200]);
  assert.deepEqual(spread([350], 0, 500, [[200, 400]]), [400]);
  // Many markers on a short edge: they fall back to overlapping rather than leaving it.
  const many = spread([10, 10, 10, 10], 0, 40, [], 30);
  for (const p of many) assert.ok(p >= 0 && p <= 40);
});

test("blockedOn only counts chrome the edge line runs through", () => {
  const r = insetRect(size, 20);
  const toolbar = { x: 250, y: 520, w: 300, h: 56 }; // bottom centre
  const strip = { x: 600, y: 12, w: 140, h: 32 }; // top right
  assert.deepEqual(blockedOn("bottom", r, [toolbar, strip], 10), [[240, 560]]);
  assert.deepEqual(blockedOn("top", r, [toolbar, strip], 10), [[590, 750]]);
  assert.deepEqual(blockedOn("left", r, [toolbar, strip], 10), []);
});

test("layoutMarkers: edges, stacking, chrome, and arrows that point at the cursor after any nudge", () => {
  const toolbar = { x: 250, y: 520, w: 300, h: 56 };
  const items = [
    { p: { x: 5000, y: 300 } }, // right
    { p: { x: 5000, y: 310 } }, // right, nearly the same point
    { p: { x: 400, y: 3000 } }, // straight down, behind the toolbar
    { p: { x: -900, y: 200 } }, // left
  ];
  const out = layoutMarkers(size, items, [toolbar], 20, 30);
  assert.deepEqual(out.map((m) => m.edge), ["right", "right", "bottom", "left"]);
  assert.ok(Math.abs(out[0].y - out[1].y) >= 30, "stacked apart");
  assert.ok(out[0].y < out[1].y, "keeps their order");
  const bottom = out[2];
  assert.ok(bottom.x <= 250 - 20 || bottom.x >= 550 + 20, `slid clear of the toolbar: ${bottom.x}`);
  out.forEach((m, i) => near(m.angle, pointAngle(m, items[i].p)));
  // The marker beside the toolbar still points at the cursor straight below the centre.
  assert.ok(bottom.angle > 0 && bottom.angle < 180);
  for (const m of out) assert.ok(m.fade >= 0.7 && m.fade <= 1);
});

test("glideStep starts where we are and ends with the target centred at its zoom", () => {
  const a = { x: 0, y: 0, zoom: 1 };
  assert.deepEqual(glideStep(a, { x: 5000, y: -200 }, 2, size, 0), a);
  const end = glideStep(a, { x: 5000, y: -200 }, 2, size, 1);
  near(end.zoom, 2);
  near(5000 * end.zoom + end.x, 400);
  near(-200 * end.zoom + end.y, 300);
  const mid = glideStep(a, { x: 5000, y: -200 }, 4, size, 0.5);
  near(mid.zoom, 2, 1e-9); // geometric: halfway from 1 to 4 is 2
});

test("glideView reaches the target through a cell that ignores near-equal views, and yields to a pan", async () => {
  const { Signal } = await import("../src/store/signal.ts");
  const frames: ((t: number) => void)[] = [];
  const g = globalThis as { requestAnimationFrame?: unknown; cancelAnimationFrame?: unknown };
  g.requestAnimationFrame = (f: (t: number) => void) => frames.push(f);
  g.cancelAnimationFrame = () => {};
  const run = (until: number) => {
    for (let t = 0; frames.length && t <= until; t += 16) frames.shift()!(t);
  };
  try {
    const same = (a: { x: number; y: number; zoom: number }, b: { x: number; y: number; zoom: number }) => Math.abs(a.x - b.x) < 0.01 && Math.abs(a.y - b.y) < 0.01 && a.zoom === b.zoom;
    const view = new Signal({ x: 0, y: 0, zoom: 1 }, same);
    glideView(view, () => size, { x: 1000, y: 0 }, 1, false, 200);
    run(1000);
    near(view.get().x, 400 - 1000, 0.01);
    // A pan mid-glide wins.
    const v2 = new Signal({ x: 0, y: 0, zoom: 1 }, same);
    glideView(v2, () => size, { x: 1000, y: 0 }, 1, false, 200);
    run(48);
    v2.set({ x: 5, y: 5, zoom: 1 });
    run(1000);
    assert.deepEqual(v2.get(), { x: 5, y: 5, zoom: 1 });
  } finally {
    delete g.requestAnimationFrame;
    delete g.cancelAnimationFrame;
  }
});
