// The library API (docs/contracts.md, "Library"): the signed-in user's own items, placing one on this board, and
// saving a node of this board into the library.
import type { NodeJSON } from "@loom/docschema";

export type ItemKind = "link" | "image" | "video" | "audio" | "file" | "note";

export interface LibraryItem {
  id: string;
  kind: ItemKind;
  title: string;
  /** /u/{asset} or /library/m/{id}/thumb, "" for none. */
  thumb: string;
  source: "x" | "instagram" | "youtube" | "web" | "board";
  url: string;
  createdAt: number;
  /** Live boards it was placed on. */
  boards: number;
  text: string;
}

const KINDS = new Set(["link", "image", "video", "audio", "file", "note"]);
const THUMB_RE = /^\/(u\/[a-z2-7]{16}|library\/m\/[a-z2-7]{16}\/thumb)$/;

/** Only items of the right shape are kept; a thumb is only ever one of loom's own asset paths. */
export function validItem(v: unknown): LibraryItem | null {
  if (!v || typeof v !== "object") return null;
  const o = v as Record<string, unknown>;
  if (typeof o.id !== "string" || !/^[a-z2-7]{16}$/.test(o.id) || !KINDS.has(o.kind as string)) return null;
  const str = (k: string) => (typeof o[k] === "string" ? (o[k] as string) : "");
  const thumb = str("thumb");
  return {
    id: o.id,
    kind: o.kind as ItemKind,
    title: str("title"),
    thumb: THUMB_RE.test(thumb) ? thumb : "",
    source: (["x", "instagram", "youtube", "web", "board"].includes(str("source")) ? str("source") : "web") as LibraryItem["source"],
    url: str("url"),
    createdAt: typeof o.createdAt === "number" ? o.createdAt : 0,
    boards: typeof o.boards === "number" ? o.boards : 0,
    text: str("text"),
  };
}

/** The error sentence of a failed answer. */
async function failure(res: Response): Promise<Error> {
  const body = (await res.json().catch(() => ({}))) as { error?: unknown };
  return new Error(typeof body.error === "string" ? body.error : `The server answered ${res.status}.`);
}

const json = { Accept: "application/json", "Content-Type": "application/json" };

/** The newest items matching q (one page). */
export async function listItems(q: string, f: typeof fetch = fetch): Promise<LibraryItem[]> {
  const qs = new URLSearchParams({ limit: "60" });
  if (q.trim()) qs.set("q", q.trim());
  const res = await f(`/api/library/items?${qs}`, { credentials: "same-origin", headers: { Accept: "application/json" } });
  if (!res.ok) throw await failure(res);
  const body = (await res.json()) as { items?: unknown };
  return Array.isArray(body.items) ? body.items.map(validItem).filter((x): x is LibraryItem => !!x) : [];
}

/** Copies item onto board and returns its node (no position yet). */
export async function placeItem(id: string, board: string, f: typeof fetch = fetch): Promise<Record<string, unknown>> {
  const res = await f(`/api/library/items/${encodeURIComponent(id)}/place`, {
    method: "POST",
    credentials: "same-origin",
    headers: json,
    body: JSON.stringify({ board }),
  });
  if (!res.ok) throw await failure(res);
  return (await res.json()) as Record<string, unknown>;
}

/** Saves a node of board into the library; `existing` is true when it was there already. */
export async function saveNode(node: NodeJSON, board: string, f: typeof fetch = fetch): Promise<{ item: LibraryItem | null; existing: boolean }> {
  const res = await f("/api/library/items", {
    method: "POST",
    credentials: "same-origin",
    headers: json,
    body: JSON.stringify({ node, fromBoard: board }),
  });
  if (!res.ok) throw await failure(res);
  return { item: validItem(await res.json()), existing: res.status === 200 };
}
