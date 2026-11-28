// Video node (MP4, WebM): the browser's own player, inline, muted to start.
//
// The viewport controller treats any press on a node as select-and-drag. The player's control bar (the bottom
// CONTROLS_PX of the element) and keys typed into the player are fenced off (stopPropagation), so seeking,
// volume and play never move the node. The picture above the bar stays the drag handle: a press there selects
// and drags like any node, and a click on a video that was not yet selected only selects it (no play toggle).
import { useRef, useState } from "preact/hooks";
import { mediaURL } from "../media/api.ts";
import { MissingCard, UploadingCard, fence, mediaData } from "../media/common.tsx";
import { lodOf } from "../media/view.ts";
import { withCaptions } from "./caption.tsx";
import { registerNode, type NodeProps } from "./registry.ts";

/** Height of the native control bar (timeline, buttons) in the element's own CSS px. */
export const CONTROLS_PX = 72;

/** Whether a pointer event on `el` lands in its control bar. Works under the world's scale transform. */
export function inControls(el: HTMLElement, clientY: number): boolean {
  if (document.fullscreenElement === el) return true;
  const r = el.getBoundingClientRect();
  const h = el.offsetHeight || r.height;
  if (!h || !r.height) return true;
  const scale = r.height / h;
  const localY = (clientY - r.top) / scale;
  // A short player is almost all control bar.
  return localY >= Math.max(h * 0.35, h - CONTROLS_PX);
}

function VideoView(props: NodeProps) {
  const { rec, ctx } = props;
  const d = mediaData(rec);
  const ref = useRef<HTMLVideoElement>(null);
  const [failed, setFailed] = useState(false);
  // Whether the press that ends in this click started on a selected node (read before the controller selects it).
  const pressed = useRef({ selected: false, controls: false });
  if (failed) return <MissingCard rec={rec} />;
  if (lodOf(props) === "card") {
    return (
      <div class="lc-media lc-video lc-video--card" data-media-id={d.mediaId} data-media-state="ready">
        <span class="pb-icon pb-icon--play" aria-hidden="true"></span>
        <span class="lc-upload__name">{d.name}</span>
      </div>
    );
  }
  const onPress = (e: PointerEvent | MouseEvent) => {
    const el = ref.current;
    const controls = !!el && inControls(el, e.clientY);
    if (e.type === "pointerdown") pressed.current = { selected: ctx.selected, controls };
    if (controls) e.stopPropagation();
  };
  return (
    <div class="lc-media lc-video" data-media-id={d.mediaId} data-media-state="ready">
      <video
        ref={ref}
        class="lc-video__el"
        src={mediaURL(d.mediaId!)}
        controls
        preload="metadata"
        playsInline
        muted
        aria-label={d.name || "Video"}
        onPointerDown={onPress}
        onMouseDown={onPress}
        onDblClick={fence}
        onKeyDown={fence}
        onClick={(e) => {
          // A first click on the picture selects the node rather than starting playback.
          if (!pressed.current.controls && !pressed.current.selected) e.preventDefault();
        }}
        onError={() => setFailed(true)}
      />
    </div>
  );
}

function VideoNode(props: NodeProps) {
  const d = mediaData(props.rec);
  if (!d.mediaId) return <UploadingCard rec={props.rec} me={props.ctx.store.session.user.get().id} />;
  return <VideoView key={d.mediaId} {...props} />;
}

registerNode(
  "video",
  withCaptions({
    Component: VideoNode,
    defaults: () => ({ w: 360, h: 203 }),
    minSize: { w: 120, h: 68 },
    keepAspect: true,
  }),
);
