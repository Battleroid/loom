// The only module that imports the Patchbay kit. It is external to the bundle and loaded from the URL the Go
// side vendors, so the page and the canvas share one copy. Pure logic modules must not import this file.
import { pbToast } from "/static/vendor/patchbay/patchbay.mjs";

export function toast(opts: { title: string; body?: string | Node; status?: "ok" | "warn" | "down" | "info"; timeout?: number }) {
  try {
    pbToast(opts);
  } catch (err) {
    console.warn("[loom] toast failed", err);
  }
}
