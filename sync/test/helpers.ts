// Test fixtures: an in-process fake of the Go internal API, ticket minting,
// and a raw ws + y-protocols client.
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { randomBytes } from "node:crypto";
import { WebSocket } from "ws";
import * as Y from "yjs";
import * as encoding from "lib0/encoding";
import * as decoding from "lib0/decoding";
import * as syncProtocol from "y-protocols/sync";
import * as awarenessProtocol from "y-protocols/awareness";
import { deriveKeys, signTicket } from "../src/auth.ts";
import { createSyncServer, type SyncServer } from "../src/server.ts";
import type { StoreOptions } from "../src/store.ts";
import { setLogLevel } from "../src/log.ts";

setLogLevel((process.env.SYNC_TEST_LOG as "debug") ?? "silent");

export const SECRET = "loom-test-sync-secret-0123456789abcdef";
export const KEYS = deriveKeys(SECRET);
export const PUBLIC_URL = "https://loom.test";
export const ORIGIN = "https://loom.test";

export const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export async function waitFor(cond: () => boolean, what = "condition", timeoutMs = 3000): Promise<void> {
  const until = Date.now() + timeoutMs;
  while (!cond()) {
    if (Date.now() > until) throw new Error(`timed out waiting for ${what}`);
    await sleep(10);
  }
}

// ---- fake Go -----------------------------------------------------------------

export interface StoredBoard {
  snapshot: Uint8Array | null;
  snapshotSeq: number;
  updates: { seq: number; data: Uint8Array }[];
  nextSeq: number;
  projection: unknown;
  refs: unknown;
}

export class FakeGo {
  boards = new Map<string, StoredBoard>();
  server: Server;
  url = "";
  loadDelayMs = 0;
  failPosts = false;
  failPuts = false;
  calls = { load: 0, post: 0, put: 0, unauthorized: 0 };
  postedCount = 0;

  constructor() {
    this.server = createServer(async (req, res) => {
      if (req.headers.authorization !== `Bearer ${KEYS.internalBearer}`) {
        this.calls.unauthorized++;
        res.writeHead(401).end();
        return;
      }
      const chunks: Buffer[] = [];
      for await (const c of req) chunks.push(c as Buffer);
      const body = chunks.length ? JSON.parse(Buffer.concat(chunks).toString()) : undefined;
      const m = /^\/internal\/docs\/([^/]+)(?:\/(updates|snapshot))?$/.exec(req.url ?? "");
      const b = m ? this.boards.get(m[1]!) : undefined;
      if (!m || !b) {
        res.writeHead(404).end();
        return;
      }
      if (req.method === "GET" && !m[2]) {
        this.calls.load++;
        if (this.loadDelayMs) await sleep(this.loadDelayMs);
        json(res, 200, {
          snapshot: b.snapshot ? Buffer.from(b.snapshot).toString("base64") : null,
          snapshotSeq: b.snapshotSeq,
          updates: b.updates.map((u) => ({ seq: u.seq, data: Buffer.from(u.data).toString("base64") })),
        });
      } else if (req.method === "POST" && m[2] === "updates") {
        this.calls.post++;
        if (this.failPosts) return void res.writeHead(500).end();
        const seqs: number[] = [];
        for (const u of body.updates as string[]) {
          const seq = b.nextSeq++;
          b.updates.push({ seq, data: new Uint8Array(Buffer.from(u, "base64")) });
          seqs.push(seq);
        }
        this.postedCount += seqs.length;
        json(res, 200, { seqs });
      } else if (req.method === "PUT" && m[2] === "snapshot") {
        this.calls.put++;
        if (this.failPuts) return void res.writeHead(500).end();
        if (body.coversSeq < b.snapshotSeq) return void res.writeHead(409).end();
        b.snapshot = new Uint8Array(Buffer.from(body.state, "base64"));
        b.snapshotSeq = body.coversSeq;
        b.updates = b.updates.filter((u) => u.seq > body.coversSeq);
        b.projection = body.projection;
        b.refs = body.refs;
        res.writeHead(204).end();
      } else {
        res.writeHead(405).end();
      }
    });
  }

  addBoard(id: string): StoredBoard {
    const b: StoredBoard = { snapshot: null, snapshotSeq: 0, updates: [], nextSeq: 1, projection: null, refs: null };
    this.boards.set(id, b);
    return b;
  }

