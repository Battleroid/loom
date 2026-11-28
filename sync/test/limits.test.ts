// Abuse limits (sec-findings P1, P2, P4): every test here is an inverted proof of concept from the review. Raw ws
// clients misbehave on purpose; the sidecar must stay bounded in memory and CPU and keep answering kicks.
import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import * as encoding from "lib0/encoding";
import * as syncProtocol from "y-protocols/sync";
import { meta, nodes, nodeToY } from "@loom/docschema";
import { KEYS, connect, connectSynced, mint, rawAwareness, sleep, startHarness, waitFor, type Client, type Harness } from "./helpers.ts";
import type { Conn } from "../src/protocol.ts";

const syncStep1 = (() => {
  const e = encoding.createEncoder();
  encoding.writeVarUint(e, 0);
  syncProtocol.writeSyncStep1(e, new Y.Doc());
  return encoding.toUint8Array(e);
})();
const queryAwareness = new Uint8Array([3]);

function awarenessFrame(id: number, clock: number, state: unknown): Uint8Array {
  const e = encoding.createEncoder();
  encoding.writeVarUint(e, 1);
  encoding.writeVarUint8Array(e, rawAwareness([{ id, clock, state }]));
  return encoding.toUint8Array(e);
}

/** Server-side socket for a ticket's link (guests) or user. */
function serverConn(h: Harness, board: string, who: { l?: string; u?: string }): Conn | undefined {
  const b = h.sync.store.boards.get(board);
  if (!b) return undefined;
  for (const c of b.conns) {
    if ((who.l && c.ticket.l === who.l) || (who.u && c.ticket.u === who.u)) return c as Conn;
  }
  return undefined;
}

/** Number of SyncStep2 (sync sub 1) frames a client received. */
const step2s = (c: Client) => c.syncStep2Count;

/** Number of awareness frames (type 1) a client received. */
const awarenessFrames = (c: Client) => c.received.filter((m) => m[0] === 1).length;

const pause = (c: Client) => (c.ws as unknown as { _socket: { pause(): void } })._socket.pause();

// ---- P1: send buffers --------------------------------------------------------

test("TestSecP1SendBuffer: a socket that stops reading is cut off, its initial sync and dropped presence are not", { timeout: 30_000 }, async () => {
  const MiB = 1024 * 1024;
  const h = await startHarness({ store: { sendBufferMax: MiB } });
  const B = "boardsecbuf00001";
  h.go.addBoard(B);
  try {
    const ed = await connectSynced(h, B, mint({ b: B, u: "editoreditor0001" }));
    for (let i = 0; i < 3; i++) meta(ed.doc).set("pad" + i, String(i).repeat(900_000)); // ~2.7 MB doc
    await waitFor(() => (h.sync.store.boards.get(B)!.sizeEstimate ?? 0) > 2_500_000, "doc grown");

    const v = connect(h, B, mint({ b: B, l: "linksecbuf000001", r: "viewer" }));
    v.auto = false;
    await v.opened;
    await sleep(100);
    pause(v);
    v.sendRaw(syncStep1); // answered with ~2.7 MB: more than the limit, but a legitimate initial sync
    await sleep(300);
    const sc = serverConn(h, B, { l: "linksecbuf000001" })!;
    assert.ok(sc && !sc.closing, "the initial sync does not close the socket");

    // Presence to a backed-up socket is dropped, not a reason to close.
    for (let i = 0; i < 20; i++) ed.awareness.setLocalStateField("cursor", { x: i, y: i });
    await sleep(200);
    assert.ok(!sc.closing, "presence is dropped for a backed-up socket");

    // Document updates cannot be dropped: past the limit the socket is cut off.
    for (let i = 0; i < 4; i++) meta(ed.doc).set("more" + i, String(i).repeat(900_000));
    await waitFor(() => !h.sync.store.boards.get(B)!.conns.has(sc), "backed-up socket dropped", 5000);
    assert.equal(ed.closeCode, null, "the editor stays connected");
    await ed.close();
  } finally {
    await h.stop();
  }
});

