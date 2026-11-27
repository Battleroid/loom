// Pure helpers for binding a <textarea> to a Y.Text with deltas, so concurrent edits merge.

export interface Splice {
  index: number;
  remove: number;
  insert: string;
}

/**
 * The single splice that turns `a` into `b`. `caret` is the selection end after the edit; when given, the
 * unchanged suffix may not reach left of it, which places inserts of repeated characters where the user typed
 * them ("aa" -> "aaa" with the caret at 1 is an insert at 0, not at 2).
 */
export function diffText(a: string, b: string, caret?: number): Splice {
  const minLen = Math.min(a.length, b.length);
  let maxSuffix = minLen;
  if (caret != null && caret >= 0 && caret <= b.length) maxSuffix = Math.min(maxSuffix, b.length - caret);
  let suffix = 0;
  while (suffix < maxSuffix && a[a.length - 1 - suffix] === b[b.length - 1 - suffix]) suffix++;
  const maxPrefix = minLen - suffix;
  let prefix = 0;
  while (prefix < maxPrefix && a[prefix] === b[prefix]) prefix++;
  return { index: prefix, remove: a.length - prefix - suffix, insert: b.slice(prefix, b.length - suffix) };
}

export type DeltaOp = { retain?: number; insert?: unknown; delete?: number };

/**
 * Moves a caret index through a Y.Text delta. Remote inserts at exactly the caret leave it in place (the remote
 * text appears after it), so a collaborator typing at the same spot does not drag your caret along.
 */
export function transformIndex(delta: readonly DeltaOp[], index: number): number {
  let old = 0; // position in the document before the change
  let out = index;
  for (const op of delta) {
    if (op.retain != null) old += op.retain;
    else if (op.insert != null) {
      if (old < index) out += typeof op.insert === "string" ? op.insert.length : 1;
    } else if (op.delete != null) {
      if (old < index) out -= Math.min(op.delete, index - old);
      old += op.delete;
    }
  }
  return Math.max(0, out);
}
