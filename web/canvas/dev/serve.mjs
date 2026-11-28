// Dev harness for the board canvas: `node dev/serve.mjs` (after `npm run build`, or with `npm run watch` alongside).
//
// It mimics the parts of the real stack the canvas talks to, under the exact CSP from docs/contracts.md:
//   GET  /b/{id}?role=editor|viewer&name=…   dev.html, shaped like the Go board page
//   GET  /static/canvas/*                    the bundle (internal/web/static/canvas)
//   GET  /static/vendor/patchbay/*           the Patchbay kit (PATCHBAY_KIT, else a sibling patchbay-ui-kit checkout)
//   GET  /static/dev/*                       dev-only scripts and styles (CSP logger, chrome boot)
//   POST /api/boards/{id}/ticket             fake single-use ticket (role and name come from the page URL)
//   WS   /ws/{id}?t=…                        y-websocket relay holding one Y.Doc per board
//   GET  /spike                              the strict-CSP probe page (docs/csp-spike.md)
//   POST /dev/kick {board,code,reason?}      close every socket on a board with `code` (4003, 4004, 4010, 4012…)
//   GET  /dev/state?board=…                  the relay's doc as JSON
//   POST /dev/csp                            violation reports from csp-log.js (also printed here)
//   POST /dev/shot?name=…                    saves a PNG data URL into dev/shots/
//
// Env: PORT (8090), HOST (127.0.0.1), PATCHBAY_KIT (kit directory).
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import crypto from "node:crypto";
import { fileURLToPath } from "node:url";
import { WebSocketServer } from "ws";
import * as Y from "yjs";
import * as syncProtocol from "y-protocols/sync";
import * as awarenessProtocol from "y-protocols/awareness";
import * as encoding from "lib0/encoding";
import * as decoding from "lib0/decoding";
import * as esbuild from "esbuild";

const here = path.dirname(fileURLToPath(import.meta.url));
const canvasDir = path.resolve(here, "..");
const repoRoot = path.resolve(canvasDir, "../..");
const bundleDir = path.join(repoRoot, "internal/web/static/canvas");
const devStatic = path.join(here, "static");
const shotsDir = path.join(here, "shots");
const PORT = Number(process.env.PORT || 8090);
const HOST = process.env.HOST || "127.0.0.1";

function findKit() {
  const cands = [];
  if (process.env.PATCHBAY_KIT) cands.push(path.resolve(process.env.PATCHBAY_KIT));
  // Walk up from the repo looking for a sibling checkout (works from the main tree and from .worktrees/*).
  for (let d = repoRoot; ; d = path.dirname(d)) {
    cands.push(path.join(d, "patchbay-ui-kit"));
    if (path.dirname(d) === d) break;
  }
  cands.push(path.join(repoRoot, "internal/web/static/vendor/patchbay"));
  const hit = cands.find((d) => fs.existsSync(path.join(d, "patchbay.mjs")));
  if (!hit) throw new Error("Patchbay kit not found; set PATCHBAY_KIT to the kit directory.");
  return hit;
}
const kitDir = findKit();

const csp = (host) =>
  [
    "default-src 'none'",
    `script-src http://${host}/static/`,
    `style-src http://${host}/static/`,
    "img-src 'self' data: blob:",
    "media-src 'self' blob:",
    "font-src 'self'",
    `connect-src 'self' ws://${host}`,
    "frame-src https://www.youtube-nocookie.com https://platform.twitter.com https://www.instagram.com",
    "form-action 'self'",
    "base-uri 'none'",
    "frame-ancestors 'none'",
  ].join("; ");

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".map": "application/json",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".svg": "image/svg+xml",
  ".png": "image/png",
};

function send(res, req, status, body, type = "text/plain; charset=utf-8", extra = {}) {
  res.writeHead(status, {
    "Content-Type": type,
    "Content-Security-Policy": csp(req.headers.host || `${HOST}:${PORT}`),
    "X-Content-Type-Options": "nosniff",
    "Cache-Control": "no-store",
    ...extra,
  });
  res.end(body);
}
const json = (res, req, status, v) => send(res, req, status, JSON.stringify(v), "application/json");

