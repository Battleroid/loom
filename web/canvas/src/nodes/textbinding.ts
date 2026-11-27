// Binds a <textarea> to a Y.Text with deltas (not full replacement), so concurrent edits merge.
//
// Local input: diff the old and new value into one splice and apply it in a LOCAL_ORIGIN transaction.
// Remote change: set the value and move the selection through the delta.
// IME: while composing, nothing is written either way. Remote deltas that arrive meanwhile are kept, and on
// compositionend the local splice is moved through them before it is applied, so neither side is lost.
import * as Y from "yjs";
import type { BoardStore } from "../store/board.ts";
import { diffText, transformIndex, type DeltaOp } from "./textdiff.ts";

export function bindTextarea(ta: HTMLTextAreaElement, text: Y.Text, store: BoardStore): () => void {
  let applying = false;
  let composing = false;
  let compBase = "";
  let compDeltas: DeltaOp[][] = [];

  ta.value = text.toString();

  const apply = (index: number, remove: number, insert: string) => {
    if (!remove && !insert) return;
    applying = true;
    try {
      store.transact(() => {
        if (remove) text.delete(index, remove);
        if (insert) text.insert(index, insert);
      });
    } finally {
      applying = false;
    }
  };

  const fromDoc = (keepCaretAt?: number) => {
    const v = text.toString();
    if (ta.value !== v) ta.value = v;
    if (keepCaretAt != null && document.activeElement === ta) ta.setSelectionRange(keepCaretAt, keepCaretAt);
  };

  const onInput = () => {
    if (composing) return;
    if (!store.canEdit()) return fromDoc();
    const s = diffText(text.toString(), ta.value, ta.selectionEnd);
    apply(s.index, s.remove, s.insert);
  };

  const onCompositionStart = () => {
    composing = true;
    compBase = text.toString();
    compDeltas = [];
  };

  const onCompositionEnd = () => {
    composing = false;
    if (!store.canEdit()) return fromDoc();
    const s = diffText(compBase, ta.value, ta.selectionEnd);
    let start = s.index;
    let end = s.index + s.remove;
    for (const d of compDeltas) {
      start = transformIndex(d, start);
      end = Math.max(start, transformIndex(d, end));
    }
    compDeltas = [];
    apply(start, end - start, s.insert);
    fromDoc(start + s.insert.length);
  };

  const observer = (e: Y.YTextEvent) => {
    if (applying) return;
    const delta = e.delta as DeltaOp[];
    if (composing) {
      compDeltas.push(delta);
      return;
    }
    const focused = document.activeElement === ta;
    const a = ta.selectionStart;
    const b = ta.selectionEnd;
    const dir = ta.selectionDirection;
    ta.value = text.toString();
    if (focused) ta.setSelectionRange(transformIndex(delta, a), transformIndex(delta, b), dir);
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const mod = e.ctrlKey || e.metaKey;
    const k = e.key.toLowerCase();
    // The browser's own undo stack knows nothing about Yjs; route both to the UndoManager.
    if (mod && k === "z") {
      e.preventDefault();
      if (e.shiftKey) store.redoLast();
      else store.undoLast();
    } else if (mod && k === "y") {
      e.preventDefault();
      store.redoLast();
    } else if (e.key === "Escape") {
      e.preventDefault();
      ta.blur();
    }
  };

  const onBeforeInput = (e: InputEvent) => {
    if (e.inputType === "historyUndo" || e.inputType === "historyRedo") {
      e.preventDefault();
      if (e.inputType === "historyUndo") store.undoLast();
      else store.redoLast();
    }
  };

  ta.addEventListener("input", onInput);
  ta.addEventListener("compositionstart", onCompositionStart);
  ta.addEventListener("compositionend", onCompositionEnd);
  ta.addEventListener("keydown", onKeyDown);
  ta.addEventListener("beforeinput", onBeforeInput);
  text.observe(observer);
  return () => {
    ta.removeEventListener("input", onInput);
    ta.removeEventListener("compositionstart", onCompositionStart);
    ta.removeEventListener("compositionend", onCompositionEnd);
    ta.removeEventListener("keydown", onKeyDown);
    ta.removeEventListener("beforeinput", onBeforeInput);
    text.unobserve(observer);
  };
}