test("TestSecP1PresenceFloodSparesVictims: relayed presence to a backed-up socket is dropped, never a reason to cut it off", { timeout: 30_000 }, async () => {
  const h = await startHarness({ store: { sendBufferMax: 64 * 1024 } });
  const B = "boardsecvict0001";
  h.go.addBoard(B);
  try {
    const victim = connect(h, B, mint({ b: B, u: "victimvictim0002", r: "viewer" }));
    victim.auto = false;
    await victim.opened;
    await sleep(100);
    pause(victim); // never sends SyncStep1: no full-state allowance
    const sc = serverConn(h, B, { u: "victimvictim0002" })!;
    // A guest floods presence with near-cap states; every accepted one is relayed to the victim.
    const g = connect(h, B, mint({ b: B, l: "linksecvict00001", r: "viewer" }));
    g.auto = false;
    await g.opened;
    await sleep(50);
    const pad = "p".repeat(3800);
    for (let round = 0; round < 10; round++) {
      for (let i = 1; i <= 100; i++) g.sendRaw(awarenessFrame(99, round * 100 + i, { cursor: { x: i, y: round }, pad }));
      await sleep(30);
    }
    await sleep(300);
    assert.ok(!sc.closing && h.sync.store.boards.get(B)!.conns.has(sc), "the victim is not cut off");
    assert.ok(sc.ws.bufferedAmount < 64 * 1024 + 16 * 1024, `victim buffered ${sc.ws.bufferedAmount}`);
    await g.close();
  } finally {
    await h.stop();
  }
});

// ---- P1: SyncStep1 and query-awareness floods --------------------------------

test("TestSecP1SyncStep1Flood: a viewer's SyncStep1 is answered once, a flood closes the socket with 1008", { timeout: 30_000 }, async () => {
  const h = await startHarness();
  const B = "boardsecstep0001";
  h.go.addBoard(B);
  try {
    const ed = await connectSynced(h, B, mint({ b: B }));
    meta(ed.doc).set("t", "y".repeat(100_000));
    await sleep(100);
    const v = connect(h, B, mint({ b: B, l: "linksecstep00001", r: "viewer" }));
    v.auto = false;
    await v.opened;
    for (let i = 0; i < 500; i++) v.sendRaw(syncStep1);
    const { code } = await v.closed;
    assert.equal(code, 1008);
    assert.equal(step2s(v), 1, "one answer");

    // Editors get a small burst; past it they are dropped and counted the same way.
    const e2 = connect(h, B, mint({ b: B, u: "editoreditor0002" }));
    e2.auto = false;
    await e2.opened;
    for (let i = 0; i < 500; i++) e2.sendRaw(syncStep1);
    assert.equal((await e2.closed).code, 1008);
    assert.ok(step2s(e2) <= 3, `editor answers ${step2s(e2)}`);
    assert.equal(ed.closeCode, null);
    await ed.close();
  } finally {
    await h.stop();
  }
});

test("TestSecP1QueryAwarenessFlood: query-awareness is rate-limited per socket and a flood closes with 1008", { timeout: 30_000 }, async () => {
  const h = await startHarness();
  const B = "boardsecquery001";
  h.go.addBoard(B);
  try {
    const ed = await connectSynced(h, B, mint({ b: B }));
    ed.awareness.setLocalState({ cursor: { x: 1, y: 1 } });
    await waitFor(() => h.sync.store.boards.get(B)!.awareness.getStates().size === 1, "state");
    const v = connect(h, B, mint({ b: B, l: "linksecquery0001", r: "viewer" }));
    v.auto = false;
    await v.opened;
    await waitFor(() => awarenessFrames(v) === 1, "initial awareness");
    for (let i = 0; i < 500; i++) v.sendRaw(queryAwareness);
    assert.equal((await v.closed).code, 1008);
    assert.ok(awarenessFrames(v) <= 1 + 3, `answers ${awarenessFrames(v) - 1}`);
    await ed.close();
  } finally {
    await h.stop();
  }
});

// ---- P1: awareness size and rate ----------------------------------------------

