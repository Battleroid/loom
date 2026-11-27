// Live boards: loading from Go, the pending-update buffer, compaction and
// unloading (docs/contracts.md §Sidecar persistence rules).
import * as Y from "yjs";
import * as awarenessProtocol from "y-protocols/awareness";
import * as encoding from "lib0/encoding";
import { toJSON, collectRefs, type Projection, type Refs } from "@loom/docschema";
import type { TicketPayload } from "./auth.ts";
import { log } from "./log.ts";
import { encodeGuestAwareness } from "./anon.ts";

export const MSG_SYNC = 0;
export const MSG_AWARENESS = 1;

/** Origin tag for updates applied while loading from Go: never re-posted or broadcast. */
export const LOAD_ORIGIN = Symbol("load");

/** One connected socket, as the store sees it (implemented by protocol.Conn). */
export interface Peer {
  readonly ticket: TicketPayload;
  /** A view-link guest (ticket `l` set): sees collaborators anonymised. */
  readonly guest: boolean;
  /** The awareness client id this socket owns, or null. */
  ownedClientId: number | null;
  send(data: Uint8Array): void;
  close(code: number, reason: string): void;
  /** Called once the board has loaded (or at once if it already had). */
  onReady(): void;
  /** Processes one message; the board is ready when this is called. */
  handle(data: Uint8Array): void;
}

// ---- Go client -------------------------------------------------------------

export interface LoadedDoc {
  snapshot: Uint8Array | null;
  snapshotSeq: number;
  updates: { seq: number; data: Uint8Array }[];
}

export interface SnapshotBody {
  coversSeq: number;
  state: Uint8Array;
  projection: Projection;
  refs: Refs;
}

export interface GoClient {
  /** Returns null when Go answers 404 (board unknown or deleted). */
  load(id: string): Promise<LoadedDoc | null>;
  postUpdates(id: string, updates: Uint8Array[]): Promise<number[]>;
  /** Returns "conflict" when Go answers 409. */
  putSnapshot(id: string, body: SnapshotBody): Promise<"ok" | "conflict">;
}

export const b64 = (u: Uint8Array) => Buffer.from(u.buffer, u.byteOffset, u.byteLength).toString("base64");
export const unb64 = (s: string) => new Uint8Array(Buffer.from(s, "base64"));

export class HttpGoClient implements GoClient {
  private baseUrl: string;

  constructor(
    baseUrl: string,
    private bearer: string,
    private timeoutMs = 10_000,
  ) {
    this.baseUrl = baseUrl.replace(/\/+$/, "");
  }

  private async call(method: string, path: string, body?: unknown): Promise<Response> {
    return fetch(this.baseUrl + path, {
      method,
      headers: {
        authorization: `Bearer ${this.bearer}`,
        ...(body !== undefined ? { "content-type": "application/json" } : {}),
      },
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: AbortSignal.timeout(this.timeoutMs),
    });
  }

  async load(id: string): Promise<LoadedDoc | null> {
    const res = await this.call("GET", `/internal/docs/${encodeURIComponent(id)}`);
    if (res.status === 404) {
      await res.body?.cancel();
      return null;
    }
    if (res.status !== 200) {
      await res.body?.cancel();
      throw new Error(`load ${id}: HTTP ${res.status}`);
    }
    const j = (await res.json()) as {
      snapshot: string | null;
      snapshotSeq: number;
      updates: { seq: number; data: string }[] | null;
    };
    return {
      snapshot: j.snapshot ? unb64(j.snapshot) : null,
      snapshotSeq: Number(j.snapshotSeq ?? 0),
      updates: (j.updates ?? []).map((u) => ({ seq: Number(u.seq), data: unb64(u.data) })),
    };
  }

  async postUpdates(id: string, updates: Uint8Array[]): Promise<number[]> {
    const res = await this.call("POST", `/internal/docs/${encodeURIComponent(id)}/updates`, {
      updates: updates.map(b64),
    });
    if (res.status !== 200) {
      await res.body?.cancel();
      throw new Error(`post updates ${id}: HTTP ${res.status}`);
    }
    const j = (await res.json()) as { seqs: number[] };
    if (!Array.isArray(j.seqs) || j.seqs.length !== updates.length) {
      throw new Error(`post updates ${id}: expected ${updates.length} seqs`);
    }
    return j.seqs.map(Number);
  }

