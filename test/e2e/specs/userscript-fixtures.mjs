// Trimmed stand-ins for x.com and instagram.com pages, for userscript.spec.mjs. They are hand-built from the
// DOM shapes the userscript reads on the live sites (checked in a real browser in November 2026), not saved
// pages: only the attributes and nesting the script depends on, plus enough styling to look like a post in
// screenshots. The permalinks are the ones internal/unfurl/testdata/fixtures can unfurl offline.

export const X_POST = "https://x.com/NASA/status/2041707173428748594";
export const X_QUOTING = "https://x.com/SpaceX/status/2125342179216261600";
export const IG_POST = "https://www.instagram.com/p/DUtJS9QEt0z/";
export const IG_REEL = "https://www.instagram.com/reel/DLoomReel01/";

const page = (title, css, body, dark) => `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>${title}</title>
<style>
  * { box-sizing: border-box; }
  body { margin: 0; font: 15px/1.35 -apple-system, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; }
  ${css}
</style></head>
<body class="${dark ? "dark" : "light"}">${body}</body></html>`;

/* ---------- X ---------- */

const X_CSS = `
  body.light { background: rgb(255, 255, 255); color: rgb(15, 20, 25); }
  body.dark { background: rgb(0, 0, 0); color: rgb(231, 233, 234); }
  main { width: 600px; margin: 0 auto; border-left: 1px solid var(--line); border-right: 1px solid var(--line); }
  body.light { --line: rgb(239, 243, 244); --muted: rgb(83, 100, 113); }
  body.dark { --line: rgb(47, 51, 54); --muted: rgb(113, 118, 123); }
  article { display: flex; gap: 8px; padding: 12px 16px; border-bottom: 1px solid var(--line); position: relative; cursor: pointer; }
  .avatar { width: 40px; height: 40px; border-radius: 50%; flex: none; background: linear-gradient(135deg, rgb(11, 61, 145), rgb(252, 61, 33)); }
  .body { flex: 1; min-width: 0; }
  .hrow { display: flex; justify-content: space-between; align-items: center; position: relative; height: 20px; }
  .head { display: flex; gap: 4px; color: var(--muted); }
  .head b { color: inherit; }
  body.light .head b { color: rgb(15, 20, 25); } body.dark .head b { color: rgb(231, 233, 234); }
  .head a { color: inherit; text-decoration: none; }
  .tools { display: flex; gap: 12px; color: var(--muted); }
  .tools button { all: unset; width: 19px; height: 20px; display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
  .text { margin: 2px 0 12px; }
  .media { display: block; border-radius: 16px; overflow: hidden; border: 1px solid var(--line); position: relative; }
  .frame, .cell { position: relative; }
  .frame a, .cell a { display: block; height: 100%; }
  .media img { display: block; width: 100%; height: 100%; object-fit: cover; }
  .frame { height: 300px; }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: 2px; height: 290px; }
  .carousel { display: flex; gap: 6px; overflow-x: auto; border: 0; border-radius: 0; }
  .carousel .cell { flex: none; width: 412px; height: 290px; border-radius: 16px; overflow: hidden; }
  .vframe { position: relative; height: 290px; }
  [data-testid="videoPlayer"] { position: absolute; inset: 0; background: linear-gradient(160deg, rgb(20, 40, 80), rgb(5, 10, 20)); }
  .alt, .vctl { position: absolute; left: 12px; bottom: 12px; padding: 2px 6px; border-radius: 4px; background: rgba(0, 0, 0, 0.75); color: #fff; font: 700 13px/16px sans-serif; }
  .vctl { left: 0; right: 0; bottom: 0; border-radius: 0; padding: 8px 12px; font-weight: 400; }
  .quote { display: block; border: 1px solid var(--line); border-radius: 16px; padding: 12px; margin-bottom: 12px; }
  .quote .thumb { width: 100%; height: 120px; margin-top: 8px; border-radius: 12px; overflow: hidden; position: relative; }
  .quote .thumb img { display: block; width: 100%; height: 100%; object-fit: cover; }
  .bar { display: flex; justify-content: space-between; margin-top: 12px; height: 20px; color: var(--muted); font-size: 13px; position: relative; }
  .bar > div { display: flex; align-items: center; }
  .bar > .grow { flex: 1; }
  .bar button { all: unset; display: inline-flex; gap: 6px; align-items: center; cursor: pointer; }
  svg { width: 18px; height: 18px; fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; }
  .tools svg { stroke-width: 2.6; }
  .promo { color: var(--muted); font-size: 13px; }
`;

