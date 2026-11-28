// y-websocket framing over one socket (docs/contracts.md §WebSocket protocol):
// sync and awareness messages, viewer enforcement, awareness ownership and
// identity, size caps, and the per-socket abuse limits (§Abuse limits).
import { WebSocket } from "ws";
import * as encoding from "lib0/encoding";
import * as decoding from "lib0/decoding";
import * as syncProtocol from "y-protocols/sync";
import * as awarenessProtocol from "y-protocols/awareness";
import type { PresenceUser } from "@loom/docschema";
import type { TicketPayload } from "./auth.ts";
import { MSG_AWARENESS, MSG_SYNC, type Board, type DocStore, type Peer, type Rate, type SendKind } from "./store.ts";
import { log } from "./log.ts";

export const MSG_QUERY_AWARENESS = 3;
export const MESSAGE_MAX_BYTES = 1024 * 1024;
export const VIEWER_WRITE_LIMIT = 50;
/** Close code for a socket that breaks the abuse limits (floods, oversized presence). */
export const CLOSE_POLICY = 1008;
/** Awareness entries longer than this are dropped unparsed (no strike: an honest select-all can get here). */
export const AWARENESS_RAW_MAX = 64 * 1024;
/** Selections are trimmed to this many ids when a state is over the size cap. */
const TRIM_IDS = 48;

/**
 * ws closes an over-long message with 1009 before any listener runs. The
 * contract wants 4008, so the server's socket class rewrites that one code.
 */
export class LoomSocket extends WebSocket {
  override close(code?: number, data?: string | Buffer): void {
    if (code === 1009) super.close(4008, "message too large");
    else super.close(code, data);
  }
}

/** A token bucket: `burst` at once, then one more every `everyMs`. */
export class Bucket {
  private tokens: number;
  private last: number;

  constructor(
    private rate: Rate,
    private now: () => number,
  ) {
    this.tokens = rate.burst;
    this.last = now();
  }

  take(): boolean {
    const t = this.now();
    this.tokens = Math.min(this.rate.burst, this.tokens + Math.max(0, t - this.last) / this.rate.everyMs);
    this.last = t;
    if (this.tokens < 1) return false;
    this.tokens--;
    return true;
  }
}

/** Presence identity from the ticket; clients cannot choose their own. */
export function presenceUser(t: TicketPayload, clientId: number): PresenceUser {
  if (t.u === "") {
    return { id: `anon:${t.l}:${clientId}`, name: "Guest", color: t.c, avatar: "", role: "viewer" };
  }
  return { id: t.u, name: t.n, color: t.c, avatar: t.a, role: t.r };
}

const sameIdentity = (a: TicketPayload, b: TicketPayload) => a.u !== "" && a.u === b.u;

const utf8 = new TextDecoder();

/** `base` with its selection lists cut short, for a state over the size cap. */
function trimSelections(base: Record<string, unknown>): Record<string, unknown> {
  const out = { ...base };
  if (Array.isArray(out.sel)) out.sel = out.sel.slice(0, TRIM_IDS);
  const drag = out.drag as Record<string, unknown> | null | undefined;
  if (drag && typeof drag === "object" && Array.isArray(drag.ids)) out.drag = { ...drag, ids: drag.ids.slice(0, TRIM_IDS) };
  return out;
}

export class Conn implements Peer {
  ownedClientId: number | null = null;
  droppedWrites = 0;
  /** Abuse-limit violations; the socket is closed with 1008 at opts.strikeLimit. */
  strikes = 0;
  /** The socket is gone or going (either side); no more sends. */
  closing = false;
  /**
   * The server closed this socket (kick, role change, se, caps). ws keeps
   * emitting messages until the peer answers the close frame, so everything
   * after this point is dropped: a kicked editor must not keep writing.
   */
  revoked = false;
  alive = true;
  /** Extra send-buffer room for full-state answers still draining (see send). */
  private allowance = 0;
  private seTimer: NodeJS.Timeout | null = null;
  private killTimer: NodeJS.Timeout | null = null;
  private step1: Bucket;
  private query: Bucket;
  private presence: Bucket;

