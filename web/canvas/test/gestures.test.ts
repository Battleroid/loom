import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { BoardStore, CAPTURE_MS } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { UIState } from "../src/store/ui.ts";
import { createNodeJSON, registerFallback, registerNode } from "../src/nodes/registry.ts";
import { duplicateSelection, nudgeSelection, toggleLock } from "../src/store/actions.ts";
import { rotatedAABB } from "../src/geom/transform.ts";

registerNode("note", { Component: () => null, defaults: () => ({ w: 220, h: 180, text: "" }), minSize: { w: 80, h: 60 }, editable: true });
registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = () => {
  const doc = new Y.Doc();
  const store = new BoardStore(doc, new Session("board1", "Board", "editor", user));
  const ui = new UIState();
  return { doc, store, ui };
};
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

test("a gesture is one undo step even with a long pause in the middle", async () => {
  const { store } = mk();
  const id = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const x0 = store.records.get(id)!.x;
  store.beginGesture();
  store.setGeometry(new Map([[id, { x: x0 + 10 }]]));
  await wait(CAPTURE_MS + 150);
  store.setGeometry(new Map([[id, { x: x0 + 40, w: 300 }]]));
  store.endGesture();
  assert.equal(store.records.get(id)!.x, x0 + 40);
  store.undoLast();
  assert.equal(store.records.get(id)!.x, x0);
  assert.equal(store.records.get(id)!.w, 220);
  // The add is a separate, older step.
  assert.ok(store.records.has(id));
  store.undoLast();
  assert.ok(!store.records.has(id));
});

test("discrete actions never merge with each other", () => {
  const { store, ui } = mk();
  const id = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  ui.select([id]);
  const c = { store, ui };
  toggleLock(c);
  store.action(() => store.setStyle([id], { color: "mint" }));
  assert.equal(store.records.get(id)!.locked, true);
  store.undoLast();
  assert.equal(store.records.get(id)!.style.color, undefined);
  assert.equal(store.records.get(id)!.locked, true);
  store.undoLast();
  assert.equal(store.records.get(id)!.locked, false);
});

test("meta.bg changes are undoable and remote changes are not", () => {
  const { doc, store } = mk();
  store.setMeta("bg", "slate");
  assert.equal(store.getMeta("bg"), "slate");
  store.undoLast();
  assert.equal(store.getMeta("bg"), undefined);
  doc.transact(() => store.meta.set("bg", "grid"), "remote");
  store.undoLast();
  assert.equal(store.getMeta("bg"), "grid");
});

test("locked nodes are skipped by geometry writes and nudges", () => {
  const { store, ui } = mk();
  const a = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const b = store.addNode(createNodeJSON("note", 500, 0, 2, "u1"))!;
  store.setLocked([a], true);
  const ax = store.records.get(a)!.x;
  const bx = store.records.get(b)!.x;
  store.setGeometry(new Map([[a, { x: 999, rot: 45 }]]));
  assert.equal(store.records.get(a)!.x, ax);
  ui.select([a, b]);
  nudgeSelection({ store, ui }, 10, 0);
  assert.equal(store.records.get(a)!.x, ax);
  assert.equal(store.records.get(b)!.x, bx + 10);
});

test("rotation updates the index with the rotated AABB", () => {
  const { store } = mk();
  const id = store.addNode({ ...createNodeJSON("note", 0, 0, 1, "u1"), x: 0, y: 95, w: 200, h: 10 })!;
  assert.ok(!store.index.query({ x: 99, y: 10, w: 2, h: 2 }).has(id));
  store.setGeometry(new Map([[id, { rot: 90 }]]));
  const r = store.records.get(id)!;
  assert.deepEqual(rotatedAABB(r), rotatedAABB({ x: 0, y: 95, w: 200, h: 10, rot: 90 }));
  assert.ok(store.index.query({ x: 99, y: 10, w: 2, h: 2 }).has(id));
});

test("duplicate copies text and edges between the copies, offset 24 px, as one step", () => {
  const { store, ui } = mk();
  const a = store.addNode({ ...createNodeJSON("note", 0, 0, 1, "u1"), text: "alpha" })!;
  const b = store.addNode(createNodeJSON("note", 400, 0, 2, "u1"))!;
  // An edge from a to b.
  store.transact(() => {
    const m = new Y.Map<unknown>();
    m.set("from", { node: a, anchor: "auto" });
    m.set("to", { node: b, anchor: "auto" });
    m.set("style", {});
    m.set("label", new Y.Text("link"));
    store.edges.set("edge000001", m);
  });
  ui.select([a, b]);
  const ids = duplicateSelection({ store, ui });
  assert.equal(ids.length, 2);
  const copyA = store.records.get(ids[0])!;
  assert.equal(copyA.x, store.records.get(a)!.x + 24);
  assert.equal(store.nodeJSON(ids[0])!.text, "alpha");
  assert.equal(store.edges.size, 2);
  assert.deepEqual([...ui.selection.get()].sort(), [...ids].sort());
  store.undoLast();
  assert.equal(store.records.size, 2);
  assert.equal(store.edges.size, 1);
});

test("sendToBack puts the nodes under everything else", () => {
  const { store } = mk();
  const a = store.addNode(createNodeJSON("note", 0, 0, 5, "u1"))!;
  const b = store.addNode(createNodeJSON("note", 0, 0, 6, "u1"))!;
  const c = store.addNode(createNodeJSON("note", 0, 0, 7, "u1"))!;
  store.sendToBack([c, b]);
  const z = (id: string) => store.records.get(id)!.z;
  assert.ok(z(b) < z(a) && z(c) < z(a));
  assert.ok(z(b) < z(c)); // order kept among themselves
});

test("UIState.lod flips only across the threshold", () => {
  const ui = new UIState();
  const seen: string[] = [];
  ui.lod.subscribe((v) => seen.push(v));
  ui.view.set({ x: 0, y: 0, zoom: 0.5 });
  ui.view.set({ x: 0, y: 0, zoom: 0.3 });
  ui.view.set({ x: 10, y: 0, zoom: 0.2 });
  ui.view.set({ x: 0, y: 0, zoom: 1 });
  assert.deepEqual(seen, ["card", "full"]);
});
