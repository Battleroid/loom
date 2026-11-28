import { test } from "node:test";
import assert from "node:assert/strict";
import { fitPreview, isHeading, MAX_SCALE, plainLines, PREVIEW_H, PREVIEW_PAD, PREVIEW_W, sameOrigin, wrap } from "../src/preview/layout.ts";

const close = (a: number, b: number, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${a} ≈ ${b}`);

test("fitPreview centres the content inside the padded cover", () => {
  const b = { x: -500, y: 100, w: 3000, h: 1000 };
  const { s, ox, oy } = fitPreview(b);
  close(s, (PREVIEW_W - 2 * PREVIEW_PAD) / b.w); // width-bound
  close(ox + b.x * s, PREVIEW_PAD);
  close(ox + (b.x + b.w) * s, PREVIEW_W - PREVIEW_PAD);
  close(oy + (b.y + b.h / 2) * s, PREVIEW_H / 2);
  const tall = fitPreview({ x: 0, y: 0, w: 100, h: 5000 });
  close(tall.oy, PREVIEW_PAD);
});

test("fitPreview never blows a small board up past MAX_SCALE", () => {
  const { s, ox, oy } = fitPreview({ x: 10, y: 20, w: 200, h: 100 });
  assert.equal(s, MAX_SCALE);
  close(ox + (10 + 100) * s, PREVIEW_W / 2);
  close(oy + (20 + 50) * s, PREVIEW_H / 2);
  assert.deepEqual(fitPreview(null), { s: MAX_SCALE, ox: PREVIEW_W / 2, oy: PREVIEW_H / 2 });
  assert.equal(fitPreview({ x: 0, y: 0, w: 0, h: 10 }).s, MAX_SCALE);
});

test("plainLines strips markdown down to the visible words", () => {
  const md = "# Night *market*\n\n- lanterns\n- [x] **steam**\n> a `quote`\nsee [the map](https://x.test)";
  assert.deepEqual(plainLines(md), ["Night market", "", "• lanterns", "• steam", "a quote", "see the map"]);
  assert.equal(isHeading("## Two"), true);
  assert.equal(isHeading("#hashtag"), false);
});

test("wrap breaks on words, cuts long words and ends cut text with an ellipsis", () => {
  const m = (s: string) => s.length; // one unit per character
  assert.deepEqual(wrap("the quick brown fox", 10, 5, m), ["the quick", "brown fox"]);
  assert.deepEqual(wrap("abcdefghijkl", 5, 5, m), ["abcde", "fghij", "kl"]);
  assert.deepEqual(wrap("one two three four five", 9, 2, m), ["one two", "three…"]);
  assert.deepEqual(wrap("abcdefghijkl", 5, 2, m), ["abcde", "fghi…"]);
  assert.deepEqual(wrap("fits", 10, 1, m), ["fits"]);
  assert.deepEqual(wrap("anything", 10, 0, m), []);
  assert.deepEqual(wrap("   ", 10, 3, m), []);
});

test("sameOrigin takes local paths only", () => {
  assert.equal(sameOrigin("/m/abc/thumb"), true);
  assert.equal(sameOrigin("//evil.test/x.png"), false);
  assert.equal(sameOrigin("https://cdn.test/x.png"), false);
  assert.equal(sameOrigin(undefined), false);
});
