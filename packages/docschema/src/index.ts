// Shared Yjs document schema for loom boards. Imported by the canvas
// (web/canvas) and the sync sidecar (sync/). Both bundle with esbuild and must
// alias "yjs" to a single copy (see docs/contracts.md §Doc schema).
import * as Y from "yjs";

export const SCHEMA_VERSION = 1;

export type NodeType = "note" | "image" | "video" | "audio" | "file" | "link";
export const NODE_TYPES: readonly NodeType[] = ["note", "image", "video", "audio", "file", "link"];

export type Role = "viewer" | "editor" | "owner";

export interface NodeStyle {
  color?: string; // token name ("paper", "amber", …) or #rrggbb
  font?: "sans" | "serif" | "mono" | "hand";
  size?: number; // font px at zoom 1
  align?: "left" | "center" | "right";
  sized?: boolean; // notes: true once resized by hand; until then the editing client grows h to fit the text
}

/**
 * How a media or link node shows its caption (the user's own note on it, NodeJSON.caption). "overlay": a translucent
 * panel over the media; "overlay-solid": an opaque band over it; "below": a block under the media that the node's
 * height includes. Absent or unknown: "overlay" ("top" for video). Audio and file cards, and link cards in the
 * "post" layout, always show "below".
 */
export type CaptionStyle = "overlay" | "overlay-solid" | "below";
export const CAPTION_STYLES: readonly CaptionStyle[] = ["overlay", "overlay-solid", "below"];
/** Where an overlay caption sits. Absent or unknown: "bottom" (video: "top", clear of the player's controls). */
export type CaptionPos = "bottom" | "top";
/** Longest caption the projection keeps (UTF-16 code units, as String.length counts). */
export const CAPTION_MAX = 2000;

/** Caption layout fields, shared by MediaData and LinkData. */
export interface CaptionData {
  captionStyle?: CaptionStyle;
  captionPos?: CaptionPos;
  /**
   * World px of the node's height that a "below" caption block takes; the media gets h - captionH. Written, with h,
   * by the client that changed the caption, its style or the node's width. Absent while no block is shown.
   */
  captionH?: number;
}

export interface MediaData extends CaptionData {
  mediaId: string;
  alt?: string;
  fit?: "cover" | "contain";
  name?: string; // original filename (file cards)
  size?: number; // bytes (file and audio cards)
  mime?: string;
}

export interface LinkData extends CaptionData {
  url: string;
  unfurlId?: string;
  /** "post" = media plus the source text, author and site. "media" = media only, no text. Absent: the board's meta.linkShow, else "post". */
  show?: "post" | "media";
}

/** Plain-JSON form of one node (the projection). */
export interface NodeJSON {
  type: NodeType;
  x: number;
  y: number;
  w: number;
  h: number;
  z: number;
  rot: number; // degrees
  locked: boolean;
  style: NodeStyle;
  by: string; // author user id ("" for anonymous/imported)
  at: number; // created, unix ms
  text?: string; // notes only
  /** Media and link nodes: the user's own note on the card, a Y.Text in the doc. Absent when empty; never on notes. */
  caption?: string;
  data?: MediaData | LinkData;
}

export interface Anchor {
  node: string;
  anchor: "auto" | "n" | "e" | "s" | "w";
}

export interface EdgeJSON {
  from: Anchor;
  to: Anchor;
  /** color: an ink name ("ink", "red", …, see the canvas themes); curve defaults to true; sketch (M7) adds a second, hand-drawn stroke. */
  style: { color?: string; dash?: boolean; head?: "arrow" | "none"; curve?: boolean; sketch?: boolean };
  label: string;
  by: string;
  at: number;
}

export interface MetaJSON {
  schema: number;
  bg?: string; // background preset name
  theme?: string;
  /** The layout a newly pasted link card takes on this board; absent: each editor's own default (Settings). Link nodes without data.show render with it. */
  linkShow?: "post" | "media";
}

export interface Projection {
  schema: number;
  meta: MetaJSON;
  nodes: Record<string, NodeJSON>;
  edges: Record<string, EdgeJSON>;
}

