import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { deriveKeys, loadSecret, parseTicket, signTicket, TicketVerifier } from "../src/auth.ts";
import { connect, mint, startHarness, waitFor } from "./helpers.ts";

const here = dirname(fileURLToPath(import.meta.url));
const vectors = JSON.parse(readFileSync(join(here, "..", "..", "docs", "testdata", "ticket-vectors.json"), "utf8")) as {
  secret: string;
  internalBearer: string;
  vectors: { name: string; payload?: Record<string, unknown>; ticket: string; valid: boolean }[];
};

// Vector clock pin from docs/contracts.md.
const PINNED = 1899999000 * 1000;

test("vectors: internal bearer derivation", () => {
  assert.equal(deriveKeys(vectors.secret).internalBearer, vectors.internalBearer);
});

for (const v of vectors.vectors) {
  test(`vectors: ${v.name} is ${v.valid ? "valid" : "invalid"}`, () => {
    const keys = deriveKeys(vectors.secret);
    const r = parseTicket(v.ticket, keys.ticketKey);
    assert.equal(r.ok, v.valid, r.ok ? "accepted" : `rejected: ${r.reason}`);
    if (r.ok) assert.deepEqual(r.payload, v.payload);

    // Full connection check with the pinned clock.
    const verifier = new TicketVerifier(keys, "https://loom.example.com", () => PINNED);
    const board = (v.payload?.b as string) ?? "aaaabbbbccccdddd";
    const full = verifier.verify(v.ticket, board, "https://loom.example.com");
    assert.equal(full.ok, v.valid);
  });
}

test("vectors: re-signing a valid payload reproduces the ticket", () => {
  const keys = deriveKeys(vectors.secret);
  for (const v of vectors.vectors.filter((x) => x.valid)) {
    assert.equal(signTicket(v.payload!, keys.ticketKey), v.ticket);
  }
});

test("verifier: replay, expiry, board, origin", () => {
  const keys = deriveKeys(vectors.secret);
  const editor = vectors.vectors.find((x) => x.name === "editor")!;
  let now = PINNED;
  const ver = new TicketVerifier(keys, "https://loom.example.com/", () => now);
  const board = "aaaabbbbccccdddd";
  assert.deepEqual(ver.verify(editor.ticket, board, "https://evil.example.com"), { ok: false, reason: "origin" });
  assert.deepEqual(ver.verify(editor.ticket, board, undefined), { ok: false, reason: "origin" });
  assert.deepEqual(ver.verify(editor.ticket, "otherboard000000", "https://loom.example.com"), { ok: false, reason: "board" });
  // The rejections above did not burn the ticket.
  assert.equal(ver.verify(editor.ticket, board, "https://loom.example.com").ok, true);
  assert.deepEqual(ver.verify(editor.ticket, board, "https://loom.example.com"), { ok: false, reason: "replay" });

  const anon = vectors.vectors.find((x) => x.name === "anon-viewer")!;
  now = 1900000000 * 1000; // exp reached
  assert.deepEqual(ver.verify(anon.ticket, board, "https://loom.example.com"), { ok: false, reason: "expired" });
});

test("verifier: seen set expires entries at exp + 60 s", () => {
  const keys = deriveKeys(vectors.secret);
  let now = 1000_000;
  const ver = new TicketVerifier(keys, "https://loom.test", () => now);
  assert.equal(ver.seen.claim("j1", 1000 + 10), true);
  assert.equal(ver.seen.claim("j1", 1000 + 10), false);
  now = (1000 + 10 + 60) * 1000;
  ver.seen.sweep();
  assert.equal(ver.seen.size, 0);
});

