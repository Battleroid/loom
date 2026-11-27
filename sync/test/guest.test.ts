// Guests (tickets with `l`) see collaborators anonymised; signed-in members see real identities.
import { test } from "node:test";
import assert from "node:assert/strict";
import * as decoding from "lib0/decoding";
import { anonUser, presenceKey } from "../src/anon.ts";
import { KEYS, connectSynced, mint, startHarness, waitFor, type Client } from "./helpers.ts";

const BOARD = "boardguest000001";
const OTHER = "boardguest000002";

/** Every awareness entry this client was sent, raw (initial state included). */
function frames(c: Client): { id: number; state: any }[] {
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

const userOf = (c: Client, id: number) => (c.awareness.getStates().get(id) as any)?.user;

test("anonUser: names, no avatar, opaque ids stable per board", () => {
  const key = presenceKey(KEYS.ticketKey);
  const ada = { id: "useraaaauseraaaa", name: "Ada", color: "#112233", avatar: "/avatars/a.png", role: "owner" as const };
  const a1 = anonUser(ada, key, BOARD);
  assert.equal(a1.name, "Collaborator");
  assert.equal(a1.avatar, "");
  assert.equal(a1.color, "#112233");
  assert.equal(a1.role, "owner");
  assert.match(a1.id, /^p:[A-Za-z0-9_-]{16}$/);
  assert.ok(!a1.id.includes("useraaaa"));
  assert.equal(anonUser(ada, key, BOARD).id, a1.id, "stable on one board");
  assert.notEqual(anonUser(ada, key, OTHER).id, a1.id, "different on another board");
  assert.notEqual(anonUser(ada, presenceKey(Buffer.alloc(32, 7)), BOARD).id, a1.id, "keyed");
  const g = anonUser({ id: "anon:linklinklinklink:42", name: "Guest", color: "#000000", role: "viewer" }, key, BOARD);
  assert.equal(g.name, "Guest");
  assert.match(g.id, /^anon:[A-Za-z0-9_-]{16}$/);
  assert.ok(!g.id.includes("linklink"));
});

test("a guest socket sees others anonymised, live and in the initial state; members see real names", async () => {
  const h = await startHarness();
  h.go.addBoard(BOARD);
  try {
    const admin = await connectSynced(h, BOARD, mint({ b: BOARD, u: "useradmnuseradmn", n: "e2e-admin", a: "/avatars/x.png", r: "owner", c: "#112233" }));
    admin.awareness.setLocalState({ cursor: { x: 1, y: 2 } });
    await waitFor(() => !!h.sync.store.boards.get(BOARD)?.awareness.getStates().has(admin.doc.clientID), "admin state");

    // Initial state on connect.
    const g = await connectSynced(h, BOARD, mint({ b: BOARD, l: "linklinklinklink", r: "viewer" }));
    await waitFor(() => !!userOf(g, admin.doc.clientID), "guest sees admin");
    const seen = userOf(g, admin.doc.clientID);
    assert.equal(seen.name, "Collaborator");
    assert.equal(seen.avatar, "");
    assert.equal(seen.color, "#112233");
    assert.match(seen.id, /^p:/);
    assert.deepEqual((g.awareness.getStates().get(admin.doc.clientID) as any).cursor, { x: 1, y: 2 });

    // Live updates.
    admin.awareness.setLocalStateField("cursor", { x: 9, y: 9 });
    await waitFor(() => (g.awareness.getStates().get(admin.doc.clientID) as any)?.cursor?.x === 9, "live cursor");
    assert.equal(userOf(g, admin.doc.clientID).id, seen.id, "id stable across updates");

    // A second guest and an editor arrive.
    const g2 = await connectSynced(h, BOARD, mint({ b: BOARD, l: "linkzzzzlinkzzzz", r: "viewer", c: "#445566" }));
    g2.awareness.setLocalState({ cursor: { x: 3, y: 3 } });
    const bob = await connectSynced(h, BOARD, mint({ b: BOARD, u: "userbobbuserbobb", n: "e2e-bob", r: "editor" }));
    bob.awareness.setLocalState({ cursor: { x: 4, y: 4 } });

    await waitFor(() => !!userOf(g, g2.doc.clientID) && !!userOf(g, bob.doc.clientID), "guest sees g2 and bob");
    assert.equal(userOf(g, g2.doc.clientID).name, "Guest");
    assert.match(userOf(g, g2.doc.clientID).id, /^anon:/);
    assert.ok(!userOf(g, g2.doc.clientID).id.includes("linkzzzz"));
    assert.equal(userOf(g, bob.doc.clientID).name, "Collaborator");

    // Members are unaffected.
    await waitFor(() => !!userOf(bob, admin.doc.clientID) && !!userOf(bob, g2.doc.clientID), "bob sees admin and g2");
    assert.equal(userOf(bob, admin.doc.clientID).name, "e2e-admin");
    assert.equal(userOf(bob, admin.doc.clientID).id, "useradmnuseradmn");
    assert.equal(userOf(bob, admin.doc.clientID).avatar, "/avatars/x.png");
    assert.equal(userOf(bob, g2.doc.clientID).id, `anon:linkzzzzlinkzzzz:${g2.doc.clientID}`);

    // Nothing a guest was ever sent carries a real name, avatar or id.
    const raw = JSON.stringify(frames(g).concat(frames(g2)));
    for (const leak of ["e2e-admin", "e2e-bob", "useradmn", "userbobb", "/avatars/", "linkzzzz", "linklink"]) {
      assert.ok(!raw.includes(leak), `guest frames leak ${leak}`);
    }

    // Removal still reaches the guest.
    await admin.close();
    await waitFor(() => !g.awareness.getStates().has(admin.doc.clientID), "removal");
    await Promise.all([g.close(), g2.close(), bob.close()]);
  } finally {
    await h.stop();
  }
});
