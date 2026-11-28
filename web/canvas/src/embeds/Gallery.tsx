// A link card's media (M5, docs/contracts.md "UnfurlJSON"): the post layout's tidy grid and the media layout's carousel.
//   Grid: 1 picture fills the band; 2 side by side; 3 as one large and two stacked; 4 as 2 x 2; more than 4 shows the
//   first four with "+N" over the last.
//   Carousel: one picture at a time with arrows, dots and a "2 / 6" count. Left and Right step through it once it has
//   focus (Tab, or a click on an arrow or dot); a horizontal trackpad swipe steps too, and so does a touch swipe on a
//   card that is already selected (an unselected card drags as usual).
// Only a real video (an X video or GIF, an Instagram video, a YouTube thumbnail) gets a play button: its re-hosted mp4
// plays in place, otherwise the provider's live embed opens. Pictures stay clean; the card's small "live" tag
// (LiveTag) opens the live post instead.
import { useEffect, useRef } from "preact/hooks";
import type { Provider, UnfurlMedia } from "./api.ts";

const GRID_MAX = 4;

/** What a tile's play button starts: the tile's own mp4, or the provider's player. null: not playable. */
export function tilePlay(m: UnfurlMedia, i: number, hasEmbed: boolean, provider: Provider): "file" | "embed" | null {
  // A YouTube card's picture is the video's own thumbnail.
  if (provider === "youtube" && i === 0) return hasEmbed ? "embed" : null;
  if (m.kind !== "video") return null;
  if (m.url) return "file";
  return hasEmbed ? "embed" : null;
}

/** The still a tile shows: the picture, or a video's poster ("" when it has none). */
export const tileSrc = (m: UnfurlMedia) => (m.kind === "video" ? m.poster : m.url);

function PlayButton({ onPlay, label }: { onPlay: () => void; label?: string }) {
  return (
    <button type="button" class="lc-link__play" data-link-play="" aria-label={label ?? "Play"} title={label ?? "Play"} onClick={onPlay}>
      <span class="pb-icon pb-icon--play" aria-hidden="true"></span>
    </button>
  );
}

/** The quiet corner tag that swaps a card for the provider's live embed (X, Instagram, YouTube). */
export function LiveTag({ onOpen, inline }: { onOpen: () => void; inline?: boolean }) {
  return (
    <button type="button" class={`pb-pill lc-link__livetag${inline ? " is-inline" : ""}`} data-link-live="" aria-label="Show the live post" title="Show the live post" onClick={onOpen}>
      live
      <span class="pb-icon pb-icon--link-external" aria-hidden="true"></span>
    </button>
  );
}

function Tile({ m, alt, eager }: { m: UnfurlMedia; alt: string; eager?: boolean }) {
  const src = tileSrc(m);
  if (!src) return <div class="lc-link__cell lc-link__cell--blank"></div>;
  return <img class="lc-link__img" src={src} alt={alt} loading={eager ? "eager" : "lazy"} decoding="async" draggable={false} />;
}

export interface GridProps {
  media: UnfurlMedia[];
  fill: boolean;
  title: string;
  hasEmbed: boolean;
  provider: Provider;
  /** Plays tile i (a video). null: nothing plays (low zoom). */
  onPlay: ((i: number) => void) | null;
}

export function MediaGrid({ media, fill, title, hasEmbed, provider, onPlay }: GridProps) {
  const shown = media.slice(0, GRID_MAX);
  const more = media.length - shown.length;
  return (
    <div class={`lc-link__grid lc-link__grid--${shown.length}${fill ? " is-fill" : ""}`} data-link-media="" data-count={media.length}>
      {shown.map((m, i) => {
        const play = onPlay && tilePlay(m, i, hasEmbed, provider);
        const last = i === shown.length - 1 && more > 0;
        return (
          <div key={i} class="lc-link__tile" data-link-tile={i} data-kind={m.kind}>
            <Tile m={m} alt={i === 0 ? title : ""} />
            {play && <PlayButton onPlay={() => onPlay(i)} label={shown.length > 1 ? `Play video ${i + 1}` : "Play"} />}
            {last && (
              <span class="lc-link__more" data-link-more="" aria-label={`${more} more`}>
                +{more}
              </span>
            )}
          </div>
        );
      })}
    </div>
  );
}

export interface CarouselProps {
  media: UnfurlMedia[];
  title: string;
  hasEmbed: boolean;
  provider: Provider;
  /** The card's own aspect (w / h): pictures far from it are letterboxed instead of cropped. */
  aspect: number;
  selected: boolean;
  index: number;
  setIndex: (i: number) => void;
  onPlay: ((i: number) => void) | null;
}

const SWIPE_PX = 36;

