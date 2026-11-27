// Strict-CSP guard for the canvas sources (docs/csp-spike.md). Fails on anything that would put a style or a script
// into markup, or that bypasses CSSOM:
//   style="…" / style={"…"} / style={`…`} / style={expr}  -> only the object form style={{ … }} is allowed
//   .cssText, setAttribute("style"), createElement("style"), innerHTML / outerHTML / insertAdjacentHTML,
//   dangerouslySetInnerHTML, and string on*="…" handlers
// It first runs itself on scripts/fixtures/bad-style.tsx and fails if any rule stops biting.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const src = path.resolve(here, "../src");
const fixture = path.join(here, "fixtures/bad-style.tsx");

const RULES = [
  { id: "style-string", re: /\bstyle\s*=\s*["'`]/g, why: "string style attribute (blocked by style-src-attr)" },
  { id: "style-expr", re: /\bstyle\s*=\s*\{(?!\{)/g, why: "style={expr}: use the object form style={{ … }} so it is always CSSOM" },
  { id: "csstext", re: /\.cssText\b/g, why: "cssText (use style.setProperty or object style)" },
  { id: "setattr-style", re: /setAttribute\(\s*["'`]style["'`]/g, why: "setAttribute('style') (blocked by style-src-attr)" },
  { id: "style-element", re: /createElement\(\s*["'`]style["'`]/g, why: "<style> element (blocked by style-src-elem)" },
  { id: "html-string", re: /\b(innerHTML|outerHTML|insertAdjacentHTML)\b/g, why: "HTML strings can carry style attributes and handlers" },
  { id: "dangerous-html", re: /dangerouslySetInnerHTML/g, why: "HTML strings can carry style attributes and handlers" },
  { id: "string-handler", re: /\bon[a-z]+\s*=\s*["'`]/g, why: "inline event handler string (blocked by script-src)" },
];

function scan(file) {
  const text = fs.readFileSync(file, "utf8");
  const hits = [];
  const lines = text.split("\n");
  lines.forEach((line, i) => {
    const code = line.replace(/\/\/.*$/, ""); // ignore line comments
    for (const r of RULES) {
      r.re.lastIndex = 0;
      if (r.re.test(code)) hits.push({ file, line: i + 1, rule: r.id, why: r.why, text: line.trim() });
    }
  });
  return hits;
}

function walk(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((d) => {
    const p = path.join(dir, d.name);
    if (d.isDirectory()) return walk(p);
    return /\.(tsx?|jsx?|mjs)$/.test(d.name) && !d.name.endsWith(".d.ts") && !d.name.endsWith(".d.mts") ? [p] : [];
  });
}

// 1. The rules must still catch every case in the fixture.
const caught = new Set(scan(fixture).map((h) => h.rule));
const missed = RULES.filter((r) => !caught.has(r.id)).map((r) => r.id);
if (missed.length) {
  console.error(`check-styles: the fixture no longer trips: ${missed.join(", ")}`);
  process.exit(1);
}

// 2. The sources must be clean.
const hits = walk(src).flatMap(scan);
if (hits.length) {
  for (const h of hits) console.error(`${path.relative(process.cwd(), h.file)}:${h.line}  ${h.rule}: ${h.why}\n    ${h.text}`);
  console.error(`check-styles: ${hits.length} problem(s)`);
  process.exit(1);
}
console.log(`check-styles: ${walk(src).length} files clean (${RULES.length} rules, fixture ok)`);
