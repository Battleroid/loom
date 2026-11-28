import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { h, render } from "preact";
import { act } from "preact/test-utils";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { getNodeDef, type NodeProps } from "../src/nodes/registry.ts";
import "../src/nodes/link.tsx";
import { clearUnfurlCache, requestUnfurl, validUnfurl } from "../src/embeds/api.ts";
import { effectiveShow, newLinkShow, resetLinkDefaults } from "../src/embeds/defaults.ts";
import { boardSettings } from "../src/ui/registry.ts";
import { fakeRoot, type FakeEl } from "./fakedom.ts";

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const IG = "https://www.instagram.com/p/DLoomSide6x/";
const X = "https://x.com/SpaceX/status/2125342179216261600";

const img = (i: number) => ({ kind: "image", url: `/u/img${String(i).padStart(13, "0")}`, poster: "", w: 1080, h: 1080 });

function preview(id: string, url: string, provider: string, media: unknown[]) {
  return {
    id,
    url,
    provider,
    title: "nasa on Instagram",
    author: "nasa",
    authorUrl: "https://www.instagram.com/nasa/",
    description: "",
    siteName: provider === "x" ? "X" : "Instagram",
    text: "Six frames from the pad",
    media,
    thumb: "/u/img0000000000000",
    icon: "",
    embed: { kind: "iframe", src: provider === "x" ? "https://platform.twitter.com/embed/Tweet.html?id=1" : "https://www.instagram.com/p/DLoomSide6x/embed/", aspect: 0, height: 0 },
  };
}

async function setup(p: ReturnType<typeof preview>, data: Record<string, unknown>, size = { w: 340, h: 460 }) {
  clearUnfurlCache();
  globalThis.fetch = (async () => new Response(JSON.stringify(p), { status: 200, headers: { "Content-Type": "application/json" } })) as typeof fetch;
  const store = new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
  const u = await requestUnfurl("board1", p.url);
  const id = store.addNode({ type: "link", x: 0, y: 0, ...size, z: 1, rot: 0, locked: false, style: {}, by: "u1", at: 1, data: { url: p.url, unfurlId: u!.id, ...data } })!;
  const root = fakeRoot();
  // The X player reads the page theme.
  const html = (globalThis.document as unknown as { documentElement: { dataset?: object } }).documentElement;
  html.dataset ??= {};
  const ctx = { store, selected: true } as unknown as NodeProps["ctx"];
  const draw = () => act(() => render(h(getNodeDef("link").Component, { rec: store.records.get(id)!, ctx, lod: "full" }), root as unknown as Element));
  draw();
  return { store, id, root, draw };
}

const cls = (e: FakeEl) => String(e.getAttribute("class") ?? e.className ?? "");
const byClass = (root: FakeEl, c: string) => root.findAll((e) => cls(e).split(/\s+/).includes(c));
const click = (e: FakeEl) => act(() => e.dispatch("click"));
const key = (e: FakeEl, k: string) =>
  act(() => {
    for (const fn of e.listeners.get("keydown") ?? []) fn.call(e, { type: "keydown", key: k, target: e, currentTarget: e, preventDefault() {}, stopPropagation() {} });
  });

test("post layout: six pictures make a 2 x 2 grid with +2, clean of play buttons, and a live tag", async () => {
  const { root } = await setup(preview("unfurl0000000g01", IG, "instagram", [1, 2, 3, 4, 5, 6].map(img)), { show: "post" });
  const grid = byClass(root, "lc-link__grid")[0]!;
  assert.match(cls(grid), /lc-link__grid--4/);
  assert.equal(grid.getAttribute("data-count"), "6");
  assert.equal(root.query("[data-link-tile]").length, 4);
  assert.equal(root.query("img").length, 4);
  assert.equal(root.query("[data-link-more]")[0]!.textContent, "+2");
  assert.equal(root.query("[data-link-play]").length, 0, "pictures carry no play button");

  // The live tag swaps in the provider's player; its bar's close button brings the card back.
  const live = root.query("[data-link-live]");
  assert.equal(live.length, 1);
  assert.match(cls(live[0]!), /pb-pill/);
  click(live[0]!);
  assert.equal(root.query("iframe").length, 1);
  assert.equal(root.query("[data-link-live]").length, 0);
  click(byClass(root, "lc-link__close")[0]!);
  assert.equal(root.query("iframe").length, 0);
  assert.equal(root.query("[data-link-live]").length, 1);
});

