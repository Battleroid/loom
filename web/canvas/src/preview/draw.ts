// Draws a board preview: the whole board, fitted to the card cover, onto a 2D canvas (docs/contracts.md, "Board
// previews"). A redraw from the store, not a screenshot: notes are paper with their first lines of text, media are
// their thumbnails, link cards their preview image or title, and edges plain strokes in their ink. Colours and fonts
// come resolved from the live board (palette.ts), so a preview looks like the board in its theme.
import { routeEdge } from "../geom/edges.ts";
import { boundsOf } from "../geom/transform.ts";
import type { BoardStore } from "../store/board.ts";
import { previewFor, type UnfurlJSON } from "../embeds/api.ts";
import { isHeading, fitPreview, plainLines, PREVIEW_H, PREVIEW_W, sameOrigin, wrap } from "./layout.ts";
import { thumbURL } from "../media/api.ts";
import { NOTE_DEFAULT_SIZE } from "../nodes/note.tsx";
import type { Palette } from "./palette.ts";

const RAD = Math.PI / 180;

/** The image a node shows in its preview, or "" for none. Same-origin URLs only. */
export function imageOf(store: BoardStore, id: string): string {
  const r = store.records.get(id);
  if (!r) return "";
  const d = (r.data ?? {}) as Record<string, unknown>;
  if (r.type === "image" && typeof d.mediaId === "string" && d.mediaId) return thumbURL(d.mediaId);
  if (r.type === "link" && typeof d.url === "string") {
    const u = unfurlOf(d);
    const m = u?.media?.[0];
    const src = m ? m.poster || (m.kind === "image" ? m.url : "") : u?.thumb;
    return sameOrigin(src) ? src : "";
  }
  return "";
}

const unfurlOf = (d: Record<string, unknown>): UnfurlJSON | null =>
  previewFor(typeof d.unfurlId === "string" ? d.unfurlId : undefined, String(d.url)).get().data;

/** Every image URL the preview would draw, for preloading. */
export function previewImages(store: BoardStore): string[] {
  const out = new Set<string>();
  for (const id of store.records.keys()) {
    const u = imageOf(store, id);
    if (u) out.add(u);
  }
  return [...out];
}

export type Images = ReadonlyMap<string, CanvasImageSource | null>;

function roundRect(g: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const rr = Math.max(0, Math.min(r, w / 2, h / 2));
  g.beginPath();
  g.moveTo(x + rr, y);
  g.arcTo(x + w, y, x + w, y + h, rr);
  g.arcTo(x + w, y + h, x, y + h, rr);
  g.arcTo(x, y + h, x, y, rr);
  g.arcTo(x, y, x + w, y, rr);
  g.closePath();
}

/** Draws `img` to cover the box (object-fit: cover). */
function cover(g: CanvasRenderingContext2D, img: CanvasImageSource, w: number, h: number) {
  const iw = (img as HTMLImageElement).naturalWidth || (img as { width: number }).width || w;
  const ih = (img as HTMLImageElement).naturalHeight || (img as { height: number }).height || h;
  const s = Math.max(w / iw, h / ih);
  const sw = w / s;
  const sh = h / s;
  g.drawImage(img, (iw - sw) / 2, (ih - sh) / 2, sw, sh, 0, 0, w, h);
}

function pattern(g: CanvasRenderingContext2D, p: Palette, s: number, ox: number, oy: number) {
  if (p.pattern === "plain") return;
  // The board's 24 px world grid, thinned out so it stays a texture at preview scale.
  let step = 24 * s;
  while (step < 9) step *= 2;
  const x0 = ((ox % step) + step) % step;
  const y0 = ((oy % step) + step) % step;
  g.save();
  g.fillStyle = p.dot;
  g.strokeStyle = p.dot;
  g.lineWidth = 1;
  if (p.pattern === "dots") {
    for (let y = y0; y < PREVIEW_H; y += step) for (let x = x0; x < PREVIEW_W; x += step) g.fillRect(x, y, 1.2, 1.2);
  } else {
    g.beginPath();
    if (p.pattern === "grid") for (let x = x0; x < PREVIEW_W; x += step) g.rect(Math.round(x), 0, 0.6, PREVIEW_H);
    for (let y = y0; y < PREVIEW_H; y += step) g.rect(0, Math.round(y), PREVIEW_W, 0.6);
    g.fill();
  }
  g.restore();
}

function noteText(g: CanvasRenderingContext2D, p: Palette, md: string, font: string, size: number, align: string, w: number, h: number) {
  const pad = 16;
  const lh = size * 1.35;
  const width = w - 2 * pad;
  const max = Math.max(0, Math.floor((h - 2 * pad) / lh));
  if (width <= 0 || max === 0) return;
  const family = p.fonts[font] ?? p.fonts.serif;
  g.fillStyle = p.noteInk;
  g.textBaseline = "top";
  g.textAlign = align === "center" ? "center" : align === "right" ? "right" : "left";
  const x = align === "center" ? w / 2 : align === "right" ? w - pad : pad;
  const raws = md.split(/\r?\n/);
  const plain = plainLines(md);
  let y = pad;
  let n = 0;
  for (let i = 0; i < plain.length && n < max; i++) {
    const head = isHeading(raws[i]);
    const fs = head ? size * 1.3 : size;
    g.font = `${head ? 600 : 400} ${fs}px ${family}`;
    if (!plain[i]) {
      y += lh * 0.6;
      continue;
    }
    for (const l of wrap(plain[i], width, max - n, (s) => g.measureText(s).width)) {
      g.fillText(l, x, y);
      y += head ? fs * 1.3 : lh;
      n++;
    }
  }
}

