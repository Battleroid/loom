// Click-to-play: the live embed, mounted only after the viewer asks for it. Only the CSP's three frame-src origins
// ever load; anything else renders nothing. The sandbox keeps the player from navigating the board or opening
// windows without a click.
import type { Provider } from "./api.ts";
import { frameAllow, safeEmbedSrc } from "./classify.ts";

export function isDark(): boolean {
  const t = document.documentElement.dataset.theme;
  if (t === "dark") return true;
  if (t === "light") return false;
  return typeof matchMedia === "function" && matchMedia("(prefers-color-scheme: dark)").matches;
}

/** The player URL with the board's theme where the provider supports one. */
export function themedSrc(src: string, provider: Provider): string {
  if (provider !== "x") return src;
  const u = new URL(src);
  u.searchParams.set("theme", isDark() ? "dark" : "light");
  return u.href;
}

export function Player({ src, provider, title, onClose }: { src: string; provider: Provider; title: string; onClose: () => void }) {
  const safe = safeEmbedSrc(src);
  if (!safe) return null;
  return (
    <div class="lc-link__player" data-link-player="">
      <iframe
        class="lc-link__frame"
        src={themedSrc(safe, provider)}
        title={title || "Embedded post"}
        allow={frameAllow(provider)}
        allowFullScreen
        sandbox="allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox allow-presentation"
        referrerpolicy="strict-origin-when-cross-origin"
        loading="eager"
      />
      <PlayerBar onClose={onClose} />
    </div>
  );
}

/** The strip under a live player: a grab area for dragging the card (the iframe swallows pointer events) and stop. */
export function PlayerBar({ onClose }: { onClose: () => void }) {
  return (
    <div class="lc-link__bar">
      <span class="lc-link__live-dot" aria-hidden="true"></span>
      <span class="lc-link__bar-label">live</span>
      <button type="button" class="lc-link__close pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm" aria-label="Stop playing" title="Stop playing" onClick={onClose}>
        <span class="pb-icon pb-icon--close" aria-hidden="true"></span>
      </button>
    </div>
  );
}
