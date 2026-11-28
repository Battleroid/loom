import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import * as encoding from "lib0/encoding";
import * as decoding from "lib0/decoding";
import * as syncProtocol from "y-protocols/sync";
import { nodes, nodeToY, newId, toJSON } from "@loom/docschema";
import { connect, connectSynced, mint, rawAwareness, sleep, startHarness, waitFor, type Client } from "./helpers.ts";

const BOARD = "boardsync0000001";

function addNote(c: Client, text: string, id = newId()): string {
  c.doc.transact(() => {
    nodes(c.doc).set(id, nodeToY({ type: "note", x: 1, y: 2, w: 240, h: 160, z: 0, rot: 0, locked: false, style: {}, by: "u", at: 1, text }));
  });
  return id;
}

function awarenessFrames(c: Client): { id: number; state: any }[] {
  const out: { id: number; state: any }[] = [];
  for (const m of c.received) {
    const d = decoding.createDecoder(m);
    if (decoding.readVarUint(d) !== 1) continue;
    const u = decoding.createDecoder(decoding.readVarUint8Array(d));
    const n = decoding.readVarUint(u);
    for (let i = 0; i < n; i++) {
      const id = decoding.readVarUint(u);
      decoding.readVarUint(u);
      out.push({ id, state: JSON.parse(decoding.readVarString(u)) });
    }
  }
  return out;
}

function noteTexts(doc: Y.Doc): string[] {
  return Object.values(toJSON(doc).nodes).map((n) => n.text ?? "").sort();
}

test("two editors converge and a third socket sees both", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const a = await connectSynced(h, BOARD, mint({ b: BOARD, u: "useraaaauseraaaa" }));
    const b = await connectSynced(h, BOARD, mint({ b: BOARD, u: "userbbbbuserbbbb" }));
    addNote(a, "from a");
    addNote(b, "from b");
    // Concurrent edits to the same text.
    const id = addNote(a, "shared");
    await waitFor(() => b.doc.getMap("nodes").has(id), "b sees shared note");
    const ta = (nodes(a.doc).get(id)!.get("text") as Y.Text);
    const tb = (nodes(b.doc).get(id)!.get("text") as Y.Text);
    ta.insert(0, "A");
    tb.insert(6, "B");
    await waitFor(() => ta.toString() === tb.toString() && ta.length === 8, "text converges");
    assert.deepEqual(noteTexts(a.doc), noteTexts(b.doc));
    assert.equal(noteTexts(a.doc).length, 3);

    const v = await connectSynced(h, BOARD, mint({ b: BOARD, r: "viewer", u: "userccccuserccccc".slice(0, 16) }));
    assert.deepEqual(noteTexts(v.doc), noteTexts(a.doc));
    await Promise.all([a.close(), b.close(), v.close()]);
  } finally {
    await h.stop();
  }
});

test("a viewer's update is dropped and not persisted, its SyncStep1 is answered", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const editor = await connectSynced(h, BOARD, mint({ b: BOARD }));
    addNote(editor, "editor note");
    await waitFor(() => h.go.postedCount === 1, "positive control: editor update posted");

    const viewer = connect(h, BOARD, mint({ b: BOARD, r: "viewer", u: "viewer00viewer00" }));
    viewer.auto = false;
    await viewer.opened;
    // SyncStep1 from a viewer gets a SyncStep2 back.
    const enc = encoding.createEncoder();
    encoding.writeVarUint(enc, 0);
    syncProtocol.writeSyncStep1(enc, viewer.doc);
    viewer.sendRaw(encoding.toUint8Array(enc));
    await waitFor(() => viewer.syncStep2Count === 1, "step2 reply");
    assert.deepEqual(noteTexts(viewer.doc), ["editor note"]);

    // The viewer's own edit, sent as an update and as a step2.
    const vdoc = new Y.Doc();
    nodes(vdoc).set(newId(), nodeToY({ type: "note", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, text: "viewer note" }));
    const upd = Y.encodeStateAsUpdate(vdoc);
    viewer.sendUpdate(upd);
    const e2 = encoding.createEncoder();
    encoding.writeVarUint(e2, 0);
    syncProtocol.writeSyncStep2(e2, vdoc);
    viewer.sendRaw(encoding.toUint8Array(e2));

    // Both writes were handled (a viewer's second SyncStep1 is rate-limited now, so it is no barrier).
    const viewerConn = () => [...h.sync.store.boards.get(BOARD)!.conns].find((c) => c.ticket.u === "viewer00viewer00") as unknown as { droppedWrites: number };
    await waitFor(() => viewerConn().droppedWrites === 2, "both writes dropped");
    addNote(editor, "second");
    await waitFor(() => noteTexts(viewer.doc).length === 2, "viewer gets editor update");
    await waitFor(() => h.go.postedCount === 2, "second editor update posted");
    await sleep(150);
    assert.equal(h.go.postedCount, 2);
    assert.deepEqual(noteTexts(editor.doc), ["editor note", "second"]);
    assert.deepEqual(noteTexts(h.go.storedDoc(BOARD)), ["editor note", "second"]);
    const board = h.sync.store.boards.get(BOARD)!;
    const conn = [...board.conns].find((c) => c.ticket.u === "viewer00viewer00") as unknown as { droppedWrites: number };
    assert.equal(conn.droppedWrites, 2);
    assert.equal(viewer.closeCode, null);

    // 48 more makes 50: closed with 4003.
    for (let i = 0; i < 48; i++) viewer.sendUpdate(upd);
    assert.equal((await viewer.closed).code, 4003);
    assert.deepEqual(noteTexts(editor.doc), ["editor note", "second"]);
    await editor.close();
  } finally {
    await h.stop();
  }
});