test("TestSecP1AwarenessSize: states over 4 KiB are rejected and counted; long selections are trimmed", { timeout: 30_000 }, async () => {
  const h = await startHarness();
  const B = "boardsecawsz0001";
  h.go.addBoard(B);
  try {
    const g = connect(h, B, mint({ b: B, l: "linksecawsz00001", r: "viewer" }));
    g.auto = false;
    await g.opened;
    await sleep(50);
    const states = () => h.sync.store.boards.get(B)!.awareness.getStates();

    // An honest client selecting 1000 nodes: kept, with the selection trimmed to fit.
    const ids = Array.from({ length: 1000 }, (_, i) => "node" + String(i).padStart(8, "0"));
    g.sendRaw(awarenessFrame(4242, 1, { cursor: { x: 1, y: 2 }, sel: ids, drag: { ids } }));
    await waitFor(() => states().has(4242), "trimmed state applied");
    const s = states().get(4242) as { sel: string[]; drag: { ids: string[] }; cursor: unknown };
    assert.ok(s.sel.length > 0 && s.sel.length < 1000, `sel ${s.sel.length}`);
    assert.ok(s.drag.ids.length < 1000);
    assert.deepEqual(s.cursor, { x: 1, y: 2 });
    assert.ok(JSON.stringify(s).length <= 4096 + 256, "fits the cap (plus the injected user)");

    // Padding is rejected, and repeated padding closes the socket.
    g.sendRaw(awarenessFrame(4242, 2, { cursor: { x: 9, y: 9 }, pad: "x".repeat(5000) }));
    await sleep(100);
    assert.deepEqual((states().get(4242) as { cursor: unknown }).cursor, { x: 1, y: 2 }, "oversized state not applied");
    for (let i = 3; i < 100; i++) g.sendRaw(awarenessFrame(4242, i, { pad: "x".repeat(5000) }));
    assert.equal((await g.closed).code, 1008);
  } finally {
    await h.stop();
  }
});

test("TestSecP1AwarenessRate: awareness updates are rate-limited per socket", { timeout: 30_000 }, async () => {
  const h = await startHarness({ store: { awarenessRate: { burst: 10, everyMs: 1000 } } });
  const B = "boardsecawrt0001";
  h.go.addBoard(B);
  try {
    const watcher = await connectSynced(h, B, mint({ b: B, u: "watcherwatcher01" }));
    const g = connect(h, B, mint({ b: B, l: "linksecawrt00001", r: "viewer" }));
    g.auto = false;
    await g.opened;
    await sleep(50);
    const before = awarenessFrames(watcher);
    for (let i = 1; i <= 200; i++) g.sendRaw(awarenessFrame(77, i, { cursor: { x: i, y: i } }));
    await sleep(300);
    const relayed = awarenessFrames(watcher) - before;
    assert.ok(relayed >= 1 && relayed <= 12, `relayed ${relayed}`);
    assert.equal(g.closeCode, null, "excess presence is dropped, not punished");
    await watcher.close();
    await g.close();
  } finally {
    await h.stop();
  }
});

// ---- P1: sockets per identity -------------------------------------------------

test("TestSecP1SocketCaps: concurrent sockets per user and per link on a board are capped (1013)", { timeout: 30_000 }, async () => {
  const h = await startHarness({ store: { maxSocketsPerUser: 2, maxSocketsPerLink: 3 } });
  const B = "boardseccaps0001";
  h.go.addBoard(B);
  try {
    const u = () => connect(h, B, mint({ b: B, u: "useruseruseruse1" }));
    const a = u();
    const b = u();
    await Promise.all([a.opened, b.opened]);
    const c = u();
    assert.equal((await c.closed).code, 1013);
    const other = await connectSynced(h, B, mint({ b: B, u: "useruseruseruse2" }));
    assert.equal(other.closeCode, null, "another user is unaffected");
    const l = () => connect(h, B, mint({ b: B, l: "linkseccaps00001", r: "viewer" }));
    const ls = [l(), l(), l()];
    await Promise.all(ls.map((x) => x.opened));
    const l4 = l();
    assert.equal((await l4.closed).code, 1013);
    // A slot frees up when a socket closes.
    await a.close();
    await waitFor(() => h.sync.store.boards.get(B)!.conns.size === 5, "a gone");
    const d = await connectSynced(h, B, mint({ b: B, u: "useruseruseruse1" }));
    assert.equal(d.closeCode, null);
    for (const x of [b, other, d, ...ls]) await x.close();
  } finally {
    await h.stop();
  }
});