export function Carousel({ media, title, hasEmbed, provider, aspect, selected, index, setIndex, onPlay }: CarouselProps) {
  const n = media.length;
  const i = Math.max(0, Math.min(index, n - 1));
  const go = (to: number) => setIndex(Math.max(0, Math.min(n - 1, to)));
  const wheelAt = useRef(0);
  const touch = useRef<{ id: number; x: number; y: number } | null>(null);
  const track = useRef<HTMLDivElement>(null);
  const root = useRef<HTMLDivElement>(null);
  // A click on the board never moves focus (the canvas prevents it), so the arrows and dots hand it to the carousel.
  const step = (to: number) => {
    root.current?.focus?.({ preventScroll: true });
    go(to);
  };

  // A horizontal trackpad swipe steps once per gesture; the board keeps vertical wheels (zoom).
  useEffect(() => {
    const el = track.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (Math.abs(e.deltaX) < 12 || Math.abs(e.deltaX) < Math.abs(e.deltaY) * 1.5) return;
      e.preventDefault();
      e.stopPropagation();
      const now = performance.now();
      if (now - wheelAt.current < 450) return;
      wheelAt.current = now;
      go(i + (e.deltaX > 0 ? 1 : -1));
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [i, n]);

  const onKeyDown = (e: KeyboardEvent) => {
    let to = -1;
    if (e.key === "ArrowLeft") to = i - 1;
    else if (e.key === "ArrowRight") to = i + 1;
    else if (e.key === "Home") to = 0;
    else if (e.key === "End") to = n - 1;
    else return;
    // The board would nudge the selected node with the arrows.
    e.preventDefault();
    e.stopPropagation();
    go(to);
  };
  const onPointerDown = (e: PointerEvent) => {
    if (e.pointerType === "mouse" || !selected) return;
    e.stopPropagation();
    touch.current = { id: e.pointerId, x: e.clientX, y: e.clientY };
  };
  const onPointerUp = (e: PointerEvent) => {
    const t = touch.current;
    touch.current = null;
    if (!t || t.id !== e.pointerId) return;
    const dx = e.clientX - t.x;
    if (Math.abs(dx) > SWIPE_PX && Math.abs(dx) > Math.abs(e.clientY - t.y)) go(i + (dx < 0 ? 1 : -1));
  };

  const m = media[i];
  const play = onPlay && tilePlay(m, i, hasEmbed, provider);
  return (
    <div
      class="lc-link__carousel"
      role="group"
      aria-roledescription="carousel"
      aria-label={title || "Media"}
      tabIndex={0}
      ref={root}
      data-link-media=""
      data-link-carousel=""
      data-index={i}
      data-count={n}
      onKeyDown={onKeyDown}
    >
      <div class="lc-link__track" ref={track} onPointerDown={onPointerDown} onPointerUp={onPointerUp} onPointerCancel={() => (touch.current = null)} style={{ transform: `translateX(${-i * 100}%)` }}>
        {media.map((s, k) => {
          const a = s.w > 0 && s.h > 0 ? s.w / s.h : 0;
          const contain = aspect > 0 && a > 0 && Math.abs(Math.log(a / aspect)) > 0.18;
          return (
            <div
              key={k}
              class={`lc-link__slide${contain ? " is-contain" : ""}`}
              role="group"
              aria-roledescription="slide"
              aria-label={`${k + 1} of ${n}`}
              aria-hidden={k !== i}
              data-link-slide={k}
              data-kind={s.kind}
            >
              {/* Only the slide in view and its neighbours load. */}
              {Math.abs(k - i) <= 1 ? <Tile m={s} alt={k === 0 ? title : ""} eager /> : <div class="lc-link__cell lc-link__cell--blank"></div>}
            </div>
          );
        })}
      </div>
      {play && <PlayButton onPlay={() => onPlay(i)} label={`Play video ${i + 1}`} />}
      <button type="button" class="lc-link__nav lc-link__nav--prev" data-carousel-prev="" aria-label="Previous" title="Previous" disabled={i === 0} tabIndex={-1} onClick={() => step(i - 1)}>
        <span class="pb-icon pb-icon--chevron-left" aria-hidden="true"></span>
      </button>
      <button type="button" class="lc-link__nav lc-link__nav--next" data-carousel-next="" aria-label="Next" title="Next" disabled={i === n - 1} tabIndex={-1} onClick={() => step(i + 1)}>
        <span class="pb-icon pb-icon--chevron-right" aria-hidden="true"></span>
      </button>
      <span class="lc-link__count" aria-live="polite" data-carousel-count="">
        {i + 1} / {n}
      </span>
      <div class="lc-link__dots">
        {media.map((_, k) => (
          <button
            key={k}
            type="button"
            class="lc-link__dot"
            data-carousel-dot={k}
            aria-label={`Show ${k + 1} of ${n}`}
            aria-current={k === i ? "true" : undefined}
            tabIndex={-1}
            onClick={() => step(k)}
          ></button>
        ))}
      </div>
    </div>
  );
}
