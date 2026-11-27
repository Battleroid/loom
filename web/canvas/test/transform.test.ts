import { test } from "node:test";
import assert from "node:assert/strict";
import {
  boundsOf,
  fitView,
  normDeg,
  pointInGeom,
  rectFrom,
  resizeGeom,
  rotateGeom,
  rotatedAABB,
  scaleGeom,
  snapAngle,
  toggleId,
  type Geom,
} from "../src/geom/transform.ts";
import { boxesIn, hitTest } from "../src/geom/hit.ts";
import { GridIndex } from "../src/geom/grid.ts";

const close = (a: number, b: number, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${a} ≈ ${b}`);
const closeGeom = (a: Geom, b: Geom, eps = 1e-6) => {
  for (const k of ["x", "y", "w", "h", "rot"] as const) close(a[k], b[k], eps);
};
const box: Geom = { x: 0, y: 0, w: 200, h: 100, rot: 0 };

test("selection math: toggle and marquee rect", () => {
  assert.deepEqual([...toggleId(new Set(["a", "b"]), "a")], ["b"]);
  assert.deepEqual([...toggleId(new Set(["a"]), "c")].sort(), ["a", "c"]);
  assert.deepEqual(rectFrom({ x: 50, y: 80 }, { x: 10, y: 20 }), { x: 10, y: 20, w: 40, h: 60 });
  const boxes = [
    { id: "a", x: 0, y: 0, w: 10, h: 10, z: 1 },
    { id: "b", x: 100, y: 100, w: 10, h: 10, z: 1 },
  ];
  assert.deepEqual(
    boxesIn(rectFrom({ x: -5, y: -5 }, { x: 20, y: 20 }), boxes).map((b) => b.id),
    ["a"],
  );
});

test("rotated AABB: 0, 90 and 45 degrees", () => {
  assert.deepEqual(rotatedAABB(box), { x: 0, y: 0, w: 200, h: 100 });
  const r90 = rotatedAABB({ ...box, rot: 90 });
  close(r90.x, 50);
  close(r90.y, -50);
  close(r90.w, 100);
  close(r90.h, 200);
  const r45 = rotatedAABB({ x: 0, y: 0, w: 100, h: 100, rot: 45 });
  close(r45.w, 100 * Math.SQRT2);
  close(r45.x, 50 - 50 * Math.SQRT2);
  assert.deepEqual(rotatedAABB({ ...box, rot: 180 }), { x: 0, y: 0, w: 200, h: 100 });
});

test("rotated hit testing and the index use the rotated shape", () => {
  const thin = { id: "t", x: 0, y: 45, w: 100, h: 10, z: 1, rot: 90 };
  // Upright after the 90° turn: covers x 45..55, y 0..100.
  assert.equal(hitTest({ x: 50, y: 5 }, [thin])?.id, "t");
  assert.equal(hitTest({ x: 5, y: 50 }, [thin]), null);
  assert.ok(pointInGeom({ x: 50, y: 95 }, thin));
  const idx = new GridIndex(64);
  idx.upsert("t", rotatedAABB(thin));
  assert.ok(idx.query({ x: 49, y: 0, w: 2, h: 2 }).has("t"));
  assert.ok(!idx.query({ x: 0, y: 49, w: 2, h: 2 }).has("t"));
  assert.deepEqual(
    boxesIn({ x: 48, y: 90, w: 4, h: 4 }, [thin]).map((b) => b.id),
    ["t"],
  );
});

test("resize from a corner keeps the opposite corner", () => {
  const g = resizeGeom(box, "se", { x: 260, y: 140 });
  closeGeom(g, { x: 0, y: 0, w: 260, h: 140, rot: 0 });
  const nw = resizeGeom(box, "nw", { x: -40, y: -20 });
  closeGeom(nw, { x: -40, y: -20, w: 240, h: 120, rot: 0 });
  const e = resizeGeom(box, "e", { x: 300, y: 999 });
  closeGeom(e, { x: 0, y: 0, w: 300, h: 100, rot: 0 });
});

test("resize respects min size and never flips", () => {
  const g = resizeGeom(box, "se", { x: -500, y: -500 }, { min: { w: 80, h: 60 } });
  closeGeom(g, { x: 0, y: 0, w: 80, h: 60, rot: 0 });
  const nw = resizeGeom(box, "nw", { x: 900, y: 900 }, { min: { w: 80, h: 60 } });
  closeGeom(nw, { x: 120, y: 40, w: 80, h: 60, rot: 0 });
});

test("resize with aspect lock", () => {
  const g = resizeGeom(box, "se", { x: 400, y: 120 }, { keepAspect: true });
  close(g.w / g.h, 2);
  close(g.w, 400);
  close(g.x, 0);
  close(g.y, 0);
  const edge = resizeGeom(box, "e", { x: 300, y: 50 }, { keepAspect: true });
  close(edge.w, 300);
  close(edge.h, 150);
  close(edge.y, -25); // grows evenly up and down
  const small = resizeGeom(box, "se", { x: 0, y: 0 }, { keepAspect: true, min: { w: 80, h: 60 } });
  close(small.w, 120);
  close(small.h, 60);
});

test("resize from the centre", () => {
  const g = resizeGeom(box, "se", { x: 250, y: 125 }, { fromCenter: true });
  closeGeom(g, { x: -50, y: -25, w: 300, h: 150, rot: 0 });
  const w = resizeGeom(box, "w", { x: -20, y: 0 }, { fromCenter: true });
  closeGeom(w, { x: -20, y: 0, w: 240, h: 100, rot: 0 });
});

test("resize of a rotated box works in its own frame and keeps the anchor corner fixed", () => {
  const r: Geom = { x: 0, y: 0, w: 200, h: 100, rot: 90 };
  // On screen the 90° box's local +x points down; its "e" edge is the bottom edge, at y = 150.
  const g = resizeGeom(r, "e", { x: 100, y: 200 });
  close(g.w, 250);
  close(g.h, 100);
  close(g.rot, 90);
  // The opposite (local w) edge stays at screen y = -50.
  const top = rotatedAABB(g).y;
  close(top, -50);
  // A rotated corner drag: the opposite corner stays where it was in world space.
  const r30: Geom = { x: 10, y: 20, w: 120, h: 80, rot: 30 };
  const corner = (g: Geom, sx: number, sy: number) => {
    const c = { x: g.x + g.w / 2, y: g.y + g.h / 2 };
    const a = (g.rot * Math.PI) / 180;
    const lx = (sx * g.w) / 2;
    const ly = (sy * g.h) / 2;
    return { x: c.x + lx * Math.cos(a) - ly * Math.sin(a), y: c.y + lx * Math.sin(a) + ly * Math.cos(a) };
  };
  const before = corner(r30, -1, -1);
  const after = resizeGeom(r30, "se", { x: 200, y: 200 });
  const moved = corner(after, -1, -1);
  close(moved.x, before.x);
  close(moved.y, before.y);
});

test("group scale keeps relative placement and per-node minimums", () => {
  const a: Geom = { x: 0, y: 0, w: 100, h: 100, rot: 0 };
  const b: Geom = { x: 200, y: 0, w: 100, h: 100, rot: 0 };
  const from = boundsOf([a, b])!;
  const to = { x: 0, y: 0, w: 600, h: 200 };
  closeGeom(scaleGeom(a, from, to), { x: 0, y: 0, w: 200, h: 200, rot: 0 });
  closeGeom(scaleGeom(b, from, to), { x: 400, y: 0, w: 200, h: 200, rot: 0 });
  const tiny = scaleGeom(a, from, { x: 0, y: 0, w: 30, h: 10 }, { w: 40, h: 40 });
  close(tiny.w, 40);
  close(tiny.h, 40);
  // A 90° node stretched along x grows along its own y.
  const r = scaleGeom({ x: 0, y: 0, w: 100, h: 50, rot: 90 }, { x: 0, y: 0, w: 100, h: 100 }, { x: 0, y: 0, w: 200, h: 100 });
  close(r.w, 100);
  close(r.h, 100);
});

test("rotation, snapping and group rotate", () => {
  close(normDeg(370), 10);
  close(normDeg(-190), 170);
  close(normDeg(180), 180);
  close(snapAngle(22), 15);
  close(snapAngle(23), 30);
  close(snapAngle(-7), 0);
  const g = rotateGeom({ x: 100, y: -10, w: 20, h: 20, rot: 0 }, { x: 0, y: 0 }, 90);
  close(g.x + g.w / 2, 0);
  close(g.y + g.h / 2, 110);
  close(g.rot, 90);
});

test("fitView centres the bounds within padding and caps the zoom", () => {
  const v = fitView({ x: 0, y: 0, w: 1000, h: 500 }, 1200, 800, 100, 1);
  close(v.zoom, 1);
  const v2 = fitView({ x: 0, y: 0, w: 4000, h: 1000 }, 1200, 800, 100, 1);
  close(v2.zoom, 0.25);
  close(v2.x + 2000 * v2.zoom, 600);
  close(v2.y + 500 * v2.zoom, 400);
});
