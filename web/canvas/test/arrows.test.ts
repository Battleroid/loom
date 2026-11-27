// M7: edge routing, curves, snapping, theme palettes, edge culling and the store's edge operations.
import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as Y from "yjs";
import {
  bezierAt,
  chooseSides,
  distanceToPath,
  GAP,
  headData,
  midpoint,
  pathBounds,
  pathData,
  routeEdge,
  routeToPoint,
  sideNormal,
  sidePoint,
  sketchData,
  tangentAt,
  type Box,
} from "../src/geom/edges.ts";
import { snapMove, snapResize, snapTargets } from "../src/geom/snap.ts";
import { boardTheme, EDGE_COLORS, edgeColor, PAPER_NAMES, THEMES, themePattern } from "../src/render/themes.ts";
import { EdgeCache, visibleEdges } from "../src/render/Edges.tsx";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { UIState } from "../src/store/ui.ts";
import { createNodeJSON, registerFallback, registerNode } from "../src/nodes/registry.ts";

registerNode("note", { Component: () => null, defaults: () => ({ w: 220, h: 180, text: "" }), minSize: { w: 80, h: 60 }, editable: true });
registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const close = (a: number, b: number, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${a} ≈ ${b}`);
const A: Box = { x: 0, y: 0, w: 200, h: 100, rot: 0 };
const right: Box = { x: 500, y: 0, w: 200, h: 100, rot: 0 };
const below: Box = { x: 0, y: 400, w: 200, h: 100, rot: 0 };

// ---- anchors ---------------------------------------------------------------------------------------

test("auto anchors pick the facing sides", () => {
  assert.deepEqual(chooseSides(A, right), ["e", "w"]);
  assert.deepEqual(chooseSides(right, A), ["w", "e"]);
  assert.deepEqual(chooseSides(A, below), ["s", "n"]);
  // Diagonal, mostly to the right: east to west.
  assert.deepEqual(chooseSides(A, { x: 600, y: 160, w: 200, h: 100 }), ["e", "w"]);
});

test("anchors turn with the node's rotation", () => {
  // Rotated 90° clockwise, the box's north side faces east.
  const n = sideNormal({ ...A, rot: 90 }, "n");
  close(n.x, 1);
  close(n.y, 0);
  assert.deepEqual(chooseSides({ ...A, rot: 90 }, right), ["n", "w"]);
  // -90°: its south side faces east.
  assert.deepEqual(chooseSides({ ...A, rot: -90 }, right), ["s", "w"]);
  // The anchor point is the rotated side midpoint (centre (100, 50), half height 50, pushed east).
  const p = sidePoint({ ...A, rot: 90 }, "n");
  close(p.x, 150);
  close(p.y, 50);
});

test("explicit anchors stay where they were set", () => {
  assert.deepEqual(chooseSides(A, right, "n", "auto"), ["n", "w"]);
  assert.deepEqual(chooseSides(A, right, "s", "s"), ["s", "s"]);
  const r = routeEdge(A, right, "n", "s");
  assert.equal(r.fromSide, "n");
  assert.equal(r.toSide, "s");
  close(r.p0.x, 100);
  close(r.p0.y, -GAP);
});

test("overlapping boxes still get a pair of sides", () => {
  const [a, b] = chooseSides(A, { x: 20, y: 10, w: 100, h: 50 });
  assert.ok(a && b);
});

// ---- curves --------------------------------------------------------------------------------------

test("a curve leaves and enters along the side normals, a gap off the paper", () => {
  const e = routeEdge(A, right, "auto", "auto", {});
  assert.equal(e.straight, false);
  close(e.p0.x, 200 + GAP);
  close(e.p0.y, 50);
  close(e.p3.x, 500 - GAP);
  // Handles point out of each side: east from A, west into the target.
  assert.ok(e.p1.x > e.p0.x && Math.abs(e.p1.y - e.p0.y) < 1e-9);
  assert.ok(e.p2.x < e.p3.x && Math.abs(e.p2.y - e.p3.y) < 1e-9);
  // Slightly unequal handles: the bend leans like a hand-drawn stroke.
  assert.ok(Math.abs(e.p1.x - e.p0.x - (e.p3.x - e.p2.x)) > 1);
  const t0 = tangentAt(e, 0);
  close(t0.x, 1);
  const t1 = tangentAt(e, 1);
  close(t1.x, 1);
});

test("midpoints: the curve at t = 0.5 and the chord middle for straight edges", () => {
  const e = routeEdge(A, below, "auto", "auto", {});
  const m = midpoint(e);
  const b = bezierAt(e, 0.5);
  close(m.x, b.x);
  close(m.y, b.y);
  close(m.x, 100); // symmetric pair of vertical sides: the middle is on the centre line
  const s = routeEdge(A, right, "auto", "auto", { curve: false });
  assert.equal(s.straight, true);
  const sm = midpoint(s);
  close(sm.x, (s.p0.x + s.p3.x) / 2);
  close(sm.y, 50);
  assert.match(pathData(s, false), /^M[\d. -]+L[\d. -]+$/);
  assert.match(pathData(e, true), /^M.+C.+$/);
});

test("bounds contain the curve and hit testing measures distance to it", () => {
  const e = routeEdge(A, { x: 600, y: 300, w: 160, h: 120 }, "auto", "auto", {});
  const b = pathBounds(e);
  for (let i = 0; i <= 20; i++) {
    const p = bezierAt(e, i / 20);
    assert.ok(p.x >= b.x - 1e-9 && p.x <= b.x + b.w + 1e-9 && p.y >= b.y - 1e-9 && p.y <= b.y + b.h + 1e-9);
  }
  assert.ok(distanceToPath(e, bezierAt(e, 0.37)) < 0.5);
  assert.ok(distanceToPath(e, { x: e.p0.x, y: e.p0.y - 40 }) > 30);
});

test("an arrowhead ends on the anchor and the line stops inside it", () => {
  const e = routeEdge(A, right, "auto", "auto", { curve: false });
  assert.ok(headData(e).startsWith(`M${e.p3.x} ${e.p3.y}`));
  const d = pathData(e, true);
  const end = d.split("L")[1].split(" ").map(Number);
  assert.ok(end[0] < e.p3.x);
});

test("sketch jitter is deterministic per edge id", () => {
  const e = routeEdge(A, right, "auto", "auto", {});
  assert.equal(sketchData(e, "edge-aaaa", true), sketchData(e, "edge-aaaa", true));
  assert.notEqual(sketchData(e, "edge-aaaa", true), sketchData(e, "edge-bbbb", true));
});

test("a wire to a free point leaves from the side facing it", () => {
  const w = routeToPoint(A, "auto", { x: 100, y: 600 });
  assert.equal(w.fromSide, "s");
  close(w.p3.y, 600);
});

// ---- snapping ------------------------------------------------------------------------------------

test("moves snap edges and centres within the tolerance, with guides", () => {
  const t = snapTargets([{ x: 300, y: 0, w: 100, h: 80 }]);
  // Left edge 4 px off the target's left edge: snaps by +4.
  const r = snapMove({ x: 296, y: 200, w: 100, h: 50 }, t, 6);
  close(r.dx, 4);
  close(r.dy, 0);
  assert.equal(r.guides.length >= 1, true);
  const g = r.guides.find((x) => x.axis === "x")!;
  close(g.at, 300);
  assert.ok(g.from <= 0 && g.to >= 250); // from the target down to the moved box
  // Centre lines: box centre x 352 vs target centre 350.
  const c = snapMove({ x: 302 - 0, y: 500, w: 100, h: 20 }, t, 6);
  close(c.dx, -2);
  // Out of tolerance: nothing.
  const none = snapMove({ x: 330, y: 500, w: 10, h: 20 }, t, 6);
  assert.equal(none.dx, 0);
  assert.equal(none.guides.length, 0);
});

test("the nearest candidate wins, and the grid applies only without an object snap", () => {
  const t = snapTargets([
    { x: 100, y: 0, w: 10, h: 10 },
    { x: 103, y: 0, w: 10, h: 10 },
  ]);
  close(snapMove({ x: 104.5, y: 50, w: 50, h: 50 }, t, 6).dx, 0.5); // left edge to 105, not 103
  const empty = snapTargets([]);
  const g = snapMove({ x: 50, y: 70, w: 30, h: 30 }, empty, 6, 24);
  close(g.dx, -2); // 48
  close(g.dy, 2); // 72
  assert.equal(g.guides.length, 0);
});

test("resizes snap only the edges that move and respect the minimum size", () => {
  const t = snapTargets([{ x: 400, y: 0, w: 50, h: 300 }]);
  const r = snapResize({ x: 100, y: 100, w: 297, h: 100 }, "max", null, t, 6);
  close(r.box.w, 300);
  close(r.box.x, 100);
  const l = snapResize({ x: 403, y: 100, w: 100, h: 100 }, "min", null, t, 6);
  close(l.box.x, 400);
  close(l.box.w, 103);
  // A snap that would shrink below min is refused.
  const m = snapResize({ x: 396, y: 0, w: 5, h: 5 }, "min", null, snapTargets([{ x: 400, y: 0, w: 1, h: 1 }]), 6, 0, { w: 4, h: 4 });
  close(m.box.x, 396);
});

// ---- themes ----------------------------------------------------------------------------------------

test("theme names: unknown values fall back to paper; colour names fall back to ink", () => {
  assert.equal(boardTheme("riso"), "riso");
  assert.equal(boardTheme("neon"), "paper");
  assert.equal(boardTheme(undefined), "paper");
  assert.equal(edgeColor("red"), "red");
  assert.equal(edgeColor("#ff0000"), "ink");
  assert.equal(themePattern("blueprint", "dots"), "grid");
  assert.equal(themePattern("paper", "dots"), "dots");
  assert.equal(themePattern("darkroom", "paper"), "plain");
  assert.equal(themePattern("riso", "slate"), "dots");
});

const here = path.dirname(fileURLToPath(import.meta.url));
const findCss = () => {
  for (let d = here; ; d = path.dirname(d)) {
    const f = path.join(d, "src/styles/canvas.css");
    if (fs.existsSync(f)) return fs.readFileSync(f, "utf8");
    const g = path.join(d, "web/canvas/src/styles/canvas.css");
    if (fs.existsSync(g)) return fs.readFileSync(g, "utf8");
    if (path.dirname(d) === d) throw new Error("canvas.css not found");
  }
};

test("every theme maps every note colour name and edge ink name in canvas.css", async () => {
  const css = findCss();
  const { NOTE_COLORS } = await import("../src/nodes/note.tsx").catch(() => ({ NOTE_COLORS: PAPER_NAMES }));
  assert.deepEqual([...NOTE_COLORS], [...PAPER_NAMES]);
  for (const t of THEMES) {
    // The block that opens with this theme's selector, up to its closing brace.
    const sel = t.id === "paper" ? ".lc-board,\n.lc-themeswatch[data-theme-swatch=\"paper\"] {" : `.lc-themeswatch[data-theme-swatch="${t.id}"] {`;
    const at = css.indexOf(sel);
    assert.ok(at >= 0, `theme block for ${t.id}`);
    const block = css.slice(at, css.indexOf("}", at));
    for (const n of PAPER_NAMES) assert.match(block, new RegExp(`--lc-paper-${n}:`), `${t.id} paper ${n}`);
    for (const n of EDGE_COLORS) assert.match(block, new RegExp(`--lc-ink-${n}:`), `${t.id} ink ${n}`);
    if (t.id !== "paper") assert.match(block, /--lc-ground:/, `${t.id} ground`);
  }
  // Each note colour class reads its theme variable.
  for (const n of PAPER_NAMES) assert.ok(css.includes(`.lc-paper--${n} { --lc-paper: var(--lc-paper-${n}); }`), `class for ${n}`);
});

// ---- store and culling ---------------------------------------------------------------------------

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = () => {
  const doc = new Y.Doc();
  const store = new BoardStore(doc, new Session("board1", "Board", "editor", user));
  return { doc, store };
};

test("edges: add, no self-loops, reattach, style, and deleting a node removes its edges in one transaction", () => {
  const { doc, store } = mk();
  const a = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const b = store.addNode(createNodeJSON("note", 600, 0, 2, "u1"))!;
  const c = store.addNode(createNodeJSON("note", 0, 600, 3, "u1"))!;
  assert.equal(store.addEdge({ node: a, anchor: "auto" }, { node: a, anchor: "auto" }), null);
  const e = store.addEdge({ node: a, anchor: "auto" }, { node: b, anchor: "auto" }, {}, "hello")!;
  assert.ok(e);
  assert.equal(store.edgeRecords.get(e)!.label!.toString(), "hello");
  assert.ok(store.edgesByNode.get(a)!.has(e));
  assert.equal(store.setEdgeEnd(e, "to", { node: a, anchor: "auto" }), false); // onto its own other end
  assert.ok(store.setEdgeEnd(e, "to", { node: c, anchor: "n" }));
  assert.deepEqual(store.edgeRecords.get(e)!.to, { node: c, anchor: "n" });
  assert.ok(!store.edgesByNode.has(b));
  store.setEdgeStyle([e], { color: "red", dash: true });
  store.setEdgeStyle([e], { color: undefined });
  assert.deepEqual(store.edgeRecords.get(e)!.style, { dash: true });
  let txns = 0;
  doc.on("afterTransaction", () => txns++);
  store.deleteNodes([c]);
  assert.equal(txns, 1);
  assert.equal(store.edgeRecords.size, 0);
  assert.equal(store.edges.size, 0);
});

test("undo covers each edge operation as its own step", () => {
  const { store } = mk();
  const a = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const b = store.addNode(createNodeJSON("note", 600, 0, 2, "u1"))!;
  let e: string | null = null;
  store.action(() => (e = store.addEdge({ node: a, anchor: "auto" }, { node: b, anchor: "auto" })));
  store.action(() => store.setEdgeStyle([e!], { head: "none" }));
  store.action(() => store.reverseEdge(e!));
  assert.equal(store.edgeRecords.get(e!)!.from.node, b);
  store.undoLast();
  assert.equal(store.edgeRecords.get(e!)!.from.node, a);
  store.undoLast();
  assert.deepEqual(store.edgeRecords.get(e!)!.style, {});
  store.action(() => store.deleteEdges([e!]));
  assert.equal(store.edgeRecords.size, 0);
  store.undoLast();
  assert.equal(store.edgeRecords.size, 1);
  store.undoLast(); // the add itself
  assert.equal(store.edgeRecords.size, 0);
  assert.equal(store.records.size, 2);
  // A note made by dropping an edge on empty board is one step with its edge.
  const made = store.addNodeWithEdge({ node: a, anchor: "auto" }, createNodeJSON("note", 0, 800, 3, "u1"));
  store.stopCapturing();
  assert.ok(made);
  assert.equal(store.records.size, 3);
  store.undoLast();
  assert.equal(store.records.size, 2);
  assert.equal(store.edgeRecords.size, 0);
});

test("edge culling keeps edges whose bounds meet the view, plus the selected one, and follows drag geometry", () => {
  const { store } = mk();
  const ui = new UIState();
  ui.size.set({ w: 1000, h: 800 });
  const ids = store.addNodes([createNodeJSON("note", 100, 100, 1, "u1"), createNodeJSON("note", 600, 100, 2, "u1"), createNodeJSON("note", 20000, 0, 3, "u1"), createNodeJSON("note", 20600, 0, 4, "u1")]);
  const near = store.addEdge({ node: ids[0], anchor: "auto" }, { node: ids[1], anchor: "auto" })!;
  const far = store.addEdge({ node: ids[2], anchor: "auto" }, { node: ids[3], anchor: "auto" })!;
  const cache = new EdgeCache();
  const view = { x: 0, y: 0, w: 1000, h: 800 };
  assert.deepEqual(visibleEdges(store, ui, cache, view).map((e) => e.rec.id), [near]);
  ui.selectEdge(far);
  assert.deepEqual(visibleEdges(store, ui, cache, view).map((e) => e.rec.id).sort(), [near, far].sort());
  ui.selectEdge(null);
  // Cached entries are reused while nothing they depend on changes.
  const first = visibleEdges(store, ui, cache, view)[0];
  assert.equal(visibleEdges(store, ui, cache, view)[0], first);
  // A drag preview moves the far pair on screen: its edge is routed from the preview, not the record.
  const r2 = store.records.get(ids[2])!;
  const r3 = store.records.get(ids[3])!;
  ui.drag.set(new Map([[ids[2], { x: 100, y: 500, w: r2.w, h: r2.h, rot: 0 }], [ids[3], { x: 700, y: 500, w: r3.w, h: r3.h, rot: 0 }]]));
  const vis = visibleEdges(store, ui, cache, view);
  assert.deepEqual(vis.map((e) => e.rec.id).sort(), [near, far].sort());
  assert.ok(vis.find((e) => e.rec.id === far)!.path.p0.x < 1000);
  // An edge whose node vanished (a concurrent delete) is skipped, not drawn.
  ui.drag.set(null);
  store.nodes.delete(ids[1]);
  assert.deepEqual(visibleEdges(store, ui, cache, view).map((e) => e.rec.id), []);
});
