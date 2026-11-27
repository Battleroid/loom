// Pure helpers for media nodes: where several dropped files go, how big a node starts, labels and icons.
// No DOM, so the node tests can import it.
import type { Point } from "../geom/rect.ts";
import type { MediaKind } from "./api.ts";

/** Width a new image or video node gets (world px), unless the picture is smaller. */
export const MEDIA_WIDTH = 360;
export const AUDIO_SIZE = { w: 320, h: 92 };
export const FILE_SIZE = { w: 280, h: 84 };
export const PLACEHOLDER_SIZE = { w: 240, h: 160 };

/** Cell of the loose grid several files are laid out in. */
const CELL = { w: MEDIA_WIDTH + 32, h: 300 };

/**
 * Centres for `n` new nodes around `at`: a grid about as wide as it is tall, nudged a little off true so
 * the drop looks laid down by hand rather than snapped. `rand` is injectable for tests.
 */
export function gridCentres(n: number, at: Point, rand: () => number = Math.random): Point[] {
  const cols = Math.max(1, Math.ceil(Math.sqrt(n)));
  const rows = Math.ceil(n / cols);
  const out: Point[] = [];
  for (let i = 0; i < n; i++) {
    const c = i % cols;
    const r = Math.floor(i / cols);
    const jitter = () => (n > 1 ? (rand() - 0.5) * 24 : 0);
    out.push({
      x: Math.round(at.x + (c - (cols - 1) / 2) * CELL.w + jitter()),
      y: Math.round(at.y + (r - (rows - 1) / 2) * CELL.h + jitter()),
    });
  }
  return out;
}

/** The kind a file probably is, for the placeholder only (the server decides). */
export function guessKind(type: string): MediaKind {
  if (/^image\/(png|jpeg|gif|webp)$/.test(type)) return "image";
  if (/^video\/(mp4|webm)$/.test(type)) return "video";
  if (/^audio\//.test(type)) return "audio";
  return "file";
}

/**
 * Size of a finished node. Images and video keep their aspect ratio at MEDIA_WIDTH wide (smaller pictures
 * keep their own width, down to 120). Without dimensions (a video whose metadata did not load) it is 16:9.
 */
export function nodeSize(kind: MediaKind, w: number, h: number): { w: number; h: number } {
  if (kind === "audio") return { ...AUDIO_SIZE };
  if (kind === "file") return { ...FILE_SIZE };
  if (!(w > 0 && h > 0)) return { w: MEDIA_WIDTH, h: Math.round((MEDIA_WIDTH * 9) / 16) };
  const width = Math.min(MEDIA_WIDTH, Math.max(120, w));
  let height = Math.round((width * h) / w);
  // Very tall or very wide pictures: keep them on screen.
  if (height > 2.5 * MEDIA_WIDTH) {
    height = Math.round(2.5 * MEDIA_WIDTH);
    return { w: Math.max(40, Math.round((height * w) / h)), h: height };
  }
  return { w: width, h: Math.max(40, height) };
}

export function humanSize(n: number): string {
  if (!(n >= 0)) return "";
  const units = ["bytes", "KB", "MB", "GB", "TB"];
  let i = 0;
  let f = n;
  while (f >= 1000 && i < units.length - 1) {
    f /= 1000;
    i++;
  }
  return i === 0 ? `${n} ${n === 1 ? "byte" : "bytes"}` : `${f < 10 ? f.toFixed(1) : Math.round(f)} ${units[i]}`;
}

/** Lowercase extension without the dot, or "". */
export const extOf = (name: string) => {
  const m = /\.([A-Za-z0-9]{1,8})$/.exec(name);
  return m ? m[1]!.toLowerCase() : "";
};

/** A kit icon name for a file card. */
export function fileIcon(name: string, mime = ""): string {
  const ext = extOf(name);
  if (/^image\//.test(mime) || ["svg", "bmp", "tif", "tiff", "heic", "avif", "psd"].includes(ext)) return "image";
  if (/^(video|audio)\//.test(mime) || ["mov", "mkv", "avi"].includes(ext)) return "play";
  if (["zip", "gz", "tgz", "7z", "rar", "tar", "xz"].includes(ext)) return "folder";
  if (["js", "ts", "go", "py", "rs", "c", "h", "json", "yaml", "yml", "toml", "sh", "html", "css"].includes(ext)) return "terminal";
  if (["csv", "xls", "xlsx", "ods"].includes(ext)) return "grid";
  if (["txt", "md", "pdf", "doc", "docx", "odt", "rtf"].includes(ext)) return "list";
  return "file";
}

/** A short type label for a file card: the extension, or the mime's subtype. */
export function typeLabel(name: string, mime = ""): string {
  const ext = extOf(name);
  if (ext) return ext.toUpperCase();
  const sub = mime.split("/")[1]?.split(/[;+]/)[0] ?? "";
  return sub && sub !== "octet-stream" ? sub.toUpperCase() : "FILE";
}