  constructor(
    readonly ws: WebSocket,
    readonly ticket: TicketPayload,
    readonly board: Board,
    private store: DocStore,
    now: () => number,
  ) {
    const ms = ticket.se * 1000 - now();
    // setTimeout overflows above 2^31-1 ms; a session never lasts that long anyway.
    this.seTimer = setTimeout(() => this.close(4010, "session expired"), Math.max(0, Math.min(ms, 2 ** 31 - 1)));
    const o = store.opts;
    this.step1 = new Bucket(this.canWrite ? o.syncStep1Editor : o.syncStep1Viewer, now);
    this.query = new Bucket(o.queryAwareness, now);
    this.presence = new Bucket(o.awarenessRate, now);
  }

  get guest(): boolean {
    return this.ticket.l !== "";
  }

  get canWrite(): boolean {
    return this.ticket.r === "editor" || this.ticket.r === "owner";
  }

  /**
   * Sends unless the socket is backed up. Past opts.sendBufferMax buffered
   * bytes (plus room for a full-state answer that is still draining),
   * presence is dropped and anything else cuts the socket off: document
   * updates cannot be skipped, and an unread socket must not grow without
   * bound.
   */
  send(data: Uint8Array, kind: SendKind = "sync"): void {
    if (this.closing || this.ws.readyState !== WebSocket.OPEN) return;
    const max = this.store.opts.sendBufferMax;
    const buffered = this.ws.bufferedAmount;
    if (buffered <= max) this.allowance = 0;
    else if (kind === "presence") return;
    else if (buffered > max + this.allowance) {
      this.cutOff(buffered);
      return;
    }
    this.ws.send(data, (err) => {
      if (err) this.close(1011, "send failed");
    });
    if (kind === "state") this.allowance += data.byteLength;
  }

  /** A peer that doesn't read: terminate at once, as a close frame would only queue behind the backlog. */
  private cutOff(buffered: number): void {
    this.closing = true;
    this.revoked = true;
    this.clearTimers();
    log.warn("socket send buffer full, terminated", { board: this.board.id, user: this.ticket.u, link: this.ticket.l, buffered });
    this.ws.terminate();
  }

  close(code: number, reason: string): void {
    if (this.closing) return;
    this.closing = true;
    this.revoked = true;
    this.clearTimers();
    // A peer that never answers the close frame is cut off.
    this.killTimer = setTimeout(() => this.ws.terminate(), 5000);
    log.info("socket closed by server", { board: this.board.id, user: this.ticket.u, link: this.ticket.l, code, reason });
    this.ws.close(code, reason);
  }

  /** Counts one abuse-limit violation; enough of them close the socket. */
  private strike(reason: string): void {
    this.strikes++;
    if (this.strikes === 1 || this.strikes % 10 === 0) {
      log.debug("abuse limit", { board: this.board.id, user: this.ticket.u, link: this.ticket.l, reason, strikes: this.strikes });
    }
    if (this.strikes >= this.store.opts.strikeLimit) this.close(CLOSE_POLICY, reason);
  }

  clearTimers(): void {
    if (this.seTimer) clearTimeout(this.seTimer);
    this.seTimer = null;
  }

  /** The socket has fully closed. */
  closed(): void {
    this.closing = true;
    this.clearTimers();
    if (this.killTimer) clearTimeout(this.killTimer);
    this.killTimer = null;
  }

  /** The board is loaded: start the sync handshake. */
  onReady(): void {
    const doc = this.board.doc;
    // Viewers are not asked for their state: anything they sent back would be dropped.
    if (this.canWrite) {
      const enc = encoding.createEncoder();
      encoding.writeVarUint(enc, MSG_SYNC);
      syncProtocol.writeSyncStep1(enc, doc);
      this.send(encoding.toUint8Array(enc));
    }
    this.sendAwarenessStates();
  }

  private sendAwarenessStates(): void {
    const ids = [...this.board.awareness.getStates().keys()];
    if (ids.length === 0) return;
    this.send(this.board.awarenessMessage(ids, this.guest), "presence");
  }

  /** Entry point for every incoming message. */
  receive(data: Uint8Array): void {
    if (this.revoked) return;
    if (this.board.state === "loading") {
      this.store.enqueue(this.board, this, data);
      return;
    }
    this.handle(data);
  }

