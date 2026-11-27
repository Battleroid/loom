// Bundles the board canvas into internal/web/static/canvas/{canvas.js,canvas.css}.
//   node build.mjs           one-off production build (minified, with sourcemap)
//   node build.mjs --watch   rebuild on change (unminified)
import * as esbuild from "esbuild";
import { fileURLToPath } from "node:url";
import path from "node:path";

const here = path.dirname(fileURLToPath(import.meta.url));
const watch = process.argv.includes("--watch");
export const KIT_URL = "/static/vendor/patchbay/patchbay.mjs";

/** Options shared with test/run.mjs so tests resolve exactly what the bundle does. */
export const sharedOptions = {
  bundle: true,
  format: "esm",
  platform: "browser",
  target: "es2022",
  // One Yjs instance for the canvas and docschema (docs/contracts.md §Doc schema).
  alias: {
    yjs: path.join(here, "node_modules/yjs"),
    "@loom/docschema": path.join(here, "../../packages/docschema/src/index.ts"),
  },
  // The kit is vendored by the Go side and loaded once, from its absolute URL.
  external: [KIT_URL],
  jsx: "automatic",
  jsxImportSource: "preact",
  logLevel: "info",
};

const options = {
  ...sharedOptions,
  entryPoints: { canvas: path.join(here, "src/main.tsx") },
  outdir: path.join(here, "../../internal/web/static/canvas"),
  minify: !watch,
  sourcemap: true,
  legalComments: "none",
  metafile: !watch,
};

if (watch) {
  const ctx = await esbuild.context(options);
  await ctx.watch();
  console.log("watching web/canvas/src …");
} else {
  const res = await esbuild.build(options);
  const outs = Object.entries(res.metafile.outputs).filter(([f]) => !f.endsWith(".map"));
  for (const [f, o] of outs) console.log(`${path.relative(here, f)}  ${(o.bytes / 1024).toFixed(1)} KiB`);
}
