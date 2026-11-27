// Sizes for link cards: how tall the media band is in the post layout, and what size fits a preview.
import type { Provider, UnfurlJSON } from "./api.ts";
import { defaultSize, mediaAspect } from "./classify.ts";

export type Show = "post" | "media";

/** Height of the media band in the post layout, for a card w wide and h tall. */
export function mediaBand(u: UnfurlJSON | null, w: number, h: number): number {
  if (!u || !u.media.length) return 0;
  const a = mediaAspect(u) || 16 / 9;
  const n = u.media.length;
  const natural = n > 1 ? w / Math.max(a, n >= 3 ? 1.1 : 1.4) : w / a;
  const body = u.text || u.title || u.description ? 84 : 44;
  return Math.max(48, Math.min(natural, w * 1.25, h - body));
}

/** A good node size for a preview in a layout (keeps the width). */
export function fitSize(u: UnfurlJSON | null, w: number, show: Show, provider: Provider): { w: number; h: number } {
  const a = mediaAspect(u);
  if (show === "media") {
    if (a) return { w, h: Math.round(Math.max(60, Math.min(w / a, w * 1.6))) };
    return { w, h: Math.round(w * 0.56) };
  }
  if (!u) return defaultSize(provider, false);
  const inner = Math.max(80, w - 24);
  const lines = (t: string, px: number, max: number) =>
    t ? Math.min(max, t.split(/\n+/).reduce((n, para) => n + Math.max(1, Math.ceil((para.length * px * 0.5) / inner)), 0)) : 0;
  // Post text in 15 px serif (22 px lines), or the title (17 px) and description when there is no text.
  const textH = u.text ? lines(u.text, 15, 7) * 22 + 8 : lines(u.title, 17, 3) * 23 + lines(u.description, 15, 3) * 22 + 6;
  const media = u.media.length ? Math.min(a ? w / a : w * 0.56, w * 1.25) : 0;
  // 12 + 12 padding, 22 byline, 8 gap.
  // A post with a live player but no media gets a "Live post" button under its text.
  const live = !u.media.length && u.embed ? 36 : 0;
  return { w, h: Math.round(Math.max(110, Math.min(media + 54 + textH + live, w * 2.4))) };
}