test("awareness: user is overwritten from the ticket, foreign ids are rejected, close removes state", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const a = await connectSynced(h, BOARD, mint({ b: BOARD, u: "useraaaauseraaaa", n: "Ada", c: "#112233" }));
    const b = await connectSynced(h, BOARD, mint({ b: BOARD, u: "userbbbbuserbbbb", n: "Bo", r: "owner" }));
    const g = await connectSynced(h, BOARD, mint({ b: BOARD, l: "linklinklinklink", r: "viewer" }));

    a.awareness.setLocalState({ user: { id: "admin", name: "Mallory", role: "owner", color: "#000000" }, cursor: { x: 5, y: 6 } });
    await waitFor(() => b.awareness.getStates().has(a.doc.clientID), "b sees a");
    const seen = b.awareness.getStates().get(a.doc.clientID) as Record<string, any>;
    assert.deepEqual(seen.user, { id: "useraaaauseraaaa", name: "Ada", color: "#112233", avatar: "", role: "editor" });
    assert.deepEqual(seen.cursor, { x: 5, y: 6 });
    // Every socket gets awareness, the sender included.
    // (y-protocols ignores an echo of the local state, so read the raw frames.)
    await waitFor(() => awarenessFrames(a).some((e) => e.id === a.doc.clientID && e.state?.user?.id === "useraaaauseraaaa"), "a gets its own rewritten state");

    g.awareness.setLocalState({ user: { id: "useraaaauseraaaa", name: "Ada" } });
    await waitFor(() => a.awareness.getStates().has(g.doc.clientID), "a sees guest");
    assert.deepEqual((a.awareness.getStates().get(g.doc.clientID) as any).user, {
      id: `anon:linklinklinklink:${g.doc.clientID}`,
      name: "Guest",
      color: "#d9822b",
      avatar: "",
      role: "viewer",
    });

    // b tries to speak for a's client id (b already owns its own id) and for a brand-new id.
    b.awareness.setLocalState({ cursor: null });
    await waitFor(() => a.awareness.getStates().has(b.doc.clientID), "a sees b");
    b.sendAwareness(rawAwareness([{ id: a.doc.clientID, clock: 999, state: { cursor: { x: -1, y: -1 } } }]));
    b.sendAwareness(rawAwareness([{ id: 424242, clock: 1, state: { cursor: { x: 1, y: 1 } } }]));
    // A fresh socket whose first claim is someone else's id is refused too.
    const m = connect(h, BOARD, mint({ b: BOARD, u: "usermmmmusermmmm" }));
    await m.opened;
    m.sendAwareness(rawAwareness([{ id: a.doc.clientID, clock: 1000, state: { cursor: { x: -2, y: -2 } } }]));
    // Ordering probe: a's next update arrives after the bad messages were handled.
    a.awareness.setLocalStateField("cursor", { x: 7, y: 8 });
    await waitFor(() => (b.awareness.getStates().get(a.doc.clientID) as any)?.cursor?.x === 7, "probe");
    await sleep(50);
    const board = h.sync.store.boards.get(BOARD)!;
    assert.deepEqual((board.awareness.getStates().get(a.doc.clientID) as any).cursor, { x: 7, y: 8 });
    assert.equal(board.awareness.getStates().has(424242), false);
    assert.equal(board.owners.get(a.doc.clientID)?.ticket.u, "useraaaauseraaaa");

    // Null state stays a removal.
    g.sendAwareness(rawAwareness([{ id: g.doc.clientID, clock: 50, state: null }]));
    await waitFor(() => !a.awareness.getStates().has(g.doc.clientID), "guest removed itself");

    // Closing a socket removes its awareness state for everyone else.
    await a.close();
    await waitFor(() => !b.awareness.getStates().has(a.doc.clientID), "a's state removed on close");
    await Promise.all([b.close(), g.close(), m.close()]);
  } finally {
    await h.stop();
  }
});

