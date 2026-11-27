import { test } from "node:test";
import assert from "node:assert/strict";
import type { NodeJSON } from "@loom/docschema";
import { CLIP_MAX_NODES, clipText, decodeClip, encodeClip, LOOM_MIME, pasteOffset } from "../src/interact/clipformat.ts";

const note = (x: number, y: number, text = "hi"): NodeJSON => ({
  type: "note",
  x,
  y,
  w: 220,
  h: 180,
  z: 1,
  rot: 0,
  locked: false,
  style: { color: "yellow" },
  by: "u1",
  at: 1,
  text,
});

test("the format round-trips nodes, bounds and edges", () => {
  assert.equal(LOOM_MIME, "application/x-loom-nodes+json");
  const nodes = [note(0, 0, "a"), note(300, 100, "b")];
  const edge = { from: 0, to: 1, edge: { fromAnchor: "auto" as const, toAnchor: "e" as const, style: {}, label: "x", by: "u1", at: 1 } };
  const raw = encodeClip("board1", { x: 0, y: 0, w: 520, h: 280 }, nodes, [edge]);
  const p = decodeClip(raw)!;
  assert.equal(p.board, "board1");
  assert.deepEqual(p.bounds, { x: 0, y: 0, w: 520, h: 280 });
  assert.deepEqual(
    p.nodes.map((n) => [n.text, n.x, n.y]),
    [
      ["a", 0, 0],
      ["b", 300, 100],
    ],
  );
  assert.equal(p.edges.length, 1);
  assert.equal(p.edges[0].edge.toAnchor, "e");
});

test("decode rejects foreign and broken payloads", () => {
  assert.equal(decodeClip(""), null);
  assert.equal(decodeClip("not json"), null);
  assert.equal(decodeClip(JSON.stringify({ kind: "other", v: 1, nodes: [note(0, 0)] })), null);
  assert.equal(decodeClip(JSON.stringify({ kind: "loom-nodes", v: 99, nodes: [note(0, 0)] })), null);
  assert.equal(decodeClip(JSON.stringify({ kind: "loom-nodes", v: 1, nodes: [] })), null);
  const many = Array.from({ length: CLIP_MAX_NODES + 1 }, () => note(0, 0));
  assert.equal(decodeClip(JSON.stringify({ kind: "loom-nodes", v: 1, board: "b", nodes: many })), null);
});

test("decode validates every node and drops edges to dropped nodes", () => {
  const raw = JSON.stringify({
    kind: "loom-nodes",
    v: 1,
    board: "b",
    nodes: [note(0, 0, "ok"), { type: "script", x: 0 }, { type: "link", data: { url: "javascript:alert(1)" } }, { ...note(1e12, NaN), w: -5 }],
    edges: [
      { from: 0, to: 1, edge: {} },
      { from: 0, to: 3, edge: { fromAnchor: "auto", toAnchor: "auto", style: {}, label: "", by: "", at: 0 } },
      { from: "x", to: 0, edge: {} },
    ],
  });
  const p = decodeClip(raw)!;
  assert.equal(p.nodes.length, 2);
  assert.equal(p.nodes[0].text, "ok");
  // Clamped by docschema, not trusted.
  assert.equal(p.nodes[1].x, 1e7);
  assert.equal(p.nodes[1].y, 0);
  assert.equal(p.nodes[1].w, 8);
  // Only the edge between surviving nodes stays, re-indexed.
  assert.deepEqual(
    p.edges.map((e) => [e.from, e.to]),
    [[0, 1]],
  );
  // Missing bounds fall back to the nodes' own.
  assert.deepEqual(p.bounds, { x: 0, y: 0, w: 1e7 + 8, h: 180 });
});

test("paste offset: 24 px on the same board in view, centred otherwise", () => {
  const bounds = { x: 100, y: 100, w: 200, h: 100 };
  const visible = { x: 0, y: 0, w: 1000, h: 800 };
  const center = { x: 500, y: 400 };
  assert.deepEqual(pasteOffset({ board: "b", bounds }, "b", visible, center, 24), { x: 24, y: 24 });
  assert.deepEqual(pasteOffset({ board: "b", bounds }, "b", visible, center, 48), { x: 48, y: 48 });
  // Another board: centred on the viewport centre.
  assert.deepEqual(pasteOffset({ board: "a", bounds }, "b", visible, center, 24), { x: 300, y: 250 });
  // Same board, originals scrolled out of view: centred too.
  assert.deepEqual(pasteOffset({ board: "b", bounds }, "b", { x: 5000, y: 5000, w: 1000, h: 800 }, { x: 5500, y: 5400 }, 24), { x: 5300, y: 5250 });
});

test("text fallback joins non-empty texts", () => {
  assert.equal(clipText(["  one ", "", "two"]), "one\n\ntwo");
});
