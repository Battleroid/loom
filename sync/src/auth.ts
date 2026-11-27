// Ticket and internal-bearer verification (docs/contracts.md §Shared secret,
// §Socket ticket).
import { createHmac, timingSafeEqual } from "node:crypto";
import { readFileSync } from "node:fs";
import type { Role } from "@loom/docschema";

export const MIN_SECRET_BYTES = 32;

export interface Keys {
  ticketKey: Buffer;
  /** Lowercase hex of internalKey, as sent in `Authorization: Bearer …`. */
  internalBearer: string;
}

export function deriveKeys(secret: string | Buffer): Keys {
  const s = typeof secret === "string" ? Buffer.from(secret, "utf8") : secret;
  if (s.length < MIN_SECRET_BYTES) {
    throw new Error(`LOOM_SYNC_SECRET must be at least ${MIN_SECRET_BYTES} bytes`);
  }
  return {
    ticketKey: createHmac("sha256", s).update("loom ticket v1").digest(),
    internalBearer: createHmac("sha256", s).update("loom internal v1").digest("hex"),
  };
}

/**
 * Reads the secret from LOOM_SYNC_SECRET, or from the file named by
 * LOOM_SYNC_SECRET_FILE with surrounding whitespace trimmed (so a trailing
 * newline from `echo` or a Docker secret does not become part of the key).
 */
export function loadSecret(env: NodeJS.ProcessEnv): string {
  let secret = env.LOOM_SYNC_SECRET;
  if (!secret && env.LOOM_SYNC_SECRET_FILE) {
    secret = readFileSync(env.LOOM_SYNC_SECRET_FILE, "utf8").trim();
  }
  if (!secret) throw new Error("LOOM_SYNC_SECRET or LOOM_SYNC_SECRET_FILE is required");
  if (Buffer.byteLength(secret, "utf8") < MIN_SECRET_BYTES) {
    throw new Error(`LOOM_SYNC_SECRET must be at least ${MIN_SECRET_BYTES} bytes`);
  }
  return secret;
}

export interface TicketPayload {
  v: 1;
  b: string;
  u: string;
  l: string;
  r: Role;
  n: string;
  c: string;
  a: string;
  exp: number;
  se: number;
  j: string;
}

export type TicketResult =
  | { ok: true; payload: TicketPayload }
  | { ok: false; reason: string };

const ROLES: readonly Role[] = ["viewer", "editor", "owner"];
const B64URL_RE = /^[A-Za-z0-9_-]+$/;

function safeEqualStr(a: string, b: string): boolean {
  const ab = Buffer.from(a, "utf8");
  const bb = Buffer.from(b, "utf8");
  return ab.length === bb.length && timingSafeEqual(ab, bb);
}

export function signTicket(payload: object, ticketKey: Buffer): string {
  const body = Buffer.from(JSON.stringify(payload), "utf8").toString("base64url");
  const sig = createHmac("sha256", ticketKey).update(body).digest("base64url");
  return `${body}.${sig}`;
}

/**
 * Checks signature, `v` and payload shape. Does not check `exp`, `j`, `b` or
 * Origin; see TicketVerifier.verify for the full connection check.
 */
export function parseTicket(ticket: string, ticketKey: Buffer): TicketResult {
  if (typeof ticket !== "string" || ticket.length > 4096) return { ok: false, reason: "malformed" };
  const dot = ticket.indexOf(".");
  if (dot <= 0 || dot !== ticket.lastIndexOf(".")) return { ok: false, reason: "malformed" };
  const body = ticket.slice(0, dot);
  const sig = ticket.slice(dot + 1);
  if (!B64URL_RE.test(body) || !B64URL_RE.test(sig)) return { ok: false, reason: "malformed" };
  // Compare the canonical re-encoding, not decoded bytes: Node's base64
  // decoder is lenient about trailing bits, so decoded comparison would
  // accept more than one spelling of a signature.
  const want = createHmac("sha256", ticketKey).update(body).digest("base64url");
  if (!safeEqualStr(sig, want)) return { ok: false, reason: "signature" };

  let p: Record<string, unknown>;
  try {
    p = JSON.parse(Buffer.from(body, "base64url").toString("utf8"));
  } catch {
    return { ok: false, reason: "malformed" };
  }
  if (!p || typeof p !== "object") return { ok: false, reason: "malformed" };
  if (p.v !== 1) return { ok: false, reason: "version" };
  for (const k of ["b", "u", "l", "r", "n", "c", "a", "j"] as const) {
    if (typeof p[k] !== "string") return { ok: false, reason: "malformed" };
  }
  for (const k of ["exp", "se"] as const) {
    if (typeof p[k] !== "number" || !Number.isFinite(p[k])) return { ok: false, reason: "malformed" };
  }
  if (!ROLES.includes(p.r as Role)) return { ok: false, reason: "malformed" };
  if ((p.u === "") === (p.l === "")) return { ok: false, reason: "malformed" };
  if (p.l !== "" && p.r !== "viewer") return { ok: false, reason: "malformed" };
  if (!p.b || !p.j) return { ok: false, reason: "malformed" };
  return { ok: true, payload: p as unknown as TicketPayload };
}

/** Single-use `j` set; each entry lives until `exp` + 60 s. */
export class SeenSet {
  private seen = new Map<string, number>();
  constructor(private now: () => number) {}

  /** Returns false if `j` was already used. */
  claim(j: string, expSec: number): boolean {
    const now = this.now();
    if (this.seen.size > 1024) this.sweep(now);
    const until = this.seen.get(j);
    if (until !== undefined && until > now) return false;
    this.seen.set(j, expSec * 1000 + 60_000);
    return true;
  }

  sweep(now = this.now()): void {
    for (const [j, until] of this.seen) if (until <= now) this.seen.delete(j);
  }

  get size(): number {
    return this.seen.size;
  }
}

export class TicketVerifier {
  readonly seen: SeenSet;
  private readonly origin: string;

  constructor(
    private keys: Keys,
    publicUrl: string,
    private now: () => number,
  ) {
    this.origin = new URL(publicUrl).origin;
    this.seen = new SeenSet(now);
  }

  /** Full connection check for `/ws/{boardId}?t=…`. */
  verify(ticket: string | null, boardId: string, origin: string | undefined): TicketResult {
    if (!origin || origin !== this.origin) return { ok: false, reason: "origin" };
    if (!ticket) return { ok: false, reason: "missing" };
    const r = parseTicket(ticket, this.keys.ticketKey);
    if (!r.ok) return r;
    const p = r.payload;
    if (p.exp * 1000 <= this.now()) return { ok: false, reason: "expired" };
    if (p.se * 1000 <= this.now()) return { ok: false, reason: "session-expired" };
    if (p.b !== boardId) return { ok: false, reason: "board" };
    // Claimed last, so a ticket rejected for another reason is not burned.
    if (!this.seen.claim(p.j, p.exp)) return { ok: false, reason: "replay" };
    return r;
  }

  checkBearer(header: string | undefined): boolean {
    if (!header || !header.startsWith("Bearer ")) return false;
    return safeEqualStr(header.slice(7), this.keys.internalBearer);
  }
}
