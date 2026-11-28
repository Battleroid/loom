import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { edges, edgeToY, meta, nodes, nodeToY, toJSON, collectRefs, type Projection } from "@loom/docschema";
import { connectSynced, FakeGo, mint, sleep, startHarness, waitFor, type Client } from "./helpers.ts";

const BOARD = "boardpersist0001";

function populate(c: Client): void {
  c.doc.transact(() => {
    meta(c.doc).set("bg", "dusk");
    const n = nodes(c.doc);
    n.set("note00000001", nodeToY({ type: "note", x: 10, y: 20, w: 240, h: 160, z: 1, rot: 3, locked: false, style: { color: "amber", font: "hand" }, by: "useraaaauseraaaa", at: 1700000000000, text: "hello" }));
    n.set("image0000001", nodeToY({ type: "image", x: -5, y: 7, w: 400, h: 300, z: 2, rot: 0, locked: true, style: {}, by: "useraaaauseraaaa", at: 1700000000001, data: { mediaId: "mediamediamedia1", alt: "a cat", fit: "cover" } }));
    n.set("link00000001", nodeToY({ type: "link", x: 0, y: 0, w: 300, h: 200, z: 3, rot: 0, locked: false, style: {}, by: "", at: 0, data: { url: "https://example.com", unfurlId: "unfurlunfurl0001" } }));
    edges(c.doc).set("edge00000001", edgeToY({ from: { node: "note00000001", anchor: "e" }, to: { node: "image0000001", anchor: "auto" }, style: { head: "arrow" }, label: "sees", by: "", at: 5 }));
  });
  (nodes(c.doc).get("note00000001")!.get("text") as Y.Text).insert(5, ", world");
}

test("persistence round trip: write, compact, reload in a fresh process state", async () => {
  const go = new FakeGo();
  go.addBoard(BOARD);
  const h1 = await startHarness({ go });
  let before: Projection;
  try {
    const c = await connectSynced(h1, BOARD, mint({ b: BOARD }));
    populate(c);
    before = toJSON(c.doc);
    await waitFor(() => go.postedCount > 0 && h1.sync.store.boards.get(BOARD)!.pending.length === 0, "posted");
    const r = await h1.internal(`/internal/docs/${BOARD}/flush`);
    assert.equal(r.status, 204);
    const stored = go.boards.get(BOARD)!;
    assert.ok(stored.snapshot);
    assert.equal(stored.snapshotSeq, go.postedCount);
    assert.equal(stored.updates.length, 0, "snapshot covers every posted update");
    assert.deepEqual(stored.projection, before);
    assert.deepEqual(stored.refs, { media: ["mediamediamedia1"], unfurls: ["unfurlunfurl0001"] });
    await c.close();
  } finally {
    await h1.sync.shutdown();
  }

  // A fresh sidecar (new DocStore, nothing in memory) against the same Go.
  const h2 = await startHarness({ go });
  try {
    const c2 = await connectSynced(h2, BOARD, mint({ b: BOARD }));
    assert.deepEqual(toJSON(c2.doc), before);
    assert.deepEqual(toJSON(h2.sync.store.boards.get(BOARD)!.doc), before);
    // And edits continue on top of the reloaded state with fresh seqs.
    nodes(c2.doc).delete("link00000001");
    await waitFor(() => go.boards.get(BOARD)!.updates.length === 1, "post after reload");
    assert.ok(go.boards.get(BOARD)!.updates[0]!.seq > go.boards.get(BOARD)!.snapshotSeq);
    assert.equal(Object.keys(toJSON(go.storedDoc(BOARD)).nodes).length, 2);
    await c2.close();
  } finally {
    await h2.stop();
  }
});

test("compaction after N posted updates", async () => {
  const h = await startHarness({ store: { compactEvery: 5, flushIntervalMs: 20 } });
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    const m = meta(c.doc);
    for (let i = 0; i < 6; i++) {
      m.set("theme", `t${i}`);
      await sleep(40); // one post per edit
    }
    await waitFor(() => h.go.calls.put >= 1, "snapshot after 5 posts");
    const stored = h.go.boards.get(BOARD)!;
    assert.ok(stored.snapshotSeq >= 5);
    assert.equal(toJSON(h.go.storedDoc(BOARD)).meta.theme, "t5");
    await c.close();
  } finally {
    await h.stop();
  }
});

