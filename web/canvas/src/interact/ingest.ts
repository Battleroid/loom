// Ingest: turns paste and drop events on the board into nodes. Feature modules register handlers here
// (M4: files and media; M5: URLs) and never touch the controller. The first handler that returns true
// claims the event. main.tsx calls mountIngest once.
//
//   order  5  loom clipboard nodes (interact/clipboard.ts)
//   order 10  files (M4)
//   order 20  URLs (M5)
//   order 90  plain text into a note (interact/clipboard.ts)
import { screenToWorld } from "../geom/viewport.ts";
import type { Point } from "../geom/rect.ts";
import type { BoardStore } from "../store/board.ts";
import type { Session } from "../store/session.ts";
import type { UIState } from "../store/ui.ts";
import { LOOM_MIME } from "./clipformat.ts";

export interface IngestContext {
  store: BoardStore;
  ui: UIState;
  session: Session;
  /** World point to place new content: the drop point, or the viewport centre for a paste. */
  at: Point;
  kind: "paste" | "drop";
}

export interface IngestItem {
  files: File[];
  /** text/uri-list or a text/plain value that parses as an http(s) URL. */
  urls: string[];
  text: string;
  /** Raw application/x-loom-nodes+json payload when the clipboard came from a loom board ("" otherwise). */
  loom?: string;
}

export type IngestHandler = (item: IngestItem, ctx: IngestContext) => boolean | Promise<boolean>;

const handlers: { order: number; fn: IngestHandler }[] = [];

/** Lower order runs first. Loom nodes: 5, files: 10, URLs: 20, plain text into a note: 90. */
export function registerIngest(order: number, fn: IngestHandler) {
  handlers.push({ order, fn });
  handlers.sort((a, b) => a.order - b.order);
}

const URL_RE = /^https?:\/\/\S+$/i;

export function readTransfer(dt: DataTransfer | null): IngestItem {
  const files = dt ? [...dt.files] : [];
  const text = dt?.getData("text/plain")?.trim() ?? "";
  const list = (dt?.getData("text/uri-list") ?? "")
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter((s) => s && !s.startsWith("#"));
  const urls = list.length ? list : URL_RE.test(text) ? [text] : [];
  let loom = "";
  try {
    loom = dt?.getData(LOOM_MIME) ?? "";
  } catch {
    /* a type the browser refuses to read */
  }
  return { files, urls: urls.filter((u) => URL_RE.test(u)), text, loom };
}

async function dispatch(item: IngestItem, ctx: IngestContext): Promise<boolean> {
  for (const h of handlers) if (await h.fn(item, ctx)) return true;
  return false;
}

function worldAt(ui: UIState, viewport: Element, clientX: number, clientY: number): Point {
  const r = viewport.getBoundingClientRect();
  return screenToWorld(ui.view.get(), { x: clientX - r.left, y: clientY - r.top });
}

function isTypingTarget(t: EventTarget | null) {
  const el = t as HTMLElement | null;
  if (!el) return false;
  if (el.tagName === "INPUT") return !/^(radio|checkbox|button|submit|reset|range|color|file)$/i.test((el as HTMLInputElement).type);
  return el.isContentEditable || el.tagName === "TEXTAREA" || el.tagName === "SELECT";
}

export function mountIngest(root: HTMLElement, store: BoardStore, ui: UIState, session: Session): () => void {
  const viewport = () => root.querySelector(".lc-viewport");
  const canEdit = () => session.role.get() !== "viewer" && session.status.get() !== "forbidden";

  const onPaste = (e: ClipboardEvent) => {
    if (!canEdit() || isTypingTarget(e.target)) return;
    const vp = viewport();
    if (!vp) return;
    const item = readTransfer(e.clipboardData);
    if (!item.files.length && !item.urls.length && !item.text && !item.loom) return;
    const r = vp.getBoundingClientRect();
    e.preventDefault();
    void dispatch(item, { store, ui, session, kind: "paste", at: worldAt(ui, vp, r.left + r.width / 2, r.top + r.height / 2) });
  };
  const onDragOver = (e: DragEvent) => {
    if (!canEdit()) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
  };
  const onDrop = (e: DragEvent) => {
    if (!canEdit()) return;
    const vp = viewport();
    if (!vp) return;
    e.preventDefault();
    void dispatch(readTransfer(e.dataTransfer), { store, ui, session, kind: "drop", at: worldAt(ui, vp, e.clientX, e.clientY) });
  };
  document.addEventListener("paste", onPaste);
  root.addEventListener("dragover", onDragOver);
  root.addEventListener("drop", onDrop);
  return () => {
    document.removeEventListener("paste", onPaste);
    root.removeEventListener("dragover", onDragOver);
    root.removeEventListener("drop", onDrop);
  };
}
