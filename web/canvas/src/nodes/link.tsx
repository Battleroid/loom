// Link node (M5): a card for a pasted URL, built from the server's unfurl (docs/contracts.md, "UnfurlJSON").
//   data.show "post": media grid (../embeds/Gallery.tsx), then the author or site line, then the post text, clamped
//   with a fade.
//   data.show "media": only the media, filling the node (a carousel when there are several); a link with no media
//   shows its thumbnail or a title card.
//   A node without data.show renders with the board's default (meta.linkShow), else "post" (../embeds/defaults.ts).
// Media are /u/ assets re-hosted by loom. The provider's live player loads only when someone asks: the play button on
// a video, or the quiet "live" tag in the corner of an X, Instagram or YouTube card. Its bar has a close button.
import "../embeds/embeds.css";
import "../embeds/ingest.ts";
import { currentBoard, effectiveShow } from "../embeds/defaults.ts";
import { Carousel, LiveTag, MediaGrid } from "../embeds/Gallery.tsx";
import type { LinkData } from "@loom/docschema";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { loadUnfurl, previewFor, requestUnfurl, type Provider, type UnfurlJSON } from "../embeds/api.ts";
import { defaultSize, guessProvider, hostOf, safeEmbedSrc, safeHref, siteOf } from "../embeds/classify.ts";
import { fitSize, mediaBand, type Show } from "../embeds/layout.ts";
import { Player, PlayerBar } from "../embeds/Player.tsx";
import { useSignal } from "../store/hooks.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { captionText, refitCaption, withCaptions } from "./caption.tsx";
import { registerNode, type NodeAction, type NodeProps } from "./registry.ts";

export const linkData = (rec: NodeRec): LinkData => {
  const d = (rec.data ?? {}) as Partial<LinkData>;
  return { url: typeof d.url === "string" ? d.url : "", unfurlId: typeof d.unfurlId === "string" ? d.unfurlId : undefined, show: d.show === "media" || d.show === "post" ? d.show : undefined };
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

function TitleCard({ u, url }: { u: UnfurlJSON | null; url: string }) {
  return (
    <div class="lc-link__titlecard" data-link-media="">
      <span class="lc-link__titlecard-site">{u?.siteName || hostOf(url)}</span>
      <span class="lc-link__titlecard-title">{u?.title || hostOf(url)}</span>
    </div>
  );
}

function ByLine({ u, url, live }: { u: UnfurlJSON | null; url: string; live: (() => void) | null }) {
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
      {live && <LiveTag onOpen={live} inline />}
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
  const store = ctx.store;
  const board = store.session.boardId;
  useSignal(store.metaVersion); // a node without its own show follows the board default
  const entry = useSignal(previewFor(d.unfurlId, d.url));
  const u = entry.data && (!d.unfurlId || entry.data.id === d.unfurlId) ? entry.data : null;
  // What plays: -1 the provider's live embed, i >= 0 media[i]'s own mp4; null nothing.
  const [playing, setPlaying] = useState<number | null>(null);
  const [slide, setSlide] = useState(0);
  const provider: Provider = u?.provider ?? guessProvider(d.url);
  const show: Show = effectiveShow(d.show, store);

  useEffect(() => {
    if (d.unfurlId && !entry.data && entry.state !== "loading") loadUnfurl(board, d.unfurlId);
  }, [d.unfurlId, board]);

  // Stop the player when the node leaves the view at low zoom, the preview changes or the carousel moves on.
  useEffect(() => setPlaying(null), [u?.id, lod === "card", show]);
  useEffect(() => setSlide(0), [u?.id]);

  const loading = entry.state === "loading" && !u;
  const media = u?.media ?? [];
  const embedSrc = safeEmbedSrc(u?.embed?.src);
  const hasEmbed = !!embedSrc;
  const target = linkTarget(d.url, u);
  const title = u?.title || hostOf(target.shown);
  const playingFile = playing !== null && playing >= 0 ? media[playing] : null;

  const stop = () => setPlaying(null);
  // Playing is local to this viewer, so viewers can play too.
  const play = (i: number) => {
    const m = media[i];
    if (m && m.kind === "video" && m.url) setPlaying(i);
    else if (embedSrc) setPlaying(-1);
  };
  const openLive = embedSrc ? () => setPlaying(-1) : null;

  const filePlayer = playingFile ? (
    <div class="lc-link__player" data-link-player="">
      <video class="lc-link__frame" src={playingFile.url} poster={playingFile.poster || undefined} controls autoPlay playsInline />
      <PlayerBar onClose={stop} />
    </div>
  ) : null;
  const livePlayer = playing === -1 && embedSrc ? <Player src={embedSrc} provider={provider} title={title} onClose={stop} /> : null;
  // X and Instagram players carry their own text, so they take the whole card; YouTube takes the media band.
  const liveInBand = provider === "youtube" && show === "post" && media.length > 0;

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
        {media.length > 1 ? (
          <Carousel
            media={media}
            title={title}
            hasEmbed={hasEmbed}
            provider={provider}
            aspect={rec.h > 0 ? rec.w / rec.h : 0}
            selected={!!ctx.selected}
            index={slide}
            setIndex={(i) => {
              setSlide(i);
              if (playing !== -1) setPlaying(null);
            }}
            onPlay={play}
          />
        ) : media.length ? (
          <MediaGrid media={media} fill title={title} hasEmbed={hasEmbed} provider={provider} onPlay={play} />
        ) : u?.thumb ? (
          <img class="lc-link__img" src={u.thumb} alt={title} draggable={false} data-link-media="" />
        ) : (
          <TitleCard u={u} url={target.shown} />
        )}
        {openLive && !livePlayer && <LiveTag onOpen={openLive} />}
        {filePlayer}
        {livePlayer}
        {loading && <span class="lc-link__spinner pb-icon pb-icon--spin" aria-label="Loading preview"></span>}
      </div>
    );
  }

  const band = mediaBand(u, rec.w, rec.h);
  return (
    <div class="lc-link lc-link--post" data-show="post" data-provider={provider} data-state={state}>
      {media.length > 0 && (
        <div class="lc-link__band" style={{ height: `${Math.round(band)}px` }}>
          <MediaGrid media={media} fill={false} title={title} hasEmbed={hasEmbed} provider={provider} onPlay={play} />
          {openLive && !livePlayer && <LiveTag onOpen={openLive} />}
          {filePlayer}
          {liveInBand && livePlayer}
        </div>
      )}
      <div class="lc-link__body">
        <ByLine u={u} url={target.shown} live={!media.length && openLive && !livePlayer ? openLive : null} />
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
      </div>
      {!liveInBand && livePlayer}
    </div>
  );
}