test("last socket closing: compact after the delay, then unload; a returning socket cancels it", async () => {
  const h = await startHarness({ store: { unloadDelayMs: 200 } });
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    meta(c.doc).set("theme", "night");
    await c.close();
    // Back within the delay: still loaded, no snapshot.
    await sleep(80);
    const c2 = await connectSynced(h, BOARD, mint({ b: BOARD }));
    await sleep(250);
    assert.ok(h.sync.store.boards.has(BOARD));
    assert.equal(h.go.calls.put, 0);
    await c2.close();
    await waitFor(() => !h.sync.store.boards.has(BOARD), "unloaded", 2000);
    assert.equal(h.go.calls.put, 1);
    assert.equal((h.go.boards.get(BOARD)!.projection as Projection).meta.theme, "night");
    assert.equal(h.go.boards.get(BOARD)!.updates.length, 0);
  } finally {
    await h.stop();
  }
});

test("unload is held while the snapshot cannot be written", async () => {
  const h = await startHarness({ store: { unloadDelayMs: 100 } });
  h.go.addBoard(BOARD);
  h.go.failPuts = true;
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    meta(c.doc).set("theme", "kept");
    await c.close();
    await waitFor(() => h.go.calls.put >= 2, "retried snapshot", 2000);
    assert.ok(h.sync.store.boards.has(BOARD));
    h.go.failPuts = false;
    await waitFor(() => !h.sync.store.boards.has(BOARD), "unloaded after recovery", 2000);
    assert.equal((h.go.boards.get(BOARD)!.projection as Projection).meta.theme, "kept");
  } finally {
    await h.stop();
  }
});

test("flush answers non-204 when the snapshot write fails", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    meta(c.doc).set("theme", "x");
    h.go.failPuts = true;
    const r = await h.internal(`/internal/docs/${BOARD}/flush`);
    assert.equal(r.status, 502);
    h.go.failPuts = false;
    assert.equal((await h.internal(`/internal/docs/${BOARD}/flush`)).status, 204);
    await c.close();
  } finally {
    await h.stop();
  }
});

test("post failures: buffer kept and retried, sockets close with 1011 after the failure window", async () => {
  const h = await startHarness({ store: { flushIntervalMs: 20, backoffMaxMs: 40, failureCloseMs: 300 } });
  h.go.addBoard(BOARD);
  h.go.failPosts = true;
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    meta(c.doc).set("theme", "retry");
    assert.equal((await c.closed).code, 1011);
    assert.ok(h.go.calls.post >= 3, "retried");
    assert.equal(h.go.postedCount, 0);
    h.go.failPosts = false;
    await waitFor(() => h.go.postedCount === 1, "posted after recovery", 2000);
    assert.equal(toJSON(h.go.storedDoc(BOARD)).meta.theme, "retry");
  } finally {
    await h.stop();
  }
});

test("SIGTERM shutdown flushes pending updates and snapshots every loaded doc", async () => {
  // A flush interval far beyond the test: only shutdown can persist the edits.
  const h = await startHarness({ store: { flushIntervalMs: 60_000 } });
  const B2 = "boardpersist0002";
  h.go.addBoard(BOARD);
  h.go.addBoard(B2);
  try {
    const a = await connectSynced(h, BOARD, mint({ b: BOARD }));
    const b = await connectSynced(h, B2, mint({ b: B2 }));
    populate(a);
    meta(b.doc).set("theme", "two");
    const expectA = toJSON(a.doc);
    await waitFor(() => h.sync.store.boards.get(BOARD)!.pending.length > 0 && h.sync.store.boards.get(B2)!.pending.length > 0, "pending");
    assert.equal(h.go.postedCount, 0);

    await h.sync.shutdown();
    assert.equal((await a.closed).code, 1012);
    assert.equal((await b.closed).code, 1012);
    assert.deepEqual(h.go.boards.get(BOARD)!.projection, expectA);
    assert.deepEqual(toJSON(h.go.storedDoc(BOARD)), expectA);
    assert.equal(toJSON(h.go.storedDoc(B2)).meta.theme, "two");
    assert.equal(h.sync.store.boards.size, 0);
  } finally {
    await h.go.stop();
  }
});

