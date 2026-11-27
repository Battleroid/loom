// Copy, cut and paste of nodes. The format lives in clipformat.ts; this module wires it to the browser.
//
//   Ctrl+C / Ctrl+X   the document `copy` / `cut` event: setData(application/x-loom-nodes+json) and text/plain
//   Ctrl+V            the `paste` event, through ingest: order 5 takes loom nodes, order 90 turns plain text into a note
//
// Paste rewrites: before nodes copied on another board are inserted, every registered rewrite runs in order and
// may replace them (M4 copies the media they reference with POST /api/media/{id}/copy and swaps the ids).
import type { NodeJSON } from "@loom/docschema";
import { boundsOf } from "../geom/transform.ts";
import { screenToWorld, visibleWorldRect } from "../geom/viewport.ts";
import { createNodeJSON, getNodeDef } from "../nodes/registry.ts";
import { DUP_STEP, deleteSelection, edgesAmong, selectedRecs, type Canvas } from "../store/actions.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import type { Session } from "../store/session.ts";
import type { UIState } from "../store/ui.ts";
import { clipText, decodeClip, encodeClip, LOOM_MIME, pasteOffset, type ClipPayload } from "./clipformat.ts";
import { isTyping } from "./controller.ts";
import { registerIngest } from "./ingest.ts";
import { toast } from "../kit.ts";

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

/** Plain text of a node for the text/plain fallback. */
function textOf(store: BoardStore, r: NodeRec): string {
  const def = getNodeDef(r.type);
  if (def.plainText) return def.plainText(r);
  if (r.type === "note") return store.nodeJSON(r.id)?.text ?? "";
  const d = r.data as { url?: string } | undefined;
  return d?.url ?? "";
}

/** The selection as a clipboard payload and its text fallback, or null when nothing is selected. */
export function buildClip(c: Canvas, boardId: string): { json: string; text: string } | null {
  const recs = selectedRecs(c).sort((a, b) => a.z - b.z);
  if (!recs.length) return null;
  const nodes = recs.map((r) => c.store.nodeJSON(r.id)).filter((n): n is NodeJSON => !!n);
  const index = new Map(recs.map((r, i) => [r.id, i]));
  const edges = edgesAmong(c.store, new Set(index.keys()), index);
  return { json: encodeClip(boardId, boundsOf(recs)!, nodes, edges), text: clipText(recs.map((r) => textOf(c.store, r))) };
}

// Repeated pastes of the same payload on the same board step further down-right: 24, 48, 72 px …
let lastPaste = { key: "", n: 0 };

/** Inserts a payload on this board, selected and on top. Returns the new ids. */
export async function pasteClip(c: Canvas, session: Session, p: ClipPayload): Promise<string[]> {
  const { store, ui } = c;
  if (!store.canEdit()) return [];
  let nodes = p.nodes;
  try {
    nodes = await runPasteRewrites(nodes, { fromBoard: p.board, toBoard: session.boardId });
  } catch (err) {
    console.warn("[loom] paste rewrite failed", err);
    toast({ title: "Could not paste those items.", body: "Copying their media to this board failed.", status: "warn" });
    return [];
  }
  if (!nodes.length) return [];
  const key = JSON.stringify(p.bounds) + p.board + p.nodes.length;
  lastPaste = key === lastPaste.key ? { key, n: lastPaste.n + 1 } : { key, n: 1 };
  const { w, h } = ui.size.get();
  const view = ui.view.get();
  const off = pasteOffset(p, session.boardId, visibleWorldRect(view, w, h), screenToWorld(view, { x: w / 2, y: h / 2 }), DUP_STEP * lastPaste.n);
  const top = store.maxZ();
  const by = session.user.get().id;
  const now = Date.now();
  const list = nodes.map((n, i) => ({ ...n, x: n.x + off.x, y: n.y + off.y, z: top + 1 + i, locked: false, by, at: now }));
  // Edges only survive when no rewrite dropped nodes (their indexes would no longer line up).
  const links = nodes.length === p.nodes.length ? p.edges : [];
  let ids: string[] = [];
  store.action(() => (ids = store.addNodes(list, links)));
  if (ids.length) ui.select(ids);
  return ids;
}

/** Plain text pasted onto the board becomes a note sized roughly to the text. */
export function textNote(c: Canvas, text: string, at: { x: number; y: number }): string | null {
  const { store, ui } = c;
  const body = text.slice(0, 20_000);
  const lines = body.split("\n").reduce((n, l) => n + Math.max(1, Math.ceil(l.length / 28)), 0);
  const n = createNodeJSON("note", at.x, at.y, store.maxZ() + 1, store.session.user.get().id);
  n.text = body;
  n.h = Math.min(1200, Math.max(n.h, 48 + lines * 25));
  n.y = Math.round(at.y - n.h / 2);
  let id: string | null = null;
  store.action(() => (id = store.addNode(n)));
  if (id) ui.select([id]);
  return id;
}

registerIngest(5, async (item, ctx) => {
  if (ctx.kind !== "paste" || !item.loom) return false;
  const p = decodeClip(item.loom);
  if (!p) return false;
  await pasteClip({ store: ctx.store, ui: ctx.ui }, ctx.session, p);
  return true;
});

registerIngest(90, (item, ctx) => {
  if (!item.text || item.files.length) return false;
  textNote({ store: ctx.store, ui: ctx.ui }, item.text, ctx.at);
  return true;
});

/** Text is selected somewhere on the page (outside a node editor): leave copy to the browser. */
function pageHasTextSelection() {
  const s = getSelection();
  return !!s && !s.isCollapsed && s.toString().length > 0;
}

/** Binds copy and cut for node selections. Returns the teardown. */
export function mountClipboard(store: BoardStore, ui: UIState, session: Session): () => void {
  const c: Canvas = { store, ui };
  const onCopy = (e: ClipboardEvent, cut: boolean) => {
    if (isTyping(e.target) || isTyping(document.activeElement) || pageHasTextSelection()) return;
    if (!ui.selection.get().size || !e.clipboardData) return;
    const clip = buildClip(c, session.boardId);
    if (!clip) return;
    e.preventDefault();
    e.clipboardData.setData(LOOM_MIME, clip.json);
    e.clipboardData.setData("text/plain", clip.text);
    if (cut && store.canEdit()) deleteSelection(c);
  };
  const copy = (e: ClipboardEvent) => onCopy(e, false);
  const cut = (e: ClipboardEvent) => onCopy(e, true);
  document.addEventListener("copy", copy);
  document.addEventListener("cut", cut);
  return () => {
    document.removeEventListener("copy", copy);
    document.removeEventListener("cut", cut);
  };
}
