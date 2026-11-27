// Putting files on the board: dropped, pasted or picked. Each file gets a placeholder node at once (in the
// doc, so collaborators see something arrive), uploads with progress, then becomes an image, video, audio or
// file node sized to the media. A failed upload removes its placeholder and says why in a toast.
import type { Point } from "../geom/rect.ts";
import { registerIngest } from "../interact/ingest.ts";
import { toast } from "../kit.ts";
import type { BoardStore } from "../store/board.ts";
import type { UIState } from "../store/ui.ts";
import { MediaError, uploadFile } from "./api.ts";
import { discardPlaceholder, finishPlaceholder, placePlaceholders, type Placed } from "./place.ts";
import { track } from "./progress.ts";

/** Reads a video's intrinsic size from the local file (the server does not parse video). */
export function videoSize(file: Blob, timeoutMs = 6000): Promise<{ w: number; h: number } | null> {
  return new Promise((resolve) => {
    if (typeof document === "undefined" || typeof URL.createObjectURL !== "function") return resolve(null);
    const url = URL.createObjectURL(file);
    const v = document.createElement("video");
    let settled = false;
    const done = (r: { w: number; h: number } | null) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      v.removeAttribute("src");
      v.load();
      URL.revokeObjectURL(url);
      resolve(r);
    };
    const timer = setTimeout(() => done(null), timeoutMs);
    v.muted = true;
    v.preload = "metadata";
    v.addEventListener("loadedmetadata", () => done(v.videoWidth > 0 ? { w: v.videoWidth, h: v.videoHeight } : null));
    v.addEventListener("error", () => done(null));
    v.src = url;
  });
}

export interface AddContext {
  store: BoardStore;
  ui: UIState;
  boardId: string;
}

/** Places `files` around world point `at`, selects them and uploads them. Returns the placeholder ids. */
export function addFiles(files: File[], at: Point, { store, ui, boardId }: AddContext): string[] {
  const placed = placePlaceholders(store, files, at);
  placed.forEach((p, i) => void upload(files[i]!, p, store, boardId));
  if (placed.length) ui.select(placed.map((p) => p.id));
  return placed.map((p) => p.id);
}

async function upload(file: File, p: Placed, store: BoardStore, boardId: string) {
  const dims = p.kind === "video" ? videoSize(file) : Promise.resolve(null);
  let t: ReturnType<typeof track> | null = null;
  const up = uploadFile(boardId, file, (f) => t?.set(f));
  t = track(p.id, up.abort);
  try {
    const info = await up.done;
    finishPlaceholder(store, p, info, await dims);
  } catch (err) {
    discardPlaceholder(store, p);
    const cancelled = err instanceof MediaError && err.message === "Cancelled.";
    if (!cancelled) toast({ title: `Couldn't add ${file.name || "that file"}.`, body: err instanceof Error ? err.message : String(err), status: "warn" });
  } finally {
    t.end();
  }
}

// Files dropped or pasted on the board (order 10: before URLs and plain text).
registerIngest(10, (item, ctx) => {
  if (!item.files.length) return false;
  addFiles(item.files, ctx.at, { store: ctx.store, ui: ctx.ui, boardId: ctx.session.boardId });
  return true;
});