const icon = (d) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${d}"/></svg>`;
const ICONS = {
  reply: "M4 12a8 8 0 1 1 4 6.9L4 20l1.1-4A8 8 0 0 1 4 12z",
  retweet: "M7 7h10l-3-3M17 17H7l3 3M7 7v7M17 17v-7",
  like: "M12 20s-7-4.4-7-10a4 4 0 0 1 7-2.6A4 4 0 0 1 19 10c0 5.6-7 10-7 10z",
  views: "M5 20V10M10 20V4M15 20v-8M20 20v-5",
  bookmark: "M6 3h12v18l-6-4-6 4z",
  share: "M12 3v12M7 8l5-5 5 5M4 15v5h16v-5",
  grok: "M5 19L19 5M8 5h11v11",
  more: "M5 12h.01M12 12h.01M19 12h.01",
};
const act = (id, n) => `<div class="${n !== undefined ? "grow" : ""}"><button data-testid="${id}" type="button">${icon(ICONS[id])}${n !== undefined ? `<span>${n}</span>` : ""}</button></div>`;
// The timeline's action bar has six children (four counters, bookmark, share); the post page's has five.
const xBar = (views = true) =>
  `<div role="group" class="bar" aria-label="236 replies, 744 reposts, 5225 likes">${act("reply", "236")}${act("retweet", "744")}${act("like", "5.2K")}${views ? act("views", "27K") : ""}${act("bookmark")}${act("share")}</div>`;

// The header row: the author on the left, Grok and the ⋯ menu (data-testid=caret) on the right.
const xHead = (name, handle, id, when) =>
  `<div class="hrow"><div class="head" data-testid="User-Name"><b>${name}</b><span>@${handle}</span><span>·</span><a href="/${handle}/status/${id}" role="link"><time datetime="2026-04-08T15:00:00.000Z">${when}</time></a></div>
    <div class="tools"><button type="button" aria-label="Grok actions">${icon(ICONS.grok)}</button><button type="button" data-testid="caret" aria-label="More">${icon(ICONS.more)}</button></div></div>`;

const xArticle = ({ name, handle, id, when, text, media = "", quote = "", tabindex = "0", views = true }) => `
<article data-testid="tweet" tabindex="${tabindex}" data-fixture="${handle}-${id}">
  <div class="avatar"></div>
  <div class="body">
    ${xHead(name, handle, id, when)}
    <div class="text" data-testid="tweetText">${text}</div>
    ${quote}${media}
    ${xBar(views)}
  </div>
</article>`;

const IMG = `<img alt="" src="https://pbs.twimg.com/media/loom-fixture.png">`;
const photoLink = (handle, id, n) => `<a href="/${handle}/status/${id}/photo/${n}" role="link"><div data-testid="tweetPhoto">${IMG}</div></a>`;
// One photo: the link sits in a positioned frame, with X's ALT badge bottom-left.
const xPhoto = (handle, id) => `<div class="media"><div class="frame">${photoLink(handle, id, 1)}<span class="alt">ALT</span></div></div>`;
const xGrid = (handle, id) => `<div class="media grid">${[1, 2, 3, 4].map((n) => `<div class="cell">${photoLink(handle, id, n)}</div>`).join("")}</div>`;
// Several photos in a sideways scroller wider than the post, as X shows some multi-photo posts.
const xCarousel = (handle, id) => `<div class="media carousel">${[1, 2, 3].map((n) => `<div class="cell">${photoLink(handle, id, n)}</div>`).join("")}</div>`;
const xVideo = `<div class="media"><div class="vframe"><div data-testid="videoPlayer"><div class="vctl">▶ 0:51</div></div></div></div>`;

// A quote card: the quoted post's time has no anchor and sits inside role=link, and its photo is not the post's.
const xQuote = `<div class="quote" role="link" tabindex="0"><div class="head" data-testid="User-Name"><b>NASA</b><span>@NASA</span><span>·</span><time datetime="2026-04-08T15:00:00.000Z">Apr 8</time></div>
  <div class="text">A new image of the Moon from orbit.</div><div class="thumb"><div data-testid="tweetPhoto">${IMG}</div></div></div>`;

export const X_IDS = { photo: "2041707173428748594", grid: "2041707173428748600", carousel: "2041707173428748601", video: "2041707173428748602", text: "2041707173428748603" };

