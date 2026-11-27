// Pasting media nodes onto another board: each node's media is copied to the target board (a new row that
// shares the stored file), so the pasted node still works when the source board goes or its people change.
// M2 calls this from its paste-rewrite hook: registerPasteRewrite((n, c) => rewriteMediaForBoard(n, c.toBoard)).
import type { MediaData, NodeJSON } from "@loom/docschema";
import { copyMedia } from "./api.ts";

const MEDIA_TYPES = new Set(["image", "video", "audio", "file"]);

/**
 * Returns `nodes` with every media node pointing at a copy on `targetBoard`. One copy per distinct media id.
 * A node whose copy fails (the media is gone, or the source board can't be read) is dropped, and the failures
 * are counted in `failed` so the caller can say so.
 */
export async function rewriteMediaForBoard(
  nodes: NodeJSON[],
  targetBoard: string,
  f: typeof fetch = fetch,
): Promise<NodeJSON[] & { failed?: number }> {
  const ids = new Set<string>();
  for (const n of nodes) {
    const d = n.data as Partial<MediaData> | undefined;
    if (MEDIA_TYPES.has(n.type) && d?.mediaId) ids.add(d.mediaId);
  }
  const copies = new Map<string, string | null>();
  await Promise.all(
    [...ids].map(async (id) => {
      try {
        copies.set(id, (await copyMedia(id, targetBoard, f)).id);
      } catch {
        copies.set(id, null);
      }
    }),
  );
  let failed = 0;
  const out: NodeJSON[] & { failed?: number } = [];
  for (const n of nodes) {
    const d = n.data as Partial<MediaData> | undefined;
    if (!MEDIA_TYPES.has(n.type) || !d?.mediaId) {
      // An unfinished placeholder (mediaId "") means nothing on another board.
      if (MEDIA_TYPES.has(n.type)) failed++;
      else out.push(n);
      continue;
    }
    const to = copies.get(d.mediaId);
    if (!to) {
      failed++;
      continue;
    }
    out.push({ ...n, data: { ...(d as MediaData), mediaId: to } });
  }
  if (failed) out.failed = failed;
  return out;
}
