// The loom clipboard format: what Ctrl+C / Ctrl+X put on the clipboard and what Ctrl+V reads back.
//
//   application/x-loom-nodes+json   (written with DataTransfer.setData in the copy/cut event)
//   text/plain                      the notes' text (and link URLs), for pasting anywhere else
//
// Pure: no DOM, no Yjs. Positions are kept absolute so a paste on the same board can land 24 px from the original.
import { validNode, type EdgeJSON, type NodeJSON } from "@loom/docschema";
import type { Rect } from "../geom/rect.ts";

/** DataTransfer type. Browsers pass custom types through copy/paste events between pages (Chromium wraps them). */
export const LOOM_MIME = "application/x-loom-nodes+json";
/** The same payload under the async Clipboard API's custom-format spelling (Chromium "web " prefix). */
export const LOOM_WEB_MIME = "web " + LOOM_MIME;

export const CLIP_KIND = "loom-nodes";
export const CLIP_VERSION = 1;
/** Pasting more than this many nodes at once is refused (a malicious or broken clipboard). */
export const CLIP_MAX_NODES = 2000;

export interface ClipEdge {
  /** Indexes into `nodes`. */
  from: number;
  to: number;
  edge: Omit<EdgeJSON, "from" | "to"> & { fromAnchor: EdgeJSON["from"]["anchor"]; toAnchor: EdgeJSON["to"]["anchor"] };
}

export interface ClipPayload {
  kind: typeof CLIP_KIND;
  v: number;
  /** Board the nodes were copied from. */
  board: string;
  /** World-space bounds (rotated AABBs) of the copied nodes. */
  bounds: Rect;
  nodes: NodeJSON[];
  edges: ClipEdge[];
}

export function encodeClip(board: string, bounds: Rect, nodes: NodeJSON[], edges: ClipEdge[] = []): string {
  const p: ClipPayload = { kind: CLIP_KIND, v: CLIP_VERSION, board, bounds, nodes, edges };
  return JSON.stringify(p);
}

const finite = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v);

/**
 * Parses and validates a payload. Every node goes through docschema's validNode; invalid nodes are dropped and edges
 * that referred to them go with them. Returns null for anything that is not a loom payload.
 */
export function decodeClip(raw: string | null | undefined): ClipPayload | null {
  if (!raw || raw.length > 8 << 20) return null;
  let p: unknown;
  try {
    p = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!p || typeof p !== "object") return null;
  const o = p as Record<string, unknown>;
  if (o.kind !== CLIP_KIND || o.v !== CLIP_VERSION || !Array.isArray(o.nodes)) return null;
  if (o.nodes.length === 0 || o.nodes.length > CLIP_MAX_NODES) return null;
  const keep: number[] = [];
  const nodes: NodeJSON[] = [];
  o.nodes.forEach((raw, i) => {
    const n = validNode(raw);
    if (!n) return;
    keep[i] = nodes.length;
    nodes.push(n);
  });
  if (!nodes.length) return null;
  const b = o.bounds as Record<string, unknown> | undefined;
  const bounds: Rect = b && finite(b.x) && finite(b.y) && finite(b.w) && finite(b.h) ? { x: b.x, y: b.y, w: b.w, h: b.h } : boundsOfNodes(nodes);
  const edges: ClipEdge[] = [];
  if (Array.isArray(o.edges))
    for (const e of o.edges as ClipEdge[]) {
      if (!e || typeof e !== "object" || !Number.isInteger(e.from) || !Number.isInteger(e.to)) continue;
      const from = keep[e.from];
      const to = keep[e.to];
      if (from == null || to == null || !e.edge || typeof e.edge !== "object") continue;
      edges.push({ from, to, edge: e.edge });
    }
  return { kind: CLIP_KIND, v: CLIP_VERSION, board: typeof o.board === "string" ? o.board : "", bounds, nodes, edges };
}

/** Unrotated bounds of node rects (fallback when a payload has none). */
export function boundsOfNodes(nodes: readonly { x: number; y: number; w: number; h: number }[]): Rect {
  let x0 = Infinity,
    y0 = Infinity,
    x1 = -Infinity,
    y1 = -Infinity;
  for (const n of nodes) {
    x0 = Math.min(x0, n.x);
    y0 = Math.min(y0, n.y);
    x1 = Math.max(x1, n.x + n.w);
    y1 = Math.max(y1, n.y + n.h);
  }
  return Number.isFinite(x0) ? { x: x0, y: y0, w: x1 - x0, h: y1 - y0 } : { x: 0, y: 0, w: 0, h: 0 };
}

/** The text/plain fallback: each node's text on its own paragraph. */
export function clipText(texts: readonly string[]): string {
  return texts.map((t) => t.trim()).filter(Boolean).join("\n\n");
}

/**
 * Where a paste goes: the shift to add to every node's position.
 * Same board with the originals in view: `step` px (24, 48, … for repeated pastes) down-right of them.
 * Otherwise the copied bounds are centred on `center` (the viewport centre).
 */
export function pasteOffset(p: Pick<ClipPayload, "board" | "bounds">, board: string, visible: Rect, center: { x: number; y: number }, step: number) {
  const b = p.bounds;
  const inView = b.x < visible.x + visible.w && b.x + b.w > visible.x && b.y < visible.y + visible.h && b.y + b.h > visible.y;
  if (p.board === board && inView) return { x: step, y: step };
  return { x: Math.round(center.x - (b.x + b.w / 2)), y: Math.round(center.y - (b.y + b.h / 2)) };
}
