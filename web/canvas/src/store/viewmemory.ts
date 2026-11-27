// Remembers each board's view (and the minimap toggle) in localStorage, per browser. Every access is guarded:
// storage may be missing, full or blocked, and the canvas works the same without it.
import { clampZoom, type View } from "../geom/viewport.ts";
import type { UIState } from "./ui.ts";

const key = (board: string) => `loom:view:${board}`;
const MINIMAP_KEY = "loom:minimap";
const SAVE_MS = 400;

export function parseView(raw: string | null): View | null {
  if (!raw) return null;
  try {
    const v = JSON.parse(raw) as Partial<View>;
    if (![v.x, v.y, v.zoom].every((n) => typeof n === "number" && Number.isFinite(n) && Math.abs(n) < 1e9)) return null;
    return { x: v.x!, y: v.y!, zoom: clampZoom(v.zoom!) };
  } catch {
    return null;
  }
}

function read(k: string): string | null {
  try {
    return localStorage.getItem(k);
  } catch {
    return null;
  }
}

function write(k: string, v: string) {
  try {
    localStorage.setItem(k, v);
  } catch {
    /* storage unavailable or full */
  }
}

/** Restores the saved view and minimap toggle, then keeps saving them. Returns the teardown. */
export function rememberView(board: string, ui: UIState): () => void {
  const saved = parseView(read(key(board)));
  if (saved) ui.view.set(saved);
  ui.minimap.set(read(MINIMAP_KEY) === "1");
  let t: ReturnType<typeof setTimeout> | null = null;
  const save = () => {
    t = null;
    const v = ui.view.get();
    write(key(board), JSON.stringify({ x: Math.round(v.x * 10) / 10, y: Math.round(v.y * 10) / 10, zoom: Math.round(v.zoom * 10000) / 10000 }));
  };
  const offView = ui.view.subscribe(() => {
    if (!t) t = setTimeout(save, SAVE_MS);
  });
  const offMini = ui.minimap.subscribe((on) => write(MINIMAP_KEY, on ? "1" : "0"));
  const flush = () => {
    if (t) {
      clearTimeout(t);
      save();
    }
  };
  addEventListener("pagehide", flush);
  return () => {
    flush();
    offView();
    offMini();
    removeEventListener("pagehide", flush);
  };
}