test("parse: malformed and role-shape tickets are rejected", () => {
  const keys = deriveKeys(vectors.secret);
  const base = { v: 1, b: "b", u: "u", l: "", r: "editor", n: "n", c: "#000000", a: "", exp: 1, se: 1, j: "j" };
  assert.equal(parseTicket(signTicket({ ...base, u: "u", l: "l" }, keys.ticketKey), keys.ticketKey).ok, false);
  assert.equal(parseTicket(signTicket({ ...base, u: "", l: "" }, keys.ticketKey), keys.ticketKey).ok, false);
  assert.equal(parseTicket(signTicket({ ...base, u: "", l: "l", r: "editor" }, keys.ticketKey), keys.ticketKey).ok, false);
  assert.equal(parseTicket(signTicket({ ...base, r: "admin" }, keys.ticketKey), keys.ticketKey).ok, false);
  assert.equal(parseTicket("nodot", keys.ticketKey).ok, false);
  assert.equal(parseTicket("a.b.c", keys.ticketKey).ok, false);
  assert.equal(parseTicket(signTicket(base, keys.ticketKey) + "=", keys.ticketKey).ok, false);
});

test("secret: short secrets fail fast, _FILE is trimmed", () => {
  assert.throws(() => deriveKeys("too-short"), /at least 32 bytes/);
  assert.throws(() => loadSecret({ LOOM_SYNC_SECRET: "x".repeat(31) }), /at least 32 bytes/);
  assert.throws(() => loadSecret({}), /required/);
  const dir = mkdtempSync(join(tmpdir(), "loom-sync-"));
  try {
    const f = join(dir, "secret");
    writeFileSync(f, vectors.secret + "\n");
    assert.equal(loadSecret({ LOOM_SYNC_SECRET_FILE: f }), vectors.secret);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("upgrade: bad signature, replay, bad origin and board mismatch get HTTP 401", async () => {
  const h = await startHarness();
  try {
    h.go.addBoard("board0000000001");
    const t = mint({ b: "board0000000001" });

    const ok = connect(h, "board0000000001", t);
    assert.equal(await ok.rejectedStatus, null);
    await ok.opened;

    const replay = connect(h, "board0000000001", t);
    assert.equal(await replay.rejectedStatus, 401);

    const forged = connect(h, "board0000000001", mint({ b: "board0000000001" }).slice(0, -2) + "AA");
    assert.equal(await forged.rejectedStatus, 401);

    const badOrigin = connect(h, "board0000000001", mint({ b: "board0000000001" }), "https://evil.test");
    assert.equal(await badOrigin.rejectedStatus, 401);

    const noOrigin = connect(h, "board0000000001", mint({ b: "board0000000001" }), null);
    assert.equal(await noOrigin.rejectedStatus, 401);

    const mismatch = connect(h, "board0000000001", mint({ b: "board0000000002" }));
    assert.equal(await mismatch.rejectedStatus, 401);

    const expired = connect(h, "board0000000001", mint({ b: "board0000000001", exp: Math.floor(Date.now() / 1000) - 1 }));
    assert.equal(await expired.rejectedStatus, 401);

    const v2 = connect(h, "board0000000001", mint({ b: "board0000000001", v: 2 }));
    assert.equal(await v2.rejectedStatus, 401);

    const missing = connect(h, "board0000000001", "");
    assert.equal(await missing.rejectedStatus, 401);

    await ok.close();
    await waitFor(() => h.sync.store.boards.get("board0000000001")?.conns.size === 0, "detach");
  } finally {
    await h.stop();
  }
});

test("internal API requires the bearer", async () => {
  const h = await startHarness();
  try {
    const health = await fetch(h.internalBase + "/healthz");
    assert.equal(health.status, 200);
    for (const p of ["/internal/docs/abcdefabcdef/flush", "/internal/docs/abcdefabcdef/kick", "/internal/encode", "/internal/project"]) {
      const r = await h.internal(p, {}, false);
      assert.equal(r.status, 401, p);
      const bad = await fetch(h.internalBase + p, { method: "POST", headers: { authorization: "Bearer " + "0".repeat(64) } });
      assert.equal(bad.status, 401, p);
    }
    const r = await h.internal("/internal/docs/abcdefabcdef/flush");
    assert.equal(r.status, 204); // not loaded: nothing to do
  } finally {
    await h.stop();
  }
});
