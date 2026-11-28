// Audio node: a compact card with the file's name over the browser's own player. The header is the drag
// handle; the player is fenced off from the viewport controller, so pressing play or seeking never drags.
import { useState } from "preact/hooks";
import { mediaURL } from "../media/api.ts";
import { MissingCard, UploadingCard, fence, mediaData } from "../media/common.tsx";
import { humanSize, typeLabel } from "../media/layout.ts";
import { lodOf } from "../media/view.ts";
import { withCaptions } from "./caption.tsx";
import { registerNode, type NodeProps } from "./registry.ts";

function AudioView(props: NodeProps) {
  const { rec } = props;
  const d = mediaData(rec);
  const [failed, setFailed] = useState(false);
  if (failed) return <MissingCard rec={rec} />;
  const name = d.name || "Audio";
  const meta = [typeLabel(name, d.mime), d.size ? humanSize(d.size) : ""].filter(Boolean).join(" · ");
  return (
    <div class="lc-media lc-card lc-audio" data-media-id={d.mediaId} data-media-state="ready">
      <div class="lc-card__head">
        <span class="lc-card__icon">
          <span class="pb-icon pb-icon--volume" aria-hidden="true"></span>
        </span>
        <span class="lc-card__text">
          <span class="lc-card__name" title={name}>
            {name}
          </span>
          <span class="lc-card__meta">{meta}</span>
        </span>
      </div>
      {lodOf(props) === "full" && (
        <audio
          class="lc-audio__el"
          src={mediaURL(d.mediaId!)}
          controls
          preload="metadata"
          aria-label={name}
          onPointerDown={fence}
          onMouseDown={fence}
          onClick={fence}
          onDblClick={fence}
          onKeyDown={fence}
          onError={() => setFailed(true)}
        />
      )}
    </div>
  );
}

function AudioNode(props: NodeProps) {
  const d = mediaData(props.rec);
  if (!d.mediaId) return <UploadingCard rec={props.rec} me={props.ctx.store.session.user.get().id} />;
  return <AudioView key={d.mediaId} {...props} />;
}

registerNode(
  "audio",
  withCaptions({
    Component: AudioNode,
    defaults: () => ({ w: 320, h: 92 }),
    minSize: { w: 220, h: 84 },
  }),
);