export interface Refs {
  media: string[];
  unfurls: string[];
}

// ---- Y accessors ---------------------------------------------------------

export const meta = (doc: Y.Doc) => doc.getMap<unknown>("meta");
export const nodes = (doc: Y.Doc) => doc.getMap<Y.Map<unknown>>("nodes");
export const edges = (doc: Y.Doc) => doc.getMap<Y.Map<unknown>>("edges");

const NODE_SCALARS = ["type", "x", "y", "w", "h", "z", "rot", "locked", "by", "at"] as const;

/** Creates a node Y.Map from JSON. Caller inserts it into nodes(doc) inside a transaction. */
export function nodeToY(n: NodeJSON): Y.Map<unknown> {
  const m = new Y.Map<unknown>();
  for (const k of NODE_SCALARS) m.set(k, n[k]);
  m.set("style", { ...plainObject<NodeStyle>(n.style) });
  if (n.type === "note") {
    const t = new Y.Text();
    if (n.text) t.insert(0, n.text);
    m.set("text", t);
  }
  if (n.type !== "note" && typeof n.caption === "string" && n.caption !== "") {
    const c = new Y.Text();
    c.insert(0, capCaption(n.caption));
    m.set("caption", c);
  }
  if (n.data) m.set("data", { ...n.data });
  return m;
}

export function nodeFromY(m: Y.Map<unknown>): NodeJSON {
  const n: Record<string, unknown> = {};
  for (const k of NODE_SCALARS) n[k] = m.get(k);
  n.style = (m.get("style") as NodeStyle | undefined) ?? {};
  const t = m.get("text");
  if (t instanceof Y.Text) n.text = t.toString();
  const c = m.get("caption");
  if (c instanceof Y.Text) n.caption = c.toString();
  const d = m.get("data");
  if (d) n.data = d;
  return normaliseNode(n);
}

export function edgeToY(e: EdgeJSON): Y.Map<unknown> {
  const m = new Y.Map<unknown>();
  m.set("from", { ...e.from });
  m.set("to", { ...e.to });
  m.set("style", { ...(e.style ?? {}) });
  m.set("by", e.by ?? "");
  m.set("at", e.at ?? 0);
  const t = new Y.Text();
  if (e.label) t.insert(0, e.label);
  m.set("label", t);
  return m;
}

export function edgeFromY(m: Y.Map<unknown>): EdgeJSON {
  const label = m.get("label");
  return {
    from: jsonObject(m.get("from")) as unknown as Anchor,
    to: jsonObject(m.get("to")) as unknown as Anchor,
    style: jsonObject(m.get("style")) as EdgeJSON["style"],
    label: label instanceof Y.Text ? label.toString() : typeof label === "string" ? label : "",
    by: typeof m.get("by") === "string" ? (m.get("by") as string) : "",
    at: num(m.get("at"), 0, 0, 1e15),
  };
}

/**
 * Full JSON projection of a doc. It is always plain JSON: an editor can put any Yjs value anywhere (BigInt, binary,
 * nested types, subdocs), and one value that does not serialise would make every snapshot of the board fail. Values
 * that are not JSON are dropped (jsonValue), and so are nodes and edges whose id is not a validId, and nodes whose
 * type is not a string.
 */
export function toJSON(doc: Y.Doc): Projection {
  const out: Projection = { schema: SCHEMA_VERSION, meta: { schema: SCHEMA_VERSION }, nodes: {}, edges: {} };
  meta(doc).forEach((v, k) => {
    const j = jsonValue(v);
    if (j !== undefined && !RESERVED_KEYS.has(k)) (out.meta as unknown as Record<string, unknown>)[k] = j;
  });
  out.meta.schema = SCHEMA_VERSION;
  nodes(doc).forEach((m, id) => {
    if (!(m instanceof Y.Map) || !validId(id)) return;
    const n = nodeFromY(m);
    if (typeof n.type === "string") out.nodes[id] = n;
  });
  edges(doc).forEach((m, id) => {
    if (m instanceof Y.Map && validId(id)) out.edges[id] = edgeFromY(m);
  });
  return out;
}

