import { test } from "node:test";
import assert from "node:assert/strict";
import { GridIndex } from "../src/geom/grid.ts";
import { intersects, type Rect } from "../src/geom/rect.ts";

const sorted = (s: Set<string>) => [...s].sort();

test("query returns overlapping entries only", () => {
  const g = new GridIndex(100);
  g.upsert("a", { x: 0, y: 0, w: 50, h: 50 });
  g.upsert("b", { x: 150, y: 150, w: 300, h: 20 }); // spans several cells
  g.upsert("c", { x: -250, y: -250, w: 10, h: 10 }); // negative cells
  assert.equal(g.size, 3);
  assert.deepEqual(sorted(g.query({ x: 0, y: 0, w: 10, h: 10 })), ["a"]);
  assert.deepEqual(sorted(g.query({ x: 400, y: 160, w: 1, h: 1 })), ["b"]);
  assert.deepEqual(sorted(g.query({ x: -300, y: -300, w: 60, h: 60 })), ["c"]);
  assert.deepEqual(sorted(g.query({ x: 60, y: 60, w: 30, h: 30 })), []); // same cell as a, no overlap
});

test("upsert moves, remove forgets, clear empties", () => {
  const g = new GridIndex(100);
  g.upsert("a", { x: 0, y: 0, w: 10, h: 10 });
  g.upsert("a", { x: 1000, y: 1000, w: 10, h: 10 });
  assert.equal(g.size, 1);
  assert.deepEqual(sorted(g.query({ x: 0, y: 0, w: 20, h: 20 })), []);
  assert.deepEqual(sorted(g.query({ x: 995, y: 995, w: 20, h: 20 })), ["a"]);
  g.upsert("a", { x: 1002, y: 1002, w: 10, h: 10 }); // same cells, new rect
  assert.deepEqual(sorted(g.query({ x: 1011, y: 1011, w: 1, h: 1 })), ["a"]);
  g.remove("a");
  g.remove("missing");
  assert.equal(g.size, 0);
  assert.deepEqual(sorted(g.query({ x: 995, y: 995, w: 20, h: 20 })), []);
  g.upsert("b", { x: 0, y: 0, w: 1, h: 1 });
  g.clear();
  assert.equal(g.size, 0);
});

test("matches a brute-force scan on random data, including huge queries", () => {
  let seed = 7;
  const rnd = () => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff;
  const g = new GridIndex(256);
  const all = new Map<string, Rect>();
  for (let i = 0; i < 500; i++) {
    const r = { x: rnd() * 20000 - 10000, y: rnd() * 20000 - 10000, w: rnd() * 800 + 1, h: rnd() * 800 + 1 };
    all.set("n" + i, r);
    g.upsert("n" + i, r);
  }
  for (let i = 0; i < 100; i++) {
    const r = all.get("n" + i)!;
    const moved = { ...r, x: r.x + rnd() * 2000 - 1000 };
    all.set("n" + i, moved);
    g.upsert("n" + i, moved);
  }
  for (let i = 0; i < 20; i++) {
    all.delete("n" + (200 + i));
    g.remove("n" + (200 + i));
  }
  for (let q = 0; q < 60; q++) {
    const big = q % 10 === 0;
    const r = { x: rnd() * 20000 - 10000, y: rnd() * 20000 - 10000, w: big ? 1e6 : rnd() * 3000, h: big ? 1e6 : rnd() * 3000 };
    const want = [...all].filter(([, b]) => intersects(r, b)).map(([id]) => id).sort();
    assert.deepEqual(sorted(g.query(r)), want);
  }
});
