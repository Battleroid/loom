import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import type { NodeJSON } from "@loom/docschema";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { getNodeDef, registerFallback } from "../src/nodes/registry.ts";
import "../src/nodes/image.tsx";
import { gridCentres, nodeSize, humanSize, fileIcon, typeLabel, MEDIA_WIDTH } from "../src/media/layout.ts";
import { discardPlaceholder, finishPlaceholder, placePlaceholders } from "../src/media/place.ts";
import { rewriteMediaForBoard } from "../src/media/rewrite.ts";
import type { MediaInfo } from "../src/media/api.ts";

registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = () => new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
const info = (o: Partial<MediaInfo>): MediaInfo => ({ id: "m1", kind: "image", mime: "image/png", size: 10, w: 0, h: 0, name: "a.png", url: "/m/m1", thumb: "", ...o });

test("several files lay out in a loose grid around the drop point", () => {
  assert.deepEqual(gridCentres(1, { x: 100, y: 50 }), [{ x: 100, y: 50 }]);
  const four = gridCentres(4, { x: 0, y: 0 }, () => 0.5);
  assert.equal(new Set(four.map((p) => p.x)).size, 2);
  assert.equal(new Set(four.map((p) => p.y)).size, 2);
  assert.equal(four.reduce((s, p) => s + p.x, 0), 0); // centred
  const five = gridCentres(5, { x: 0, y: 0 }, () => 0.5);
  assert.equal(new Set(five.map((p) => p.x)).size, 3);
  // Jitter stays small.
  const j = gridCentres(2, { x: 0, y: 0 }, () => 1);
  const k = gridCentres(2, { x: 0, y: 0 }, () => 0.5);
  assert.ok(Math.abs(j[0]!.x - k[0]!.x) <= 12);
});

test("node sizes keep the media's aspect ratio", () => {
  assert.deepEqual(nodeSize("image", 1200, 600), { w: MEDIA_WIDTH, h: MEDIA_WIDTH / 2 });
  assert.deepEqual(nodeSize("image", 200, 100), { w: 200, h: 100 }); // smaller than the default width
  assert.deepEqual(nodeSize("image", 20, 20), { w: 120, h: 120 });
  const tall = nodeSize("image", 100, 4000);
  assert.ok(tall.h <= 2.5 * MEDIA_WIDTH && Math.abs(tall.w / tall.h - 100 / 4000) < 0.02);
  assert.deepEqual(nodeSize("video", 0, 0), { w: MEDIA_WIDTH, h: 203 });
  assert.equal(nodeSize("audio", 0, 0).h, 92);
});

test("labels", () => {
  assert.equal(humanSize(1), "1 byte");
  assert.equal(humanSize(2_500_000), "2.5 MB");
  assert.equal(fileIcon("a.zip"), "folder");
  assert.equal(fileIcon("x.svg", "image/svg+xml"), "image");
  assert.equal(typeLabel("report.PDF"), "PDF");
  assert.equal(typeLabel("noext", "application/octet-stream"), "FILE");
});

test("a placeholder becomes the finished node, and one undo removes it", () => {
  const store = mk();
  const [p] = placePlaceholders(store, [{ name: "clip.mov", type: "video/quicktime" }], { x: 0, y: 0 });
  assert.ok(p);
  assert.equal(p.kind, "file"); // a guess: quicktime is not one we play
  let r = store.records.get(p.id)!;
  assert.deepEqual(r.data, { mediaId: "", name: "clip.mov", mime: "video/quicktime" });
  // The server says it is an image (the bytes win), 800x400.
  finishPlaceholder(store, p, info({ id: "m1", kind: "image", w: 800, h: 400, name: "clip.mov", size: 99 }));
  r = store.records.get(p.id)!;
  assert.equal(r.type, "image");
  assert.deepEqual(r.data, { mediaId: "m1", name: "clip.mov", mime: "image/png", size: 99 });
  assert.equal(r.w, MEDIA_WIDTH);
  assert.equal(r.h, MEDIA_WIDTH / 2);
  assert.equal(r.x + r.w / 2, 0); // still centred on the drop point
  store.undoLast();
  assert.equal(store.records.size, 0, "undo removes the node outright, not back to a placeholder");
  store.redoLast();
  assert.equal(store.records.get(p.id)?.type, "image");
});

