// File node: any upload the board doesn't show inline (documents, archives, SVG, HTML…). A card with a type
// icon, the name, the size and a download link. The server always sends these as attachments.
import { mediaURL } from "../media/api.ts";
import { UploadingCard, mediaData } from "../media/common.tsx";
import { fileIcon, humanSize, typeLabel } from "../media/layout.ts";
import { withCaptions } from "./caption.tsx";
import { registerNode, type NodeProps } from "./registry.ts";

function FileNode({ rec, ctx }: NodeProps) {
  const d = mediaData(rec);
  if (!d.mediaId) return <UploadingCard rec={rec} me={ctx.store.session.user.get().id} />;
  const name = d.name || "file";
  const meta = [typeLabel(name, d.mime), d.size ? humanSize(d.size) : ""].filter(Boolean).join(" · ");
  return (
    <div class="lc-media lc-card lc-file" data-media-id={d.mediaId} data-media-state="ready">
      <div class="lc-card__head">
        <span class="lc-card__icon">
          <span class={`pb-icon pb-icon--${fileIcon(name, d.mime)}`} aria-hidden="true"></span>
        </span>
        <span class="lc-card__text">
          <span class="lc-card__name" title={name}>
            {name}
          </span>
          <span class="lc-card__meta">{meta}</span>
        </span>
        <a
          class="pb-btn pb-btn--sm pb-btn--icon pb-btn--ghost lc-file__dl"
          href={`${mediaURL(d.mediaId)}?download=1`}
          download={name}
          aria-label={`Download ${name}`}
          title="Download"
          draggable={false}
        >
          <span class="pb-icon pb-icon--download" aria-hidden="true"></span>
        </a>
      </div>
    </div>
  );
}

registerNode(
  "file",
  withCaptions({
    Component: FileNode,
    defaults: () => ({ w: 280, h: 84 }),
    minSize: { w: 200, h: 72 },
  }),
);