/** Fills an empty doc from a projection (import). Invalid entries are skipped. */
export function fromJSON(p: Projection, doc: Y.Doc = new Y.Doc()): Y.Doc {
  doc.transact(() => {
    const mm = meta(doc);
    for (const [k, v] of Object.entries(p.meta ?? {})) mm.set(k, v);
    mm.set("schema", SCHEMA_VERSION);
    const nm = nodes(doc);
    for (const [id, raw] of Object.entries(p.nodes ?? {})) {
      const n = validNode(raw);
      if (n && validId(id)) nm.set(id, nodeToY(n));
    }
    const em = edges(doc);
    for (const [id, e] of Object.entries(p.edges ?? {})) {
      if (validId(id) && e && e.from?.node && e.to?.node && nm.has(e.from.node) && nm.has(e.to.node)) em.set(id, edgeToY(e));
    }
  });
  return doc;
}

/** Media and unfurl ids the doc references (for server-side GC and export). Only non-empty string ids count. */
export function collectRefs(p: Projection): Refs {
  const media = new Set<string>();
  const unfurls = new Set<string>();
  for (const n of Object.values(p.nodes ?? {})) {
    const d = (n && typeof n === "object" ? n.data : undefined) as Record<string, unknown> | undefined;
    if (!d || typeof d !== "object") continue;
    if (typeof d.mediaId === "string" && d.mediaId !== "") media.add(d.mediaId);
    if (typeof d.unfurlId === "string" && d.unfurlId !== "") unfurls.add(d.unfurlId);
  }
  return { media: [...media].sort(), unfurls: [...unfurls].sort() };
}

// ---- validation ----------------------------------------------------------

const ID_RE = /^[A-Za-z0-9_-]{6,32}$/;
/** Names of Object.prototype machinery: as an id or a key they vanish from, or rewire, a plain object. */
const RESERVED_KEYS: ReadonlySet<string> = new Set(["__proto__", "constructor", "prototype"]);
export const validId = (id: string) => typeof id === "string" && ID_RE.test(id) && !RESERVED_KEYS.has(id);

const ID_ALPHABET = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-";
/** 12-char random id (nanoid alphabet). */
export function newId(): string {
  const b = new Uint8Array(12);
  globalThis.crypto.getRandomValues(b);
  let s = "";
  for (const x of b) s += ID_ALPHABET[x & 63];
  return s;
}

/** A plain (non-array) object, else {}: spreading a string or array would turn it into indexed keys. */
const plainObject = <T extends object>(v: unknown): T => (v && typeof v === "object" && !Array.isArray(v) ? (v as T) : ({} as T));

const JSON_DEPTH_MAX = 32;

const isPlain = (v: object) => {
  const proto = Object.getPrototypeOf(v);
  return proto === Object.prototype || proto === null;
};

/**
 * v as plain JSON: finite numbers, strings, booleans, null, and plain objects and arrays of those. Anything else
 * (BigInt, Uint8Array, Y types, a Y.Doc, NaN, undefined, nesting deeper than 32) is undefined, and is dropped from
 * its parent. Reserved keys are skipped.
 */
export function jsonValue(v: unknown, depth = 0): unknown {
  switch (typeof v) {
    case "string":
    case "boolean":
      return v;
    case "number":
      return Number.isFinite(v) ? v : undefined;
    case "object": {
      if (v === null) return null;
      if (depth >= JSON_DEPTH_MAX) return undefined;
      if (Array.isArray(v)) {
        const out: unknown[] = [];
        for (const x of v) {
          const j = jsonValue(x, depth + 1);
          if (j !== undefined) out.push(j);
        }
        return out;
      }
      if (!isPlain(v)) return undefined;
      const out: Record<string, unknown> = {};
      for (const k of Object.keys(v)) {
        if (RESERVED_KEYS.has(k)) continue;
        const j = jsonValue((v as Record<string, unknown>)[k], depth + 1);
        if (j !== undefined) out[k] = j;
      }
      return out;
    }
    default:
      return undefined;
  }
}

