// Pieces every media node shares: the upload placeholder, the "unavailable" card, data edits and event fences.
import "./media.css";
import type { MediaData } from "@loom/docschema";
import { useSignal } from "../store/hooks.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { Signal } from "../store/signal.ts";
import { cancelUpload, uploadProgress } from "./progress.ts";
import { fileIcon } from "./layout.ts";

export const mediaData = (rec: NodeRec): Partial<MediaData> => (rec.data as Partial<MediaData> | undefined) ?? {};

/** Merges `patch` into a node's data, as one undoable edit. */
export function setMediaData(store: BoardStore, id: string, patch: Partial<MediaData>) {
  store.transact(() => {
    const m = store.nodes.get(id);
    if (m) m.set("data", { ...((m.get("data") as MediaData | undefined) ?? { mediaId: "" }), ...patch });
  });
}

/**
 * Stops an event from reaching the viewport controller, so a press on a native player's controls (or a key
 * typed into one) is the player's, not a node drag, a pan or a board shortcut.
 */
export const fence = (e: Event) => e.stopPropagation();

const idle = new Signal(0);

/** The node before its upload finishes (mediaId ""). */
export function UploadingCard({ rec, me }: { rec: NodeRec; me: string }) {
  const d = mediaData(rec);
  const local = uploadProgress(rec.id);
  const p = useSignal(local ?? idle);
  const name = d.name || "file";
  // Ours, but this tab is not uploading it: the page was reloaded mid-upload.
  const stale = !local && rec.map.get("by") === me && me !== "";
  const pct = Math.round(p * 100);
  return (
    <div class="lc-media lc-upload" data-media-state={stale ? "missing" : "uploading"}>
      <span class={`pb-icon pb-icon--${fileIcon(name, d.mime)}`} aria-hidden="true"></span>
      <span class="lc-upload__name" title={name}>
        {name}
      </span>
      {local ? (
        <div class="pb-progressrow lc-upload__row">
          <span class="pb-progressrow__label" id={`lc-up-${rec.id}`}>
            Uploading
          </span>
          <span class="pb-progressrow__value">{pct >= 100 ? "processing" : `${pct}%`}</span>
          <progress class="pb-progressbar" max={1} value={p} aria-labelledby={`lc-up-${rec.id}`}></progress>
        </div>
      ) : (
        <span class="lc-upload__note">{stale ? "This upload didn't finish. Delete it and add the file again." : "Uploading…"}</span>
      )}
      {local && (
        <button
          type="button"
          class="pb-btn pb-btn--ghost pb-btn--sm lc-upload__cancel"
          onPointerDown={fence}
          onMouseDown={fence}
          onClick={() => cancelUpload(rec.id)}
        >
          Cancel
        </button>
      )}
    </div>
  );
}

/** The media can't be loaded: deleted by GC, or this viewer has lost access. */
export function MissingCard({ rec }: { rec: NodeRec }) {
  const d = mediaData(rec);
  return (
    <div class="lc-media lc-missing" data-media-id={d.mediaId} data-media-state="missing">
      <span class="pb-icon pb-icon--status-warn" aria-hidden="true"></span>
      <span class="lc-upload__name">{d.name || rec.type}</span>
      <span class="lc-upload__note">Unavailable</span>
    </div>
  );
}
