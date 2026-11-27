// Stand-in card for node types that have no component yet (image, video, audio, file and link until M4/M5).
// It shows what the node is, so a doc written by a newer client still renders and can be moved or deleted.
import type { LinkData, MediaData } from "@loom/docschema";
import { registerFallback, type NodeProps } from "./registry.ts";

const ICON: Record<string, string> = { image: "image", video: "play", audio: "volume", file: "file", link: "link" };

function label(p: NodeProps["rec"]): string {
  const d = p.data as Partial<MediaData & LinkData> | undefined;
  if (d?.url) {
    try {
      return new URL(d.url).host;
    } catch {
      return d.url;
    }
  }
  return d?.name || d?.alt || "";
}

function Placeholder({ rec }: NodeProps) {
  return (
    <div class="lc-placeholder">
      <span class={`pb-icon pb-icon--${ICON[rec.type] ?? "file"}`} aria-hidden="true"></span>
      <span class="lc-placeholder__type">{rec.type}</span>
      <span class="lc-placeholder__label">{label(rec)}</span>
    </div>
  );
}

registerFallback({ Component: Placeholder, defaults: () => ({ w: 240, h: 160 }), minSize: { w: 40, h: 40 } });
