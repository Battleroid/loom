// Internal control API on SYNC_INTERNAL_LISTEN (docs/contracts.md §Internal API: sync).
import type { IncomingMessage, ServerResponse } from "node:http";
import * as Y from "yjs";
import { collectRefs, fromJSON, toJSON, type Projection } from "@loom/docschema";
import type { TicketVerifier } from "./auth.ts";
import { b64, unb64, type DocStore, type KickRequest } from "./store.ts";
import { log } from "./log.ts";

/** Encoded docs are capped at 50 MiB; base64 plus JSON overhead fits well inside this. */
export const INTERNAL_BODY_MAX = 80 * 1024 * 1024;

const ROLES = new Set(["viewer", "editor", "owner"]);
const BOARD_RE = /^[A-Za-z0-9_-]{1,64}$/;

class HttpError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

function send(res: ServerResponse, status: number, body?: unknown): void {
  if (body === undefined) {
    res.writeHead(status).end();
    return;
  }
  const s = JSON.stringify(body);
  res.writeHead(status, { "content-type": "application/json", "content-length": Buffer.byteLength(s) }).end(s);
}

async function readJSON(req: IncomingMessage, max = INTERNAL_BODY_MAX): Promise<unknown> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of req) {
    size += (chunk as Buffer).length;
    if (size > max) throw new HttpError(413, "Body too large.");
    chunks.push(chunk as Buffer);
  }
  if (size === 0) return {};
  try {
    return JSON.parse(Buffer.concat(chunks).toString("utf8"));
  } catch {
    throw new HttpError(400, "Invalid JSON.");
  }
}

export function encodeProjection(p: Projection): Uint8Array {
  const doc = fromJSON(p);
  try {
    return Y.encodeStateAsUpdate(doc);
  } finally {
    doc.destroy();
  }
}

export function projectState(state: Uint8Array) {
  const doc = new Y.Doc();
  try {
    Y.applyUpdate(doc, state);
    const projection = toJSON(doc);
    return { projection, refs: collectRefs(projection) };
  } finally {
    doc.destroy();
  }
}

export function internalHandler(store: DocStore, verifier: TicketVerifier) {
  return async (req: IncomingMessage, res: ServerResponse): Promise<void> => {
    const method = req.method ?? "GET";
    let path = "";
    try {
      try {
        path = new URL(req.url ?? "/", "http://internal").pathname;
      } catch {
        throw new HttpError(400, "Bad request.");
      }
      if (path === "/healthz") {
        if (method !== "GET" && method !== "HEAD") throw new HttpError(405, "Method not allowed.");
        send(res, 200, { ok: true });
        return;
      }
      if (!path.startsWith("/internal/")) throw new HttpError(404, "Not found.");
      if (!verifier.checkBearer(req.headers.authorization)) throw new HttpError(401, "Unauthorized.");
      if (method !== "POST") throw new HttpError(405, "Method not allowed.");

      const m = /^\/internal\/docs\/([^/]+)\/(flush|kick)$/.exec(path);
      if (m) {
        const id = m[1]!;
        if (!BOARD_RE.test(id)) throw new HttpError(400, "Invalid board id.");
        if (m[2] === "flush") {
          const r = await store.flush(id);
          if (r === "conflict") throw new HttpError(409, "Snapshot conflict.");
          send(res, 204);
          return;
        }
        const body = (await readJSON(req, 64 * 1024)) as Record<string, unknown>;
        const k: KickRequest = {};
        if (body.userId !== undefined) {
          if (typeof body.userId !== "string") throw new HttpError(400, "userId must be a string.");
          k.userId = body.userId;
        }
        if (body.linkId !== undefined) {
          if (typeof body.linkId !== "string") throw new HttpError(400, "linkId must be a string.");
          k.linkId = body.linkId;
        }
        if (body.all !== undefined) {
          if (typeof body.all !== "boolean") throw new HttpError(400, "all must be a boolean.");
          k.all = body.all;
        }
        if (body.gone !== undefined) {
          if (typeof body.gone !== "boolean") throw new HttpError(400, "gone must be a boolean.");
          k.gone = body.gone;
        }
        if (body.newRole !== undefined) {
          if (typeof body.newRole !== "string" || !ROLES.has(body.newRole)) throw new HttpError(400, "Invalid newRole.");
          k.newRole = body.newRole;
        }
        const n = store.kick(id, k);
        log.info("kick", { board: id, userId: k.userId, linkId: k.linkId, all: k.all, gone: k.gone, newRole: k.newRole, sockets: n });
        send(res, 204);
        return;
      }
      if (path === "/internal/encode") {
        const body = (await readJSON(req)) as { projection?: Projection };
        if (!body.projection || typeof body.projection !== "object") throw new HttpError(400, "projection is required.");
        send(res, 200, { state: b64(encodeProjection(body.projection)) });
        return;
      }
      if (path === "/internal/project") {
        const body = (await readJSON(req)) as { state?: string };
        if (typeof body.state !== "string") throw new HttpError(400, "state is required.");
        let out;
        try {
          out = projectState(unb64(body.state));
        } catch {
          throw new HttpError(400, "Invalid state.");
        }
        send(res, 200, out);
        return;
      }
      throw new HttpError(404, "Not found.");
    } catch (err) {
      if (err instanceof HttpError) {
        send(res, err.status, { error: err.message });
        return;
      }
      log.error("internal request failed", { path, method, err });
      send(res, 502, { error: "Upstream failure." });
    }
  };
}
