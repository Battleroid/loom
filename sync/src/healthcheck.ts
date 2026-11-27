// Docker HEALTHCHECK: GET /healthz on the internal listener.
const addr = process.env.SYNC_INTERNAL_LISTEN || ":1235";
const i = addr.lastIndexOf(":");
let host = addr.slice(0, i).replace(/^\[(.*)\]$/, "$1");
if (host === "" || host === "0.0.0.0") host = "127.0.0.1";
if (host === "::") host = "::1";
const url = `http://${host.includes(":") ? `[${host}]` : host}:${addr.slice(i + 1)}/healthz`;

try {
  const res = await fetch(url, { signal: AbortSignal.timeout(3000) });
  process.exit(res.status === 200 ? 0 : 1);
} catch {
  process.exit(1);
}
