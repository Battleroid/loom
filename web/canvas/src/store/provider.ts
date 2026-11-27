// LoomProvider: y-websocket framing over our own ticketed socket (docs/contracts.md §Socket ticket, §WebSocket protocol).
//
//   1. POST /api/boards/{id}/ticket (same-origin cookies) -> {ticket, ws, role, user}
//   2. open ws(s)://<host>/ws/{id}?t=<ticket>
//   3. sync step1 / step2 / update (type 0) and awareness (type 1), lib0 varint framed
//
// Every attempt fetches a fresh ticket: tickets are single use and short-lived (see docs/contracts.md). Network errors, 4001, 4010 and 4012
// reconnect with jittered backoff (4010/4012 at once on the first try). 4003 and 4004 stop for good and show a notice.
import * as Y from "yjs";
import * as syncProtocol from "y-protocols/sync";
import * as awarenessProtocol from "y-protocols/awareness";
import * as encoding from "lib0/encoding";
import * as decoding from "lib0/decoding";
import type { Role } from "@loom/docschema";
import type { Session, TicketUser } from "./session.ts";

const MSG_SYNC = 0;
const MSG_AWARENESS = 1;
const MSG_QUERY_AWARENESS = 3;

export const CLOSE = {
  badTicket: 4001,
  forbidden: 4003,
  gone: 4004,
  tooLarge: 4008,
  expired: 4010,
  roleChanged: 4012,
} as const;

export interface TicketResponse {
  ticket: string;
  ws: string;
  role: Role;
  user: TicketUser;
}

/** Backoff for attempt n (0-based): 0.5 s doubling to 15 s, ±25 % jitter. */
export function backoffDelay(attempt: number, rand = Math.random): number {
  const base = Math.min(15_000, 500 * 2 ** attempt);
  return Math.round(base * (0.75 + rand() * 0.5));
}

type Stop = { title: string; body: string };
class StopError extends Error {
  constructor(readonly stop: Stop) {
    super(stop.title);
  }
}

export interface ProviderOptions {
  boardId: string;
  doc: Y.Doc;
  awareness: awarenessProtocol.Awareness;
  session: Session;
  /** Called when the socket is closed with 4008 (a change was too large). */
  onTooLarge?: () => void;
}

export class LoomProvider {
  readonly doc: Y.Doc;
  readonly awareness: awarenessProtocol.Awareness;
  private session: Session;
  private boardId: string;
  private ws: WebSocket | null = null;
  private attempt = 0;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private stopped = false;
  private destroyed = false;
  /** True once the server's SyncStep2 arrived on the current socket. */
  synced = false;
  private opts: ProviderOptions;

  constructor(opts: ProviderOptions) {
    this.opts = opts;
    this.doc = opts.doc;
    this.awareness = opts.awareness;
    this.session = opts.session;
    this.boardId = opts.boardId;
    this.doc.on("update", this.onDocUpdate);
    this.awareness.on("update", this.onAwarenessUpdate);
    addEventListener("online", this.onOnline);
    addEventListener("pagehide", this.onPageHide);
    this.connect();
  }

  private async connect() {
    if (this.destroyed || this.stopped) return;
    this.timer = null;
    if (this.session.status.get() !== "offline") this.session.status.set("connecting");
    let t: TicketResponse;
    try {
      t = await this.fetchTicket();
    } catch (err) {
      if (err instanceof StopError) return this.stop(err.stop);
      return this.retry();
    }
    if (this.destroyed || this.stopped) return;
    this.session.role.set(t.role);
    if (t.user && typeof t.user === "object") this.session.user.set({ ...this.session.user.get(), ...t.user });
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const path = typeof t.ws === "string" && t.ws.startsWith("/ws/") ? t.ws : `/ws/${encodeURIComponent(this.boardId)}`;
    let ws: WebSocket;
    try {
      ws = new WebSocket(`${proto}//${location.host}${path}?t=${encodeURIComponent(t.ticket)}`);
    } catch {
      return this.retry();
    }
    ws.binaryType = "arraybuffer";
    this.ws = ws;
    this.synced = false;
    ws.onopen = () => this.onOpen(ws);
    ws.onmessage = (e) => this.onMessage(ws, e);
    ws.onclose = (e) => this.onClose(ws, e);
  }

  private async fetchTicket(): Promise<TicketResponse> {
    const res = await fetch(`/api/boards/${encodeURIComponent(this.boardId)}/ticket`, {
      method: "POST",
      credentials: "same-origin",
      headers: { Accept: "application/json" },
    });
    if (res.status === 403) throw new StopError({ title: "You don't have access to this board.", body: "Ask its owner to share it with you again." });
    if (res.status === 404) throw new StopError({ title: "This board no longer exists.", body: "It was deleted or moved." });
    if (!res.ok) throw new Error(`ticket ${res.status}`);
    const t = (await res.json()) as TicketResponse;
    if (!t || typeof t.ticket !== "string") throw new Error("bad ticket response");
    return t;
  }

  private send(ws: WebSocket | null, msg: Uint8Array<ArrayBufferLike>) {
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(msg as Uint8Array<ArrayBuffer>);
  }