function setShow(rec: NodeRec, store: BoardStore, show: Show) {
  const d = linkData(rec);
  if (effectiveShow(d.show, store) === show && d.show) return;
  const entry = previewFor(d.unfurlId, d.url).get();
  const size = fitSize(entry.data, rec.w, show, entry.data?.provider ?? guessProvider(d.url));
  // A caption block under the card stays under it; the caption re-fits to the new layout a frame later.
  const cap = (rec.data as { captionH?: unknown } | undefined)?.captionH;
  patchData(store, rec.id, { show }, { h: size.h + (typeof cap === "number" && cap > 0 ? cap : 0) });
  if (captionText(rec)) refitCaption(rec.id);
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
  const show = effectiveShow(d.show, store);
  const out: NodeAction[] = [
    { id: "show-post", label: "Post", group: "show", checked: show === "post", run: () => setShow(rec, store, "post") },
    { id: "show-media", label: "Media only", group: "show", checked: show === "media", run: () => setShow(rec, store, "media") },
    { id: "refresh", label: "Refresh preview", run: () => void refreshPreview(store, rec.id, d.url) },
  ];
  if (href) out.push({ id: "open", label: "Open original", run: () => void window.open(href, "_blank", "noopener,noreferrer") });
  return out;
}

registerNode(
  "link",
  withCaptions({
    Component: Link,
    // show is left out: a node made without ingest (../embeds/ingest.ts picks the defaults) follows the board's.
    defaults: () => ({ ...defaultSize("web"), data: { url: "" } }),
    minSize: { w: 140, h: 90 },
    actions,
    // Fixed per type in the registry; the media layout covers (object-fit) rather than letterboxing, so any
    // aspect still fills. Switching layouts resizes the node to the media's aspect.
    keepAspect: (rec) => effectiveShow((rec.data as { show?: string } | undefined)?.show, currentBoard()) === "media",
  }),
);