  async putSnapshot(id: string, s: SnapshotBody): Promise<"ok" | "conflict"> {
    const res = await this.call("PUT", `/internal/docs/${encodeURIComponent(id)}/snapshot`, {
      coversSeq: s.coversSeq,
      state: b64(s.state),
      projection: s.projection,
      refs: s.refs,
    });
    await res.body?.cancel();
    if (res.status === 409) return "conflict";
    if (res.status !== 204 && res.status !== 200) throw new Error(`put snapshot ${id}: HTTP ${res.status}`);
    return "ok";
  }
}

// ---- boards ----------------------------------------------------------------

export interface StoreOptions {
  flushIntervalMs: number; // pending buffer post interval (1 s)
  failureCloseMs: number; // close sockets with 1011 after this long failing (30 s)
  backoffMaxMs: number;
  unloadDelayMs: number; // compact and unload this long after the last socket (30 s)
  compactEvery: number; // snapshot after this many posted updates (500)
  shutdownGraceMs: number; // SIGTERM budget (10 s)
  docMaxBytes: number; // 50 MiB of encoded state
  postBatchBytes: number; // split pending posts above this size
  loadQueueMax: number; // messages queued per board while loading
}

export const DEFAULT_STORE_OPTIONS: StoreOptions = {
  flushIntervalMs: 1000,
  failureCloseMs: 30_000,
  backoffMaxMs: 8000,
  unloadDelayMs: 30_000,
  compactEvery: 500,
  shutdownGraceMs: 10_000,
  docMaxBytes: 50 * 1024 * 1024,
  postBatchBytes: 8 * 1024 * 1024,
  loadQueueMax: 10_000,
};

export type BoardState = "loading" | "ready" | "closed";

export class Board {
  readonly doc = new Y.Doc({ gc: true });
  readonly awareness: awarenessProtocol.Awareness;
  readonly conns = new Set<Peer>();
  /** Awareness client id → the socket that owns it. */
  readonly owners = new Map<number, Peer>();
  state: BoardState = "loading";
  /** Messages that arrived while loading, replayed in order. */
  queue: { peer: Peer; data: Uint8Array }[] = [];

  pending: Uint8Array[] = [];
  /** Highest seq Go has acknowledged (from load or a post). Only ever a seq Go returned. */
  lastSeq = 0;
  postedSinceSnapshot = 0;
  /** Bumped for every socket update; compared with snapVersion for "dirty". */
  version = 0;
  snapVersion = 0;
  /** Upper bound on the encoded state size, recomputed exactly near the cap. */
  sizeEstimate = 0;

  failingSince: number | null = null;
  backoffMs = 0;
  nextAttemptAt = 0;
  tickQueued = false;
  unloadTimer: NodeJS.Timeout | null = null;
  private chain: Promise<unknown> = Promise.resolve();

  constructor(
    readonly id: string,
    /** Hashes user ids in what guests see (anon.ts presenceKey). */
    private presenceKey: Buffer = Buffer.alloc(32),
  ) {
    this.awareness = new awarenessProtocol.Awareness(this.doc);
    this.awareness.setLocalState(null);

    this.doc.on("update", (update: Uint8Array, origin: unknown) => {
      if (origin === LOAD_ORIGIN) return;
      this.pending.push(update);
      this.version++;
      const enc = encoding.createEncoder();
      encoding.writeVarUint(enc, MSG_SYNC);
      encoding.writeVarUint(enc, 2); // y-protocols messageYjsUpdate
      encoding.writeVarUint8Array(enc, update);
      const msg = encoding.toUint8Array(enc);
      for (const c of this.conns) if (c !== origin) c.send(msg);
    });

    this.awareness.on(
      "update",
      ({ added, updated, removed }: { added: number[]; updated: number[]; removed: number[] }) => {
        const changed = [...added, ...updated, ...removed];
        if (changed.length === 0) return;
        let plain: Uint8Array | null = null;
        let guest: Uint8Array | null = null;
        for (const c of this.conns) {
          if (c.guest) c.send((guest ??= this.awarenessMessage(changed, true)));
          else c.send((plain ??= this.awarenessMessage(changed, false)));
        }
      },
    );
  }

