// Node type registry. M0 registers `note`; M4 adds image/video/audio/file and M5 adds link by calling
// registerNode from their own modules (imported once from nodes/builtin.ts). Unregistered types render the
// fallback placeholder card, so docs that contain them never crash.
import type { ComponentType } from "preact";
import type { NodeJSON, NodeType } from "@loom/docschema";
import type { BoardStore, NodeRec } from "../store/board.ts";
import type { ReadSignal } from "../store/signal.ts";
import type { View } from "../geom/viewport.ts";

export interface NodeContext {
  store: BoardStore;
  readOnly: boolean;
  selected: boolean;
  /** True while this node's editor has focus. */
  editing: boolean;
  /** Set once by the canvas when this node was just created and its editor should take focus. */
  autoFocus: boolean;
  /** Tells the canvas this node's editor took or lost focus. */
  setEditing(on: boolean): void;
  /** The live view (zoom, pan). Subscribe in an effect; reading it during render does not re-render on change. */
  view: ReadSignal<View>;
}

/**
 * Level of detail. "card" is used below zoom LOD_ZOOM (0.35): render something light (a flat tile, a thumbnail, a
 * title) with no iframes, video or editors. "full" is the normal rendering. Treat undefined as "full".
 */
export type NodeLod = "full" | "card";
export const LOD_ZOOM = 0.35;

export interface NodeProps {
  rec: NodeRec;
  ctx: NodeContext;
  lod: NodeLod;
}

export interface NodeDef {
  Component: ComponentType<NodeProps>;
  /** Fields a new node of this type starts with (size, style, text, data). */
  defaults: () => Partial<NodeJSON>;
  minSize: { w: number; h: number };
  /** Whether double-click / Enter / a second click focuses an editor inside the node ([data-note-editor]). */
  editable?: boolean;
  /** Per-type entries for the node menu (M2 renders them for a single selected node; editors only). */
  actions?: (rec: NodeRec, store: BoardStore) => NodeAction[];
  /** Keep the aspect ratio while resizing (media). Shift toggles it. */
  keepAspect?: boolean | ((rec: NodeRec) => boolean);
  /**
   * World px at the bottom of the node that sit outside the media box (a caption block, ./caption.tsx). Resizing
   * keeps the aspect of the box above it only, and minSize applies to that box. Default 0.
   */
  aspectExtra?: (rec: NodeRec) => number;
  /** Plain text for the clipboard's text/plain fallback and for search (default: a note's text, else nothing). */
  plainText?: (rec: NodeRec) => string;
}

export interface NodeAction {
  id: string;
  label: string;
  /** Tooltip, when the label alone is terse. */
  title?: string;
  /** For toggles: whether the option is on, so the menu shows a check. */
  checked?: boolean;
  /** Radio group name: options sharing a group render as one segmented choice. */
  group?: string;
  run(): void;
}

/** Node-menu entries for every type (the library's "Save to library"), after each type's own actions. */
const shared: ((rec: NodeRec, store: BoardStore) => NodeAction | null)[] = [];
export function registerNodeAction(fn: (rec: NodeRec, store: BoardStore) => NodeAction | null) {
  shared.push(fn);
}

/** The node menu's per-node actions: the type's own, then the shared ones. */
export function nodeActions(rec: NodeRec, store: BoardStore): NodeAction[] {
  const own = getNodeDef(rec.type).actions?.(rec, store) ?? [];
  return [...own, ...shared.map((fn) => fn(rec, store)).filter((a): a is NodeAction => !!a)];
}

/** Whether resizing `rec` keeps its aspect ratio by default (before Shift toggles it). */
export function keepsAspect(rec: NodeRec): boolean {
  const k = getNodeDef(rec.type).keepAspect;
  return typeof k === "function" ? !!k(rec) : !!k;
}

/** The height at the bottom of `rec` that its aspect lock leaves out (NodeDef.aspectExtra). */
export function aspectExtraOf(rec: NodeRec): number {
  const v = getNodeDef(rec.type).aspectExtra?.(rec) ?? 0;
  return Number.isFinite(v) && v > 0 ? Math.min(v, Math.max(0, rec.h - 1)) : 0;
}

const defs = new Map<string, NodeDef>();
let fallback: NodeDef | null = null;

export function registerNode(type: NodeType, def: NodeDef) {
  defs.set(type, def);
}

/** The card used for types nobody registered yet. */
export function registerFallback(def: NodeDef) {
  fallback = def;
}

export function getNodeDef(type: string): NodeDef {
  const d = defs.get(type) ?? fallback;
  if (!d) throw new Error(`no node definition for ${type} and no fallback registered`);
  return d;
}

export const hasNodeDef = (type: string) => defs.has(type);

/** A new node of `type` centred on world point (cx, cy). */
export function createNodeJSON(type: NodeType, cx: number, cy: number, z: number, by: string, now = Date.now()): NodeJSON {
  const def = getNodeDef(type);
  const d = def.defaults();
  const w = Math.max(d.w ?? 240, def.minSize.w);
  const h = Math.max(d.h ?? 160, def.minSize.h);
  return {
    type,
    x: Math.round(cx - w / 2),
    y: Math.round(cy - h / 2),
    w,
    h,
    z,
    rot: d.rot ?? 0,
    locked: false,
    style: { ...(d.style ?? {}) },
    by,
    at: now,
    ...(type === "note" ? { text: d.text ?? "" } : {}),
    ...(d.data ? { data: d.data } : {}),
  };
}