test("SIGTERM shutdown gives up after the grace period", async () => {
  const h = await startHarness({ store: { flushIntervalMs: 60_000, shutdownGraceMs: 200 } });
  h.go.addBoard(BOARD);
  try {
    const a = await connectSynced(h, BOARD, mint({ b: BOARD }));
    meta(a.doc).set("theme", "x");
    await waitFor(() => h.sync.store.boards.get(BOARD)!.pending.length > 0, "pending");
    // Go hangs on every post.
    h.go.server.removeAllListeners("request");
    h.go.server.on("request", () => {});
    const t0 = Date.now();
    await h.sync.shutdown();
    assert.ok(Date.now() - t0 < 1500);
  } finally {
    await h.go.stop();
  }
});

test("encode and project round-trip a projection", async () => {
  const h = await startHarness();
  try {
    const src = new Y.Doc();
    const fake = { doc: src } as unknown as Client;
    populate(fake);
    const projection = toJSON(src);

    const enc = await h.internal("/internal/encode", { projection });
    assert.equal(enc.status, 200);
    const { state } = (await enc.json()) as { state: string };
    const doc = new Y.Doc();
    Y.applyUpdate(doc, new Uint8Array(Buffer.from(state, "base64")));
    assert.deepEqual(toJSON(doc), projection);

    const proj = await h.internal("/internal/project", { state });
    assert.equal(proj.status, 200);
    const out = (await proj.json()) as { projection: Projection; refs: unknown };
    assert.deepEqual(out.projection, projection);
    assert.deepEqual(out.refs, collectRefs(projection));

    assert.equal((await h.internal("/internal/project", { state: 42 })).status, 400);
    assert.equal((await h.internal("/internal/encode", {})).status, 400);
  } finally {
    await h.stop();
  }
});

test("captions survive encode (import) and project (snapshot) as Y.Text", async () => {
  const h = await startHarness();
  try {
    const projection: Projection = {
      schema: 1,
      meta: { schema: 1 },
      nodes: {
        image0001: { type: "image", x: 0, y: 0, w: 300, h: 260, z: 1, rot: 0, locked: false, style: {}, by: "", at: 1, caption: "Low tide, **6am**", data: { mediaId: "media0000000001", captionStyle: "below", captionH: 60 } },
        link00001: { type: "link", x: 0, y: 400, w: 300, h: 200, z: 2, rot: 0, locked: false, style: {}, by: "", at: 2, caption: "x".repeat(2100), data: { url: "https://example.com/", captionStyle: "overlay", captionPos: "top" } },
      },
      edges: {},
    };
    const enc = await h.internal("/internal/encode", { projection });
    assert.equal(enc.status, 200);
    const { state } = (await enc.json()) as { state: string };
    const doc = new Y.Doc();
    Y.applyUpdate(doc, new Uint8Array(Buffer.from(state, "base64")));
    const c = doc.getMap<Y.Map<unknown>>("nodes").get("image0001")!.get("caption");
    assert.ok(c instanceof Y.Text, "the caption is a Y.Text, so edits merge");
    const proj = await h.internal("/internal/project", { state });
    const out = (await proj.json()) as { projection: Projection };
    assert.equal(out.projection.nodes.image0001.caption, "Low tide, **6am**");
    assert.deepEqual(out.projection.nodes.image0001.data, { mediaId: "media0000000001", captionStyle: "below", captionH: 60 });
    assert.equal(out.projection.nodes.link00001.caption!.length, 2000, "the sanitiser caps a caption");
  } finally {
    await h.stop();
  }
});