  /** A type-1 frame with the awareness of `ids`; guests get it anonymised (anon.ts). */
  awarenessMessage(ids: readonly number[], guest: boolean): Uint8Array {
    const update = guest
      ? encodeGuestAwareness(this.awareness, ids, this.presenceKey, this.id)
      : awarenessProtocol.encodeAwarenessUpdate(this.awareness, [...ids]);
    const enc = encoding.createEncoder();
    encoding.writeVarUint(enc, MSG_AWARENESS);
    encoding.writeVarUint8Array(enc, update);
    return encoding.toUint8Array(enc);
  }

  get dirty(): boolean {
    return this.version !== this.snapVersion || this.pending.length > 0;
  }

  /** Runs fn after every earlier operation on this board (posts, snapshots, unload). */
  run<T>(fn: () => Promise<T>): Promise<T> {
    const p = this.chain.then(fn);
    this.chain = p.catch(() => undefined);
    return p;
  }

  /** True if applying `len` more bytes could take the doc over the cap. */
  wouldExceed(len: number, cap: number): boolean {
    if (this.sizeEstimate + len <= cap) return false;
    this.sizeEstimate = Y.encodeStateAsUpdate(this.doc).byteLength;
    return this.sizeEstimate + len > cap;
  }

  /** Applies an update from a socket; the doc "update" handler buffers and broadcasts it. */
  applyFromPeer(update: Uint8Array, peer: Peer): void {
    Y.applyUpdate(this.doc, update, peer);
    this.sizeEstimate += update.byteLength;
  }

  closeAll(code: number, reason: string): void {
    for (const c of [...this.conns]) c.close(code, reason);
  }

  destroy(): void {
    this.state = "closed";
    if (this.unloadTimer) clearTimeout(this.unloadTimer);
    this.unloadTimer = null;
    this.awareness.destroy();
    this.doc.destroy();
  }
}

export interface KickRequest {
  userId?: string;
  linkId?: string;
  all?: boolean;
  newRole?: string;
}

export class DocStore {
  readonly boards = new Map<string, Board>();
  private flushTimer: NodeJS.Timeout | null = null;
  private stopped = false;

  constructor(
    readonly go: GoClient,
    readonly opts: StoreOptions,
    private now: () => number = Date.now,
    /** Hashes user ids for guests; server.ts derives it from the ticket key. */
    private presenceKey: Buffer = Buffer.alloc(32),
  ) {}

  start(): void {
    if (this.flushTimer) return;
    this.flushTimer = setInterval(() => this.flushTick(), this.opts.flushIntervalMs);
  }

  // ---- sockets -------------------------------------------------------------

  /** Returns the live board for id, starting a load if it isn't loaded. */
  acquire(id: string): Board {
    let b = this.boards.get(id);
    if (!b) {
      b = new Board(id, this.presenceKey);
      this.boards.set(id, b);
      void this.load(b);
    }
    return b;
  }

  attach(b: Board, peer: Peer): void {
    if (b.unloadTimer) {
      clearTimeout(b.unloadTimer);
      b.unloadTimer = null;
    }
    b.conns.add(peer);
    if (b.state === "ready") peer.onReady();
  }

  /** Queues a message that arrived while the board was loading. */
  enqueue(b: Board, peer: Peer, data: Uint8Array): void {
    if (b.queue.length >= this.opts.loadQueueMax) {
      peer.close(1013, "too many messages while loading");
      return;
    }
    b.queue.push({ peer, data });
  }

  detach(b: Board, peer: Peer): void {
    b.conns.delete(peer);
    const id = peer.ownedClientId;
    if (id !== null && b.owners.get(id) === peer) {
      b.owners.delete(id);
      if (b.state !== "closed") awarenessProtocol.removeAwarenessStates(b.awareness, [id], null);
    }
    if (b.conns.size === 0 && b.state === "ready") this.scheduleUnload(b);
  }

