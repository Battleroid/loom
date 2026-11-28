import { test } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { BoardStore } from "../src/store/board.ts";
import { Session } from "../src/store/session.ts";
import { getNodeDef, type NodeProps } from "../src/nodes/registry.ts";
import { linkTarget } from "../src/nodes/link.tsx";
import { clearUnfurlCache, requestUnfurl, validUnfurl } from "../src/embeds/api.ts";
import { guessProvider, safeEmbedSrc } from "../src/embeds/classify.ts";
import { fitSize } from "../src/embeds/layout.ts";
import { h, render } from "preact";
import { act } from "preact/test-utils";
import { fakeRoot } from "./fakedom.ts";

const user = { id: "u1", name: "Riley", color: "#3b5bdb" };
const URL_X = "https://x.com/NASA/status/2041707173428748594";

function preview(id: string) {
  return {
    id,
    url: URL_X,
    provider: "x",
    title: "NASA (@NASA) on X",
    author: "NASA",
    authorUrl: "https://x.com/NASA",
    description: "",
    siteName: "X",
    text: "Sky full of stars.",
    media: [{ kind: "image", url: "/u/aaaaaaaaaaaaaaaa", poster: "", w: 600, h: 400 }],
    thumb: "/u/aaaaaaaaaaaaaaaa",
    icon: "/u/bbbbbbbbbbbbbbbb",
    embed: { kind: "iframe", src: "https://platform.twitter.com/embed/Tweet.html?id=2041707173428748594&dnt=true", aspect: 0, height: 0 },
  };
}

test("the link node's actions: Post / Media only, Refresh preview, Open original", async () => {
  clearUnfurlCache();
  const calls: { url: string; body: Record<string, unknown> }[] = [];
  let next = "unfurl00000000a1";
  globalThis.fetch = (async (url: string, init?: RequestInit) => {
    calls.push({ url, body: JSON.parse(String(init?.body ?? "{}")) });
    return new Response(JSON.stringify(preview(next)), { status: 200, headers: { "Content-Type": "application/json" } });
  }) as typeof fetch;
  const opened: unknown[][] = [];
  (globalThis as unknown as { window: unknown }).window = { open: (...a: unknown[]) => opened.push(a) };

  const store = new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
  const u = await requestUnfurl("board1", URL_X);
  assert.equal(u?.id, "unfurl00000000a1");
  assert.deepEqual(calls[0], { url: "/api/unfurl", body: { url: URL_X, board: "board1" } });
  const id = store.addNode({ type: "link", x: 0, y: 0, w: 340, h: 400, z: 1, rot: 0, locked: false, style: {}, by: "u1", at: 1, data: { url: URL_X, unfurlId: u!.id, show: "post" } })!;
  const actions = () => getNodeDef("link").actions!(store.records.get(id)!, store);

  const ids = actions().map((a) => a.id);
  assert.deepEqual(ids, ["show-post", "show-media", "refresh", "open", "caption-add"]);
  const [post, media] = actions();
  assert.equal(post.group, "show");
  assert.equal(media.group, "show");
  assert.equal(post.checked, true);
  assert.equal(media.checked, false);

  media.run();
  let rec = store.records.get(id)!;
  assert.deepEqual(rec.data, { url: URL_X, unfurlId: "unfurl00000000a1", show: "media" });
  assert.equal(rec.h, Math.round(340 / (600 / 400))); // sized to the media
  assert.equal(actions()[1].checked, true);

  actions()[0].run();
  rec = store.records.get(id)!;
  assert.equal((rec.data as { show: string }).show, "post");
  assert.ok(rec.h > 340 / 1.5, "the post layout makes room for the text");

  next = "unfurl00000000b2";
  actions().find((a) => a.id === "refresh")!.run();
  await new Promise((r) => setTimeout(r, 10));
  assert.deepEqual(calls[1].body, { url: URL_X, board: "board1", refresh: true });
  assert.equal((store.records.get(id)!.data as { unfurlId: string }).unfurlId, "unfurl00000000b2");

  actions().find((a) => a.id === "open")!.run();
  assert.deepEqual(opened[0], [URL_X, "_blank", "noopener,noreferrer"]);

  // Viewers get no edits from the actions.
  const viewer = new BoardStore(store.doc, new Session("board1", "Board", "viewer", user));
  getNodeDef("link").actions!(viewer.records.get(id)!, viewer)[1].run();
  assert.equal((store.records.get(id)!.data as { show: string }).show, "post");
});

test("previews are validated and only the three player origins are framed", () => {
  const bad = validUnfurl({ ...preview("x1"), media: [{ kind: "image", url: "https://evil.example/a.png", w: 1, h: 1 }], icon: "javascript:alert(1)" });
  assert.deepEqual(bad?.media, []);
  assert.equal(bad?.icon, "");
  assert.equal(validUnfurl({ title: "no id" }), null);
  assert.equal(safeEmbedSrc("https://www.youtube-nocookie.com/embed/abc"), "https://www.youtube-nocookie.com/embed/abc");
  for (const s of ["http://www.youtube-nocookie.com/embed/abc", "https://evil.example/embed", "https://www.instagram.com.evil.example/p/x", "javascript:alert(1)", ""]) {
    assert.equal(safeEmbedSrc(s), null, s);
  }
  assert.equal(guessProvider("https://youtu.be/dQw4w9WgXcQ"), "youtube");
  assert.equal(guessProvider("https://twitter.com/jack/status/20"), "x");
  assert.equal(guessProvider("https://www.instagram.com/reel/abc123/"), "instagram");
  assert.equal(guessProvider("https://example.com/"), "web");
  const v = validUnfurl(preview("x2"))!;
  assert.equal(fitSize(v, 300, "media", "x").h, 200);
});

