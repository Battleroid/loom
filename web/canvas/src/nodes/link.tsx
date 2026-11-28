// Link node (M5): a card for a pasted URL, built from the server's unfurl (docs/contracts.md, "UnfurlJSON").
//   data.show "post" (default): media grid, then the author or site line, then the post text, clamped with a fade.
//   data.show "media": only the media, filling the node; a link with no media shows its thumbnail or a title card.
// Media are /u/ assets re-hosted by loom; the provider's live player loads only when someone presses play.
import "../embeds/embeds.css";
import "../embeds/ingest.ts";
import type { LinkData } from "@loom/docschema";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { loadUnfurl, previewFor, requestUnfurl, type Provider, type UnfurlJSON, type UnfurlMedia } from "../embeds/api.ts";
import { defaultSize, guessProvider, hostOf, safeEmbedSrc, safeHref, siteOf } from "../embeds/classify.ts";
import { fitSize, mediaBand, type Show } from "../embeds/layout.ts";
import { Player, PlayerBar } from "../embeds/Player.tsx";
import { useSignal } from "../store/hooks.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { registerNode, type NodeAction, type NodeProps } from "./registry.ts";

export const linkData = (rec: NodeRec): LinkData => {
  const d = (rec.data ?? {}) as Partial<LinkData>;
  return { url: typeof d.url === "string" ? d.url : "", unfurlId: typeof d.unfurlId === "string" ? d.unfurlId : undefined, show: d.show === "media" ? "media" : "post" };
};

/**
 * Where the card links to (C2). Once the preview has loaded it is the server's canonical `u.url`, never the node's own
 * `data.url`: the two could name different sites, and the card shows the preview's. `mismatch` says the hosts differ, so
 * the card shows the canonical URL as text too. Before the preview loads, the node's URL is all there is.
 */
export function linkTarget(url: string, u: UnfurlJSON | null): { href: string | null; shown: string; mismatch: boolean } {
  if (!u) return { href: safeHref(url), shown: url, mismatch: false };
  const href = safeHref(u.url);
  return { href, shown: u.url, mismatch: !href || siteOf(u.url) !== siteOf(url) };
}

/** Replaces the node's data with a patch of it (data is stored whole, docs/contracts.md §Doc schema). */
function patchData(store: BoardStore, id: string, patch: Partial<LinkData>, size?: { w?: number; h?: number }) {
  store.transact(() => {
    const m = store.nodes.get(id);
    if (!m) return;
    m.set("data", { ...((m.get("data") as LinkData | undefined) ?? {}), ...patch });
    if (size?.w) m.set("w", Math.round(size.w));
    if (size?.h) m.set("h", Math.round(size.h));
  });
}

function MediaGrid({ media, fill, onPlay, playable, title }: { media: UnfurlMedia[]; fill: boolean; onPlay: (() => void) | null; playable: boolean; title: string }) {
  const n = Math.min(media.length, 4);
  return (
    <div class={`lc-link__grid lc-link__grid--${n}${fill ? " is-fill" : ""}`} data-link-media="">
      {media.slice(0, 4).map((m, i) =>
        m.kind === "video" && !m.poster ? (
          <div key={i} class="lc-link__cell lc-link__cell--blank"></div>
        ) : (
          <img key={i} class="lc-link__img" src={m.kind === "video" ? m.poster : m.url} alt={i === 0 ? title : ""} loading="lazy" decoding="async" draggable={false} />
        ),
      )}
      {playable && onPlay && (
        <button type="button" class="lc-link__play" data-link-play="" aria-label="Play" title="Play" onClick={onPlay}>
          <span class="pb-icon pb-icon--play" aria-hidden="true"></span>
        </button>
      )}
    </div>
  );
}

function TitleCard({ u, url }: { u: UnfurlJSON | null; url: string }) {
  return (
    <div class="lc-link__titlecard" data-link-media="">
      <span class="lc-link__titlecard-site">{u?.siteName || hostOf(url)}</span>
      <span class="lc-link__titlecard-title">{u?.title || hostOf(url)}</span>
    </div>
  );
}