export function xTimeline({ dark = false } = {}) {
  return page(
    "Home / X",
    X_CSS,
    `<main>
  ${xArticle({ name: "NASA", handle: "NASA", id: X_IDS.photo, when: "Apr 8", text: "Earthrise, again. Our crew looked back on the way home.", media: xPhoto("NASA", X_IDS.photo) })}
  ${xArticle({ name: "SpaceX", handle: "SpaceX", id: "2125342179216261600", when: "Nov 20", text: "Four views from the latest flight.", quote: xQuote })}
  ${xArticle({ name: "NASA", handle: "NASA", id: X_IDS.grid, when: "Apr 7", text: "Four photos from the flyby.", media: xGrid("NASA", X_IDS.grid) })}
  ${xArticle({ name: "NASA", handle: "NASA", id: X_IDS.carousel, when: "Apr 6", text: "Three more, to scroll through.", media: xCarousel("NASA", X_IDS.carousel) })}
  ${xArticle({ name: "NASA", handle: "NASA", id: X_IDS.video, when: "Apr 5", text: "Launch, from the pad camera.", media: xVideo })}
  ${xArticle({ name: "NASA", handle: "NASA", id: X_IDS.text, when: "Apr 4", text: "Go for launch." })}
  <article data-testid="tweet" tabindex="0" data-fixture="ad"><div class="avatar"></div><div class="body"><div class="hrow"><div class="head" data-testid="User-Name"><b>Advertiser</b><span class="promo">Ad</span></div></div>
    <div class="text">A promoted post: no time link, so no pill.</div>${xBar()}</div></article>
</main>`,
    dark,
  );
}

export function xDetail({ dark = false } = {}) {
  return page(
    "NASA on X",
    X_CSS,
    `<main>
  ${xArticle({ name: "NASA", handle: "NASA", id: X_IDS.photo, when: "3:00 PM · Apr 8, 2026", text: "Earthrise, again. Our crew looked back on the way home.", media: xPhoto("NASA", X_IDS.photo), tabindex: "-1", views: false })}
  ${xArticle({ name: "A reader", handle: "reader", id: "2041707999999999999", when: "Apr 8", text: "A reply in the thread under it." })}
</main>`,
    dark,
  );
}

/* ---------- Instagram ---------- */

const IG_CSS = `
  body.light { background: rgb(255, 255, 255); color: rgb(0, 0, 0); --line: rgb(219, 219, 219); --muted: rgb(115, 115, 115); }
  body.dark { background: rgb(0, 0, 0); color: rgb(245, 245, 245); --line: rgb(38, 38, 38); --muted: rgb(168, 168, 168); }
  main { width: 470px; margin: 24px auto; }
  article { border-bottom: 1px solid var(--line); padding-bottom: 12px; margin-bottom: 16px; }
  header { display: flex; gap: 10px; align-items: center; padding: 8px 0; font-size: 14px; }
  header a { color: inherit; text-decoration: none; font-weight: 600; }
  header time { color: var(--muted); }
  .ring { width: 32px; height: 32px; border-radius: 50%; background: conic-gradient(rgb(254, 218, 117), rgb(214, 41, 118), rgb(79, 91, 213), rgb(254, 218, 117)); }
  .photo img { display: block; width: 100%; border-radius: 4px; }
  section { display: flex; justify-content: space-between; align-items: center; height: 40px; }
  section .row { display: flex; align-items: center; }
  [role=button] { display: inline-flex; padding: 8px; cursor: pointer; }
  section svg { width: 24px; height: 24px; fill: none; stroke: currentColor; stroke-width: 1.8; }
  .likes { font-size: 14px; font-weight: 600; } .likes a { color: inherit; text-decoration: none; }
  .grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 4px; width: 935px; margin: 24px auto; }
  .tile { position: relative; aspect-ratio: 3 / 4; overflow: hidden; }
  .tile a, .tile img { display: block; width: 100%; height: 100%; object-fit: cover; }
  [role=dialog] { position: fixed; inset: 40px; display: flex; align-items: center; justify-content: center; background: rgba(0, 0, 0, 0.65); }
  [role=dialog] article { display: flex; width: 860px; border: 0; margin: 0; padding: 0; }
  body.light [role=dialog] article { background: rgb(255, 255, 255); } body.dark [role=dialog] article { background: rgb(0, 0, 0); }
  [role=dialog] .photo { width: 520px; } [role=dialog] .side { flex: 1; padding: 0 12px; display: flex; flex-direction: column; }
  [role=dialog] .comments { flex: 1; font-size: 14px; }
  [role=dialog] .comments a { color: var(--muted); font-size: 12px; }
`;

