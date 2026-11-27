import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import "../src/nodes/registry.ts";
import { BoardStore, LOCAL_ORIGIN } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { createNodeJSON, registerFallback, registerNode } from "../src/nodes/registry.ts";

// Register stand-ins (the real components need a DOM); the store only uses defaults and minSize.
registerNode("note", { Component: () => null, defaults: () => ({ w: 220, h: 180, text: "" }), minSize: { w: 80, h: 60 }, editable: true });
registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = (role: "editor" | "viewer" = "editor") => {
  const doc = new Y.Doc();
  const store = new BoardStore(doc, new Session("board1", "Board", role, user));
  return { doc, store };
};

test("add, move, delete keep records and the index in step", () => {
  const { store } = mk();
  const id = store.addNode(createNodeJSON("note", 100, 100, 1, "u1"))!;
  assert.ok(id);
  const r = store.records.get(id)!;
  assert.equal(r.type, "note");
  assert.equal(r.x, 100 - r.w / 2);
  assert.ok(store.index.query({ x: 99, y: 99, w: 2, h: 2 }).has(id));
  store.moveNodes(new Map([[id, { x: 5000, y: 5000 }]]));
  assert.equal(store.records.get(id)!.x, 5000);
  assert.ok(!store.index.query({ x: 99, y: 99, w: 2, h: 2 }).has(id));
  assert.ok(store.index.query({ x: 5001, y: 5001, w: 1, h: 1 }).has(id));
  store.deleteNodes([id]);
  assert.equal(store.records.size, 0);
  assert.equal(store.index.size, 0);
});

test("text edits do not rebuild records", () => {
  const { store } = mk();
  const id = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const before = store.records.get(id);
  const v = store.version.get();
  store.transact(() => (store.records.get(id)!.map.get("text") as Y.Text).insert(0, "hi"));
  assert.equal(store.records.get(id), before);
  assert.equal(store.version.get(), v);
});

test("undo covers local edits only, not remote ones", () => {
  const { doc, store } = mk();
  const remote = new Y.Doc();
  doc.on("update", (u: Uint8Array, origin: unknown) => {
    if (origin !== "remote") Y.applyUpdate(remote, u, "peer");
  });
  const id = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  store.stopCapturing();
  store.moveNodes(new Map([[id, { x: 10, y: 10 }]]));
  store.stopCapturing();
  // A collaborator recolours the node; that arrives with the provider as origin.
  const sv = Y.encodeStateVector(doc);
  remote.getMap<Y.Map<unknown>>("nodes").get(id)!.set("style", { color: "mint" });
  Y.applyUpdate(doc, Y.encodeStateAsUpdate(remote, sv), "remote");
  assert.equal(store.records.get(id)!.style.color, "mint");
  store.undoLast(); // undoes our move, keeps their colour
  assert.equal(store.records.get(id)!.x, -110);
  assert.equal(store.records.get(id)!.style.color, "mint");
  store.undoLast(); // undoes our add
  assert.equal(store.records.size, 0);
  store.redoLast();
  assert.ok(store.records.get(id));
});

test("viewers cannot change the doc through the store", () => {
  const { doc, store } = mk("viewer");
  let updates = 0;
  doc.on("update", () => updates++);
  assert.equal(store.addNode(createNodeJSON("note", 0, 0, 1, "u1")), null);
  assert.equal(store.transact(() => doc.getMap("meta").set("x", 1)), false);
  store.deleteNodes(["nope00"]);
  store.setStyle(["nope00"], { color: "red" });
  store.undoLast();
  assert.equal(updates, 0);
});

test("delete removes attached edges; bringToFront raises z", () => {
  const { doc, store } = mk();
  const a = store.addNode(createNodeJSON("note", 0, 0, 1, "u1"))!;
  const b = store.addNode(createNodeJSON("note", 500, 0, 2, "u1"))!;
  doc.transact(() => {
    const e = new Y.Map<unknown>();
    e.set("from", { node: a, anchor: "auto" });
    e.set("to", { node: b, anchor: "auto" });
    store.edges.set("edge01", e);
  }, LOCAL_ORIGIN);
  store.bringToFront([a]);
  assert.ok(store.records.get(a)!.z > store.records.get(b)!.z);
  const z = store.records.get(a)!.z;
  store.bringToFront([a]); // already on top: no write
  assert.equal(store.records.get(a)!.z, z);
  store.deleteNodes([b]);
  assert.equal(store.edges.size, 0);
});

test("unknown node types still produce records (rendered as placeholders)", () => {
  const { doc, store } = mk();
  doc.transact(() => {
    const m = new Y.Map<unknown>();
    for (const [k, v] of Object.entries({ type: "image", x: 1, y: 2, w: 30, h: 40, z: 0, rot: 0, locked: false, by: "", at: 0 })) m.set(k, v);
    m.set("data", { mediaId: "m1" });
    store.nodes.set("img001", m);
  });
  assert.equal(store.records.get("img001")?.type, "image");
  assert.equal(createNodeJSON("image", 0, 0, 0, "").w, 240);
});