test("awareness: a reconnecting tab of the same user takes over its client id", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const a1 = await connectSynced(h, BOARD, mint({ b: BOARD, u: "useraaaauseraaaa" }));
    a1.awareness.setLocalState({ cursor: { x: 1, y: 1 } });
    const board = await (async () => {
      await waitFor(() => !!h.sync.store.boards.get(BOARD)?.owners.has(a1.doc.clientID), "owned");
      return h.sync.store.boards.get(BOARD)!;
    })();
    const a2 = await connectSynced(h, BOARD, mint({ b: BOARD, u: "useraaaauseraaaa" }));
    a2.sendAwareness(rawAwareness([{ id: a1.doc.clientID, clock: 100, state: { cursor: { x: 2, y: 2 } } }]));
    await waitFor(() => (board.awareness.getStates().get(a1.doc.clientID) as any)?.cursor?.x === 2, "takeover");
    // The old socket closing no longer removes the state.
    await a1.close();
    await sleep(50);
    assert.equal(board.awareness.getStates().has(a1.doc.clientID), true);
    await a2.close();
    await waitFor(() => !board.awareness.getStates().has(a1.doc.clientID), "removed with new owner");
  } finally {
    await h.stop();
  }
});

test("kick: newRole closes 4012, without it 4003, selectors match user, link and all", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const u1 = await connectSynced(h, BOARD, mint({ b: BOARD, u: "user1111user1111" }));
    const u2 = await connectSynced(h, BOARD, mint({ b: BOARD, u: "user2222user2222" }));
    const g = await connectSynced(h, BOARD, mint({ b: BOARD, l: "linklinklinklink", r: "viewer" }));
    const other = await connectSynced(h, BOARD, mint({ b: BOARD, u: "user3333user3333" }));

    let r = await h.internal(`/internal/docs/${BOARD}/kick`, { userId: "user1111user1111", newRole: "viewer" });
    assert.equal(r.status, 204);
    assert.equal((await u1.closed).code, 4012);

    r = await h.internal(`/internal/docs/${BOARD}/kick`, { userId: "user2222user2222" });
    assert.equal(r.status, 204);
    assert.equal((await u2.closed).code, 4003);

    r = await h.internal(`/internal/docs/${BOARD}/kick`, { linkId: "linklinklinklink" });
    assert.equal((await g.closed).code, 4003);
    assert.equal(other.closeCode, null);

    r = await h.internal(`/internal/docs/${BOARD}/kick`, { newRole: "bogus" });
    assert.equal(r.status, 400);
    r = await h.internal(`/internal/docs/${BOARD}/kick`, { all: true, newRole: "owner" });
    assert.equal(r.status, 204);
    assert.equal((await other.closed).code, 4012);

    r = await h.internal(`/internal/docs/notloaded000000/kick`, { all: true });
    assert.equal(r.status, 204);
  } finally {
    await h.stop();
  }
});

test("kick: all with gone closes 4004 (the board's project was deleted); gone must be a boolean", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const u1 = await connectSynced(h, BOARD, mint({ b: BOARD, u: "user1111user1111" }));
    const g = await connectSynced(h, BOARD, mint({ b: BOARD, l: "linklinklinklink", r: "viewer" }));
    let r = await h.internal(`/internal/docs/${BOARD}/kick`, { all: true, gone: "yes" });
    assert.equal(r.status, 400);
    assert.equal(u1.closeCode, null);
    r = await h.internal(`/internal/docs/${BOARD}/kick`, { all: true, gone: true });
    assert.equal(r.status, 204);
    assert.equal((await u1.closed).code, 4004);
    assert.equal((await g.closed).code, 4004);
  } finally {
    await h.stop();
  }
});

test("nothing a socket sends after a server-side close is applied", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD, u: "user1111user1111" }));
    addNote(c, "before");
    await waitFor(() => h.go.postedCount === 1, "positive control posted");
    const board = h.sync.store.boards.get(BOARD)!;
    const conn = [...board.conns][0] as unknown as { close(code: number, r: string): void; receive(d: Uint8Array): void };
    // A peer that ignores the close frame keeps talking: simulate its frames arriving after the kick.
    conn.close(4003, "access revoked");
    const late = new Y.Doc();
    nodes(late).set("latenode0001", nodeToY({ type: "note", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, text: "after" }));
    const enc = encoding.createEncoder();
    encoding.writeVarUint(enc, 0);
    syncProtocol.writeUpdate(enc, Y.encodeStateAsUpdate(late));
    conn.receive(encoding.toUint8Array(enc));
    assert.equal((await c.closed).code, 4003);
    await sleep(150);
    assert.deepEqual(noteTexts(board.doc), ["before"]);
    assert.equal(h.go.postedCount, 1);
  } finally {
    await h.stop();
  }
});

