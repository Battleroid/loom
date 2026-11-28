// Client-side guesses about a link before its preview arrives (the server's internal/unfurl/classify.go decides for
// real): which provider it is, for the default node size and the placeholder icon, and which iframe origins may play.
import type { Provider, UnfurlJSON } from "./api.ts";

export function guessProvider(raw: string): Provider {
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return "web";
  }
  const host = u.hostname.toLowerCase().replace(/^www\./, "");
  const p = u.pathname;
  if (host === "youtu.be" || (/(^|\.)youtube(-nocookie)?\.com$/.test(host) && /^\/(watch|shorts\/|embed\/|live\/)/.test(p))) return "youtube";
  if (/^(mobile\.)?(x|twitter)\.com$/.test(host) && /\/status(es)?\/\d+/.test(p)) return "x";
  if (/^(m\.)?instagram\.com$/.test(host) && /\/(p|reels?|tv)\/[\w-]+/.test(p)) return "instagram";
  return "web";
}

/** The site behind a host, so aliases of one provider compare equal (twitter.com and x.com, youtu.be and youtube.com). */
const SITE_ALIASES: Record<string, string> = {
  "twitter.com": "x.com",
  "mobile.twitter.com": "x.com",
  "mobile.x.com": "x.com",
  "youtu.be": "youtube.com",
  "m.youtube.com": "youtube.com",
  "music.youtube.com": "youtube.com",
};
export const siteOf = (raw: string): string => {
  const h = hostOf(raw);
  return SITE_ALIASES[h] ?? h;
};

export function hostOf(raw: string): string {
  try {
    return new URL(raw).hostname.replace(/^www\./, "");
  } catch {
    return raw;
  }
}

/** Default node size per provider, for the "post" layout. */
export function defaultSize(p: Provider, portrait = false): { w: number; h: number } {
  switch (p) {
    case "youtube":
      return portrait ? { w: 260, h: 520 } : { w: 360, h: 300 };
    case "x":
      return { w: 340, h: 400 };
    case "instagram":
      return { w: 320, h: 460 };
    default:
      return { w: 320, h: 300 };
  }
}

/** The only origins a live embed may load from: the CSP's frame-src (docs/contracts.md, "CSP"). */
export const FRAME_ORIGINS = ["https://www.youtube-nocookie.com", "https://platform.twitter.com", "https://www.instagram.com"] as const;

/** The embed URL if it is https on one of FRAME_ORIGINS, else null. */
export function safeEmbedSrc(src: string | undefined): string | null {
  if (!src) return null;
  try {
    const u = new URL(src);
    return u.protocol === "https:" && (FRAME_ORIGINS as readonly string[]).includes(u.origin) && !u.username && !u.password ? u.href : null;
  } catch {
    return null;
  }
}

/** Permissions each provider's player may use (the iframe's allow attribute). */
export function frameAllow(p: Provider): string {
  switch (p) {
    case "youtube":
      return "autoplay; encrypted-media; picture-in-picture; fullscreen";
    case "instagram":
      return "autoplay; encrypted-media; fullscreen";
    default:
      return "fullscreen";
  }
}

/** An http(s) link for "open original", or null. */
export function safeHref(raw: string | undefined): string | null {
  if (!raw) return null;
  try {
    const u = new URL(raw);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

/** Aspect (w/h) of the preview's main media, or of its player; 0 if unknown. */
export function mediaAspect(u: UnfurlJSON | null): number {
  const m = u?.media[0];
  if (m && m.w > 0 && m.h > 0) return m.w / m.h;
  if (u?.embed?.aspect) return u.embed.aspect;
  return 0;
}