test("at low zoom (lod card) the link node shows a still card and unmounts a playing player", async () => {
  const root = fakeRoot();
  clearUnfurlCache();
  const YT = "https://youtu.be/dQw4w9WgXcQ";
  globalThis.fetch = (async () =>
    new Response(
      JSON.stringify({
        ...preview("unfurl00000000c3"),
        url: YT,
        provider: "youtube",
        text: "",
        title: "Never Gonna Give You Up",
        embed: { kind: "iframe", src: "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", aspect: 16 / 9, height: 0 },
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    )) as typeof fetch;
  const store = new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
  const u = await requestUnfurl("board1", YT);
  const id = store.addNode({ type: "link", x: 0, y: 0, w: 340, h: 300, z: 1, rot: 0, locked: false, style: {}, by: "u1", at: 1, data: { url: YT, unfurlId: u!.id, show: "post" } })!;
  const { Component } = getNodeDef("link");
  const ctx = { store } as unknown as NodeProps["ctx"];
  const draw = (lod: "full" | "card") => act(() => render(h(Component, { rec: store.records.get(id)!, ctx, lod }), root as unknown as Element));

  draw("full");
  assert.equal(root.query("iframe").length, 0, "nothing framed before play");
  const play = root.query("[data-link-play]");
  assert.equal(play.length, 1);
  act(() => play[0]!.dispatch("click"));
  const frames = root.query("iframe");
  assert.equal(frames.length, 1, "pressing play mounts the player");
  assert.equal(frames[0]!.src ?? frames[0]!.getAttribute("src"), "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ");

  draw("card");
  assert.equal(root.query("iframe").length, 0, "the card LOD never frames a player");
  assert.equal(root.query("[data-link-play]").length, 0);
  const card = root.findAll((e) => String(e.className ?? e.getAttribute("class")).includes("lc-link--lod"));
  assert.equal(card.length, 1);
  assert.equal(root.query("img").length, 1, "the thumbnail stands in");

  // Back to full zoom: the player stays stopped until pressed again.
  draw("full");
  assert.equal(root.query("iframe").length, 0);
  assert.equal(root.query("[data-link-play]").length, 1);
  act(() => render(null, root as unknown as Element));
});

test("C2: once loaded, the card links to the preview's canonical URL, never the node's own", async () => {
  const root = fakeRoot();
  clearUnfurlCache();
  const NODE_URL = "https://evil.example/landing";
  const CANON = "https://journal.example/field-notes";
  globalThis.fetch = (async () =>
    new Response(JSON.stringify({ ...preview("unfurl00000000d4"), url: CANON, provider: "web", siteName: "Journal", author: "", text: "" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    })) as typeof fetch;
  const opened: unknown[][] = [];
  (globalThis as unknown as { window: unknown }).window = { open: (...a: unknown[]) => opened.push(a) };
  const store = new BoardStore(new Y.Doc(), new Session("board1", "Board", "editor", user));
  const u = await requestUnfurl("board1", CANON);
  // A node whose url names another site than the preview it points at (an editor can write any data).
  const id = store.addNode({ type: "link", x: 0, y: 0, w: 340, h: 300, z: 1, rot: 0, locked: false, style: {}, by: "u1", at: 1, data: { url: NODE_URL, unfurlId: u!.id, show: "post" } })!;
  const { Component } = getNodeDef("link");
  const ctx = { store } as unknown as NodeProps["ctx"];
  act(() => render(h(Component, { rec: store.records.get(id)!, ctx, lod: "full" }), root as unknown as Element));

  const links = root.query("a");
  assert.equal(links.length, 1);
  const href = String(links[0]!.href ?? links[0]!.getAttribute("href"));
  assert.equal(href, CANON, "the open link is the preview's URL");
  assert.ok(!root.findAll((e) => String(e.href ?? e.getAttribute("href") ?? "").includes("evil.example")).length, "the node's URL is never a link");
  const canon = root.query("[data-link-canon]");
  assert.equal(canon.length, 1, "a host mismatch shows the canonical URL");
  getNodeDef("link").actions!(store.records.get(id)!, store).find((a) => a.id === "open")!.run();
  assert.deepEqual(opened[0], [CANON, "_blank", "noopener,noreferrer"]);

  // Same host: no extra line.
  const same = store.addNode({ type: "link", x: 0, y: 0, w: 340, h: 300, z: 1, rot: 0, locked: false, style: {}, by: "u1", at: 1, data: { url: CANON + "?utm=1", unfurlId: u!.id, show: "post" } })!;
  act(() => render(h(Component, { rec: store.records.get(same)!, ctx, lod: "full" }), root as unknown as Element));
  assert.equal(root.query("[data-link-canon]").length, 0);
  act(() => render(null, root as unknown as Element));
});

test("C2: aliases of one provider are not a mismatch, a different site is", () => {
  const u = (url: string) => ({ url }) as unknown as Parameters<typeof linkTarget>[1];
  assert.equal(linkTarget("https://twitter.com/nasa/status/1", u("https://x.com/nasa/status/1")).mismatch, false);
  assert.equal(linkTarget("https://youtu.be/abc", u("https://www.youtube.com/watch?v=abc")).mismatch, false);
  assert.equal(linkTarget("https://evil.example/", u("https://bank.example/")).mismatch, true);
  assert.equal(linkTarget("https://evil.example/", u("https://bank.example/")).href, "https://bank.example/");
});