test("se expiry closes the socket with 4010", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const se = Math.floor(Date.now() / 1000) + 1;
    const c = await connectSynced(h, BOARD, mint({ b: BOARD, se }));
    const t0 = Date.now();
    assert.equal((await c.closed).code, 4010);
    assert.ok(Date.now() >= se * 1000 - 50 && Date.now() - t0 < 2500);
    // A ticket already past se is refused outright.
    const late = connect(h, BOARD, mint({ b: BOARD, se: Math.floor(Date.now() / 1000) - 1 }));
    assert.equal(await late.rejectedStatus, 401);
  } finally {
    await h.stop();
  }
});

test("messages sent during a slow load are queued and applied afterwards", async () => {
  const h = await startHarness();
  const stored = h.go.addBoard(BOARD);
  // Existing content in Go: a snapshot plus one later update.
  const seed = new Y.Doc();
  nodes(seed).set("seednode0001", nodeToY({ type: "note", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, text: "seed" }));
  stored.snapshot = Y.encodeStateAsUpdate(seed);
  stored.snapshotSeq = 4;
  const sv = Y.encodeStateVector(seed);
  nodes(seed).set("seednode0002", nodeToY({ type: "note", x: 0, y: 0, w: 10, h: 10, z: 0, rot: 0, locked: false, style: {}, by: "", at: 0, text: "seed2" }));
  stored.updates = [{ seq: 5, data: Y.encodeStateAsUpdate(seed, sv) }];
  stored.nextSeq = 6;
  h.go.loadDelayMs = 400;
  try {
    const a = connect(h, BOARD, mint({ b: BOARD, u: "useraaaauseraaaa" }));
    const b = connect(h, BOARD, mint({ b: BOARD, u: "userbbbbuserbbbb" }));
    await Promise.all([a.opened, b.opened]);
    assert.equal(h.sync.store.boards.get(BOARD)!.state, "loading");
    // Edits and presence sent before the server has said anything.
    addNote(a, "early a");
    b.awareness.setLocalState({ cursor: { x: 3, y: 3 } });
    await sleep(50);
    assert.equal(h.sync.store.boards.get(BOARD)!.state, "loading");
    assert.ok(h.sync.store.boards.get(BOARD)!.queue.length >= 3);

    await waitFor(() => noteTexts(b.doc).length === 3, "b converges after load", 3000);
    assert.deepEqual(noteTexts(b.doc), ["early a", "seed", "seed2"]);
    await waitFor(() => a.awareness.getStates().has(b.doc.clientID), "queued awareness applied");
    await waitFor(() => h.go.postedCount >= 1, "early edit posted");
    // Loaded updates are not re-posted: only the early edit is new.
    const posted = h.go.boards.get(BOARD)!.updates.filter((u) => u.seq >= 6);
    const check = new Y.Doc();
    for (const u of posted) Y.applyUpdate(check, u.data);
    assert.ok(Object.values(toJSON(check).nodes).every((n) => n.text === "early a"));
    assert.equal(h.go.calls.load, 1);
    await Promise.all([a.close(), b.close()]);
  } finally {
    await h.stop();
  }
});

test("unknown board closes with 4004", async () => {
  const h = await startHarness();
  try {
    const c = connect(h, "missingboard0000", mint({ b: "missingboard0000" }));
    assert.equal((await c.closed).code, 4004);
    assert.equal(h.sync.store.boards.has("missingboard0000"), false);
  } finally {
    await h.stop();
  }
});

test("a message over 1 MiB closes with 4008", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    const ok = await connectSynced(h, BOARD, mint({ b: BOARD }));
    const big = new Uint8Array(1024 * 1024 + 1);
    c.sendRaw(big);
    assert.equal((await c.closed).code, 4008);
    assert.equal(ok.closeCode, null);
    await ok.close();
  } finally {
    await h.stop();
  }
});

test("an update taking the doc over the cap closes with 4008 and is not applied", async () => {
  const h = await startHarness({ store: { docMaxBytes: 64 * 1024 } });
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    addNote(c, "x".repeat(10_000));
    await waitFor(() => h.go.postedCount === 1, "small note posted");
    addNote(c, "y".repeat(80_000));
    assert.equal((await c.closed).code, 4008);
    await sleep(100);
    const texts = noteTexts(h.sync.store.boards.get(BOARD)!.doc);
    assert.deepEqual(texts.map((t) => t[0]), ["x"]);
  } finally {
    await h.stop();
  }
});

test("malformed messages close the socket", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const c = await connectSynced(h, BOARD, mint({ b: BOARD }));
    c.sendRaw(new Uint8Array([0, 9, 1, 2]));
    assert.equal((await c.closed).code, 1007);
  } finally {
    await h.stop();
  }
});