  handle(data: Uint8Array): void {
    if (this.board.state !== "ready" || this.revoked) return;
    // Messages replayed after a load can belong to a socket that has since
    // gone; its document updates still count, its presence does not.
    try {
      const dec = decoding.createDecoder(data);
      const type = decoding.readVarUint(dec);
      switch (type) {
        case MSG_SYNC:
          this.handleSync(dec);
          break;
        case MSG_AWARENESS:
          if (!this.closing) this.handleAwareness(decoding.readVarUint8Array(dec));
          break;
        case MSG_QUERY_AWARENESS:
          if (this.closing) break;
          if (this.query.take()) this.sendAwarenessStates();
          else this.strike("too many awareness queries");
          break;
        default:
          // y-websocket's auth message (2) and unknown types are ignored.
          break;
      }
    } catch (err) {
      log.warn("malformed message", { board: this.board.id, user: this.ticket.u, err });
      this.close(1007, "malformed message");
    }
  }

  private handleSync(dec: decoding.Decoder): void {
    const sub = decoding.readVarUint(dec);
    if (sub === syncProtocol.messageYjsSyncStep1) {
      if (this.closing) return;
      // Each answer can be a full encode of the doc: viewers get one per
      // connection (then a few a minute), editors a small burst.
      if (!this.step1.take()) {
        this.strike("too many sync requests");
        return;
      }
      const enc = encoding.createEncoder();
      encoding.writeVarUint(enc, MSG_SYNC);
      syncProtocol.readSyncStep1(dec, enc, this.board.doc);
      this.send(encoding.toUint8Array(enc), "state");
      return;
    }
    if (sub !== syncProtocol.messageYjsSyncStep2 && sub !== syncProtocol.messageYjsUpdate) {
      throw new Error(`unknown sync message ${sub}`);
    }
    if (!this.canWrite) {
      this.droppedWrites++;
      if (this.droppedWrites >= VIEWER_WRITE_LIMIT) this.close(4003, "viewers cannot edit");
      return;
    }
    const update = decoding.readVarUint8Array(dec);
    if (this.board.wouldExceed(update.byteLength, this.store.opts.docMaxBytes)) {
      log.warn("document size cap reached", { board: this.board.id, bytes: this.board.sizeEstimate });
      this.close(4008, "document too large");
      return;
    }
    this.board.applyFromPeer(update, this);
  }

  /** Claims `id` for this socket; false if another socket owns it. */
  private claim(id: number): boolean {
    if (this.ownedClientId !== null) return id === this.ownedClientId;
    const owner = this.board.owners.get(id);
    if (owner && owner !== this) {
      // A reconnecting tab reuses its client id while the old socket may still
      // be half-open. Hand the id over only within the same signed-in user.
      if (!sameIdentity(owner.ticket, this.ticket)) return false;
      owner.ownedClientId = null;
    }
    this.ownedClientId = id;
    this.board.owners.set(id, this);
    return true;
  }

  private handleAwareness(update: Uint8Array): void {
    // Every accepted update is relayed to every socket on the board.
    if (!this.presence.take()) return;
    const max = this.store.opts.awarenessStateMax;
    const dec = decoding.createDecoder(update);
    const n = decoding.readVarUint(dec);
    const out: { id: number; clock: number; state: unknown }[] = [];
    for (let i = 0; i < n; i++) {
      const id = decoding.readVarUint(dec);
      const clock = decoding.readVarUint(dec);
      // A varstring is a varuint length plus UTF-8 bytes: measure before parsing.
      const raw = decoding.readVarUint8Array(dec);
      if (raw.byteLength > AWARENESS_RAW_MAX) continue;
      let state: unknown = JSON.parse(utf8.decode(raw));
      if (!this.claim(id)) {
        log.debug("foreign awareness client id rejected", { board: this.board.id, user: this.ticket.u, clientId: id });
        continue;
      }
      if (state !== null) {
        // null is a removal and stays one; anything else carries the ticket identity.
        let base = typeof state === "object" && !Array.isArray(state) ? (state as Record<string, unknown>) : {};
        if (raw.byteLength > max) {
          base = trimSelections(base);
          if (Buffer.byteLength(JSON.stringify(base)) > max) {
            this.strike("awareness state too large");
            continue;
          }
        }
        state = { ...base, user: presenceUser(this.ticket, id) };
      }
      out.push({ id, clock, state });
    }
    if (out.length === 0) return;
    const enc = encoding.createEncoder();
    encoding.writeVarUint(enc, out.length);
    for (const e of out) {
      encoding.writeVarUint(enc, e.id);
      encoding.writeVarUint(enc, e.clock);
      encoding.writeVarString(enc, JSON.stringify(e.state));
    }
    awarenessProtocol.applyAwarenessUpdate(this.board.awareness, encoding.toUint8Array(enc), this);
  }
}