const IG_ICONS = { like: ICONS.like, comment: ICONS.reply, repost: ICONS.retweet, share: "M3 11l18-8-8 18-2-8z", save: ICONS.bookmark };
const igBtn = (k) => `<div role="button" tabindex="0" aria-label="${k}"><svg viewBox="0 0 24 24" aria-label="${k}" role="img"><path d="${IG_ICONS[k]}"/></svg></div>`;
// The feed's action section is [buttons, save]; the modal's is flat.
const igFeedSection = `<section><div class="row">${["like", "comment", "repost", "share"].map(igBtn).join("")}</div><div>${igBtn("save")}</div></section>`;
const igFlatSection = `<section>${["like", "comment", "repost", "share", "save"].map(igBtn).join("")}</section>`;
const photo = (src) => `<div class="photo"><img alt="" src="${src}"></div>`;

export function igFeed({ dark = false } = {}) {
  return page(
    "Instagram",
    IG_CSS,
    `<main>
  <article data-fixture="post">
    <header><span class="ring"></span><a href="/nasa/">nasa</a><span>•</span><a href="/p/DUtJS9QEt0z/"><time datetime="2026-02-10T12:00:00.000Z">1w</time></a></header>
    ${photo("https://scontent.cdninstagram.com/v/loom-fixture.png")}
    ${igFeedSection}
    <div class="likes"><a href="/p/DUtJS9QEt0z/liked_by/">756K likes</a></div>
  </article>
  <article data-fixture="reel">
    <header><span class="ring"></span><a href="/nasa/">nasa</a><span>•</span><a href="/reel/DLoomReel01/"><time datetime="2026-02-09T12:00:00.000Z">2w</time></a></header>
    ${photo("https://scontent.cdninstagram.com/v/loom-fixture.png")}
    ${igFeedSection}
  </article>
  <article data-fixture="ad">
    <header><span class="ring"></span><a href="https://shop.example/?utm=1">shop</a><span>Sponsored</span></header>
    ${igFeedSection}
  </article>
</main>`,
    dark,
  );
}

// A profile grid (tile links carry the username, as on a profile), with the post modal open over it when
// `open`, as at /p/{code}/ after clicking a tile. Comment permalinks inside the modal are /p/{code}/c/{id}/.
export function igProfile({ dark = false, open = false } = {}) {
  const tile = (href) => `<div class="tile"><a href="${href}" role="link"><img alt="" src="https://scontent.cdninstagram.com/v/loom-fixture.png"></a></div>`;
  return page(
    "Instagram",
    IG_CSS,
    `<div class="grid">${tile("/nasa/p/DUtJS9QEt0z/")}${tile("/nasa/reel/DLoomReel01/")}${tile("/nasa/p/DLoomSide6x/")}</div>
${open ? `<div role="dialog" aria-modal="true">
  <article data-fixture="modal">
    ${photo("https://scontent.cdninstagram.com/v/loom-fixture.png")}
    <div class="side">
      <header><span class="ring"></span><a href="/nasa/">nasa</a><time datetime="2026-02-10T12:00:00.000Z"></time></header>
      <div class="comments">
        <p>Crew-12 is go for launch. <a href="/p/DUtJS9QEt0z/c/18118082573031329/"><time datetime="2026-02-11T12:00:00.000Z">1w</time></a></p>
        <p>What a view. <a href="/p/DUtJS9QEt0z/c/18134079103820021/"><time datetime="2026-02-11T13:00:00.000Z">1w</time></a></p>
      </div>
      ${igFlatSection}
      <div class="likes">756K likes</div>
      <a href="/nasa/p/DUtJS9QEt0z/"><time datetime="2026-02-10T12:00:00.000Z">February 10</time></a>
    </div>
  </article>
</div>` : ""}`,
    dark,
  );
}

// The standalone post page (/p/{code}/): the post is an article in main, not in a dialog.
export function igPostPage({ dark = false } = {}) {
  return page(
    "Instagram",
    IG_CSS,
    `<main><article data-fixture="page">
  <header><span class="ring"></span><a href="/nasa/">nasa</a></header>
  ${photo("https://scontent.cdninstagram.com/v/loom-fixture.png")}
  ${igFlatSection}
  <a href="/p/DUtJS9QEt0z/"><time datetime="2026-02-10T12:00:00.000Z">February 10</time></a>
</article></main>`,
    dark,
  );
}