  private async load(b: Board): Promise<void> {
    let loaded: LoadedDoc | null;
    try {
      loaded = await this.go.load(b.id);
    } catch (err) {
      log.error("load failed", { board: b.id, err });
      this.drop(b, 1011, "load failed");
      return;
    }
    if (b.state !== "loading") return;
    if (loaded === null) {
      log.info("board gone", { board: b.id });
      this.drop(b, 4004, "board gone");
      return;
    }
    const doc = loaded;
    try {
      Y.transact(
        b.doc,
        () => {
          if (doc.snapshot) Y.applyUpdate(b.doc, doc.snapshot, LOAD_ORIGIN);
          for (const u of [...doc.updates].sort((x, y) => x.seq - y.seq)) {
            Y.applyUpdate(b.doc, u.data, LOAD_ORIGIN);
          }
        },
        LOAD_ORIGIN,
      );
    } catch (err) {
      log.error("stored doc is corrupt", { board: b.id, err });
      this.drop(b, 1011, "load failed");
      return;
    }
    b.lastSeq = Math.max(doc.snapshotSeq, ...doc.updates.map((u) => u.seq));
    // Updates past the snapshot are worth compacting even if nobody edits.
    b.snapVersion = doc.updates.length > 0 ? -1 : 0;
    b.sizeEstimate = Y.encodeStateAsUpdate(b.doc).byteLength;
    b.state = "ready";
    log.info("board loaded", { board: b.id, seq: b.lastSeq, bytes: b.sizeEstimate, sockets: b.conns.size });

    for (const c of [...b.conns]) c.onReady();
    const q = b.queue;
    b.queue = [];
    for (const { peer, data } of q) {
      if (b.state !== "ready") break;
      peer.handle(data);
    }
    if (b.conns.size === 0) this.scheduleUnload(b);
  }

  private drop(b: Board, code: number, reason: string): void {
    if (this.boards.get(b.id) === b) this.boards.delete(b.id);
    b.queue = [];
    b.closeAll(code, reason);
    b.destroy();
  }

  // ---- persistence -----------------------------------------------------------

  /** Posts every pending update. Must run inside b.run. Throws on failure, keeping the buffer. */
  private async postPending(b: Board): Promise<void> {
    while (b.pending.length > 0) {
      let n = 0;
      let bytes = 0;
      while (
        n < b.pending.length &&
        n < 1000 &&
        (n === 0 || bytes + b.pending[n]!.byteLength <= this.opts.postBatchBytes)
      ) {
        bytes += b.pending[n]!.byteLength;
        n++;
      }
      const batch = b.pending.splice(0, n);
      let seqs: number[];
      try {
        seqs = await this.go.postUpdates(b.id, batch);
      } catch (err) {
        b.pending.unshift(...batch);
        throw err;
      }
      b.lastSeq = Math.max(b.lastSeq, ...seqs);
      b.postedSinceSnapshot += seqs.length;
    }
  }

  /** Flushes pending updates, then writes a snapshot. Must run inside b.run. */
  private async compactNow(b: Board, force: boolean): Promise<"ok" | "conflict" | "clean"> {
    await this.postPending(b);
    if (!force && !b.dirty) return "clean";
    const version = b.version;
    const coversSeq = b.lastSeq;
    const state = Y.encodeStateAsUpdate(b.doc);
    const projection = toJSON(b.doc);
    const refs = collectRefs(projection);
    b.sizeEstimate = state.byteLength;
    const r = await this.go.putSnapshot(b.id, { coversSeq, state, projection, refs });
    if (r === "conflict") {
      log.warn("snapshot conflict", { board: b.id, coversSeq });
      return r;
    }
    b.snapVersion = version;
    b.postedSinceSnapshot = 0;
    log.info("snapshot written", { board: b.id, coversSeq, bytes: state.byteLength });
    return r;
  }

  private flushTick(): void {
    const now = this.now();
    for (const b of this.boards.values()) {
      if (b.state !== "ready" || b.tickQueued || b.pending.length === 0 || now < b.nextAttemptAt) continue;
      b.tickQueued = true;
      void b
        .run(async () => {
          try {
            await this.postPending(b);
          } catch (err) {
            this.noteFailure(b, err);
            return;
          }
          b.failingSince = null;
          b.backoffMs = 0;
          b.nextAttemptAt = 0;
          if (b.postedSinceSnapshot >= this.opts.compactEvery) {
            try {
              await this.compactNow(b, false);
            } catch (err) {
              log.warn("compaction failed", { board: b.id, err });
            }
          }
        })
        .finally(() => {
          b.tickQueued = false;
        });
    }
  }