function ByLine({ u, url }: { u: UnfurlJSON | null; url: string }) {
  const site = u?.siteName || hostOf(url);
  const author = u?.author || "";
  let handle = "";
  if (u && (u.provider === "x" || u.provider === "instagram") && u.authorUrl) {
    const seg = safeHref(u.authorUrl)?.replace(/\/+$/, "").split("/").pop();
    if (seg && seg.toLowerCase() !== author.toLowerCase()) handle = "@" + seg;
  }
  const href = safeHref(url);
  return (
    <div class="lc-link__by">
      {u?.icon ? <img class="lc-link__icon" src={u.icon} alt="" draggable={false} /> : <span class="lc-link__icon pb-icon pb-icon--link" aria-hidden="true"></span>}
      <span class="lc-link__who">
        {author ? <span class="lc-link__author">{author}</span> : <span class="lc-link__author">{site}</span>}
        {handle && <span class="lc-link__handle">{handle}</span>}
        {author && !handle && <span class="lc-link__handle">{site}</span>}
      </span>
      {href && (
        <a class="lc-link__open" href={href} target="_blank" rel="noopener noreferrer" data-link-open="" title="Open original" aria-label="Open original">
          <span class="pb-icon pb-icon--link-external" aria-hidden="true"></span>
        </a>
      )}
    </div>
  );
}

function ClampedText({ text, title }: { text: string; title: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [clamped, setClamped] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const check = () => setClamped(el.scrollHeight > el.clientHeight + 2);
    check();
    if (typeof ResizeObserver !== "function") return;
    const ro = new ResizeObserver(check);
    ro.observe(el);
    return () => ro.disconnect();
  }, [text, title]);
  return (
    <div ref={ref} class={`lc-link__text${clamped ? " is-clamped" : ""}`} data-link-text="">
      {title && <p class="lc-link__title">{title}</p>}
      {text &&
        text.split(/\n{2,}/).map((para, i) => (
          <p key={i} class="lc-link__post">
            {para.split("\n").flatMap((line, j) => (j ? [<br key={j} />, line] : [line]))}
          </p>
        ))}
    </div>
  );
}