// ---- P1: kicks stay responsive ------------------------------------------------

test("TestSecP1KickUnderFlood: a kick is answered quickly while a viewer floods SyncStep1 on a big doc", { timeout: 30_000 }, async () => {
  const h = await startHarness();
  const B = "boardseckick0001";
  h.go.addBoard(B);
  try {
    const victim = await connectSynced(h, B, mint({ b: B, u: "victimvictim0001" }));
    // Many small items make the full-state encode slow (the review's 1M-item doc took ~170 ms).
    const src = new Y.Doc();
    const t = src.getText("t");
    let sv = Y.encodeStateVector(src);
    for (let k = 0; k < 3; k++) {
      src.transact(() => {
        for (let i = 0; i < 80_000; i++) t.insert(0, "a");
      });
      victim.sendUpdate(Y.encodeStateAsUpdate(src, sv));
      sv = Y.encodeStateVector(src);
    }
    await waitFor(() => h.sync.store.boards.get(B)!.doc.getText("t").length === 240_000, "doc grown", 10_000);
    const t0 = performance.now();
    Y.encodeStateAsUpdate(h.sync.store.boards.get(B)!.doc);
    const encodeMs = performance.now() - t0;

    const v = connect(h, B, mint({ b: B, l: "linkseckick00001", r: "viewer" }));
    v.auto = false;
    await v.opened;
    // This client runs in the test process: decoding the answer here would be counted as the server's time.
    v.ws.removeAllListeners("message");
    for (let i = 0; i < 400; i++) v.sendRaw(syncStep1);
    await sleep(10);
    const k0 = performance.now();
    const r = await fetch(h.internalBase + `/internal/docs/${B}/kick`, {
      method: "POST",
      signal: AbortSignal.timeout(3000),
      headers: { authorization: "Bearer " + KEYS.internalBearer, "content-type": "application/json" },
      body: JSON.stringify({ userId: "victimvictim0001" }),
    });
    const kickMs = performance.now() - k0;
    assert.equal(r.status, 204);
    assert.ok(kickMs < Math.max(500, 4 * encodeMs), `kick took ${kickMs.toFixed(0)} ms (one encode ${encodeMs.toFixed(0)} ms)`);
    assert.equal((await victim.closed).code, 4003);
  } finally {
    await h.stop();
  }
});

// ---- P2: snapshots survive hostile values ----------------------------------------

test("TestSecP2BigIntSnapshot: a BigInt or a non-string mediaId does not break flush or the snapshot", { timeout: 30_000 }, async () => {
  const h = await startHarness();
  const B = "boardsecbig00001";
  h.go.addBoard(B);
  try {
    const ed = await connectSynced(h, B, mint({ b: B }));
    ed.doc.transact(() => {
      meta(ed.doc).set("x", 1n as unknown as string);
      meta(ed.doc).set("bin", new Uint8Array([1, 2]) as unknown as string);
      nodes(ed.doc).set(
        "imagenode001",
        nodeToY({ type: "image", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, data: { mediaId: { evil: 1 } as unknown as string } }),
      );
      nodes(ed.doc).set(
        "imagenode002",
        nodeToY({ type: "image", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, data: { mediaId: "mediamediamedia2" } }),
      );
    });
    await waitFor(() => h.sync.store.boards.get(B)!.pending.length === 0 && h.go.postedCount > 0, "posted");
    const r = await h.internal(`/internal/docs/${B}/flush`);
    assert.equal(r.status, 204);
    const stored = h.go.boards.get(B)!;
    assert.deepEqual(stored.refs, { media: ["mediamediamedia2"], unfurls: [] });
    assert.equal((stored.projection as { meta: Record<string, unknown> }).meta.x, undefined);
    await ed.close();
  } finally {
    await h.stop();
  }
});

// ---- P4: unloading -------------------------------------------------------------------