/** jsonValue for a value that must be an object: anything else becomes {}. */
function jsonObject(v: unknown): Record<string, unknown> {
  const j = jsonValue(v);
  return isJSONObject(j) ? j : {};
}

const num = (v: unknown, d: number, lo = -1e7, hi = 1e7) =>
  typeof v === "number" && Number.isFinite(v) ? Math.min(hi, Math.max(lo, v)) : d;

const isJSONObject = (j: unknown): j is Record<string, unknown> => !!j && typeof j === "object" && !Array.isArray(j);

/** s cut to CAPTION_MAX code units, never splitting a surrogate pair. */
export function capCaption(s: string): string {
  if (s.length <= CAPTION_MAX) return s;
  const out = s.slice(0, CAPTION_MAX);
  const last = out.charCodeAt(out.length - 1);
  return last >= 0xd800 && last <= 0xdbff ? out.slice(0, -1) : out;
}

/** Drops caption layout fields that are not valid, so readers see a known value or none. */
function cleanCaptionData(d: Record<string, unknown>) {
  if ("captionStyle" in d && !CAPTION_STYLES.includes(d.captionStyle as CaptionStyle)) delete d.captionStyle;
  if ("captionPos" in d && d.captionPos !== "bottom" && d.captionPos !== "top") delete d.captionPos;
  if ("captionH" in d) {
    if (typeof d.captionH === "number" && d.captionH > 0) d.captionH = Math.min(20000, d.captionH);
    else delete d.captionH;
  }
}

function normaliseNode(n: Record<string, unknown>): NodeJSON {
  const data = jsonValue(n.data);
  if (isJSONObject(data)) cleanCaptionData(data);
  const caption = n.type !== "note" && typeof n.caption === "string" ? capCaption(n.caption) : "";
  return {
    type: (typeof n.type === "string" ? n.type : undefined) as NodeType,
    x: num(n.x, 0),
    y: num(n.y, 0),
    w: num(n.w, 240, 8, 20000),
    h: num(n.h, 160, 8, 20000),
    z: num(n.z, 0, -1e9, 1e9),
    rot: num(n.rot, 0, -360, 360),
    locked: n.locked === true,
    style: jsonObject(n.style) as NodeStyle,
    by: typeof n.by === "string" ? n.by : "",
    at: num(n.at, 0, 0, 1e15),
    ...(typeof n.text === "string" ? { text: n.text } : {}),
    ...(caption ? { caption } : {}),
    ...(isJSONObject(data) ? { data: data as unknown as MediaData | LinkData } : {}),
  };
}

export function validNode(raw: unknown): NodeJSON | null {
  if (!raw || typeof raw !== "object") return null;
  const r = raw as Record<string, unknown>;
  if (!NODE_TYPES.includes(r.type as NodeType)) return null;
  const n = normaliseNode(r);
  if (n.type === "link") {
    const d = n.data as LinkData | undefined;
    if (!d || typeof d.url !== "string" || !/^https?:\/\//i.test(d.url)) return null;
  } else if (n.type !== "note") {
    const d = n.data as MediaData | undefined;
    if (!d || typeof d.mediaId !== "string") return null;
  }
  return n;
}

// ---- awareness ------------------------------------------------------------

export interface PresenceUser {
  id: string; // user id, or "anon:<linkId>:<clientID>" for anonymous viewers
  name: string;
  color: string; // #rrggbb
  avatar?: string; // same-origin URL or ""
  role: Role;
}

/** Awareness state each client publishes. The sidecar overwrites `user` from the ticket. */
export interface PresenceState {
  user: PresenceUser;
  hidden?: boolean; // true = "stop broadcasting": only user is meaningful
  cursor?: { x: number; y: number } | null; // world coords
  sel?: string[]; // selected node ids
  drag?: { ids: string[] } | null;
  typing?: string | null; // node id being edited
  // Optional, for "follow". x, y, zoom map world to screen (screen = world * zoom + (x, y)); center is the world
  // point at the middle of the sender's viewport, so a follower with another screen size centres on it.
  view?: { x: number; y: number; zoom: number; center?: { x: number; y: number } } | null;
}
