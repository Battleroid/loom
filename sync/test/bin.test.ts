// Runs the real bundle, dist/server.mjs, as a child process.
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { createInterface } from "node:readline";

const here = dirname(fileURLToPath(import.meta.url));
const bundle = join(here, "..", "dist", "server.mjs");
const healthcheck = join(here, "..", "dist", "healthcheck.mjs");

function run(env: Record<string, string>) {
  return spawn(process.execPath, [bundle], {
    env: { PATH: process.env.PATH ?? "", ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
}

test("bundle refuses a short secret", async () => {
  const child = run({ LOOM_SYNC_SECRET: "short", LOOM_PUBLIC_URL: "https://loom.test" });
  const [code] = await new Promise<[number | null]>((r) => child.on("exit", (c) => r([c])));
  assert.equal(code, 2);
});

test("bundle starts, answers /healthz, and keeps secrets out of its log", async () => {
  const secret = "bundle-test-secret-0123456789abcdef-xyz";
  const child = run({
    LOOM_SYNC_SECRET: secret,
    LOOM_PUBLIC_URL: "https://loom.test",
    LOOM_INTERNAL_URL: "http://127.0.0.1:9",
    SYNC_LISTEN: "127.0.0.1:0",
    SYNC_INTERNAL_LISTEN: "127.0.0.1:0",
  });
  const lines: string[] = [];
  try {
    const ports = await new Promise<{ publicPort: number; internalPort: number }>((resolve, reject) => {
      const t = setTimeout(() => reject(new Error("no listening line")), 5000);
      createInterface({ input: child.stdout! }).on("line", (line) => {
        lines.push(line);
        const rec = JSON.parse(line);
        if (rec.msg === "listening") {
          clearTimeout(t);
          resolve(rec);
        }
      });
      child.on("exit", () => reject(new Error("exited early")));
    });
    const res = await fetch(`http://127.0.0.1:${ports.internalPort}/healthz`);
    assert.equal(res.status, 200);
    // The bundled healthcheck script against the same listener.
    const hc = spawn(process.execPath, [healthcheck], {
      env: { PATH: process.env.PATH ?? "", SYNC_INTERNAL_LISTEN: `:${ports.internalPort}` },
    });
    assert.equal(await new Promise((r) => hc.on("exit", r)), 0);
    // An upgrade with a ticket; the log must not carry it.
    const pub = await fetch(`http://127.0.0.1:${ports.publicPort}/ws/abc?t=SECRETTICKET`);
    assert.equal(pub.status, 404);
    assert.ok(!lines.join("\n").includes(secret));
    assert.ok(!lines.join("\n").includes("SECRETTICKET"));
  } finally {
    child.kill();
  }
});
