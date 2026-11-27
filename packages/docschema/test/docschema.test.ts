// Run from web/canvas: `npm test` bundles this with the canvas's yjs (see web/canvas/test/run.mjs).
import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import {
  SCHEMA_VERSION,
  collectRefs,
  edges,
  fromJSON,
  newId,
  nodes,
  toJSON,
  validId,
  validNode,
  type Projection,
} from "../src/index.ts";

const sample = (): Projection => ({
  schema: SCHEMA_VERSION,
  meta: { schema: SCHEMA_VERSION, bg: "dots", theme: "paper" },
  nodes: {
    note0001: { type: "note", x: 10, y: -20, w: 220, h: 180, z: 1, rot: 0, locked: false, style: { color: "yellow", font: "serif" }, by: "u1", at: 1700000000000, text: "Hello\nloom" },
    image001: { type: "image", x: 300, y: 0, w: 400, h: 300, z: 2, rot: -3, locked: true, style: {}, by: "u1", at: 1700000000001, data: { mediaId: "media00000000001", alt: "dunes", fit: "cover" } },
    file0001: { type: "file", x: 0, y: 400, w: 240, h: 80, z: 3, rot: 0, locked: false, style: {}, by: "", at: 0, data: { mediaId: "media00000000002", name: "brief.pdf", mime: "application/pdf" } },
    link0001: { type: "link", x: 0, y: 600, w: 320, h: 200, z: 4, rot: 0, locked: false, style: {}, by: "u2", at: 5, data: { url: "https://www.youtube.com/watch?v=x", unfurlId: "unfurl0000000001" } },
    link0002: { type: "link", x: 0, y: 900, w: 320, h: 200, z: 5, rot: 0, locked: false, style: {}, by: "u2", at: 6, data: { url: "https://example.com/" } },
  },
  edges: {
    edge0001: { from: { node: "note0001", anchor: "e" }, to: { node: "image001", anchor: "w" }, style: { head: "arrow", curve: true }, label: "inspires", by: "u1", at: 7 },
  },
});

test("fromJSON then toJSON returns the same projection", () => {
  const p = sample();
  const doc = fromJSON(p);
  assert.deepEqual(toJSON(doc), p);
  // And it survives encoding, as the sidecar stores it.
  const copy = new Y.Doc();
  Y.applyUpdate(copy, Y.encodeStateAsUpdate(doc));
  assert.deepEqual(toJSON(copy), p);
});

test("notes and edge labels are Y.Text", () => {
  const doc = fromJSON(sample());
  assert.ok(nodes(doc).get("note0001")!.get("text") instanceof Y.Text);
  assert.ok(edges(doc).get("edge0001")!.get("label") instanceof Y.Text);
  assert.equal(nodes(doc).get("image001")!.get("text"), undefined);
});

test("collectRefs lists media and unfurl ids, sorted and unique", () => {
  const p = sample();
  p.nodes.image002 = { ...p.nodes.image001, data: { mediaId: "media00000000001" } };
  assert.deepEqual(collectRefs(p), { media: ["media00000000001", "media00000000002"], unfurls: ["unfurl0000000001"] });
  assert.deepEqual(collectRefs(toJSON(fromJSON(p))), collectRefs(p));
  assert.deepEqual(collectRefs({ schema: 1, meta: { schema: 1 }, nodes: {}, edges: {} }), { media: [], unfurls: [] });
});

test("fromJSON skips invalid nodes, bad ids and dangling edges", () => {
  const p = sample();
  const raw = p as unknown as { nodes: Record<string, unknown>; edges: Record<string, unknown> };
  raw.nodes["bad id!"] = p.nodes.note0001;
  raw.nodes.nomedia1 = { ...p.nodes.image001, data: {} };
  raw.nodes.badlink1 = { ...p.nodes.link0001, data: { url: "javascript:alert(1)" } };
  raw.nodes.badtype1 = { ...p.nodes.note0001, type: "script" };
  raw.nodes.notobj01 = "nope";
  raw.edges.dangle01 = { ...p.edges.edge0001, to: { node: "missing1", anchor: "auto" } };
  const out = toJSON(fromJSON(p));
  assert.deepEqual(Object.keys(out.nodes).sort(), ["file0001", "image001", "link0001", "link0002", "note0001"]);
  assert.deepEqual(Object.keys(out.edges), ["edge0001"]);
});

test("numbers are clamped and defaults filled", () => {
  const n = validNode({ type: "note", x: Infinity, y: "3", w: 1, h: 1e9, z: 0, rot: 720, style: {} })!;
  assert.equal(n.x, 0);
  assert.equal(n.y, 0);
  assert.equal(n.w, 8);
  assert.equal(n.h, 20000);
  assert.equal(n.rot, 360);
  assert.equal(n.locked, false);
  assert.equal(n.by, "");
});

test("a style that is not a plain object becomes {}", () => {
  for (const style of ["red", 5, null, ["a"]]) {
    const n = validNode({ type: "note", x: 0, y: 0, w: 10, h: 10, style })!;
    assert.deepEqual(n.style, {}, JSON.stringify(style));
    const doc = fromJSON({ schema: 1, meta: { schema: 1 }, nodes: { note0001: n }, edges: {} });
    assert.deepEqual(toJSON(doc).nodes.note0001.style, {});
  }
});

test("the schema version is forced on import", () => {
  const p = sample();
  p.meta.schema = 99;
  const out = toJSON(fromJSON(p));
  assert.equal(out.meta.schema, SCHEMA_VERSION);
  assert.equal(out.schema, SCHEMA_VERSION);
});

test("newId produces valid, distinct ids", () => {
  const seen = new Set<string>();
  for (let i = 0; i < 2000; i++) {
    const id = newId();
    assert.ok(validId(id), id);
    assert.equal(id.length, 12);
    seen.add(id);
  }
  assert.equal(seen.size, 2000);
  assert.ok(!validId("short"));
  assert.ok(!validId("has space1"));
});
