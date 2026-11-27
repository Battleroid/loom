// Copy, cut and paste of nodes. The format lives in clipformat.ts; this module wires it to the browser.
//
// Paste rewrites: before nodes copied on another board are inserted, every registered rewrite runs in order and
// may replace them (M4 copies the media they reference with POST /api/media/{id}/copy and swaps the ids).
import type { NodeJSON } from "@loom/docschema";

export interface PasteRewriteContext {
  /** Board the nodes were copied from. */
  fromBoard: string;
  /** Board they are being pasted into. */
  toBoard: string;
}

export type PasteRewrite = (nodes: NodeJSON[], ctx: PasteRewriteContext) => NodeJSON[] | Promise<NodeJSON[]>;

const rewrites: PasteRewrite[] = [];

/**
 * Registers a rewrite for cross-board pastes. It is called only when fromBoard !== toBoard, before the nodes are
 * inserted; it returns the nodes to insert (drop a node by leaving it out). A rewrite that throws cancels the paste.
 */
export function registerPasteRewrite(fn: PasteRewrite) {
  rewrites.push(fn);
}

export async function runPasteRewrites(nodes: NodeJSON[], ctx: PasteRewriteContext): Promise<NodeJSON[]> {
  if (ctx.fromBoard === ctx.toBoard) return nodes;
  let out = nodes;
  for (const fn of rewrites) out = await fn(out, ctx);
  return out;
}
