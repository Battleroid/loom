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

// ---- security regressions (sec-findings P2, O7) ------------------------------------------------------------------

test("TestSecP2BigIntSnapshot: toJSON drops values that are not JSON, so the projection always serialises", () => {
  const doc = fromJSON(sample());
  doc.transact(() => {
    const m = doc.getMap<unknown>("meta");
    m.set("big", 1n);
    m.set("bin", new Uint8Array([1, 2, 3]));
    m.set("ytext", new Y.Text("x"));
    m.set("nested", { ok: 1, big: 2n, bin: new Uint8Array([4]), arr: [1, 3n, "s", null], deep: { n: Infinity } });
    const n = nodes(doc).get("note0001")!;
    n.set("style", { color: "amber", size: 5n, raw: new Uint8Array([9]) });
    n.set("x", 7n);
    n.set("by", 42n);
    const img = nodes(doc).get("image001")!;
    img.set("data", { mediaId: 99n, alt: new Uint8Array([1]) });
    const e = edges(doc).get("edge0001")!;
    e.set("style", { head: "arrow", w: 3n });
    e.set("from", { node: "note0001", anchor: "e", junk: new Uint8Array([1]) });
    e.set("at", 5n);
    e.set("by", new Uint8Array([1]));
    // A node with a non-string type, and one whose map holds a nested Y.Map in data.
    const odd = new Y.Map<unknown>();
    odd.set("type", 1n);
    nodes(doc).set("oddnode01", odd);
    const nested = new Y.Map<unknown>();
    nested.set("type", "image");
    const inner = new Y.Map<unknown>();
    inner.set("mediaId", "x");
    nested.set("data", inner);
    nodes(doc).set("nested001", nested);
  });
  // Survive the wire, as the sidecar sees it.
  const copy = new Y.Doc();
  Y.applyUpdate(copy, Y.encodeStateAsUpdate(doc));
  const p = toJSON(copy);
  const s = JSON.stringify(p); // must not throw
  const back = JSON.parse(s);
  assert.deepEqual(back, p, "the projection is plain JSON");
  assert.equal((p.meta as any).big, undefined);
  assert.equal((p.meta as any).bin, undefined);
  assert.equal((p.meta as any).ytext, undefined);
  assert.deepEqual((p.meta as any).nested, { ok: 1, arr: [1, "s", null], deep: {} });
  assert.deepEqual(p.nodes.note0001!.style, { color: "amber" });
  assert.equal(p.nodes.note0001!.x, 0);
  assert.equal(p.nodes.note0001!.by, "");
  assert.deepEqual(p.nodes.image001!.data, {});
  assert.deepEqual(p.edges.edge0001!.style, { head: "arrow" });
  assert.deepEqual(p.edges.edge0001!.from, { node: "note0001", anchor: "e" });
  assert.equal(p.edges.edge0001!.at, 0);
  assert.equal(p.edges.edge0001!.by, "");
  assert.equal(p.nodes.oddnode01, undefined, "a node without a string type is dropped");
  assert.equal(p.nodes.nested001!.data, undefined, "a Y.Map in data is dropped");
  assert.deepEqual(collectRefs(p), { media: ["media00000000002"], unfurls: ["unfurl0000000001"] });
});

test("TestSecP2NonStringRefs: collectRefs keeps string ids only", () => {
  const p = sample();
  const raw = p.nodes as unknown as Record<string, { data: unknown }>;
  raw.image001!.data = { mediaId: { evil: 1 } };
  raw.file0001!.data = { mediaId: 12 };
  raw.link0001!.data = { url: "https://x.test/", unfurlId: ["a"] };
  raw.link0002!.data = { url: "https://x.test/", unfurlId: "unfurl0000000002" };
  assert.deepEqual(collectRefs(p), { media: [], unfurls: ["unfurl0000000002"] });
  for (const id of [...collectRefs(toJSON(fromJSON(p))).media]) assert.equal(typeof id, "string");
});

test("TestSecO7ReservedIds: __proto__, constructor and prototype are not valid ids", () => {
  for (const id of ["__proto__", "constructor", "prototype"]) assert.ok(!validId(id), id);
  // fromJSON skips them; toJSON skips them when an editor plants one over Yjs.
  const p = JSON.parse(
    `{"schema":1,"meta":{"schema":1,"__proto__":{"polluted":1}},"nodes":{"__proto__":{"type":"note","x":0,"y":0,"w":10,"h":10,"z":0,"rot":0,"locked":false,"style":{},"by":"","at":0,"text":"x"},"constructor":{"type":"note","x":0,"y":0,"w":10,"h":10,"z":0,"rot":0,"locked":false,"style":{},"by":"","at":0,"text":"y"}},"edges":{}}`,
  );
  const doc = fromJSON(p);
  assert.equal(nodes(doc).size, 0);
  doc.transact(() => {
    const n = new Y.Map<unknown>();
    n.set("type", "note");
    nodes(doc).set("__proto__", n);
    nodes(doc).set("prototype", n.clone());
    nodes(doc).set("goodnode01", n.clone());
  });
  const out = toJSON(doc);
  assert.deepEqual(Object.keys(out.nodes), ["goodnode01"]);
  assert.equal(Object.getPrototypeOf(out.nodes), Object.prototype);
  assert.equal(Object.getPrototypeOf(out.meta), Object.prototype);
  assert.equal(({} as any).polluted, undefined);
});

