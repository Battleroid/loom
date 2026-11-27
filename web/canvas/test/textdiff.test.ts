import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { diffText, transformIndex, type DeltaOp } from "../src/nodes/textdiff.ts";

const apply = (a: string, s: { index: number; remove: number; insert: string }) => a.slice(0, s.index) + s.insert + a.slice(s.index + s.remove);

test("diffText finds one splice for inserts, deletes and replacements", () => {
  assert.deepEqual(diffText("hello", "hello world"), { index: 5, remove: 0, insert: " world" });
  assert.deepEqual(diffText("hello world", "hello"), { index: 5, remove: 6, insert: "" });
  assert.deepEqual(diffText("abcdef", "abXYef"), { index: 2, remove: 2, insert: "XY" });
  assert.deepEqual(diffText("same", "same"), { index: 0, remove: 0, insert: "" });
  assert.deepEqual(diffText("", "new"), { index: 0, remove: 0, insert: "new" });
});

test("diffText uses the caret to place repeated characters", () => {
  assert.deepEqual(diffText("aa", "aaa", 1), { index: 0, remove: 0, insert: "a" });
  assert.deepEqual(diffText("aa", "aaa", 3), { index: 2, remove: 0, insert: "a" });
  assert.deepEqual(diffText("abab", "ababab", 4), { index: 2, remove: 0, insert: "ab" });
  assert.deepEqual(diffText("xxxx", "xxx", 1), { index: 1, remove: 1, insert: "" }); // backspace in a run
});

test("diffText round-trips random edits and never places an insert after the caret", () => {
  let seed = 11;
  const rnd = (n: number) => ((seed = (seed * 48271) % 2147483647), seed % n);
  const chars = "ab\n";
  for (let i = 0; i < 3000; i++) {
    const a = Array.from({ length: rnd(12) }, () => chars[rnd(3)]).join("");
    const at = rnd(a.length + 1);
    const del = rnd(a.length - at + 1);
    const ins = Array.from({ length: rnd(4) }, () => chars[rnd(3)]).join("");
    const b = a.slice(0, at) + ins + a.slice(at + del);
    const s = diffText(a, b, at + ins.length);
    assert.equal(apply(a, s), b, JSON.stringify({ a, b, s }));
    assert.ok(s.index + s.insert.length <= at + ins.length, JSON.stringify({ a, b, s }));
  }
});

test("transformIndex moves a caret through a delta", () => {
  assert.equal(transformIndex([{ insert: "abc" }], 0), 0); // insert at the caret leaves it before the new text
  assert.equal(transformIndex([{ insert: "abc" }], 2), 5);
  assert.equal(transformIndex([{ retain: 5 }, { insert: "x" }], 3), 3);
  assert.equal(transformIndex([{ retain: 1 }, { delete: 2 }], 5), 3);
  assert.equal(transformIndex([{ retain: 1 }, { delete: 5 }], 3), 1); // caret inside the deleted range
  assert.equal(transformIndex([{ delete: 2 }, { insert: "xyz" }], 4), 5);
});

test("transformIndex agrees with Y.Text on random concurrent edits", () => {
  let seed = 5;
  const rnd = (n: number) => ((seed = (seed * 48271) % 2147483647), seed % n);
  for (let i = 0; i < 300; i++) {
    const d = new Y.Doc();
    const t = d.getText("t");
    t.insert(0, "0123456789");
    const caret = rnd(11);
    // Mark the caret with a sentinel to see where it should end up.
    const mark = new Y.Doc();
    Y.applyUpdate(mark, Y.encodeStateAsUpdate(d));
    let delta: DeltaOp[] = [];
    t.observe((e) => (delta = e.delta as DeltaOp[]));
    d.transact(() => {
      const at = rnd(t.length + 1);
      if (rnd(2)) t.insert(at, "xy");
      else t.delete(Math.min(at, t.length - 1), Math.min(3, t.length - at));
    });
    const out = transformIndex(delta, caret);
    assert.ok(out >= 0 && out <= t.length);
    // Characters before the caret that survived are exactly the ones before the new caret.
    const before = "0123456789".slice(0, caret).split("").filter((c) => t.toString().includes(c)).join("");
    assert.equal(t.toString().slice(0, out).replace(/[xy]/g, ""), before);
  }
});

test("splices from two clients editing the same Y.Text concurrently both survive", () => {
  const a = new Y.Doc();
  const b = new Y.Doc();
  const ta = a.getText("t");
  ta.insert(0, "Hello loom");
  Y.applyUpdate(b, Y.encodeStateAsUpdate(a));
  const tb = b.getText("t");

  // A types at the start while B appends at the end; neither has seen the other's edit.
  const sa = diffText(ta.toString(), "Robin: Hello loom", 7);
  ta.insert(sa.index, sa.insert);
  const sb = diffText(tb.toString(), "Hello loom!!", 12);
  tb.insert(sb.index, sb.insert);

  // B's caret (at the end) follows A's insert when A's update arrives.
  let caretB = 12;
  tb.observe((e) => (caretB = transformIndex(e.delta as DeltaOp[], caretB)));
  Y.applyUpdate(b, Y.encodeStateAsUpdate(a, Y.encodeStateVector(b)));
  Y.applyUpdate(a, Y.encodeStateAsUpdate(b, Y.encodeStateVector(a)));
  assert.equal(ta.toString(), "Robin: Hello loom!!");
  assert.equal(tb.toString(), "Robin: Hello loom!!");
  assert.equal(caretB, 19);
});
