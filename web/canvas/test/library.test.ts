import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import type { LinkData, MediaData } from "@loom/docschema";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { UIState } from "../src/store/ui.ts";
import { nodeActions, registerFallback, registerNodeAction } from "../src/nodes/registry.ts";
import { resetLinkDefaults } from "../src/embeds/defaults.ts";
import { validItem } from "../src/library/api.ts";
import { nodeAt, placeOnBoard } from "../src/library/place.ts";

registerFallback({ Component: () => null, defaults: () => ({}), minSize: { w: 40, h: 40 } });

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const mk = (role: "editor" | "viewer" = "editor") => new BoardStore(new Y.Doc(), new Session("board1aaaaaaaaaa", "Board", role, user));

test("a placed node is centred on the point, on top, and by the person placing it", () => {
  const store = mk();
  store.addNode({ type: "note", x: 0, y: 0, w: 10, h: 10, z: 7, rot: 0, locked: false, style: {}, by: "", at: 0, text: "" });
  const n = nodeAt({ type: "image", w: 400, h: 300, rot: 0, locked: false, style: {}, caption: "front", data: { mediaId: "m2", captionStyle: "below" } }, { x: 100, y: 50 }, store, "u1", 5)!;
  assert.equal(n.x, -100);
  assert.equal(n.y, -100);
  assert.equal(n.z, 8);
  assert.equal(n.by, "u1");
  assert.equal(n.at, 5);
  assert.equal((n.data as MediaData).mediaId, "m2");
  assert.equal((n.data as unknown as Record<string, unknown>).captionStyle, "below");
  assert.equal((n as unknown as { caption?: string }).caption, "front");
});

test("a link takes the board's layout, else the person's, and a default size when it has none", () => {
  resetLinkDefaults("media");
  const store = mk();
  const raw = { type: "link", w: 0, h: 0, rot: 0, locked: false, style: {}, data: { url: "https://x.com/NASA/status/1", unfurlId: "aaaaaaaaaaaaaaaa", show: "post" } };
  let n = nodeAt(raw, { x: 0, y: 0 }, store, "u1")!;
  assert.equal((n.data as LinkData).show, "media");
  assert.deepEqual([n.w, n.h], [340, 400]);
  store.setMeta("linkShow", "post");
  n = nodeAt(raw, { x: 0, y: 0 }, store, "u1")!;
  assert.equal((n.data as LinkData).show, "post");
  resetLinkDefaults(null);
  assert.equal(nodeAt({ type: "frame" }, { x: 0, y: 0 }, store, "u1"), null);
  assert.equal(nodeAt({ type: "link", data: { url: "javascript:x" } }, { x: 0, y: 0 }, store, "u1"), null);
});

test("placing posts to the item's place route and adds the node", async () => {
  const store = mk();
  const ui = new UIState();
  const calls: string[] = [];
  const f = (async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method} ${url} ${init?.body}`);
    return new Response(JSON.stringify({ type: "note", w: 240, h: 180, rot: 0, locked: false, style: {}, text: "hi" }), { status: 200 });
  }) as typeof fetch;
  const id = await placeOnBoard({ store, ui }, "bbbbbbbbbbbbbbbb", { x: 0, y: 0 }, f);
  assert.deepEqual(calls, ['POST /api/library/items/bbbbbbbbbbbbbbbb/place {"board":"board1aaaaaaaaaa"}']);
  assert.equal(store.nodeJSON(id)?.text, "hi");
  assert.deepEqual([...ui.selection.get()], [id]);
  const err = (async () => new Response(JSON.stringify({ error: "This board is full." }), { status: 413 })) as typeof fetch;
  await assert.rejects(placeOnBoard({ store, ui }, "bbbbbbbbbbbbbbbb", { x: 0, y: 0 }, err), /This board is full/);
  await assert.rejects(placeOnBoard({ store: mk("viewer"), ui }, "bbbbbbbbbbbbbbbb", { x: 0, y: 0 }, f), /can't edit/);
});

test("items keep only loom's own thumbnails", () => {
  const ok = validItem({ id: "aaaaaaaaaaaaaaaa", kind: "image", title: "a", thumb: "/library/m/bbbbbbbbbbbbbbbb/thumb", boards: 2 });
  assert.equal(ok?.thumb, "/library/m/bbbbbbbbbbbbbbbb/thumb");
  assert.equal(ok?.boards, 2);
  assert.equal(validItem({ id: "aaaaaaaaaaaaaaaa", kind: "link", thumb: "https://evil.example/x.png" })?.thumb, "");
  assert.equal(validItem({ id: "aaaaaaaaaaaaaaaa", kind: "board" }), null);
  assert.equal(validItem({ id: "../x", kind: "link" }), null);
});

test("a shared node action shows for every type, after the type's own", () => {
  registerNodeAction((rec) => (rec.type === "note" ? { id: "shared", label: "Shared", run() {} } : null));
  const store = mk();
  const id = store.addNode({ type: "note", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, text: "" })!;
  const rec = store.records.get(id)!;
  assert.deepEqual(
    nodeActions(rec, store).map((a) => a.id),
    ["shared"],
  );
});