test("grids of 2 and 3, and only video tiles get a play button", async () => {
  const video = { kind: "video", url: "/u/vid0000000000001", poster: "/u/pst0000000000001", w: 1080, h: 1440 };
  const posterOnly = { kind: "video", url: "", poster: "/u/pst0000000000002", w: 1080, h: 1440 };
  let r = await setup(preview("unfurl0000000g02", X, "x", [img(1), img(2)]), { show: "post" });
  assert.match(cls(byClass(r.root, "lc-link__grid")[0]!), /lc-link__grid--2/);
  assert.equal(r.root.query("[data-link-more]").length, 0);

  r = await setup(preview("unfurl0000000g03", X, "x", [video, img(2), posterOnly]), { show: "post" });
  assert.match(cls(byClass(r.root, "lc-link__grid")[0]!), /lc-link__grid--3/);
  const plays = r.root.query("[data-link-play]");
  assert.equal(plays.length, 2, "the mp4 and the poster-only video");
  // A re-hosted mp4 plays in place...
  click(plays[0]!);
  const v = r.root.query("video");
  assert.equal(v.length, 1);
  assert.equal(v[0]!.src ?? v[0]!.getAttribute("src"), "/u/vid0000000000001");
  assert.equal(r.root.query("iframe").length, 0);
  click(byClass(r.root, "lc-link__close")[0]!);
  // ...a video loom did not re-host opens the live embed.
  click(r.root.query("[data-link-play]")[1]!);
  assert.equal(r.root.query("video").length, 0);
  assert.equal(r.root.query("iframe").length, 1);
});

test("media layout: several pictures make a carousel with arrows, dots and keys", async () => {
  const { root } = await setup(preview("unfurl0000000g04", IG, "instagram", [1, 2, 3, 4, 5, 6].map(img)), { show: "media" }, { w: 340, h: 340 });
  const car = () => root.query("[data-link-carousel]")[0]!;
  assert.equal(car().getAttribute("data-count"), "6");
  assert.equal(car().getAttribute("aria-roledescription"), "carousel");
  assert.equal(car().getAttribute("data-index"), "0");
  assert.equal(root.query("[data-link-slide]").length, 6);
  assert.equal(root.query("img").length, 2, "only the slide in view and its neighbour load");
  assert.equal(root.query("[data-carousel-dot]").length, 6);
  assert.equal(root.query("[data-link-play]").length, 0);
  assert.equal(root.query("[data-link-live]").length, 1);

  click(root.query("[data-carousel-next]")[0]!);
  assert.equal(car().getAttribute("data-index"), "1");
  assert.equal(root.query("[data-carousel-count]")[0]!.textContent, "2 / 6");
  key(car(), "ArrowRight");
  assert.equal(car().getAttribute("data-index"), "2");
  key(car(), "End");
  assert.equal(car().getAttribute("data-index"), "5");
  key(car(), "ArrowRight");
  assert.equal(car().getAttribute("data-index"), "5", "stops at the last");
  click(root.query("[data-carousel-dot]")[1]!);
  assert.equal(car().getAttribute("data-index"), "1");
  assert.equal(root.query("[data-carousel-dot]")[1]!.getAttribute("aria-current"), "true");
  key(car(), "Home");
  assert.equal(car().getAttribute("data-index"), "0");
  const prev = root.query("[data-carousel-prev]")[0]!;
  assert.ok(prev.hasAttribute("disabled") || prev.disabled === true);
});

test("defaults: board, then personal, then post; old nodes follow the board", async () => {
  resetLinkDefaults();
  const store = new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
  assert.equal(newLinkShow(store), "post");
  resetLinkDefaults("media");
  assert.equal(newLinkShow(store), "media", "the personal default when the board has none");
  store.setMeta("linkShow", "post");
  assert.equal(newLinkShow(store), "post", "the board's default wins");
  assert.equal(effectiveShow(undefined, store), "post");
  assert.equal(effectiveShow("media", store), "media", "a node's own choice wins");

  // The Board menu's group sets and clears meta.linkShow.
  const def = boardSettings.get().find((s) => s.id === "link-show")!;
  assert.deepEqual(
    def.options.map((o) => o.id),
    ["post", "media", "personal"],
  );
  def.set(store, "media");
  assert.equal(store.getMeta("linkShow"), "media");
  assert.equal(def.get(store), "media");
  def.set(store, "personal");
  assert.equal(store.getMeta("linkShow"), undefined);
  assert.equal(def.get(store), "personal");
  resetLinkDefaults();

  // A node without show renders with the board default, and the menu shows that choice.
  const r = await setup(preview("unfurl0000000g05", IG, "instagram", [img(1), img(2)]), {});
  assert.equal(r.root.query("[data-link-carousel]").length, 0);
  r.store.setMeta("linkShow", "media");
  r.draw();
  assert.equal(r.root.query("[data-link-carousel]").length, 1);
  const acts = getNodeDef("link").actions!(r.store.records.get(r.id)!, r.store);
  assert.equal(acts.find((a) => a.id === "show-media")!.checked, true);
});

test("previews: up to 10 media, and a video without a file needs a poster", () => {
  const many = validUnfurl(preview("x1", IG, "instagram", Array.from({ length: 14 }, (_, i) => img(i))))!;
  assert.equal(many.media.length, 10);
  const v = validUnfurl(
    preview("x2", X, "x", [
      { kind: "video", url: "", poster: "/u/pst0000000000001", w: 1, h: 1 },
      { kind: "video", url: "", poster: "", w: 1, h: 1 },
      { kind: "video", url: "", poster: "https://evil.example/p.jpg", w: 1, h: 1 },
      { kind: "image", url: "", poster: "/u/pst0000000000001", w: 1, h: 1 },
    ]),
  )!;
  assert.equal(v.media.length, 1);
  assert.equal(v.media[0]!.url, "");
});
