// Default layout for link cards (docs/contracts.md, "Link card defaults"). A new link node takes `show` from the
// board's default (meta.linkShow, set by editors in the Board menu), then the user's own default (GET /api/me/prefs,
// set in Settings), then "post". A node without `show` (older or imported docs) renders with the board default, then
// "post": what one viewer prefers never changes how a card looks for the others.
import type { BoardStore } from "../store/board.ts";
import { registerBoardSetting, registerOverlay, type ChromeContext } from "../ui/registry.ts";
import type { Show } from "./layout.ts";

export const asShow = (v: unknown): Show | null => (v === "post" || v === "media" ? v : null);

/** The board's default layout, or null when it has none. */
export const boardLinkShow = (store: BoardStore): Show | null => asShow(store.getMeta("linkShow"));

let personal: Show | null = null;
let loading: Promise<void> | null = null;
let loaded = false;

/** Fetches the signed-in user's preferences once. Failures (guests: 401) mean "no preference". */
export function loadPersonalPrefs(): Promise<void> {
  if (!loading) {
    loading = (async () => {
      try {
        const res = await fetch("/api/me/prefs", { credentials: "same-origin", headers: { Accept: "application/json" } });
        if (res.ok) personal = asShow(((await res.json()) as { linkShow?: unknown }).linkShow);
      } catch {
        // offline or no server: no preference
      } finally {
        loaded = true;
      }
    })();
  }
  return loading;
}

export const personalLoaded = () => loaded;
export const personalLinkShow = () => personal;

/** The layout a link node pasted now gets. */
export const newLinkShow = (store: BoardStore): Show => boardLinkShow(store) ?? personal ?? "post";

/** How a node's stored `show` renders on this board. */
export const effectiveShow = (stored: unknown, store: BoardStore | null): Show => asShow(stored) ?? (store ? boardLinkShow(store) : null) ?? "post";

/** The last board the canvas mounted, for keepAspect (which only sees the record). */
let current: BoardStore | null = null;
export const currentBoard = () => current;

/** Test hook. */
export function resetLinkDefaults(p: Show | null = null) {
  personal = p;
  loaded = p !== null;
  loading = p !== null ? Promise.resolve() : null;
  current = null;
}

function PrefsLoader({ store, readOnly, session }: ChromeContext) {
  current = store;
  // Only someone who can paste needs the personal default; guests have no account to ask.
  if (!readOnly && session.user.get().id) void loadPersonalPrefs();
  return null;
}
registerOverlay(PrefsLoader);

const NO_DEFAULT = "personal";
registerBoardSetting({
  id: "link-show",
  label: "New link cards",
  order: 50,
  options: [
    { id: "post", label: "Post", hint: "Pictures, author and the post's text" },
    { id: "media", label: "Media only", hint: "Just the pictures or video" },
    { id: NO_DEFAULT, label: "Each person's default", hint: "What each editor chose in Settings" },
  ],
  get: (store) => boardLinkShow(store) ?? NO_DEFAULT,
  set: (store, option) => {
    const v = asShow(option);
    if (v) store.setMeta("linkShow", v);
    else if (store.getMeta("linkShow") !== undefined) store.action(() => store.meta.delete("linkShow"));
  },
});