function serveFile(res, req, root, rel) {
  const file = path.resolve(root, "." + path.posix.normalize("/" + rel));
  if (!file.startsWith(path.resolve(root) + path.sep)) return send(res, req, 403, "forbidden");
  fs.readFile(file, (err, buf) => {
    if (err) return send(res, req, 404, "not found");
    send(res, req, 200, buf, TYPES[path.extname(file)] || "application/octet-stream");
  });
}

const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const readBody = (req) =>
  new Promise((ok, bad) => {
    const parts = [];
    req.on("data", (c) => parts.push(c));
    req.on("end", () => ok(Buffer.concat(parts)));
    req.on("error", bad);
  });

// ---- identities, derived from the page URL so two tabs can be two people --------------------
const COLORS = ["#3b5bdb", "#c2410c", "#0f766e", "#7c3aed", "#b45309", "#be185d"];
function identity(params) {
  const name = (params.get("name") || "Riley").slice(0, 40);
  const role = ["viewer", "editor", "owner"].includes(params.get("role")) ? params.get("role") : "editor";
  const id = "dev-" + crypto.createHash("sha1").update(name).digest("hex").slice(0, 12);
  const color = COLORS[parseInt(id.slice(4, 6), 16) % COLORS.length];
  return { role, user: { id, name, color, avatar: "" } };
}

// ---- tickets: single use, 60 s ----------------------------------------------------------------
const tickets = new Map(); // ticket -> {board, role, user, exp}
function mintTicket(board, who) {
  const t = crypto.randomBytes(18).toString("base64url");
  tickets.set(t, { board, ...who, exp: Date.now() + 60_000 });
  return t;
}
setInterval(() => {
  const now = Date.now();
  for (const [t, v] of tickets) if (v.exp < now) tickets.delete(t);
}, 10_000).unref();

// ---- relay: one Y.Doc + Awareness per board -----------------------------------------------------
const boards = new Map();
function board(id) {
  let b = boards.get(id);
  if (b) return b;
  const doc = new Y.Doc();
  const awareness = new awarenessProtocol.Awareness(doc);
  awareness.setLocalState(null); // the relay itself has no presence
  b = { id, doc, awareness, conns: new Set() };
  doc.on("update", (update, origin) => {
    const e = encoding.createEncoder();
    encoding.writeVarUint(e, 0);
    syncProtocol.writeUpdate(e, update);
    const msg = encoding.toUint8Array(e);
    for (const c of b.conns) if (c !== origin) c.ws.send(msg);
  });
  awareness.on("update", ({ added, updated, removed }, origin) => {
    const changed = added.concat(updated, removed);
    if (origin && origin.ids) {
      for (const id of added) origin.ids.add(id);
      for (const id of removed) origin.ids.delete(id);
    }
    const e = encoding.createEncoder();
    encoding.writeVarUint(e, 1);
    encoding.writeVarUint8Array(e, awarenessProtocol.encodeAwarenessUpdate(awareness, changed));
    const msg = encoding.toUint8Array(e);
    for (const c of b.conns) if (c !== origin) c.ws.send(msg);
  });
  boards.set(id, b);
  return b;
}

