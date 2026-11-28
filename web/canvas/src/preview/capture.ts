// Keeps the board's card preview current (docs/contracts.md, "Board previews"). Only an editor's client sends one,
// and only for its own changes: every local transaction marks the preview dirty, and IDLE_MS later (at most once
// every MIN_GAP_MS) the board is drawn (draw.ts) and PUT. Uploads go with keepalive, so leaving the page never cuts
// one off; leaving also sends whatever is still unsent, and the board chrome's way back to the project waits for it,
// so the card shows the edit just made. A board whose page
// says its preview is missing or behind the doc ([data-preview-stale]) gets one once it has loaded.
import type * as Y from "yjs";
import type { BoardStore } from "../store/board.ts";
import type { Session } from "../store/session.ts";
import { drawPreview, previewImages, type Images } from "./draw.ts";
import { PREVIEW_H, PREVIEW_W } from "./layout.ts";
import { readPalette } from "./palette.ts";

/** Delay from a local change to drawing and sending the preview (changes in between ride along). */
export const IDLE_MS = 1500;
/** Least time between two uploads while someone keeps editing. */
export const MIN_GAP_MS = 6000;
/** A keepalive body must stay under 64 KiB, shared by every keepalive request in flight. */
const KEEPALIVE_MAX = 60 * 1024;
const IMAGE_TIMEOUT_MS = 4000;
/** How long the way back to the project waits for a pending preview. */
const LEAVE_WAIT_MS = 1500;

export interface PreviewOptions {
  root: HTMLElement;
  doc: Y.Doc;
  store: BoardStore;
  session: Session;
  /** The board's viewport element, for the palette; looked up under root when absent. */
  viewport?: () => HTMLElement | null;
  fetch?: typeof fetch;
}

