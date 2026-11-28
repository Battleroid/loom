// Image node (PNG, JPEG, GIF, WebP). Shows the 512 px thumbnail while small on screen and the original once it
// is larger than about 600 device pixels; animated GIFs use the original so they play. The original is only fetched
// once the thumbnail has loaded: an image with none (too large to make one, C4) shows a card that loads it on a
// press. "card" level of detail (zoomed far out, M2) uses the thumbnail even for GIFs.
import { useState } from "preact/hooks";
import { mediaURL, thumbURL } from "../media/api.ts";
import { promptAlt } from "../media/alt.tsx";
import { MissingCard, UploadingCard, fence, mediaData, setMediaData } from "../media/common.tsx";
import { lodOf, useBigOnScreen } from "../media/view.ts";
import type { NodeRec } from "../store/board.ts";
import { withCaptions } from "./caption.tsx";
import { registerNode, type NodeAction, type NodeProps } from "./registry.ts";

/**
 * Asks why the thumbnail failed (C4): an image too large (or too costly) for one answers /thumb with a 404 marked
 * X-Loom-No-Thumb, and is shown as a card that loads the original only when asked; anything else is missing.
 */
async function noThumb(id: string): Promise<boolean> {
  try {
    const res = await fetch(thumbURL(id), { credentials: "same-origin" });
    return res.status === 404 && res.headers.get("X-Loom-No-Thumb") === "large";
  } catch {
    return false;
  }
}

/** An image with no thumbnail: the original is only fetched on a press, never at every zoom for every viewer. */
function LargeCard({ rec, onLoad }: { rec: NodeRec; onLoad: () => void }) {
  const d = mediaData(rec);
  return (
    <div class="lc-media lc-missing lc-image--large" data-media-id={d.mediaId} data-media-state="large">
      <span class="pb-icon pb-icon--image" aria-hidden="true"></span>
      <span class="lc-upload__name">{d.name || "image"}</span>
      <span class="lc-upload__note">Large image, no preview</span>
      <button type="button" class="pb-btn pb-btn--ghost pb-btn--sm" data-media-load="" onPointerDown={fence} onMouseDown={fence} onClick={onLoad}>
        Click to load
      </button>
    </div>
  );
}

function ImageView(props: NodeProps) {
  const { rec, ctx } = props;
  const d = mediaData(rec);
  const id = d.mediaId!;
  const big = useBigOnScreen(rec.w, ctx);
  const [fullReady, setFullReady] = useState(false);
  const [failed, setFailed] = useState(false);
  // The thumbnail's fate: the original is only requested once it has loaded (so a large image's original is never
  // fetched behind its missing thumbnail), or once the viewer asked for it on the large-image card.
  const [thumb, setThumb] = useState<"loading" | "ok" | "large">("loading");
  const [asked, setAsked] = useState(false);
  const lod = lodOf(props);
  if (failed) return <MissingCard rec={rec} />;
  if (thumb === "large" && !asked) return <LargeCard rec={rec} onLoad={() => setAsked(true)} />;
  const gif = d.mime === "image/gif";
  const wantFull = asked || (lod === "full" && (gif || big) && thumb === "ok");
  const fit = d.fit === "cover" ? "cover" : "contain";
  const alt = d.alt ?? "";
  const thumbFailed = () => void noThumb(id).then((large) => (large ? setThumb("large") : setFailed(true)));
  return (
    <div class={`lc-media lc-image lc-fit--${fit}`} data-media-id={id} data-media-state="ready" data-src={wantFull && fullReady ? "full" : "thumb"}>
      {!asked && !(wantFull && fullReady) && (
        <img
          class="lc-image__img"
          src={thumbURL(id)}
          alt={wantFull ? "" : alt}
          decoding="async"
          draggable={false}
          onLoad={() => setThumb("ok")}
          onError={thumbFailed}
        />
      )}
      {wantFull && (
        <img
          class={`lc-image__img lc-image__full${fullReady ? "" : " is-loading"}`}
          src={mediaURL(id)}
          alt={alt}
          decoding="async"
          draggable={false}
          onLoad={() => setFullReady(true)}
          onError={() => setFailed(true)}
        />
      )}
    </div>
  );
}

function ImageNode(props: NodeProps) {
  const d = mediaData(props.rec);
  if (!d.mediaId) return <UploadingCard rec={props.rec} me={props.ctx.store.session.user.get().id} />;
  return <ImageView key={d.mediaId} {...props} />;
}

registerNode(
  "image",
  withCaptions({
    Component: ImageNode,
    defaults: () => ({ w: 360, h: 240 }),
    minSize: { w: 40, h: 40 },
    keepAspect: true,
    actions: (rec, store): NodeAction[] => {
      const d = mediaData(rec);
      if (!d.mediaId) return [];
      const fit = d.fit === "cover" ? "cover" : "contain";
      return [
        { id: "fit-contain", label: "Fit: whole image", group: "fit", checked: fit === "contain", run: () => setMediaData(store, rec.id, { fit: "contain" }) },
        { id: "fit-cover", label: "Fit: fill the frame", group: "fit", checked: fit === "cover", run: () => setMediaData(store, rec.id, { fit: "cover" }) },
        {
          id: "alt",
          label: d.alt ? "Edit alt text…" : "Add alt text…",
          run: () => {
            void promptAlt(d.alt ?? "", d.name ?? "").then((v) => {
              if (v !== null) setMediaData(store, rec.id, { alt: v });
            });
          },
        },
      ];
    },
  }),
);
