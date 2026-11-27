// Image node (PNG, JPEG, GIF, WebP). Shows the 512 px thumbnail while small on screen and the original once it
// is larger than about 600 device pixels; animated GIFs always use the original so they play. "card" level of
// detail (zoomed far out, M2) uses the thumbnail even for GIFs.
import { useState } from "preact/hooks";
import { mediaURL, thumbURL } from "../media/api.ts";
import { promptAlt } from "../media/alt.tsx";
import { MissingCard, UploadingCard, mediaData, setMediaData } from "../media/common.tsx";
import { lodOf, useBigOnScreen } from "../media/view.ts";
import { registerNode, type NodeAction, type NodeProps } from "./registry.ts";

function ImageView(props: NodeProps) {
  const { rec, ctx } = props;
  const d = mediaData(rec);
  const id = d.mediaId!;
  const big = useBigOnScreen(rec.w, ctx);
  const [fullReady, setFullReady] = useState(false);
  const [failed, setFailed] = useState(false);
  const lod = lodOf(props);
  if (failed) return <MissingCard rec={rec} />;
  const gif = d.mime === "image/gif";
  const wantFull = lod === "full" && (gif || big);
  const fit = d.fit === "cover" ? "cover" : "contain";
  const alt = d.alt ?? "";
  return (
    <div class={`lc-media lc-image lc-fit--${fit}`} data-media-id={id} data-media-state="ready" data-src={wantFull && fullReady ? "full" : "thumb"}>
      {!(wantFull && (fullReady || gif)) && (
        <img class="lc-image__img" src={thumbURL(id)} alt={wantFull ? "" : alt} decoding="async" draggable={false} onError={() => setFailed(true)} />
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

registerNode("image", {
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
});
