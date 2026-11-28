import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { UIState } from "../src/store/ui.ts";
import { createNodeJSON, registerFallback, registerNode } from "../src/nodes/registry.ts";
import { rotateSelection, selectionAngle, setSelectionRotation } from "../src/interact/rotate.ts";
import { centerOf } from "../src/geom/transform.ts";

registerNode("note", { Component: () => null, defaults: () => ({ w: 220, h: 180, text: "" }), minSize: { w: 80, h: 60 }, editable: true });
registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = (role: "editor" | "viewer" = "editor") => {
  const store = new BoardStore(new Y.Doc(), new Session("board1", "Board", role, user));
  return { store, ui: new UIState() };
};

test("one node turns about its own centre, one undo step per call", () => {
  const c = mk();
  const id = c.store.addNode(createNodeJSON("note", 100, 100, 1, "u1"))!;
  const before = { ...c.store.records.get(id)! };
  c.ui.select([id]);
  assert.ok(rotateSelection(c, 15));
  assert.ok(rotateSelection(c, 15));
  const r = c.store.records.get(id)!;
  assert.equal(r.rot, 30);
  assert.equal(r.x, before.x);
  assert.equal(r.y, before.y);
  assert.equal(selectionAngle([r]), 30);
  c.store.undoLast();
  assert.equal(c.store.records.get(id)!.rot, 15);
});

test("a group turns about the centre of its bounds; reset straightens each in place", () => {
  const c = mk();
  const a = c.store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const b = c.store.addNode(createNodeJSON("note", 400, 0, 2, "u1"))!;
  c.ui.select([a, b]);
  rotateSelection(c, 90);
  const ra = c.store.records.get(a)!;
  const rb = c.store.records.get(b)!;
  assert.equal(ra.rot, 90);
  assert.equal(rb.rot, 90);
  // Side by side on x before, stacked on y after (about the group centre at x = 200).
  assert.ok(Math.abs(centerOf(ra).x - 200) < 1e-6 && Math.abs(centerOf(rb).x - 200) < 1e-6);
  assert.ok(centerOf(rb).y > centerOf(ra).y + 300);
  c.store.setGeometry(new Map([[a, { rot: 10 }]]));
  assert.equal(selectionAngle([c.store.records.get(a)!, c.store.records.get(b)!]), null);
  const cb = centerOf(c.store.records.get(b)!);
  setSelectionRotation(c, 0);
  assert.equal(c.store.records.get(a)!.rot, 0);
  assert.equal(c.store.records.get(b)!.rot, 0);
  assert.deepEqual(centerOf(c.store.records.get(b)!), cb);
});

test("angles wrap into (-180, 180] so the doc never clamps them", () => {
  const c = mk();
  const id = c.store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  c.ui.select([id]);
  for (let i = 0; i < 13; i++) rotateSelection(c, 15); // 195°
  assert.equal(c.store.records.get(id)!.rot, -165);
});

test("nothing turns when a selected node is locked, or for a viewer", () => {
  const c = mk();
  const a = c.store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const b = c.store.addNode(createNodeJSON("note", 400, 0, 2, "u1"))!;
  c.store.setLocked([b], true);
  c.ui.select([a, b]);
  assert.equal(rotateSelection(c, 15), false);
  assert.equal(setSelectionRotation(c, 45), false);
  assert.equal(c.store.records.get(a)!.rot, 0);

  const v = mk("viewer");
  v.ui.select([a]);
  assert.equal(rotateSelection(v, 15), false);
});
