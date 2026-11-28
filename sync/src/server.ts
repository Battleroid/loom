// The two listeners: SYNC_LISTEN for `/ws/{boardId}` upgrades and
// SYNC_INTERNAL_LISTEN for the control API.
import { createServer, type IncomingMessage, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import type { Duplex } from "node:stream";
import { WebSocketServer } from "ws";
import { deriveKeys, loadSecret, TicketVerifier, type TicketPayload } from "./auth.ts";
import { internalHandler } from "./internal.ts";
import { presenceKey } from "./anon.ts";
import { Conn, LoomSocket, MESSAGE_MAX_BYTES } from "./protocol.ts";
import { Board, DEFAULT_STORE_OPTIONS, DocStore, HttpGoClient, type GoClient, type StoreOptions } from "./store.ts";
import { log } from "./log.ts";

export interface SyncConfig {
  secret: string;
  publicUrl: string;
  internalUrl: string;
  listen: string;
  internalListen: string;
  /** Clock in unix ms; tests pin it. */
  now?: () => number;
  /** Replaces the HTTP Go client (tests). */
  go?: GoClient;
  store?: Partial<StoreOptions>;
  pingIntervalMs?: number;
}

/** A positive integer from env[name], or undefined when unset. */
function envInt(env: NodeJS.ProcessEnv, name: string): number | undefined {
  const v = env[name];
  if (v === undefined || v === "") return undefined;
  const n = Number(v);
  if (!Number.isInteger(n) || n < 1) throw new Error(`${name} must be a positive integer`);
  return n;
}

export function configFromEnv(env: NodeJS.ProcessEnv): SyncConfig {
  const publicUrl = env.LOOM_PUBLIC_URL;
  if (!publicUrl) throw new Error("LOOM_PUBLIC_URL is required");
  new URL(publicUrl); // throws on a malformed URL
  const store: Partial<StoreOptions> = {};
  const budgetMiB = envInt(env, "SYNC_MEMORY_BUDGET_MB");
  if (budgetMiB !== undefined) store.memoryBudget = budgetMiB * 1024 * 1024;
  const perUser = envInt(env, "SYNC_MAX_SOCKETS_PER_USER");
  if (perUser !== undefined) store.maxSocketsPerUser = perUser;
  const perLink = envInt(env, "SYNC_MAX_SOCKETS_PER_LINK");
  if (perLink !== undefined) store.maxSocketsPerLink = perLink;
  return {
    secret: loadSecret(env),
    publicUrl,
    internalUrl: env.LOOM_INTERNAL_URL || "http://loom:8081",
    listen: env.SYNC_LISTEN || ":1234",
    internalListen: env.SYNC_INTERNAL_LISTEN || ":1235",
    store,
  };
}

/** Splits ":1234", "127.0.0.1:0" or "[::1]:1234" into host and port. */
export function parseListen(addr: string): { host: string | undefined; port: number } {
  const i = addr.lastIndexOf(":");
  if (i < 0) throw new Error(`invalid listen address ${addr}`);
  const host = addr.slice(0, i).replace(/^\[(.*)\]$/, "$1");
  const port = Number(addr.slice(i + 1));
  if (!Number.isInteger(port) || port < 0 || port > 65535) throw new Error(`invalid listen address ${addr}`);
  return { host: host || undefined, port };
}

const BOARD_PATH = /^\/ws\/([A-Za-z0-9_-]{1,64})$/;

function reject(socket: Duplex, status: number, text: string): void {
  socket.end(`HTTP/1.1 ${status} ${text}\r\nConnection: close\r\nContent-Length: 0\r\n\r\n`);
}

export interface SyncServer {
  store: DocStore;
  verifier: TicketVerifier;
  publicServer: Server;
  internalServer: Server;
  listen(): Promise<{ publicPort: number; internalPort: number }>;
  /** SIGTERM path: stop accepting, close sockets, flush every board within the grace period. */
  shutdown(): Promise<void>;
}

export function createSyncServer(cfg: SyncConfig): SyncServer {
  const now = cfg.now ?? Date.now;
  const keys = deriveKeys(cfg.secret);
  const verifier = new TicketVerifier(keys, cfg.publicUrl, now);
  const go = cfg.go ?? new HttpGoClient(cfg.internalUrl, keys.internalBearer);
  const store = new DocStore(go, { ...DEFAULT_STORE_OPTIONS, ...cfg.store }, now, presenceKey(keys.ticketKey));
  const conns = new Set<Conn>();
  let shuttingDown = false;

  const wss = new WebSocketServer({
    noServer: true,
    maxPayload: MESSAGE_MAX_BYTES,
    perMessageDeflate: false,
    WebSocket: LoomSocket,
    // One message per socket per event-loop turn, and no reading ahead while it waits: a flood on one socket cannot
    // starve the others or the internal listener (kicks, flushes).
    allowSynchronousEvents: false,
  });

  const publicServer = createServer((_req, res) => {
    res.writeHead(404, { "content-type": "text/plain" }).end("not found\n");
  });

  publicServer.on("upgrade", (req: IncomingMessage, socket: Duplex, head: Buffer) => {
    socket.on("error", () => socket.destroy());
    let url: URL;
    try {
      url = new URL(req.url ?? "/", "http://sync");
    } catch {
      return reject(socket, 400, "Bad Request");
    }
    const m = BOARD_PATH.exec(url.pathname);
    if (!m) return reject(socket, 404, "Not Found");
    if (shuttingDown) return reject(socket, 503, "Service Unavailable");
    const boardId = m[1]!;
    const r = verifier.verify(url.searchParams.get("t"), boardId, req.headers.origin);
    if (!r.ok) {
      log.info("connection rejected", { board: boardId, reason: r.reason });
      return reject(socket, 401, "Unauthorized");
    }
    wss.handleUpgrade(req, socket, head, (ws) => onConnection(ws, r.payload, boardId));
  });

  function onConnection(ws: LoomSocket, ticket: TicketPayload, boardId: string): void {
    const admitted = store.admit(boardId, ticket);
    if (!(admitted instanceof Board)) {
      log.info("connection refused", { board: boardId, user: ticket.u, link: ticket.l, code: admitted.code, reason: admitted.reason });
      ws.close(admitted.code, admitted.reason);
      return;
    }
    const board = admitted;
    const conn = new Conn(ws, ticket, board, store, now);
    conns.add(conn);
    // Listeners go on before anything async, so nothing sent during the load is lost.
    ws.on("message", (data: Buffer | ArrayBuffer | Buffer[]) => {
      const buf = Array.isArray(data) ? Buffer.concat(data) : Buffer.isBuffer(data) ? data : Buffer.from(data);
      conn.receive(new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength));
    });
    ws.on("pong", () => {
      conn.alive = true;
    });
    ws.on("error", (err) => log.debug("socket error", { board: boardId, err }));
    ws.on("close", (code) => {
      conns.delete(conn);
      conn.closed();
      store.detach(board, conn);
      log.debug("socket closed", { board: boardId, user: ticket.u, link: ticket.l, code });
    });
    log.info("socket open", { board: boardId, user: ticket.u, link: ticket.l, role: ticket.r });
    store.attach(board, conn);
  }

  // Dead sockets would otherwise pin their board and awareness state forever.
  const pingTimer = setInterval(() => {
    for (const c of conns) {
      if (!c.alive) {
        c.ws.terminate();
        continue;
      }
      c.alive = false;
      c.ws.ping();
    }
  }, cfg.pingIntervalMs ?? 30_000);

  const internalServer = createServer(internalHandler(store, verifier));

  const sweepTimer = setInterval(() => verifier.seen.sweep(), 60_000);

  async function listenOn(server: Server, addr: string): Promise<number> {
    const { host, port } = parseListen(addr);
    await new Promise<void>((resolve, reject) => {
      server.once("error", reject);
      server.listen(port, host, () => {
        server.off("error", reject);
        resolve();
      });
    });
    return (server.address() as AddressInfo).port;
  }

  return {
    store,
    verifier,
    publicServer,
    internalServer,
    async listen() {
      store.start();
      const publicPort = await listenOn(publicServer, cfg.listen);
      const internalPort = await listenOn(internalServer, cfg.internalListen);
      log.info("listening", { publicPort, internalPort });
      return { publicPort, internalPort };
    },
    async shutdown() {
      if (shuttingDown) return;
      shuttingDown = true;
      clearInterval(pingTimer);
      clearInterval(sweepTimer);
      publicServer.close();
      await store.shutdown();
      for (const c of conns) c.ws.terminate();
      wss.close();
      publicServer.closeAllConnections();
      internalServer.close();
      internalServer.closeAllConnections();
      log.info("shut down");
    },
  };
}
