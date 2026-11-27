import { test } from "node:test";
import assert from "node:assert/strict";
import { boxesIn, hitTest, type Box } from "../src/geom/hit.ts";
import { containsPoint, intersects } from "../src/geom/rect.ts";

const b = (id: string, x: number, y: number, w: number, h: number, z = 0): Box => ({ id, x, y, w, h, z });

test("hitTest picks the topmost box by z, then the later one", () => {
  const boxes = [b("a", 0, 0, 100, 100, 1), b("b", 50, 50, 100, 100, 3), b("c", 60, 60, 10, 10, 2)];
  assert.equal(hitTest({ x: 10, y: 10 }, boxes)?.id, "a");
  assert.equal(hitTest({ x: 65, y: 65 }, boxes)?.id, "b");
  assert.equal(hitTest({ x: 500, y: 500 }, boxes), null);
  const tie = [b("first", 0, 0, 10, 10, 5), b("second", 0, 0, 10, 10, 5)];
  assert.equal(hitTest({ x: 5, y: 5 }, tie)?.id, "second");
});

test("hitTest edges are inclusive and slop grows boxes", () => {
  const boxes = [b("a", 0, 0, 10, 10)];
  assert.equal(hitTest({ x: 10, y: 10 }, boxes)?.id, "a");
  assert.equal(hitTest({ x: 12, y: 5 }, boxes), null);
  assert.equal(hitTest({ x: 12, y: 5 }, boxes, 3)?.id, "a");
});

test("rect helpers and boxesIn", () => {
  assert.ok(containsPoint({ x: 0, y: 0, w: 1, h: 1 }, { x: 1, y: 0 }));
  assert.ok(intersects({ x: 0, y: 0, w: 10, h: 10 }, { x: 10, y: 10, w: 5, h: 5 }));
  assert.ok(!intersects({ x: 0, y: 0, w: 10, h: 10 }, { x: 10.01, y: 0, w: 5, h: 5 }));
  const boxes = [b("a", 0, 0, 10, 10), b("b", 100, 100, 10, 10), b("c", -50, 5, 60, 1)];
  assert.deepEqual(
    boxesIn({ x: -1, y: -1, w: 20, h: 20 }, boxes).map((x) => x.id),
    ["a", "c"],
  );
});