function onSocket(ws, b, who) {
  const conn = { ws, role: who.role, user: who.user, ids: new Set(), dropped: 0 };
  b.conns.add(conn);
  ws.binaryType = "arraybuffer";
  // Like the sidecar: send our SyncStep1 (editors and owners only; a viewer's reply would be dropped),
  // then every known awareness state.
  {
    if (who.role !== "viewer") {
      const e = encoding.createEncoder();
      encoding.writeVarUint(e, 0);
      syncProtocol.writeSyncStep1(e, b.doc);
      ws.send(encoding.toUint8Array(e));
    }
    const states = [...b.awareness.getStates().keys()];
    if (states.length) {
      const a = encoding.createEncoder();
      encoding.writeVarUint(a, 1);
      encoding.writeVarUint8Array(a, awarenessProtocol.encodeAwarenessUpdate(b.awareness, states));
      ws.send(encoding.toUint8Array(a));
    }
  }
  ws.on("message", (data) => {
    const buf = new Uint8Array(data);
    if (buf.byteLength > 1 << 20) return ws.close(4008, "message too large");
    const d = decoding.createDecoder(buf);
    const type = decoding.readVarUint(d);
    if (type === 0) {
      // Viewer enforcement, as in the sidecar: answer step1, drop step2/update, kick after 50.
      const peek = decoding.createDecoder(buf);
      decoding.readVarUint(peek);
      const sub = decoding.readVarUint(peek);
      if (conn.role === "viewer" && sub !== syncProtocol.messageYjsSyncStep1) {
        conn.dropped++;
        console.warn(`[relay] dropped viewer sync message (type ${sub}), count ${conn.dropped}`);
        if (conn.dropped >= 50) ws.close(4003, "viewer writes");
        return;
      }
      const e = encoding.createEncoder();
      encoding.writeVarUint(e, 0);
      syncProtocol.readSyncMessage(d, e, b.doc, conn);
      if (encoding.length(e) > 1) ws.send(encoding.toUint8Array(e));
    } else if (type === 1) {
      awarenessProtocol.applyAwarenessUpdate(b.awareness, decoding.readVarUint8Array(d), conn);
    }
  });
  ws.on("close", () => {
    b.conns.delete(conn);
    if (conn.ids.size) awarenessProtocol.removeAwarenessStates(b.awareness, [...conn.ids], null);
  });
}

// ---- spike bundle (built in memory at startup) ------------------------------------------------
let spikeJS = "";
async function buildSpike() {
  const r = await esbuild.build({
    entryPoints: [path.join(here, "spike/spike.jsx")],
    bundle: true,
    format: "esm",
    write: false,
    jsx: "automatic",
    jsxImportSource: "preact",
    nodePaths: [path.join(canvasDir, "node_modules")],
    logLevel: "warning",
  });
  spikeJS = r.outputFiles[0].text;
}

