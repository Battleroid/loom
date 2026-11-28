// Guard: user text is never rendered as HTML. loom formats notes with markdown that builds DOM nodes, and every
// other surface sets text, so nothing outside the vendored kit may parse an HTML string or mark a Go string as
// trusted markup. The canvas has its own, stricter check (web/canvas/scripts/check-styles.mjs); this one covers the
// page scripts in internal/web/static/js and the Go server. It runs itself on fixtures first so a rule that stops
// matching fails the check too.
//
//   node scripts/check-no-html.mjs        (from the repo root; `make test` runs it)
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

const JS_RULES = [
  { id: "html-string", re: /\b(innerHTML|outerHTML|insertAdjacentHTML)\b/, why: "parses an HTML string" },
  { id: "domparser", re: /\bDOMParser\b/, why: "parses an HTML string" },
  { id: "fragment", re: /\bcreateContextualFragment\b/, why: "parses an HTML string" },
  { id: "document-write", re: /\bdocument\.write(ln)?\s*\(/, why: "writes an HTML string" },
  { id: "srcdoc", re: /\bsrcdoc\b/, why: "an iframe srcdoc is an HTML string" },
];

const GO_RULES = [
  { id: "template-html", re: /\btemplate\.(HTML|HTMLAttr|JS|JSStr|CSS|URL|Srcset)\s*\(/, why: "marks a string as trusted markup, bypassing html/template escaping" },
  { id: "text-template", re: /"text\/template"/, why: "text/template does not escape; render pages and email with html/template" },
];

// Reviewed exceptions: file -> rule ids allowed there, with the reason.
const ALLOW = {
  // Plain-text email bodies (templates/*.txt). The HTML part of every message uses html/template.
  "internal/mail/templates.go": ["text-template"],
};

function scan(file, rules) {
  const allowed = ALLOW[path.relative(root, file).split(path.sep).join("/")] ?? [];
  const hits = [];
  fs.readFileSync(file, "utf8").split("\n").forEach((line, i) => {
    const code = line.replace(/\/\/.*$/, "");
    for (const r of rules) if (!allowed.includes(r.id) && r.re.test(code)) hits.push(`${path.relative(root, file)}:${i + 1}: ${r.id}: ${r.why}\n    ${line.trim()}`);
  });
  return hits;
}

function walk(dir, ext, skip) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (skip(p)) continue;
    if (e.isDirectory()) out.push(...walk(p, ext, skip));
    else if (ext.some((x) => e.name.endsWith(x))) out.push(p);
  }
  return out;
}

// Self-test: every rule must fire on its fixture line.
const fixtures = path.join(root, "scripts/fixtures");
const jsHits = scan(path.join(fixtures, "bad-html.js"), JS_RULES);
const goHits = scan(path.join(fixtures, "bad-html.go.txt"), GO_RULES);
const missing = [
  ...JS_RULES.filter((r) => !jsHits.some((h) => h.includes(`: ${r.id}:`))),
  ...GO_RULES.filter((r) => !goHits.some((h) => h.includes(`: ${r.id}:`))),
];
if (missing.length) {
  console.error("check-no-html: rules no longer match their fixtures: " + missing.map((r) => r.id).join(", "));
  process.exit(1);
}

const staticJS = path.join(root, "internal/web/static/js");
const jsFiles = walk(staticJS, [".js", ".mjs"], (p) => p.includes(`${path.sep}vendor${path.sep}`));
const goFiles = walk(root, [".go"], (p) => {
  const rel = path.relative(root, p);
  return rel.startsWith(".") || rel.startsWith("node_modules") || rel.includes(`${path.sep}node_modules`) || rel.startsWith("bin") || p.endsWith("_test.go");
});

const hits = [...jsFiles.flatMap((f) => scan(f, JS_RULES)), ...goFiles.flatMap((f) => scan(f, GO_RULES))];
if (hits.length) {
  console.error("check-no-html: user text must never be rendered as HTML (see CLAUDE.md, Rules):\n" + hits.join("\n"));
  process.exit(1);
}
console.log(`check-no-html: ok (${jsFiles.length} page scripts, ${goFiles.length} Go files)`);