test("TestSecP4BoardGone: a deleted board with unsnapshotted edits is dropped, and open sockets close with 4004", { timeout: 30_000 }, async () => {
  const h = await startHarness({ store: { unloadDelayMs: 100 } });
  const B = "boardsecgone0001";
  const B2 = "boardsecgone0002";
  h.go.addBoard(B);
  h.go.addBoard(B2);
  try {
    // No socket left: the unload's snapshot gets a 404.
    const ed = await connectSynced(h, B, mint({ b: B }));
    meta(ed.doc).set("t", "z".repeat(10_000));
    await waitFor(() => h.go.postedCount > 0 && h.sync.store.boards.get(B)!.pending.length === 0, "posted");
    h.go.boards.delete(B);
    await ed.close();
    await waitFor(() => !h.sync.store.boards.has(B), "dropped", 3000);

    // Sockets open: the next post gets a 404.
    const e2 = await connectSynced(h, B2, mint({ b: B2 }));
    h.go.boards.delete(B2);
    meta(e2.doc).set("t", "after delete");
    assert.equal((await e2.closed).code, 4004);
    await waitFor(() => !h.sync.store.boards.has(B2), "dropped", 3000);
  } finally {
    await h.stop();
  }
});

test("TestSecP4SnapshotGiveUp: when snapshots keep failing, an idle board with every update stored still unloads", { timeout: 30_000 }, async () => {
  const h = await startHarness({ store: { unloadDelayMs: 50, snapshotGiveUpMs: 400 } });
  const B = "boardsecgive0001";
  h.go.addBoard(B);
  h.go.failPuts = true;
  try {
    const ed = await connectSynced(h, B, mint({ b: B }));
    meta(ed.doc).set("theme", "kept");
    await waitFor(() => h.go.postedCount > 0 && h.sync.store.boards.get(B)!.pending.length === 0, "posted");
    await ed.close();
    await waitFor(() => !h.sync.store.boards.has(B), "unloaded despite failing snapshots", 4000);
    assert.ok(h.go.calls.put >= 2);
    assert.equal(meta(h.go.storedDoc(B)).get("theme"), "kept", "nothing lost: the updates are stored");
  } finally {
    await h.stop();
  }
});

test("TestSecP4MemoryBudget: idle docs are unloaded to make room; past the budget new loads get 1013", { timeout: 30_000 }, async () => {
  const h = await startHarness({ store: { memoryBudget: 2_000_000 } });
  const [A, B, C] = ["boardsecmema0001", "boardsecmemb0001", "boardsecmemc0001"];
  for (const id of [A, B, C]) h.go.addBoard(id);
  try {
    const a = await connectSynced(h, A, mint({ b: A }));
    meta(a.doc).set("pad", "a".repeat(900_000));
    await waitFor(() => h.sync.store.boards.get(A)!.sizeEstimate > 900_000 && h.sync.store.boards.get(A)!.pending.length === 0 && h.go.postedCount > 0, "A posted");
    await a.close(); // A is now idle (unload timer 60 s in the harness)
    await waitFor(() => h.sync.store.boards.get(A)!.conns.size === 0, "A idle");
    const b = await connectSynced(h, B, mint({ b: B }));
    meta(b.doc).set("pad", "b".repeat(900_000));
    await waitFor(() => h.sync.store.boards.get(B)!.sizeEstimate > 900_000 && h.sync.store.boards.get(B)!.pending.length === 0, "B grown");
    assert.ok(h.sync.store.boards.has(A), "under budget: A stays loaded");

    // C: over budget. A is idle, so it is snapshotted and unloaded to make room.
    const c = await connectSynced(h, C, mint({ b: C }));
    await waitFor(() => !h.sync.store.boards.has(A), "A evicted");
    assert.ok(h.go.boards.get(A)!.snapshot, "A was snapshotted before unloading");
    meta(c.doc).set("pad", "c".repeat(900_000));
    await waitFor(() => h.sync.store.boards.get(C)!.sizeEstimate > 900_000 && h.sync.store.boards.get(C)!.pending.length === 0, "C grown");

    // B and C are both in use and over the budget: a new load is refused, a loaded board still accepts sockets.
    const again = connect(h, A, mint({ b: A }));
    assert.equal((await again.closed).code, 1013);
    assert.ok(!h.sync.store.boards.has(A));
    const b2 = await connectSynced(h, B, mint({ b: B, u: "useruseruserb002" }));
    assert.equal(b2.closeCode, null);
    for (const x of [b, b2, c]) await x.close();
  } finally {
    await h.stop();
  }
});