  private onOpen(ws: WebSocket) {
    if (ws !== this.ws) return;
    const e = encoding.createEncoder();
    encoding.writeVarUint(e, MSG_SYNC);
    syncProtocol.writeSyncStep1(e, this.doc);
    this.send(ws, encoding.toUint8Array(e));
    // Re-set (not re-send) our state: peers dropped it with the old socket but kept its clock, so an unchanged
    // clock would be ignored until the 15 s renewal. Setting it bumps the clock; onAwarenessUpdate sends it.
    const local = this.awareness.getLocalState();
    if (local !== null) this.awareness.setLocalState({ ...local });
  }

  private onMessage(ws: WebSocket, ev: MessageEvent) {
    if (ws !== this.ws || !(ev.data instanceof ArrayBuffer)) return;
    const d = decoding.createDecoder(new Uint8Array(ev.data));
    const type = decoding.readVarUint(d);
    if (type === MSG_SYNC) {
      const e = encoding.createEncoder();
      encoding.writeVarUint(e, MSG_SYNC);
      const sub = syncProtocol.readSyncMessage(d, e, this.doc, this);
      // A viewer never sends SyncStep2 or updates: the sidecar drops them and kicks after 50.
      if (encoding.length(e) > 1 && this.session.canEdit()) this.send(ws, encoding.toUint8Array(e));
      if (sub === syncProtocol.messageYjsSyncStep2 && !this.synced) {
        this.synced = true;
        this.attempt = 0;
        this.session.status.set("connected");
        this.session.notice.set(null);
      }
    } else if (type === MSG_AWARENESS) {
      awarenessProtocol.applyAwarenessUpdate(this.awareness, decoding.readVarUint8Array(d), this);
    } else if (type === MSG_QUERY_AWARENESS) {
      this.sendAwareness([...this.awareness.getStates().keys()].filter((id) => id === this.doc.clientID));
    }
  }

  private onClose(ws: WebSocket, ev: CloseEvent) {
    if (ws !== this.ws) return;
    this.ws = null;
    this.synced = false;
    // Remote presence is stale once we are off the socket.
    const remote = [...this.awareness.getStates().keys()].filter((id) => id !== this.doc.clientID);
    if (remote.length) awarenessProtocol.removeAwarenessStates(this.awareness, remote, this);
    if (this.destroyed) return;
    switch (ev.code) {
      case CLOSE.forbidden:
        return this.stop({ title: "You no longer have access to this board.", body: "Your access was removed. Reload the page if it was given back." });
      case CLOSE.gone:
        return this.stop({ title: "This board no longer exists.", body: "It was deleted while you had it open." });
      case CLOSE.expired:
      case CLOSE.roleChanged:
        // Expected mid-session: fetch a fresh ticket straight away the first time.
        this.session.status.set("connecting");
        if (this.attempt === 0) {
          this.attempt = 1;
          this.timer = setTimeout(() => this.connect(), 0);
          return;
        }
        return this.retry();
      case CLOSE.tooLarge:
        this.opts.onTooLarge?.();
        this.attempt = Math.max(this.attempt, 3); // do not hot-loop on a change the server keeps refusing
        return this.retry();
      default:
        // Network errors (1006), 4001, and the sidecar's 1007 / 1011 / 1012 / 1013: fresh ticket after backoff.
        return this.retry();
    }
  }

  private retry() {
    if (this.destroyed || this.stopped || this.timer) return;
    this.session.status.set("offline");
    const delay = backoffDelay(this.attempt++);
    this.timer = setTimeout(() => this.connect(), delay);
  }

  private stop(s: Stop) {
    this.stopped = true;
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
    this.session.status.set("forbidden");
    this.session.notice.set({ status: "down", title: s.title, body: s.body });
    this.ws?.close();
    this.ws = null;
  }

  private onDocUpdate = (update: Uint8Array, origin: unknown) => {
    if (origin === this || !this.session.canEdit()) return;
    const e = encoding.createEncoder();
    encoding.writeVarUint(e, MSG_SYNC);
    syncProtocol.writeUpdate(e, update);
    this.send(this.ws, encoding.toUint8Array(e));
  };

  private onAwarenessUpdate = ({ added, updated, removed }: { added: number[]; updated: number[]; removed: number[] }, origin: unknown) => {
    if (origin === this) return;
    // The sidecar only accepts the client id this socket owns.
    const mine = added.concat(updated, removed).filter((id) => id === this.doc.clientID);
    if (mine.length) this.sendAwareness(mine);
  };

  private sendAwareness(ids: number[]) {
    if (!ids.length) return;
    const e = encoding.createEncoder();
    encoding.writeVarUint(e, MSG_AWARENESS);
    encoding.writeVarUint8Array(e, awarenessProtocol.encodeAwarenessUpdate(this.awareness, ids));
    this.send(this.ws, encoding.toUint8Array(e));
  }

  private onOnline = () => {
    if (this.ws || this.stopped || this.destroyed) return;
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
    this.attempt = 0;
    this.connect();
  };

  private onPageHide = () => {
    awarenessProtocol.removeAwarenessStates(this.awareness, [this.doc.clientID], "pagehide");
  };

  destroy() {
    this.destroyed = true;
    if (this.timer) clearTimeout(this.timer);
    this.doc.off("update", this.onDocUpdate);
    this.awareness.off("update", this.onAwarenessUpdate);
    removeEventListener("online", this.onOnline);
    removeEventListener("pagehide", this.onPageHide);
    this.ws?.close();
    this.ws = null;
  }
}
