// Runs the node:test suites. Each *.test.ts (here and in packages/docschema/test) is bundled with esbuild using the
// same aliases as the canvas bundle (one yjs, @loom/docschema), then executed with `node --test`.
import * as esbuild from "esbuild";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const canvasDir = path.resolve(here, "..");
const roots = [here, path.resolve(canvasDir, "../../packages/docschema/test")];
const outDir = path.join(canvasDir, ".cache/test");

const entries = roots.flatMap((d) => (fs.existsSync(d) ? fs.readdirSync(d).filter((f) => f.endsWith(".test.ts")).map((f) => path.join(d, f)) : []));
if (!entries.length) {
  console.error("no tests found");
  process.exit(1);
}

fs.rmSync(outDir, { recursive: true, force: true });
await esbuild.build({
  entryPoints: entries.map((f) => ({ in: f, out: path.basename(f, ".ts") })),
  outdir: outDir,
  outExtension: { ".js": ".mjs" },
  bundle: true,
  format: "esm",
  platform: "node",
  target: "node22",
  sourcemap: "inline",
  packages: "bundle",
  external: ["node:*"],
  alias: {
    yjs: path.join(canvasDir, "node_modules/yjs"),
    "@loom/docschema": path.join(canvasDir, "../../packages/docschema/src/index.ts"),
  },
  nodePaths: [path.join(canvasDir, "node_modules")],
  jsx: "automatic",
  jsxImportSource: "preact",
  logLevel: "warning",
});

const files = fs.readdirSync(outDir).filter((f) => f.endsWith(".mjs")).map((f) => path.join(outDir, f));
const r = spawnSync(process.execPath, ["--enable-source-maps", "--test", ...files], { stdio: "inherit" });
process.exit(r.status ?? 1);
