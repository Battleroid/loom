// Board preview layout (docs/contracts.md, "Board previews"): how the whole board fits the card cover, and how note
// text becomes the few lines a thumbnail can show. Pure: no DOM, so node:test can load it.
import type { Rect } from "../geom/rect.ts";

/** The preview's size in px: the kit CollectionCard cover is 16:10. The server stores it at this size. */
export const PREVIEW_W = 640;
export const PREVIEW_H = 400;
/** Margin around the content, in preview px. */
export const PREVIEW_PAD = 24;
/** Largest world-to-preview scale: a board with one note shows it at a fair size, not filling the card. */
export const MAX_SCALE = 0.6;

export interface Fit {
  s: number;
  ox: number;
  oy: number;
}

/** Maps world px to preview px so `b` sits centred inside the padded cover. No content: the origin at the centre. */
export function fitPreview(b: Rect | null, w = PREVIEW_W, h = PREVIEW_H, pad = PREVIEW_PAD): Fit {
  if (!b || !(b.w > 0) || !(b.h > 0)) return { s: MAX_SCALE, ox: w / 2, oy: h / 2 };
  const s = Math.min(MAX_SCALE, (w - 2 * pad) / b.w, (h - 2 * pad) / b.h);
  return { s, ox: (w - b.w * s) / 2 - b.x * s, oy: (h - b.h * s) / 2 - b.y * s };
}

/**
 * The visible text of a note's markdown, one entry per source line: heading marks, quote marks, emphasis and code
 * ticks go; list items get a bullet. Blank lines stay, so paragraphs keep their gap.
 */
export function plainLines(md: string): string[] {
  return md.split(/\r?\n/).map((raw) => {
    let l = raw.trim();
    l = l.replace(/^#{1,6}\s+/, "").replace(/^>\s?/, "");
    l = l.replace(/^[-*+]\s+\[[ xX]\]\s+/, "• ").replace(/^[-*+]\s+/, "• ");
    l = l.replace(/(\*\*|__|~~|`)/g, "").replace(/(^|\W)[*_](\S[^*_]*?)[*_](?=\W|$)/g, "$1$2");
    l = l.replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1");
    return l;
  });
}

/** Whether a source line is a markdown heading (drawn bold). */
export const isHeading = (raw: string) => /^\s*#{1,6}\s+/.test(raw);

/**
 * Greedy word wrap of `text` to `width`, by `measure`. A word wider than the line is cut by characters. Stops after
 * `maxLines`, ending the last line with an ellipsis when text was left over.
 */
export function wrap(text: string, width: number, maxLines: number, measure: (s: string) => number): string[] {
  const out: string[] = [];
  if (maxLines <= 0) return out;
  const words = text.split(/\s+/).filter(Boolean);
  let line = "";
  let cut = false;
  outer: for (const w of words) {
    let word = w;
    const next = line ? `${line} ${word}` : word;
    if (measure(next) <= width) {
      line = next;
      continue;
    }
    if (line) {
      out.push(line);
      line = "";
      if (out.length === maxLines) {
        cut = true;
        break;
      }
    }
    while (word.length > 1 && measure(word) > width) {
      let n = word.length - 1;
      while (n > 1 && measure(word.slice(0, n)) > width) n--;
      out.push(word.slice(0, n));
      word = word.slice(n);
      if (out.length === maxLines) {
        cut = true;
        break outer;
      }
    }
    line = word;
  }
  if (!cut && line) out.push(line);
  if (cut) {
    let last = out[out.length - 1];
    while (last && measure(last + "…") > width) last = last.slice(0, -1);
    out[out.length - 1] = last + "…";
  }
  return out;
}

/** Same-origin paths only: anything else would taint the canvas (and the preview could not be read back). */
export const sameOrigin = (url: unknown): url is string => typeof url === "string" && url.startsWith("/") && !url.startsWith("//");