/** Draws the preview of `store` onto `g`, a PREVIEW_W x PREVIEW_H context. */
export function drawPreview(g: CanvasRenderingContext2D, store: BoardStore, p: Palette, images: Images) {
  const recs = [...store.records.entries()].sort((a, b) => a[1].z - b[1].z);
  const { s, ox, oy } = fitPreview(boundsOf(store.records.values()));
  g.setTransform(1, 0, 0, 1, 0, 0);
  g.fillStyle = p.ground;
  g.fillRect(0, 0, PREVIEW_W, PREVIEW_H);
  pattern(g, p, s, ox, oy);
  g.setTransform(s, 0, 0, s, ox, oy);

  // Edges under the nodes, as on the board.
  g.lineCap = "round";
  for (const e of store.edgeRecords.values()) {
    const a = store.records.get(e.from.node);
    const b = store.records.get(e.to.node);
    if (!a || !b || a === b) continue;
    const path = routeEdge(a, b, e.from.anchor, e.to.anchor, e.style);
    g.strokeStyle = p.edgeInk(e.style.color);
    g.lineWidth = Math.max(2, 1.5 / s);
    g.setLineDash(e.style.dash ? [10, 8] : []);
    g.beginPath();
    g.moveTo(path.p0.x, path.p0.y);
    if (path.straight) g.lineTo(path.p3.x, path.p3.y);
    else g.bezierCurveTo(path.p1.x, path.p1.y, path.p2.x, path.p2.y, path.p3.x, path.p3.y);
    g.stroke();
  }
  g.setLineDash([]);

  for (const [id, r] of recs) {
    g.save();
    g.translate(r.x + r.w / 2, r.y + r.h / 2);
    if (r.rot) g.rotate(r.rot * RAD);
    g.translate(-r.w / 2, -r.h / 2);
    const d = (r.data ?? {}) as Record<string, unknown>;
    // A soft drop shadow lifts every card off the ground.
    g.shadowColor = p.shadow;
    g.shadowBlur = 10;
    g.shadowOffsetY = 3;
    if (r.type === "note") {
      if (!p.noteShadow) g.shadowColor = "transparent";
      g.fillStyle = p.paper(r.style.color);
      roundRect(g, 0, 0, r.w, r.h, 6);
      g.fill();
      g.shadowColor = "transparent";
      if (p.noteBorder > 0) {
        g.strokeStyle = p.paperBorder(r.style.color);
        g.lineWidth = Math.max(p.noteBorder, 1.2 / s);
        g.stroke();
      }
      const t = r.map.get("text");
      const size = typeof r.style.size === "number" && r.style.size >= 8 && r.style.size <= 96 ? r.style.size : NOTE_DEFAULT_SIZE;
      noteText(g, p, t ? String(t) : "", r.style.font ?? "serif", size, r.style.align ?? "left", r.w, r.h);
    } else {
      const img = images.get(imageOf(store, id));
      roundRect(g, 0, 0, r.w, r.h, 6);
      g.fillStyle = r.type === "video" ? p.night : p.surface;
      g.fill();
      g.shadowColor = "transparent";
      g.save();
      roundRect(g, 0, 0, r.w, r.h, 6);
      g.clip();
      if (img) cover(g, img, r.w, r.h);
      else placeholder(g, p, r.type, d, r.w, r.h);
      g.restore();
      if (r.type === "video") play(g, r.w, r.h);
    }
    g.restore();
  }
  g.setTransform(1, 0, 0, 1, 0, 0);
}

function play(g: CanvasRenderingContext2D, w: number, h: number) {
  const r = Math.min(w, h) * 0.12;
  g.fillStyle = "rgba(0,0,0,0.45)";
  g.beginPath();
  g.arc(w / 2, h / 2, r, 0, Math.PI * 2);
  g.fill();
  g.fillStyle = "#fff";
  g.beginPath();
  g.moveTo(w / 2 - r * 0.35, h / 2 - r * 0.5);
  g.lineTo(w / 2 + r * 0.55, h / 2);
  g.lineTo(w / 2 - r * 0.35, h / 2 + r * 0.5);
  g.closePath();
  g.fill();
}

/** A card with no image: its title, file name or host, set in the card's ink. */
function placeholder(g: CanvasRenderingContext2D, p: Palette, type: string, d: Record<string, unknown>, w: number, h: number) {
  let label = "";
  if (type === "link") {
    const u = unfurlOf(d);
    label = u?.title || u?.siteName || hostOf(String(d.url ?? ""));
  } else if (typeof d.name === "string") label = d.name;
  if (!label || type === "video") return;
  const size = Math.max(14, Math.min(28, w / 12));
  g.fillStyle = p.surfaceInk;
  g.textBaseline = "top";
  g.textAlign = "left";
  g.font = `600 ${size}px ${p.fonts.serif}`;
  let y = 16;
  for (const l of wrap(label, w - 32, Math.max(1, Math.floor((h - 32) / (size * 1.3))), (s) => g.measureText(s).width)) {
    g.fillText(l, 16, y);
    y += size * 1.3;
  }
}

function hostOf(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, "");
  } catch {
    return "";
  }
}
