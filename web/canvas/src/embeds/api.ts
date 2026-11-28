// Link previews (docs/contracts.md, "UnfurlJSON"). The server unfurls; this module asks for previews and keeps a
// small client cache keyed by unfurlId, so every link node on the board that points at one preview shares it.
// Pending requests are tracked per URL, so the node that triggered one can show a loading state.
import { Signal } from "../store/signal.ts";

export type Provider = "youtube" | "x" | "instagram" | "web";

export interface UnfurlMedia {
  kind: "image" | "video";
  /** A /u/ asset; "" for a video loom did not re-host (its poster shows, and it plays in the live embed). */
  url: string;
  poster: string;
  w: number;
  h: number;
}

export interface UnfurlEmbed {
  kind: "iframe";
  src: string;
  aspect: number;
  height: number;
}

export interface UnfurlJSON {
  id: string;
  url: string;
  provider: Provider;
  title: string;
  author: string;
  authorUrl: string;
  description: string;
  siteName: string;
  text: string;
  media: UnfurlMedia[];
  thumb: string;
  icon: string;
  embed: UnfurlEmbed | null;
}

/** One cache entry: the preview once known, and whether a request for it is in flight or failed. */
export interface Entry {
  data: UnfurlJSON | null;
  state: "idle" | "loading" | "error";
}

const byId = new Map<string, Signal<Entry>>();
const byUrl = new Map<string, Signal<Entry>>();
const MAX_ENTRIES = 500;
/** The server keeps at most 10 media per preview (an Instagram carousel can hold 20). */
export const MAX_MEDIA = 10;

function entry(map: Map<string, Signal<Entry>>, key: string): Signal<Entry> {
  let s = map.get(key);
  if (!s) {
    if (map.size >= MAX_ENTRIES) {
      // Drop the oldest entries nobody watches; the server has them all.
      for (const [k] of map) {
        map.delete(k);
        if (map.size < MAX_ENTRIES * 0.8) break;
      }
    }
    s = new Signal<Entry>({ data: null, state: "idle" });
    map.set(key, s);
  }
  return s;
}

/** The preview signal for a node: by unfurlId when the node has one, else by URL (a request this client made). */
export function previewFor(unfurlId: string | undefined, url: string): Signal<Entry> {
  return unfurlId ? entry(byId, unfurlId) : entry(byUrl, url);
}

function remember(u: UnfurlJSON, url?: string) {
  const s = entry(byId, u.id);
  s.set({ data: u, state: "idle" });
  if (url) entry(byUrl, url).set({ data: u, state: "idle" });
}

/** Only previews whose fields have the right shape are kept; anything else is treated as no preview. */
export function validUnfurl(v: unknown): UnfurlJSON | null {
  if (!v || typeof v !== "object") return null;
  const u = v as Record<string, unknown>;
  const str = (k: string) => (typeof u[k] === "string" ? (u[k] as string) : "");
  if (!str("id")) return null;
  const provider = (["youtube", "x", "instagram", "web"] as const).find((p) => p === u.provider) ?? "web";
  const same = (s: string) => (s.startsWith("/u/") ? s : "");
  const media: UnfurlMedia[] = Array.isArray(u.media)
    ? (u.media as Record<string, unknown>[])
        .filter(
          (m) =>
            m &&
            typeof m.url === "string" &&
            ((m.kind === "image" && same(m.url as string)) ||
              (m.kind === "video" && (same(m.url as string) || (m.url === "" && typeof m.poster === "string" && !!same(m.poster))))),
        )
        .slice(0, MAX_MEDIA)
        .map((m) => ({
          kind: m.kind as "image" | "video",
          url: m.url as string,
          poster: typeof m.poster === "string" ? same(m.poster) : "",
          w: Number(m.w) || 0,
          h: Number(m.h) || 0,
        }))
    : [];
  const e = u.embed as Record<string, unknown> | null | undefined;
  const embed = e && typeof e.src === "string" ? { kind: "iframe" as const, src: e.src, aspect: Number(e.aspect) || 0, height: Number(e.height) || 0 } : null;
  return {
    id: str("id"),
    url: str("url"),
    provider,
    title: str("title"),
    author: str("author"),
    authorUrl: str("authorUrl"),
    description: str("description"),
    siteName: str("siteName"),
    text: str("text"),
    media,
    thumb: same(str("thumb")),
    icon: same(str("icon")),
    embed,
  };
}

/** Asks the server to unfurl url for board (editors). Resolves to the preview, or null when it failed. */
export async function requestUnfurl(board: string, url: string, refresh = false): Promise<UnfurlJSON | null> {
  const pending = entry(byUrl, url);
  pending.set({ data: pending.get().data, state: "loading" });
  try {
    const res = await fetch("/api/unfurl", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify(refresh ? { url, board, refresh } : { url, board }),
    });
    const u = res.ok ? validUnfurl(await res.json()) : null;
    if (!u) {
      pending.set({ data: pending.get().data, state: "error" });
      return null;
    }
    remember(u, url);
    return u;
  } catch {
    pending.set({ data: pending.get().data, state: "error" });
    return null;
  }
}

/** Loads a preview another client made (GET /api/unfurl/{id}?board=). Safe to call repeatedly. */
export function loadUnfurl(board: string, id: string) {
  const s = entry(byId, id);
  const cur = s.get();
  if (cur.data || cur.state === "loading") return;
  s.set({ data: null, state: "loading" });
  fetch(`/api/unfurl/${encodeURIComponent(id)}?board=${encodeURIComponent(board)}`, {
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  })
    .then(async (res) => {
      const u = res.ok ? validUnfurl(await res.json()) : null;
      if (u) remember(u);
      else s.set({ data: null, state: "error" });
    })
    .catch(() => s.set({ data: null, state: "error" }));
}

/** Test hook: forget everything. */
export function clearUnfurlCache() {
  byId.clear();
  byUrl.clear();
}