function Link({ rec, ctx, lod }: NodeProps & { lod?: "full" | "card" }) {
  const d = linkData(rec);
  const board = ctx.store.session.boardId;
  const entry = useSignal(previewFor(d.unfurlId, d.url));
  const u = entry.data && (!d.unfurlId || entry.data.id === d.unfurlId) ? entry.data : null;
  const [playing, setPlaying] = useState(false);
  const provider: Provider = u?.provider ?? guessProvider(d.url);
  const show: Show = d.show === "media" ? "media" : "post";

  useEffect(() => {
    if (d.unfurlId && !entry.data && entry.state !== "loading") loadUnfurl(board, d.unfurlId);
  }, [d.unfurlId, board]);

  // Stop the player when the node leaves the view at low zoom or the preview changes.
  useEffect(() => setPlaying(false), [u?.id, lod === "card"]);

  const loading = entry.state === "loading" && !u;
  const media = u?.media ?? [];
  const embedSrc = safeEmbedSrc(u?.embed?.src);
  const video = media[0]?.kind === "video" ? media[0] : null;
  const playable = !!(video || embedSrc);
  const target = linkTarget(d.url, u);
  const title = u?.title || hostOf(target.shown);
  // X and Instagram players carry their own text, so they take the whole card; YouTube and files take the media band.
  const fullPlayer = provider === "x" || provider === "instagram" || show === "media" || !media.length;

  const player = playing ? (
    video ? (
      <div class="lc-link__player" data-link-player="">
        <video class="lc-link__frame" src={video.url} poster={video.poster || undefined} controls autoPlay playsInline />
        <PlayerBar onClose={() => setPlaying(false)} />
      </div>
    ) : embedSrc ? (
      <Player src={embedSrc} provider={provider} title={title} onClose={() => setPlaying(false)} />
    ) : null
  ) : null;

  // Playing is local to this viewer, so viewers can play too.
  const play = playable ? () => setPlaying(true) : null;

  if (lod === "card") {
    return (
      <div class="lc-link lc-link--lod" data-show={show} data-provider={provider}>
        {u?.thumb ? <img class="lc-link__img" src={u.thumb} alt={title} draggable={false} /> : <TitleCard u={u} url={target.shown} />}
      </div>
    );
  }

  const state = loading ? "loading" : u ? "ready" : "plain";
  if (show === "media") {
    return (
      <div class="lc-link lc-link--media" data-show="media" data-provider={provider} data-state={state}>
        {media.length ? (
          <MediaGrid media={media} fill onPlay={play} playable={playable} title={title} />
        ) : u?.thumb ? (
          <img class="lc-link__img" src={u.thumb} alt={title} draggable={false} data-link-media="" />
        ) : (
          <TitleCard u={u} url={target.shown} />
        )}
        {!media.length && embedSrc && (
          <button type="button" class="lc-link__play lc-link__play--corner" data-link-play="" aria-label="Play" title="Play" onClick={() => setPlaying(true)}>
            <span class="pb-icon pb-icon--play" aria-hidden="true"></span>
          </button>
        )}
        {player}
        {loading && <span class="lc-link__spinner pb-icon pb-icon--spin" aria-label="Loading preview"></span>}
      </div>
    );
  }

  const band = mediaBand(u, rec.w, rec.h);
  return (
    <div class="lc-link lc-link--post" data-show="post" data-provider={provider} data-state={state}>
      {media.length > 0 && (
        <div class="lc-link__band" style={{ height: `${Math.round(band)}px` }}>
          <MediaGrid media={media} fill={false} onPlay={play} playable={playable} title={title} />
          {playing && !fullPlayer && player}
        </div>
      )}
      <div class="lc-link__body">
        <ByLine u={u} url={target.shown} />
        {target.mismatch && (
          <p class="lc-link__canon" data-link-canon="" title={target.shown}>
            {target.shown}
          </p>
        )}
        {loading ? (
          <div class="lc-link__text lc-link__text--loading" data-link-text="">
            <span class="pb-icon pb-icon--spin" aria-hidden="true"></span> Fetching preview…
          </div>
        ) : (
          <ClampedText text={u?.text || u?.description || (u ? "" : d.url)} title={u?.text ? "" : u ? title : ""} />
        )}
        {!media.length && embedSrc && (
          <button type="button" class="lc-link__live pb-btn pb-btn--sm pb-btn--ghost" data-link-play="" onClick={() => setPlaying(true)}>
            <span class="pb-icon pb-icon--play" aria-hidden="true"></span> Live post
          </button>
        )}
      </div>
      {playing && fullPlayer && player}
    </div>
  );
}

function setShow(rec: NodeRec, store: BoardStore, show: Show) {
  const d = linkData(rec);
  if (d.show === show) return;
  const entry = previewFor(d.unfurlId, d.url).get();
  const size = fitSize(entry.data, rec.w, show, entry.data?.provider ?? guessProvider(d.url));
  patchData(store, rec.id, { show }, { h: size.h });
}

/** Asks the server to fetch the preview again and points the node at it. */
export async function refreshPreview(store: BoardStore, id: string, url: string) {
  const u = await requestUnfurl(store.session.boardId, url, true);
  if (u) patchData(store, id, { unfurlId: u.id });
}

function actions(rec: NodeRec, store: BoardStore): NodeAction[] {
  const d = linkData(rec);
  const data = previewFor(d.unfurlId, d.url).get().data;
  const href = linkTarget(d.url, data && (!d.unfurlId || data.id === d.unfurlId) ? data : null).href;
  const out: NodeAction[] = [
    { id: "show-post", label: "Post", group: "show", checked: d.show !== "media", run: () => setShow(rec, store, "post") },
    { id: "show-media", label: "Media only", group: "show", checked: d.show === "media", run: () => setShow(rec, store, "media") },
    { id: "refresh", label: "Refresh preview", run: () => void refreshPreview(store, rec.id, d.url) },
  ];
  if (href) out.push({ id: "open", label: "Open original", run: () => void window.open(href, "_blank", "noopener,noreferrer") });
  return out;
}

registerNode("link", {
  Component: Link,
  defaults: () => ({ ...defaultSize("web"), data: { url: "", show: "post" } }),
  minSize: { w: 140, h: 90 },
  actions,
  // Fixed per type in the registry; the media layout covers (object-fit) rather than letterboxing, so any
  // aspect still fills. Switching layouts resizes the node to the media's aspect.
  keepAspect: (rec) => (rec.data as { show?: string } | undefined)?.show === "media",
});