// ---- HTTP ------------------------------------------------------------------------------------
const devHTML = () => fs.readFileSync(path.join(here, "dev.html"), "utf8");

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, `http://${req.headers.host}`);
  const p = url.pathname;
  try {
    if (req.method === "GET" && (p === "/" || p === "/b" || p === "/b/")) {
      res.writeHead(302, { Location: "/b/devboard0001" });
      return res.end();
    }
    let m;
    if (req.method === "GET" && (m = p.match(/^\/b\/([A-Za-z0-9_-]{1,64})$/))) {
      const who = identity(url.searchParams);
      const html = devHTML()
        .replaceAll("{{board}}", esc(m[1]))
        .replaceAll("{{role}}", esc(who.role))
        .replaceAll("{{name}}", esc(url.searchParams.get("board") || "Dev board"))
        .replaceAll("{{user}}", esc(JSON.stringify(who.user)))
        .replaceAll("{{username}}", esc(who.user.name));
      return send(res, req, 200, html, TYPES[".html"]);
    }
    if (req.method === "GET" && p === "/spike") {
      return send(res, req, 200, fs.readFileSync(path.join(here, "spike/spike.html")), TYPES[".html"]);
    }
    if (req.method === "GET" && p === "/static/dev/spike.js") return send(res, req, 200, spikeJS, TYPES[".js"]);
    if (req.method === "GET" && p.startsWith("/static/canvas/")) return serveFile(res, req, bundleDir, p.slice(15));
    if (req.method === "GET" && p.startsWith("/static/vendor/patchbay/")) return serveFile(res, req, kitDir, p.slice(24));
    if (req.method === "GET" && p.startsWith("/static/dev/")) return serveFile(res, req, devStatic, p.slice(12));
    // Media stand-ins: every /m/{id} (and its /thumb) is one picture, "busy" for ids starting busy, else a landscape.
    if (req.method === "GET" && (m = p.match(/^\/m\/([A-Za-z0-9_-]{1,64})(\/thumb)?$/))) {
      const fx = await import("../../../test/e2e/specs/media-fixtures.mjs");
      return send(res, req, 200, m[1].startsWith("busy") ? fx.busyPng() : fx.landscapePng(), "image/png");
    }

    if (req.method === "POST" && (m = p.match(/^\/api\/boards\/([A-Za-z0-9_-]{1,64})\/ticket$/))) {
      // Same-origin only, like http.CrossOriginProtection.
      const site = req.headers["sec-fetch-site"];
      if (site && site !== "same-origin") return json(res, req, 403, { error: "Cross-origin request." });
      if (m[1].startsWith("gone")) return json(res, req, 404, { error: "Board not found." });
      if (m[1].startsWith("forbid")) return json(res, req, 403, { error: "No access to this board." });
      const ref = req.headers.referer ? new URL(req.headers.referer) : url;
      const who = identity(ref.searchParams);
      return json(res, req, 200, { ticket: mintTicket(m[1], who), ws: `/ws/${m[1]}`, role: who.role, user: who.user });
    }
    if (req.method === "POST" && p === "/dev/kick") {
      const { board: id, code = 4010, reason = "dev kick" } = JSON.parse((await readBody(req)).toString() || "{}");
      const b = boards.get(id);
      let n = 0;
      if (b) for (const c of b.conns) (c.ws.close(code, reason), n++);
      return json(res, req, 200, { closed: n });
    }
    if (req.method === "GET" && p === "/dev/state") {
      const b = boards.get(url.searchParams.get("board") || "");
      return json(res, req, 200, b ? { nodes: b.doc.getMap("nodes").toJSON(), conns: b.conns.size } : null);
    }
    if (req.method === "POST" && p === "/dev/csp") {
      console.error("[csp] violation reported by page:", (await readBody(req)).toString());
      return send(res, req, 204, "");
    }
    if (req.method === "POST" && p === "/dev/shot") {
      const name = (url.searchParams.get("name") || "shot").replace(/[^a-z0-9_-]/gi, "_");
      const body = (await readBody(req)).toString();
      const b64 = body.replace(/^data:image\/png;base64,/, "");
      fs.mkdirSync(shotsDir, { recursive: true });
      fs.writeFileSync(path.join(shotsDir, name + ".png"), Buffer.from(b64, "base64"));
      return json(res, req, 200, { saved: `dev/shots/${name}.png` });
    }
    send(res, req, 404, "not found");
  } catch (err) {
    console.error(err);
    send(res, req, 500, "server error");
  }
});

const wss = new WebSocketServer({ noServer: true, maxPayload: 1 << 20 });
server.on("upgrade", (req, socket, head) => {
  const url = new URL(req.url, `http://${req.headers.host}`);
  const m = url.pathname.match(/^\/ws\/([A-Za-z0-9_-]{1,64})$/);
  const t = url.searchParams.get("t") || "";
  const tk = tickets.get(t);
  tickets.delete(t); // single use
  const originOK = req.headers.origin === `http://${req.headers.host}`;
  if (!m || !tk || tk.board !== m[1] || tk.exp < Date.now() || !originOK) {
    socket.write("HTTP/1.1 401 Unauthorized\r\nConnection: close\r\nContent-Length: 0\r\n\r\n");
    return socket.destroy();
  }
  wss.handleUpgrade(req, socket, head, (ws) => onSocket(ws, board(m[1]), tk));
});

await buildSpike();
server.listen(PORT, HOST, () => {
  console.log(`loom canvas dev harness on http://${HOST}:${PORT}/b/devboard0001`);
  console.log(`  kit: ${kitDir}`);
  console.log(`  bundle: ${bundleDir}`);
});