  /** The doc Go would hand a fresh sidecar: snapshot plus updates. */
  storedDoc(id: string): Y.Doc {
    const b = this.boards.get(id)!;
    const doc = new Y.Doc();
    if (b.snapshot) Y.applyUpdate(doc, b.snapshot);
    for (const u of b.updates) Y.applyUpdate(doc, u.data);
    return doc;
  }

  async start(): Promise<void> {
    await new Promise<void>((r) => this.server.listen(0, "127.0.0.1", r));
    this.url = `http://127.0.0.1:${(this.server.address() as AddressInfo).port}`;
  }

  async stop(): Promise<void> {
    this.server.closeAllConnections();
    await new Promise((r) => this.server.close(r));
  }
}

function json(res: import("node:http").ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "content-type": "application/json" }).end(JSON.stringify(body));
}

// ---- sidecar -----------------------------------------------------------------

export interface Harness {
  go: FakeGo;
  sync: SyncServer;
  wsBase: string;
  internalBase: string;
  internal(path: string, body?: unknown, auth?: boolean): Promise<Response>;
  stop(): Promise<void>;
}

export async function startHarness(
  opts: { store?: Partial<StoreOptions>; now?: () => number; go?: FakeGo; pingIntervalMs?: number } = {},
): Promise<Harness> {
  const go = opts.go ?? new FakeGo();
  if (!go.url) await go.start();
  const sync = createSyncServer({
    secret: SECRET,
    publicUrl: PUBLIC_URL,
    internalUrl: go.url,
    listen: "127.0.0.1:0",
    internalListen: "127.0.0.1:0",
    now: opts.now,
    pingIntervalMs: opts.pingIntervalMs,
    store: { flushIntervalMs: 50, unloadDelayMs: 60_000, ...opts.store },
  });
  const { publicPort, internalPort } = await sync.listen();
  const internalBase = `http://127.0.0.1:${internalPort}`;
  return {
    go,
    sync,
    wsBase: `ws://127.0.0.1:${publicPort}`,
    internalBase,
    internal(path, body, auth = true) {
      return fetch(internalBase + path, {
        method: "POST",
        headers: {
          ...(auth ? { authorization: `Bearer ${KEYS.internalBearer}` } : {}),
          ...(body !== undefined ? { "content-type": "application/json" } : {}),
        },
        body: body !== undefined ? JSON.stringify(body) : undefined,
      });
    },
    async stop() {
      await sync.shutdown();
      await go.stop();
    },
  };
}

// ---- tickets -----------------------------------------------------------------

export interface TicketFields {
  v?: number;
  b: string;
  u?: string;
  l?: string;
  r?: "viewer" | "editor" | "owner";
  n?: string;
  c?: string;
  a?: string;
  exp?: number;
  se?: number;
  j?: string;
}

export function mint(f: TicketFields): string {
  const nowS = Math.floor(Date.now() / 1000);
  return signTicket(
    {
      v: f.v ?? 1,
      b: f.b,
      u: f.u ?? (f.l ? "" : "user0000user0000"),
      l: f.l ?? "",
      r: f.r ?? "editor",
      n: f.n ?? "Riley",
      c: f.c ?? "#d9822b",
      a: f.a ?? "",
      exp: f.exp ?? nowS + 60,
      se: f.se ?? nowS + 3600,
      j: f.j ?? randomBytes(16).toString("hex"),
    },
    KEYS.ticketKey,
  );
}

// ---- client ------------------------------------------------------------------

const REMOTE = Symbol("remote");

export class Client {
  ws: WebSocket;
  doc = new Y.Doc();
  awareness = new awarenessProtocol.Awareness(this.doc);
  opened: Promise<void>;
  closed: Promise<{ code: number; reason: string }>;
  closeCode: number | null = null;
  /** HTTP status when the upgrade is refused. */
  rejectedStatus: Promise<number | null>;
  received: Uint8Array[] = [];
  syncStep2Count = 0;
  updateCount = 0;
  /** Set false to stop the client from answering or sending sync traffic itself. */
  auto = true;

