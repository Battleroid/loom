// Placing a library item on this board: the server copies its file or preview here and answers the node (without
// x and y); this module centres it on a world point, gives a link the board's or the person's layout, and adds it.
import { validNode, type LinkData, type NodeJSON } from "@loom/docschema";
import type { Point } from "../geom/rect.ts";
import type { BoardStore } from "../store/board.ts";
import type { UIState } from "../store/ui.ts";
import { loadUnfurl, previewFor } from "../embeds/api.ts";
import { defaultSize, guessProvider } from "../embeds/classify.ts";
import { newLinkShow } from "../embeds/defaults.ts";
import { fitSize } from "../embeds/layout.ts";
import { placeItem } from "./api.ts";

/**
 * The node the server answered, as a node of this board centred on `at`: on top, by `by`, now. A link without a
 * size takes its provider's default, and every link takes `show` from the board, then the person's default.
 * null for anything that is not a valid node.
 */
export function nodeAt(raw: Record<string, unknown>, at: Point, store: BoardStore, by: string, now = Date.now()): NodeJSON | null {
  const n = validNode({ ...raw, x: 0, y: 0, z: 0, by, at: now });
  if (!n) return null;
  if (n.type === "link") {
    const d = { ...(n.data as LinkData) };
    d.show = newLinkShow(store);
    n.data = d;
    if (!(typeof raw.w === "number" && raw.w >= 8 && typeof raw.h === "number" && raw.h >= 8)) {
      const size = defaultSize(guessProvider(d.url));
      n.w = size.w;
      n.h = size.h;
    }
  }
  n.x = Math.round(at.x - n.w / 2);
  n.y = Math.round(at.y - n.h / 2);
  n.z = store.maxZ() + 1;
  // A caption (media and link nodes) rides along as is; the doc schema keeps it.
  if (typeof raw.caption === "string" && raw.caption) (n as NodeJSON & { caption?: string }).caption = raw.caption;
  return n;
}

/** Fits a placed link card to its preview once the preview loads, unless someone resized it meanwhile. */
function fitWhenLoaded(store: BoardStore, id: string, placed: { w: number; h: number }) {
  const m = store.nodes.get(id);
  const d = m?.get("data") as LinkData | undefined;
  if (!d?.unfurlId) return;
  const sig = previewFor(d.unfurlId, d.url);
  const apply = () => {
    const u = sig.get().data;
    if (!u) return false;
    store.transact(() => {
      const cur = store.nodes.get(id);
      if (!cur || cur.get("w") !== placed.w || cur.get("h") !== placed.h) return;
      const show = (cur.get("data") as LinkData | undefined)?.show === "media" ? "media" : "post";
      const size = fitSize(u, placed.w, show, u.provider);
      if (Math.abs(size.h - placed.h) > 8) cur.set("h", size.h);
    });
    return true;
  };
  if (apply()) return;
  const stop = sig.subscribe(() => {
    if (sig.get().state === "error" || apply()) stop();
  });
  loadUnfurl(store.session.boardId, d.unfurlId);
}

/** Places library item `id` centred on `at`, selects it and returns its node id. Throws the server's sentence. */
export async function placeOnBoard(c: { store: BoardStore; ui: UIState }, itemId: string, at: Point, f: typeof fetch = fetch): Promise<string> {
  const { store, ui } = c;
  const raw = await placeItem(itemId, store.session.boardId, f);
  const n = nodeAt(raw, at, store, store.session.user.get().id);
  if (!n) throw new Error("The library answered something that isn't a node.");
  const id = store.addNode(n);
  if (!id) throw new Error("You can't edit this board.");
  ui.select([id]);
  if (n.type === "link") fitWhenLoaded(store, id, { w: n.w, h: n.h });
  return id;
}
