// "Save to library" in the node menu, for every node type: the node and its file or preview are copied into the
// person's library (POST /api/library/items {node, fromBoard}). A toast links to the library page.
import { registerNodeAction } from "../nodes/registry.ts";
import { toast } from "../kit.ts";
import type { BoardStore } from "../store/board.ts";
import { saveNode } from "./api.ts";

/** The toast's link to the library page (DOM, never HTML). */
function openLink(): HTMLElement {
  const p = document.createElement("span");
  const a = document.createElement("a");
  a.href = "/library";
  a.className = "pb-link";
  a.textContent = "Open your library";
  a.setAttribute("data-library-toast-link", "");
  p.append(a);
  return p;
}

export async function saveToLibrary(store: BoardStore, id: string, f: typeof fetch = fetch) {
  const node = store.nodeJSON(id);
  if (!node) return;
  try {
    const { existing } = await saveNode(node, store.session.boardId, f);
    toast({ title: existing ? "Already in your library" : "Saved to your library", body: openLink(), status: "ok" });
  } catch (e) {
    toast({ title: "Not saved", body: e instanceof Error ? e.message : String(e), status: "down" });
  }
}

registerNodeAction((rec, store) => {
  // A media node still uploading has no file to save yet.
  const d = rec.data as { mediaId?: unknown } | undefined;
  if (rec.type !== "note" && rec.type !== "link" && !(typeof d?.mediaId === "string" && d.mediaId)) return null;
  if (!store.session.user.get().id) return null;
  return { id: "save-library", label: "Save to library", run: () => void saveToLibrary(store, rec.id) };
});