  constructor(url: string, origin: string | null = ORIGIN) {
    this.ws = new WebSocket(url, origin ? { origin } : {});
    this.ws.binaryType = "nodebuffer";
    let resolveRejected!: (s: number | null) => void;
    this.rejectedStatus = new Promise((r) => (resolveRejected = r));
    this.ws.on("unexpected-response", (_req, res) => {
      resolveRejected(res.statusCode ?? 0);
      this.ws.terminate();
    });
    this.opened = new Promise((resolve, reject) => {
      this.ws.once("open", () => {
        resolveRejected(null);
        resolve();
      });
      this.ws.once("error", reject);
    });
    this.opened.catch(() => {});
    this.closed = new Promise((resolve) =>
      this.ws.on("close", (code, reason) => {
        this.closeCode = code;
        this.awareness.destroy();
        resolve({ code, reason: reason.toString() });
      }),
    );
    this.ws.on("error", () => {});
    this.ws.on("open", () => {
      if (!this.auto) return;
      const enc = encoding.createEncoder();
      encoding.writeVarUint(enc, 0);
      syncProtocol.writeSyncStep1(enc, this.doc);
      this.sendRaw(encoding.toUint8Array(enc));
    });
    this.ws.on("message", (data: Buffer) => this.onMessage(new Uint8Array(data)));
    this.doc.on("update", (update: Uint8Array, origin: unknown) => {
      if (origin === REMOTE || !this.auto) return;
      this.sendUpdate(update);
    });
    this.awareness.on("update", ({ added, updated, removed }: Record<string, number[]>, origin: unknown) => {
      if (origin === REMOTE) return;
      const changed = [...added!, ...updated!, ...removed!];
      this.sendAwareness(awarenessProtocol.encodeAwarenessUpdate(this.awareness, changed));
    });
  }

  private onMessage(data: Uint8Array) {
    this.received.push(data);
    const dec = decoding.createDecoder(data);
    const type = decoding.readVarUint(dec);
    if (type === 0) {
      const enc = encoding.createEncoder();
      encoding.writeVarUint(enc, 0);
      const sub = syncProtocol.readSyncMessage(dec, enc, this.doc, REMOTE);
      if (sub === 1) this.syncStep2Count++;
      if (sub === 2) this.updateCount++;
      if (this.auto && encoding.length(enc) > 1) this.sendRaw(encoding.toUint8Array(enc));
    } else if (type === 1) {
      awarenessProtocol.applyAwarenessUpdate(this.awareness, decoding.readVarUint8Array(dec), REMOTE);
    }
  }

  sendRaw(data: Uint8Array) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(data);
  }

  sendUpdate(update: Uint8Array) {
    const enc = encoding.createEncoder();
    encoding.writeVarUint(enc, 0);
    syncProtocol.writeUpdate(enc, update);
    this.sendRaw(encoding.toUint8Array(enc));
  }

  sendAwareness(update: Uint8Array) {
    const enc = encoding.createEncoder();
    encoding.writeVarUint(enc, 1);
    encoding.writeVarUint8Array(enc, update);
    this.sendRaw(encoding.toUint8Array(enc));
  }

  async close() {
    if (this.ws.readyState === WebSocket.OPEN || this.ws.readyState === WebSocket.CONNECTING) this.ws.close();
    await this.closed;
    this.doc.destroy();
  }
}

/** Raw awareness update with arbitrary client ids, clocks and states. */
export function rawAwareness(entries: { id: number; clock: number; state: unknown }[]): Uint8Array {
  const enc = encoding.createEncoder();
  encoding.writeVarUint(enc, entries.length);
  for (const e of entries) {
    encoding.writeVarUint(enc, e.id);
    encoding.writeVarUint(enc, e.clock);
    encoding.writeVarString(enc, JSON.stringify(e.state));
  }
  return encoding.toUint8Array(enc);
}

export function connect(h: Harness, board: string, ticket: string, origin: string | null = ORIGIN): Client {
  return new Client(`${h.wsBase}/ws/${board}?t=${encodeURIComponent(ticket)}`, origin);
}

/** Connects and waits until the server's initial handshake has arrived. */
export async function connectSynced(h: Harness, board: string, ticket: string): Promise<Client> {
  const c = connect(h, board, ticket);
  await c.opened;
  await waitFor(() => c.syncStep2Count > 0, "initial sync");
  return c;
}