export function mountPreview(o: PreviewOptions) {
  const doFetch = o.fetch ?? ((...a: Parameters<typeof fetch>) => fetch(...a));
  const viewport = o.viewport ?? (() => o.root.querySelector<HTMLElement>(".lc-viewport"));
  const url = `/api/boards/${encodeURIComponent(o.session.boardId)}/preview`;
  const images = new Map<string, HTMLImageElement | null>();
  let dirty = false; // local changes not yet in a sent preview
  let timer: ReturnType<typeof setTimeout> | 0 = 0;
  let lastSent = 0;
  let inflight: Promise<void> | null = null;
  let gone = false; // the board was deleted or access was lost

  const canSend = () => !gone && o.session.canEdit() && o.session.status.get() === "connected";

  function loadImage(src: string): Promise<void> {
    if (images.has(src)) return Promise.resolve();
    return new Promise((resolve) => {
      const img = new Image();
      img.decoding = "async";
      const end = (ok: boolean) => {
        clearTimeout(t);
        images.set(src, ok ? img : null);
        resolve();
      };
      const t = setTimeout(() => end(false), IMAGE_TIMEOUT_MS);
      img.onload = () => end(true);
      img.onerror = () => end(false);
      img.src = src;
    });
  }

  /** Draws the preview with the images loaded so far; null when the board is not mounted yet. */
  function paint(): HTMLCanvasElement | null {
    const vp = viewport();
    if (!vp) return null;
    const cv = document.createElement("canvas");
    cv.width = PREVIEW_W;
    cv.height = PREVIEW_H;
    const g = cv.getContext("2d");
    if (!g) return null;
    drawPreview(g, o.store, readPalette(vp), images as Images);
    return cv;
  }

  const toBlob = (cv: HTMLCanvasElement, q: number) => new Promise<Blob | null>((r) => cv.toBlob(r, "image/jpeg", q));

  async function send() {
    timer = 0;
    if (!dirty || !canSend()) return;
    if (inflight) return void inflight.then(schedule);
    const wait = lastSent + MIN_GAP_MS - Date.now();
    if (wait > 0) {
      timer = setTimeout(send, wait);
      return;
    }
    dirty = false;
    lastSent = Date.now();
    inflight = (async () => {
      if (o.store.records.size === 0) {
        // Nothing on the board: no picture of an empty ground, the card shows the kit's empty cover instead.
        await answer(await doFetch(url, { method: "DELETE", credentials: "same-origin" }));
        return;
      }
      await Promise.all([document.fonts?.ready, ...previewImages(o.store).map(loadImage)]);
      const cv = paint();
      const blob = cv && (await toBlob(cv, 0.85));
      if (!blob) {
        dirty = true;
        return;
      }
      await put(blob, blob.size <= KEEPALIVE_MAX);
    })()
      .catch(() => {
        dirty = true;
      })
      .finally(() => {
        inflight = null;
      });
    await inflight;
  }

  async function put(body: Blob, keepalive: boolean) {
    markSent(o.session.boardId);
    const headers = { "Content-Type": "image/jpeg", "X-Loom-Items": String(o.store.records.size) };
    answer(await doFetch(url, { method: "PUT", body, keepalive, credentials: "same-origin", headers }));
  }

  function answer(res: Response) {
    if (res.status === 401 || res.status === 403 || res.status === 404) gone = true;
    else if (!res.ok) dirty = true;
  }

  function schedule() {
    if (!dirty || timer) return;
    timer = setTimeout(send, IDLE_MS);
  }

  /** Sends now, synchronously drawn, for a page that is going away. */
  function flushNow() {
    // A send still drawing (waiting on images) has not reached fetch yet: draw now with what has loaded.
    if ((!dirty && !inflight) || !canSend()) return;
    if (o.store.records.size === 0) {
      dirty = false;
      void doFetch(url, { method: "DELETE", keepalive: true, credentials: "same-origin" }).catch(() => {});
      return;
    }
    if (timer) clearTimeout(timer);
    timer = 0;
    const cv = paint();
    if (!cv) return;
    let blob: Blob | null = null;
    for (const q of [0.8, 0.6, 0.4]) {
      blob = dataURLBlob(cv.toDataURL("image/jpeg", q));
      if (blob.size <= KEEPALIVE_MAX) break;
    }
    if (!blob || blob.size > KEEPALIVE_MAX) return;
    dirty = false;
    lastSent = Date.now();
    void put(blob, true).catch(() => {});
  }

  /** Sends what is pending at once (no idle wait, no gap) and resolves when nothing is left, or after `ms`. */
  async function settle(ms: number) {
    const until = Date.now() + ms;
    if (timer) clearTimeout(timer);
    timer = 0;
    lastSent = 0;
    while (Date.now() < until && (inflight || (dirty && canSend()))) {
      if (!inflight) void send();
      await Promise.race([inflight ?? Promise.resolve(), new Promise((r) => setTimeout(r, 50))]);
    }
  }

  const onTx = (tr: Y.Transaction) => {
    if (!tr.local || (tr.changed.size === 0 && tr.deleteSet.clients.size === 0)) return;
    if (!o.session.canEdit()) return;
    dirty = true;
    schedule();
  };
  o.doc.on("afterTransaction", onTx);
  // Changes made while offline go out once the socket is back.
  const offStatus = o.session.status.subscribe((st) => {
    if (st === "connected") schedule();
  });

  // A missing or stale preview: draw one once the doc has arrived and the first images had a moment to load.
  if (o.root.dataset.previewStale !== undefined) {
    const start = () => {
      if (o.session.status.get() !== "connected") return false;
      setTimeout(() => {
        dirty = true;
        schedule();
      }, IDLE_MS);
      return true;
    };
    if (!start()) {
      const off = o.session.status.subscribe(() => {
        if (start()) off();
      });
    }
  }

  const onHide = () => {
    if (document.visibilityState === "hidden") flushNow();
  };
  document.addEventListener("visibilitychange", onHide);
  addEventListener("pagehide", flushNow);

  // The chrome's way back to the project ([data-board-back]) waits for a pending preview, so the projects page shows
  // the change just made. Modified clicks (new tab, new window) go through untouched.
  const onClick = (e: MouseEvent) => {
    const a = e.target instanceof Element ? e.target.closest<HTMLAnchorElement>("a[data-board-back]") : null;
    if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (!inflight && !(dirty && canSend())) return;
    e.preventDefault();
    void settle(LEAVE_WAIT_MS).then(() => location.assign(a.href));
  };
  document.addEventListener("click", onClick);

  return {
    /** Test hook: draw and send now if anything is pending. */
    flush: () => settle(LEAVE_WAIT_MS),
    dispose() {
      o.doc.off("afterTransaction", onTx);
      offStatus();
      document.removeEventListener("visibilitychange", onHide);
      removeEventListener("pagehide", flushNow);
      document.removeEventListener("click", onClick);
      if (timer) clearTimeout(timer);
    },
  };
}

/**
 * Notes in this tab's session storage that the board just sent a preview: the projects page that Back shows may
 * predate it (the back/forward cache, or a load that beat the upload), and js/home.js looks those covers up again.
 */
export const SENT_KEY = "loom:preview-sent:";
function markSent(boardId: string) {
  try {
    sessionStorage.setItem(SENT_KEY + boardId, String(Date.now()));
  } catch {
    /* storage off: Back may show the old cover until a reload */
  }
}

function dataURLBlob(u: string): Blob {
  const [head, b64] = u.split(",", 2);
  const bin = atob(b64 ?? "");
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new Blob([bytes], { type: head.slice(5, head.indexOf(";")) || "image/jpeg" });
}