// ---- captions ------------------------------------------------------------------------------------------------------

test("captions round-trip as Y.Text with their layout fields", () => {
  const p = sample();
  p.nodes.image001 = { ...p.nodes.image001, caption: "Shot at **dawn**, before the wind", data: { mediaId: "media00000000001", captionStyle: "below", captionH: 64 } };
  p.nodes.link0001 = { ...p.nodes.link0001, caption: "the second clip", data: { url: "https://www.youtube.com/watch?v=x", unfurlId: "unfurl0000000001", captionStyle: "overlay-solid", captionPos: "top" } };
  const doc = fromJSON(p);
  const c = nodes(doc).get("image001")!.get("caption");
  assert.ok(c instanceof Y.Text);
  assert.equal(c.toString(), "Shot at **dawn**, before the wind");
  assert.deepEqual(toJSON(doc), p);
  const copy = new Y.Doc();
  Y.applyUpdate(copy, Y.encodeStateAsUpdate(doc));
  assert.deepEqual(toJSON(copy), p);
  // Concurrent edits to one caption merge, as note text does.
  const a = new Y.Doc();
  const b = new Y.Doc();
  Y.applyUpdate(a, Y.encodeStateAsUpdate(doc));
  Y.applyUpdate(b, Y.encodeStateAsUpdate(doc));
  (nodes(a).get("link0001")!.get("caption") as Y.Text).insert(0, "A: ");
  (nodes(b).get("link0001")!.get("caption") as Y.Text).insert(15, " (B)");
  Y.applyUpdate(a, Y.encodeStateAsUpdate(b));
  assert.equal(toJSON(a).nodes.link0001.caption, "A: the second clip (B)");
});

test("the sanitiser caps captions, drops them on notes and when empty, and cleans the layout fields", () => {
  const long = "x".repeat(1999) + "😀" + "tail";
  const n = validNode({ type: "image", x: 0, y: 0, w: 10, h: 10, style: {}, caption: long, data: { mediaId: "m", captionStyle: "sideways", captionPos: "left", captionH: -4 } })!;
  assert.equal(n.caption!.length, 1999, "a surrogate pair cut in half is dropped whole");
  assert.deepEqual(n.data, { mediaId: "m" });
  const ok = validNode({ type: "video", x: 0, y: 0, w: 10, h: 10, style: {}, caption: "é".repeat(2000), data: { mediaId: "m", captionStyle: "overlay", captionPos: "top", captionH: 1e9 } })!;
  assert.equal(ok.caption!.length, 2000);
  assert.deepEqual(ok.data, { mediaId: "m", captionStyle: "overlay", captionPos: "top", captionH: 20000 });
  for (const caption of [5, { t: "x" }, "", null]) {
    const m = validNode({ type: "image", x: 0, y: 0, w: 10, h: 10, style: {}, caption, data: { mediaId: "m" } })!;
    assert.equal("caption" in m, false, JSON.stringify(caption));
  }
  const note = validNode({ type: "note", x: 0, y: 0, w: 10, h: 10, style: {}, text: "t", caption: "not here" })!;
  assert.equal("caption" in note, false);
  const doc = fromJSON({ schema: 1, meta: { schema: 1 }, nodes: { note0001: { ...note, caption: "x" }, image001: { ...n, caption: long } }, edges: {} });
  assert.equal(nodes(doc).get("note0001")!.get("caption"), undefined);
  assert.equal((nodes(doc).get("image001")!.get("caption") as Y.Text).length, 1999);
  // A live Y.Text longer than the cap (an editor over Yjs) is cut in the projection, and an empty one is left out.
  doc.transact(() => {
    (nodes(doc).get("image001")!.get("caption") as Y.Text).insert(0, "y".repeat(50));
    nodes(doc).get("note0001")!.set("caption", new Y.Text());
  });
  assert.equal(toJSON(doc).nodes.image001.caption!.length, 2000);
  assert.equal("caption" in toJSON(doc).nodes.note0001, false);
  doc.transact(() => (nodes(doc).get("image001")!.get("caption") as Y.Text).delete(0, 3000));
  assert.equal("caption" in toJSON(doc).nodes.image001, false);
});
