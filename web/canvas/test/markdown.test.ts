import { test } from "node:test";
import assert from "node:assert/strict";
import { buildMarkdown, parseInline, parseMarkdown, safeHref, type DocLike, type ElementLike } from "../src/nodes/markdown.ts";

// A fake document that records exactly what the builder creates: elements (tag, attributes, children) and text nodes.
type FakeText = { text: string };
type FakeEl = ElementLike & { tag: string; attrs: Record<string, string>; children: (FakeEl | FakeText)[] };
const fakeDoc = (): DocLike & { created: string[] } => {
  const created: string[] = [];
  return {
    created,
    createElement(tag: string) {
      created.push(tag);
      const el: FakeEl = {
        tag,
        attrs: {},
        children: [],
        appendChild(n: unknown) {
          el.children.push(n as FakeEl | FakeText);
          return n;
        },
        setAttribute(k: string, v: string) {
          el.attrs[k] = v;
        },
      };
      return el;
    },
    createTextNode(text: string) {
      return { text } satisfies FakeText;
    },
  };
};

const html = (n: FakeEl | FakeText): string =>
  "text" in n ? n.text : `<${n.tag}${Object.entries(n.attrs).map(([k, v]) => ` ${k}="${v}"`).join("")}>${n.children.map(html).join("")}</${n.tag}>`;
const render = (src: string) => (buildMarkdown(fakeDoc(), src) as FakeEl[]).map(html).join("");

test("headings, emphasis, code and paragraphs", () => {
  assert.equal(render("# Title\n## Sub\n### Small"), "<h1>Title</h1><h2>Sub</h2><h3>Small</h3>");
  assert.equal(render("some **bold** and *it* and _it2_ and `x*y`"), "<p>some <strong>bold</strong> and <em>it</em> and <em>it2</em> and <code>x*y</code></p>");
  assert.equal(render("one\ntwo\n\nthree"), "<p>one<br></br>two</p><p>three</p>");
  assert.equal(render("####### not a heading"), "<p>####### not a heading</p>");
  assert.equal(render("snake_case_name and 2 * 3 * 4"), "<p>snake_case_name and 2 * 3 * 4</p>");
  assert.equal(render("\\*literal\\*"), "<p>*literal*</p>");
});

test("lists", () => {
  assert.equal(render("- a\n- **b**\n* c"), "<ul><li>a</li><li><strong>b</strong></li><li>c</li></ul>");
  assert.equal(render("1. one\n2) two"), "<ol><li>one</li><li>two</li></ol>");
  assert.equal(render("- a\n1. b"), "<ul><li>a</li></ul><ol><li>b</li></ol>");
  assert.equal(render("intro\n- item"), "<p>intro</p><ul><li>item</li></ul>");
});

test("links get target=_blank and rel=noopener; bare URLs are linked", () => {
  assert.equal(
    render("see [the site](https://example.com/a?b=1)"),
    '<p>see <a href="https://example.com/a?b=1" target="_blank" rel="noopener noreferrer">the site</a></p>',
  );
  assert.equal(
    render("go to https://example.com/x."),
    '<p>go to <a href="https://example.com/x" target="_blank" rel="noopener noreferrer">https://example.com/x</a>.</p>',
  );
  assert.equal(safeHref("mailto:a@b.c"), "mailto:a@b.c");
  assert.equal(safeHref("javascript:alert(1)"), null);
  assert.equal(safeHref("data:text/html,x"), null);
  assert.equal(safeHref("//evil.example"), null);
});

test("unsafe link schemes stay text", () => {
  assert.equal(render("[x](javascript:alert(1))"), "<p>[x](javascript:alert(1))</p>");
  assert.equal(render("[x](JaVaScRiPt:alert(1))"), "<p>[x](JaVaScRiPt:alert(1))</p>");
  assert.equal(render("[x](data:text/html;base64,PHNjcmlwdD4=)"), "<p>[x](data:text/html;base64,PHNjcmlwdD4=)</p>");
});

test("injection-like input only ever produces allowed elements and text nodes", () => {
  const evil = [
    "<script>alert(1)</script>",
    '<img src=x onerror="alert(1)">',
    "**<b onclick=alert(1)>x</b>**",
    "[<svg onload=alert(1)>](https://ok.example)",
    "# <iframe src=javascript:alert(1)>",
    '- <a href="javascript:alert(1)">x</a>',
    "`</code><script>x</script>`",
    "&lt;script&gt; &amp; \u0000 ‮",
  ].join("\n");
  const doc = fakeDoc();
  const nodes = buildMarkdown(doc, evil) as FakeEl[];
  const allowed = new Set(["p", "h1", "h2", "h3", "ul", "ol", "li", "strong", "em", "code", "a", "br"]);
  for (const tag of doc.created) assert.ok(allowed.has(tag), `unexpected element <${tag}>`);
  const walk = (n: FakeEl | FakeText) => {
    if ("text" in n) return;
    for (const k of Object.keys(n.attrs)) assert.ok(["href", "target", "rel"].includes(k), `unexpected attribute ${k}`);
    if (n.tag === "a") assert.match(n.attrs.href, /^https:\/\/ok\.example\/?$/);
    n.children.forEach(walk);
  };
  nodes.forEach(walk);
  // The markup survives as visible characters.
  const text = nodes.map(html).join("");
  assert.ok(text.includes("<script>alert(1)</script>"));
  assert.ok(text.includes('<img src=x onerror="alert(1)">'));
});

test("deep nesting and long input are bounded", () => {
  const deep = "**".repeat(200) + "x" + "**".repeat(200);
  assert.doesNotThrow(() => parseInline(deep));
  const long = "a".repeat(100_000);
  const blocks = parseMarkdown(long);
  assert.equal(blocks.length, 1);
});
