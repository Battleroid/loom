// Bundles the sidecar into dist/server.mjs, and with --tests the node:test
// suites into dist-test/. Everything (yjs, y-protocols, lib0, ws and
// ../packages/docschema) is inlined, and "yjs" is aliased to this package's
// copy so exactly one Yjs instance exists at runtime.
import { build } from "esbuild";
import { readdirSync, rmSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const require = createRequire(import.meta.url);
const yjsDir = dirname(require.resolve("yjs/package.json"));

const common = {
  bundle: true,
  platform: "node",
  format: "esm",
  target: "node24",
  sourcemap: true,
  logLevel: "warning",
  alias: {
    yjs: yjsDir,
    "@loom/docschema": join(here, "..", "packages", "docschema", "src", "index.ts"),
  },
  // ws is CommonJS and require()s Node built-ins; give the ESM bundle a require.
  banner: {
    js: "import { createRequire as __loomCreateRequire } from 'node:module'; const require = __loomCreateRequire(import.meta.url);",
  },
  // ws's optional native addons; absent is the supported fallback.
  external: ["bufferutil", "utf-8-validate"],
};

await build({
  ...common,
  entryPoints: [join(here, "src", "main.ts")],
  outfile: join(here, "dist", "server.mjs"),
});
await build({
  ...common,
  entryPoints: [join(here, "src", "healthcheck.ts")],
  outfile: join(here, "dist", "healthcheck.mjs"),
  sourcemap: false,
});

if (process.argv.includes("--tests")) {
  const outdir = join(here, "dist-test");
  rmSync(outdir, { recursive: true, force: true });
  const entries = readdirSync(join(here, "test"))
    .filter((f) => f.endsWith(".test.ts"))
    .map((f) => join(here, "test", f));
  await build({ ...common, entryPoints: entries, outdir, outExtension: { ".js": ".mjs" } });
}