  private noteFailure(b: Board, err: unknown): void {
    const now = this.now();
    b.failingSince ??= now;
    b.backoffMs = Math.min(this.opts.backoffMaxMs, Math.max(this.opts.flushIntervalMs, b.backoffMs * 2));
    b.nextAttemptAt = now + b.backoffMs;
    log.warn("posting updates failed", { board: b.id, pending: b.pending.length, retryMs: b.backoffMs, err });
    if (now - b.failingSince >= this.opts.failureCloseMs && b.conns.size > 0) {
      log.error("persistence failing, closing sockets", { board: b.id, failingMs: now - b.failingSince });
      b.closeAll(1011, "persistence unavailable");
    }
  }

  private scheduleUnload(b: Board): void {
    if (b.unloadTimer || this.stopped) return;
    b.unloadTimer = setTimeout(() => {
      b.unloadTimer = null;
      void b
        .run(async () => {
          if (b.conns.size > 0 || b.state !== "ready") return;
          await this.compactNow(b, false);
          // Re-check: a socket may have attached while the snapshot was in flight.
          if (b.conns.size > 0 || b.state !== "ready") return;
          if (b.pending.length > 0) {
            this.scheduleUnload(b);
            return;
          }
          if (this.boards.get(b.id) === b) this.boards.delete(b.id);
          b.destroy();
          log.info("board unloaded", { board: b.id });
        })
        .catch((err) => {
          // Never drop a board whose state isn't safely stored; try again later.
          log.warn("unload compaction failed", { board: b.id, err });
          if (b.conns.size === 0 && b.state === "ready") this.scheduleUnload(b);
        });
    }, this.opts.unloadDelayMs);
  }

  // ---- control API -----------------------------------------------------------

  /** Posts pending updates and a fresh snapshot. Returns "absent" if the doc isn't loaded. */
  async flush(id: string): Promise<"ok" | "conflict" | "absent"> {
    const b = this.boards.get(id);
    if (!b || b.state !== "ready") return "absent";
    const r = await b.run(() => this.compactNow(b, true));
    return r === "conflict" ? "conflict" : "ok";
  }

  kick(id: string, k: KickRequest): number {
    const b = this.boards.get(id);
    if (!b) return 0;
    const code = k.newRole ? 4012 : 4003;
    const reason = k.newRole ? "role changed" : "access revoked";
    let n = 0;
    for (const c of [...b.conns]) {
      const t = c.ticket;
      const match =
        k.all === true || (!!k.userId && t.u === k.userId) || (!!k.linkId && t.l === k.linkId);
      if (match) {
        c.close(code, reason);
        n++;
      }
    }
    return n;
  }

  /** SIGTERM: close sockets, then flush and snapshot every board within the grace period. */
  async shutdown(): Promise<void> {
    this.stopped = true;
    if (this.flushTimer) clearInterval(this.flushTimer);
    this.flushTimer = null;
    const boards = [...this.boards.values()];
    for (const b of boards) {
      if (b.unloadTimer) clearTimeout(b.unloadTimer);
      b.unloadTimer = null;
      b.closeAll(1012, "server restarting");
    }
    const work = Promise.allSettled(
      boards
        .filter((b) => b.state === "ready")
        .map((b) =>
          b.run(() => this.compactNow(b, false)).catch((err) => {
            log.error("shutdown flush failed", { board: b.id, pending: b.pending.length, err });
          }),
        ),
    );
    let timer: NodeJS.Timeout | undefined;
    const grace = new Promise<"timeout">((r) => (timer = setTimeout(() => r("timeout"), this.opts.shutdownGraceMs)));
    const r = await Promise.race([work, grace]);
    clearTimeout(timer);
    if (r === "timeout") log.error("shutdown grace period exceeded", { boards: boards.length });
    for (const b of boards) {
      if (this.boards.get(b.id) === b) this.boards.delete(b.id);
      b.destroy();
    }
  }
}
