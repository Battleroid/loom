// Captions on media and link nodes: the "below" resize maths, the fit, and the menu actions on a real store.
import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import type { NodeJSON } from "@loom/docschema";
import { resizeGeom, type Geom } from "../src/geom/transform.ts";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { aspectExtraOf, getNodeDef, keepsAspect, registerFallback } from "../src/nodes/registry.ts";
import "../src/nodes/image.tsx";
import "../src/nodes/file.tsx";
import { addCaption, captionActions, captionExtra, captionLayout, captionText, fitBelow, removeCaption, setCaptionStyle } from "../src/nodes/caption.tsx";

registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const close = (a: number, b: number, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${a} ≈ ${b}`);
const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = () => new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
const image = (o: Partial<NodeJSON> = {}): NodeJSON => ({ type: "image", x: 0, y: 0, w: 400, h: 300, z: 1, rot: 0, locked: false, style: {}, by: "u1", at: 1, data: { mediaId: "m1" }, ...o });

// A 400 x 300 image (4:3) with an 80 px caption block under it: the node is 400 x 380.
const below: Geom = { x: 0, y: 0, w: 400, h: 380, rot: 0 };
const aspect = (g: Geom, extra: number) => g.w / (g.h - extra);

test("resizing a 'below' node keeps the aspect of the media box, not of the whole card", () => {
  // Corner, right edge and bottom edge, growing and shrinking.
  for (const [handle, p] of [
    ["se", { x: 600, y: 700 }],
    ["se", { x: 200, y: 100 }],
    ["e", { x: 800, y: 0 }],
    ["s", { x: 0, y: 530 }],
    ["nw", { x: -200, y: -50 }],
  ] as const) {
    const g = resizeGeom(below, handle, p, { keepAspect: true, extraH: 80, min: { w: 40, h: 40 } });
    close(aspect(g, 80), 4 / 3, 1e-9);
    assert.ok(g.h - 80 > 0, handle);
  }
  // Dragging the bottom edge 150 px down grows the media by 150 px: the block's height is carried over.
  const s = resizeGeom(below, "s", { x: 200, y: 530 }, { keepAspect: true, extraH: 80 });
  close(s.h, 530);
  close(s.w, (530 - 80) * (4 / 3));
  // Without the extra height the old maths would have kept the card's own aspect instead.
  const naive = resizeGeom(below, "e", { x: 800, y: 0 }, { keepAspect: true });
  assert.ok(Math.abs(aspect(naive, 80) - 4 / 3) > 0.05);
  // The minimum applies to the media box; the block comes on top of it.
  const tiny = resizeGeom(below, "se", { x: 1, y: 1 }, { keepAspect: true, extraH: 80, min: { w: 40, h: 40 } });
  close(tiny.h - 80, 40);
  close(tiny.w, 40 * (4 / 3));
  // Free resize (Shift) still leaves room for the block.
  const free = resizeGeom(below, "se", { x: 10, y: 10 }, { extraH: 80, min: { w: 40, h: 40 } });
  close(free.h, 120);
  // The opposite corner stays put.
  const nw = resizeGeom(below, "nw", { x: 100, y: 75 }, { keepAspect: true, extraH: 80 });
  close(nw.x + nw.w, 400);
  close(nw.y + nw.h, 380);
});

test("fitBelow moves h by the block's change and keeps the media height", () => {
  assert.deepEqual(fitBelow(300, 0, 64), { h: 364, captionH: 64 });
  assert.deepEqual(fitBelow(364, 64, 88.2), { h: 389, captionH: 89 });
  assert.deepEqual(fitBelow(389, 89, 0), { h: 300, captionH: 0 });
  // A block that claims more than the node holds never leaves the media less than the minimum.
  assert.deepEqual(fitBelow(50, 80, 20, 10), { h: 30, captionH: 20 });
});

test("caption layout: defaults, video at the top, cards always below", () => {
  const store = mk();
  const [img, vid, file] = store.addNodes([image({ caption: "a" }), image({ type: "video", caption: "b" }), image({ type: "file", w: 280, h: 84, caption: "c" })]);
  assert.deepEqual(captionLayout(store.records.get(img!)!), { style: "overlay", pos: "bottom" });
  assert.deepEqual(captionLayout(store.records.get(vid!)!), { style: "overlay", pos: "top" });
  assert.equal(captionLayout(store.records.get(file!)!).style, "below");
  // A file card offers no style choice.
  const ids = captionActions(store.records.get(file!)!, store).map((a) => a.id);
  assert.deepEqual(ids, ["caption-edit", "caption-remove"]);
});

test("menu actions: add, switch to below and back, remove, and undo", () => {
  globalThis.requestAnimationFrame ??= ((fn: FrameRequestCallback) => setTimeout(() => fn(0), 0)) as unknown as typeof requestAnimationFrame;
  const store = mk();
  const id = store.addNode(image())!;
  const rec = () => store.records.get(id)!;
  assert.deepEqual(
    captionActions(rec(), store).map((a) => a.id),
    ["caption-add"],
  );
  addCaption(store, id);
  assert.ok(captionText(rec()) instanceof Y.Text);
  captionText(rec())!.insert(0, "low tide");
  const acts = captionActions(rec(), store).map((a) => a.id);
  assert.deepEqual(acts, ["caption-edit", "caption-style-overlay", "caption-style-solid", "caption-style-below", "caption-top", "caption-remove"]);
  assert.equal(getNodeDef("image").actions!(rec(), store).filter((a) => a.group === "Note style").length, 3);

  // Below: the client's fit (here by hand, as the mounted node would) records the block and grows h.
  setCaptionStyle(store, id, "below");
  assert.equal(captionLayout(rec()).style, "below");
  store.transact(() => {
    const m = store.nodes.get(id)!;
    m.set("data", { ...(m.get("data") as object), captionH: 60 });
    m.set("h", 360);
  });
  assert.equal(captionExtra(rec()), 60);
  assert.equal(aspectExtraOf(rec()), 60);
  assert.ok(keepsAspect(rec()));
  // Back to an overlay: the block goes and the node shrinks to the media again.
  setCaptionStyle(store, id, "overlay-solid");
  assert.equal(rec().h, 300);
  assert.equal((rec().data as { captionH?: number }).captionH, undefined);
  assert.equal(captionExtra(rec()), 0);

  // Remove, then undo brings the text back.
  store.stopCapturing();
  removeCaption(store, id);
  assert.equal(captionText(rec()), null);
  assert.equal((rec().data as { captionStyle?: string }).captionStyle, undefined);
  store.undoLast();
  assert.equal(captionText(rec())?.toString(), "low tide");
  assert.equal((rec().data as { captionStyle?: string }).captionStyle, "overlay-solid");
  // The projection carries it, so copy, duplicate and the library get it too.
  assert.equal(store.nodeJSON(id)!.caption, "low tide");
});