test("finishing after another edit keeps both undo steps", () => {
  const store = mk();
  const [p] = placePlaceholders(store, [{ name: "a.png", type: "image/png" }], { x: 0, y: 0 });
  store.setStyle([p!.id], { color: "mint" });
  finishPlaceholder(store, p!, info({ w: 100, h: 100 }));
  store.undoLast(); // the finish
  assert.equal((store.records.get(p!.id)!.data as { mediaId: string }).mediaId, "");
});

test("a failed upload's placeholder goes and undo does not bring it back", () => {
  const store = mk();
  const [p] = placePlaceholders(store, [{ name: "a.png", type: "image/png" }], { x: 0, y: 0 });
  discardPlaceholder(store, p!);
  assert.equal(store.records.size, 0);
  store.undoLast();
  assert.equal(store.records.size, 0);
});

test("a placeholder deleted mid-upload stays deleted", () => {
  const store = mk();
  const [p] = placePlaceholders(store, [{ name: "a.png", type: "image/png" }], { x: 0, y: 0 });
  store.deleteNodes([p!.id]);
  finishPlaceholder(store, p!, info({}));
  assert.equal(store.records.size, 0);
});

test("viewers place nothing", () => {
  const store = new BoardStore(new Y.Doc(), new Session("b", "B", "viewer", user));
  assert.deepEqual(placePlaceholders(store, [{ name: "a", type: "" }], { x: 0, y: 0 }), []);
});

test("image actions: fit and alt", () => {
  const store = mk();
  const [p] = placePlaceholders(store, [{ name: "a.png", type: "image/png" }], { x: 0, y: 0 });
  const def = getNodeDef("image");
  assert.equal(def.keepAspect, true);
  assert.deepEqual(def.actions!(store.records.get(p!.id)!, store), [], "no actions before the upload finishes");
  finishPlaceholder(store, p!, info({ w: 10, h: 10 }));
  const acts = def.actions!(store.records.get(p!.id)!, store);
  assert.deepEqual(
    acts.map((a) => [a.id, a.group ?? "", !!a.checked]),
    [
      ["fit-contain", "fit", true],
      ["fit-cover", "fit", false],
      ["alt", "", false],
      ["caption-add", "", false], // ../src/nodes/caption.tsx, tested in caption.test.ts
    ],
  );
  acts.find((a) => a.id === "fit-cover")!.run();
  const d = store.records.get(p!.id)!.data as { fit?: string; mediaId: string };
  assert.equal(d.fit, "cover");
  assert.equal(d.mediaId, "m1");
});

test("cross-board paste copies each media once and drops what can't be copied", async () => {
  const calls: string[] = [];
  const fake = (async (url: string) => {
    calls.push(url);
    const id = /\/api\/media\/([^/]+)\/copy/.exec(url)![1]!;
    if (id === "gone") return new Response(JSON.stringify({ error: "No such media." }), { status: 404 });
    return new Response(JSON.stringify(info({ id: `${id}-copy` })), { status: 201 });
  }) as typeof fetch;
  const base = { x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0 };
  const nodes: NodeJSON[] = [
    { ...base, type: "image", data: { mediaId: "a", name: "a.png" } },
    { ...base, type: "video", data: { mediaId: "a" } },
    { ...base, type: "file", data: { mediaId: "gone" } },
    { ...base, type: "image", data: { mediaId: "" } }, // unfinished upload
    { ...base, type: "note", text: "hi" },
  ];
  const out = await rewriteMediaForBoard(nodes, "board2", fake);
  assert.equal(calls.length, 2);
  assert.ok(calls.every((c) => c.endsWith("?to=board2")));
  assert.deepEqual(
    out.map((n) => [n.type, (n.data as { mediaId?: string } | undefined)?.mediaId]),
    [
      ["image", "a-copy"],
      ["video", "a-copy"],
      ["note", undefined],
    ],
  );
  assert.equal((out[0]!.data as { name?: string }).name, "a.png");
  assert.equal(out.failed, 2);
});
