// The userscript (internal/userscript, docs/userscript.md), run the way a userscript manager runs it: the
// script loom serves at /userscript/loom.user.js is injected into stand-ins for x.com and instagram.com
// (userscript-fixtures.mjs, served by page.route at the real origins, so nothing reaches the network) with
// small GM_* shims. The first tests answer the shim's requests with canned statuses; the last one sends them
// to this stack's loom with a real API key and checks the item lands in the library. It skips itself until
// the API keys (POST /api/me/keys) and library (/api/library/items) routes exist.
import { mkdirSync } from "node:fs";
import { test, expect, login } from "../helpers.mjs";
import { landscapePng } from "./media-fixtures.mjs";
import { X_POST, X_QUOTING, IG_POST, IG_REEL, xTimeline, xDetail, igFeed, igProfile, igPostPage } from "./userscript-fixtures.mjs";

const FAKE_KEY = "loom_" + "f".repeat(43);
const IMAGE = landscapePng(640, 400);
const SQUARE = landscapePng(480, 480);

// Serves the fixture pages and their images at the sites' real origins; anything else off this stack is
// refused, so a stray request fails instead of leaving the container.
async function serveSites(page, pages) {
  const base = new URL(test.info().project.use.baseURL);
  await page.route("**/*", (route) => {
    const u = new URL(route.request().url());
    if (u.origin === base.origin) return route.fallback();
    if (u.hostname === "pbs.twimg.com") return route.fulfill({ contentType: "image/png", body: IMAGE });
    if (u.hostname === "scontent.cdninstagram.com") return route.fulfill({ contentType: "image/png", body: SQUARE });
    const html = pages[u.origin + u.pathname];
    if (html && route.request().resourceType() === "document") return route.fulfill({ contentType: "text/html; charset=utf-8", body: html });
    return route.abort();
  });
}

// Installs GM_* shims, then the served script. `fake` is a status for every request (or "offline"); null sends
// them to loom through `api`, a cookie-free request context, as GM_xmlhttpRequest with anonymous: true does.
async function install(page, script, { key = FAKE_KEY, fake = 201 } = {}) {
  await page.evaluate(
    ({ key, fake }) => {
      const store = key ? { loomKey: key } : {};
      const loom = (window.__loom = { calls: [], menu: {}, notes: [], fake, store });
      window.GM_getValue = (k, d) => (k in store ? store[k] : d);
      window.GM_setValue = (k, v) => { store[k] = v; };
      window.GM_registerMenuCommand = (name, fn) => { loom.menu[name] = fn; };
      window.GM_notification = (o) => loom.notes.push(o.text);
      window.GM_openInTab = (url) => { loom.opened = url; };
      window.GM_xmlhttpRequest = (o) => {
        loom.calls.push({ method: o.method, url: o.url, headers: o.headers, data: o.data ?? null, anonymous: o.anonymous });
        const f = loom.fake;
        if (f === "offline") return void setTimeout(() => o.onerror({}), 30);
        if (typeof f === "number") {
          const body = f >= 400 ? JSON.stringify({ error: "Canned error." }) : JSON.stringify({ id: "fake" });
          return void setTimeout(() => o.onload({ status: f, responseText: body }), 150);
        }
        window.__loomFetch({ method: o.method, url: o.url, headers: o.headers, data: o.data ?? null, anonymous: o.anonymous === true }).then(
          (r) => o.onload(r),
          () => o.onerror({}),
        );
      };
    },
    { key, fake },
  );
  await page.addScriptTag({ content: script });
}

async function bridge(page, api) {
  await page.exposeFunction("__loomFetch", async (o) => {
    if (!o.anonymous) throw new Error("GM_xmlhttpRequest without anonymous: true would carry cookies");
    const res = await api.fetch(o.url, { method: o.method, headers: o.headers, data: o.data ?? undefined });
    return { status: res.status(), responseText: await res.text() };
  });
}

async function servedScript(request) {
  const res = await request.get("/userscript/loom.user.js");
  expect(res.status()).toBe(200);
  expect(res.headers()["content-type"]).toBe("text/javascript; charset=utf-8");
  expect(res.headers()["content-disposition"]).toMatch(/^inline/);
  return res.text();
}

const calls = (page) => page.evaluate(() => window.__loom.calls);
const pillOf = (post) => post.locator(".loom-pill");
const rects = (bar) => bar.evaluate((el) => [...el.children].filter((c) => !c.classList.contains("loom-pill")).map((c) => c.getBoundingClientRect().toJSON()));

test("the served script names this instance", async ({ request }) => {
  const script = await servedScript(request);
  const base = test.info().project.use.baseURL;
  const host = new URL(base).hostname;
  expect(script).toContain(`// @namespace    ${base}\n`);
  expect(script).toContain(`// @connect      ${host}\n`);
  expect(script).toContain(`// @downloadURL  ${base}/userscript/loom.user.js\n`);
  expect(script).toMatch(/\n\/\/ @version +(\d+\.\d+\.\d+\S*|0\.0\.0\.\d{14})\n/);
  expect(script).toContain(`const LOOM = ${JSON.stringify(base)};`);
});

test("X: a quiet pill on hover sends the post's own permalink", async ({ page, request }) => {
  const script = await servedScript(request);
  const base = test.info().project.use.baseURL;
  await serveSites(page, { "https://x.com/home": xTimeline() });
  await page.goto("https://x.com/home");
  // X opens the post when a click inside an article reaches it.
  await page.evaluate(() => document.querySelectorAll("article").forEach((a) => a.addEventListener("click", () => (window.__opened = (window.__opened || 0) + 1))));
  const post = page.locator('article[data-fixture="NASA-2041707173428748594"]');
  const bar = post.locator('[role="group"]');
  const before = await rects(bar);
  await install(page, script);

  const pill = pillOf(post);
  await expect(pill).toHaveText("→ loom");
  // The fixture's `.bar button { all: unset }` stands in for site CSS: the pill's own rules still win.
  await expect(pill).toHaveCSS("height", "22px");
  await expect(pill).toHaveCSS("opacity", "0");
  const placed = await rects(bar);
  await post.hover();
  await expect(pill).toHaveCSS("opacity", "1");
  // Hovering moves nothing: the pill was already in place, only hidden.
  expect(await rects(bar)).toEqual(placed);
  expect(placed.length).toBe(before.length);

  // The ad has no time link and gets no pill; each post gets exactly one.
  await expect(pillOf(page.locator('article[data-fixture="ad"]'))).toHaveCount(0);
  await expect(page.locator(".loom-pill")).toHaveCount(2);

  await pill.click();
  await expect(pill).toHaveText("saved ✓");
  await expect(pill).toHaveAttribute("data-state", "saved");
  expect(await page.evaluate(() => window.__opened || 0)).toBe(0);
  expect(page.url()).toBe("https://x.com/home");
  const [call] = await calls(page);
  expect(call).toEqual({
    method: "POST",
    url: base + "/api/library/items",
    headers: { Accept: "application/json", Authorization: "Bearer " + FAKE_KEY, "Content-Type": "application/json" },
    data: JSON.stringify({ url: X_POST }),
    anonymous: true,
  });

  // A quote-tweet sends the quoting post, never the quoted one.
  const quoting = page.locator('article[data-fixture="SpaceX-2125342179216261600"]');
  await quoting.hover();
  await pillOf(quoting).click();
  await expect(pillOf(quoting)).toHaveText("saved ✓");
  expect((await calls(page))[1].data).toBe(JSON.stringify({ url: X_QUOTING }));
});

test("X: the post page, and each answer's label", async ({ page, request }) => {
  const script = await servedScript(request);
  await serveSites(page, { "https://x.com/NASA/status/2041707173428748594": xDetail({ dark: true }) });
  await page.goto("https://x.com/NASA/status/2041707173428748594");
  await install(page, script, { fake: 200 });
  const main = page.locator("article").first();
  const pill = pillOf(main);
  await expect(pill).toHaveAttribute("data-loom-dark", "");
  await main.hover();
  await pill.click();
  await expect(pill).toHaveText("in library ✓");
  expect((await calls(page))[0].data).toBe(JSON.stringify({ url: X_POST }));
  const reply = page.locator("article").nth(1);
  for (const [fake, label] of [[401, "bad key"], [403, "no access"], [413, "library full"], [422, "can’t save"], [429, "slow down"], [500, "error 500"], ["offline", "offline"]]) {
    await page.evaluate((f) => (window.__loom.fake = f), fake);
    await reply.hover();
    await pillOf(reply).click();
    await expect(pillOf(reply)).toHaveText(label);
    await expect(pillOf(reply)).toHaveAttribute("data-state", "error");
  }
  await expect(pillOf(reply)).toHaveAttribute("title", /Could not reach/);
});

test("no key yet: the first click asks for one, and the menu has the three commands", async ({ page, request }) => {
  const script = await servedScript(request);
  await serveSites(page, { "https://x.com/home": xTimeline() });
  await page.goto("https://x.com/home");
  await install(page, script, { key: "" });
  expect(Object.keys(await page.evaluate(() => window.__loom.menu)).sort()).toEqual(["Open my loom library", "Set loom API key", "Test connection"]);
  const post = page.locator("article").first();
  page.once("dialog", (d) => d.accept("  " + FAKE_KEY + "  "));
  await post.hover();
  await pillOf(post).click();
  await expect(pillOf(post)).toHaveText("saved ✓");
  expect(await page.evaluate(() => window.__loom.store.loomKey)).toBe(FAKE_KEY);
  expect((await calls(page))[0].headers.Authorization).toBe("Bearer " + FAKE_KEY);

  // A cancelled prompt sends nothing.
  await page.evaluate(() => delete window.__loom.store.loomKey);
  page.once("dialog", (d) => d.dismiss());
  const other = page.locator("article").nth(1);
  await other.hover();
  await pillOf(other).click();
  await expect(pillOf(other)).toHaveText("→ loom");
  expect(await calls(page)).toHaveLength(1);

  await page.evaluate(() => window.__loom.menu["Open my loom library"]());
  expect(await page.evaluate(() => window.__loom.opened)).toBe(test.info().project.use.baseURL + "/library");
});

test("Instagram: feed posts, reels, the modal, the post page and profile tiles", async ({ page, request }) => {
  const script = await servedScript(request);
  await serveSites(page, {
    "https://www.instagram.com/": igFeed(),
    "https://www.instagram.com/p/DUtJS9QEt0z/": igProfile({ open: true, dark: true }),
    "https://www.instagram.com/nasa/": igProfile(),
  });

  await page.goto("https://www.instagram.com/");
  await install(page, script);
  const post = page.locator('article[data-fixture="post"]');
  const row = post.locator("section > .row");
  await expect(row.locator(".loom-pill")).toHaveCount(1); // in the button row, before Save
  await expect(pillOf(page.locator('article[data-fixture="ad"]'))).toHaveCount(0);
  await post.hover();
  await expect(pillOf(post)).toHaveCSS("opacity", "1");
  await pillOf(post).click();
  await expect(pillOf(post)).toHaveText("saved ✓");
  const reel = page.locator('article[data-fixture="reel"]');
  await reel.hover();
  await pillOf(reel).click();
  await expect(pillOf(reel)).toHaveText("saved ✓");
  expect((await calls(page)).map((c) => JSON.parse(c.data).url)).toEqual([IG_POST, IG_REEL]);

  // The modal: the flat section, the address bar as the permalink, comment links ignored.
  await page.goto("https://www.instagram.com/p/DUtJS9QEt0z/");
  await install(page, script);
  const modal = page.locator('[role="dialog"] article');
  await expect(modal.locator("section > .loom-pill")).toHaveCount(1);
  await expect(modal.locator("section > .loom-pill + div[role=button]")).toHaveCount(1); // just before Save
  await expect(pillOf(modal)).toHaveAttribute("data-loom-dark", "");
  await modal.hover();
  await pillOf(modal).click();
  await expect(pillOf(modal)).toHaveText("saved ✓");
  expect(JSON.parse((await calls(page))[0].data).url).toBe(IG_POST);

  // The standalone post page.
  await page.unroute("**/*");
  await serveSites(page, { "https://www.instagram.com/p/DUtJS9QEt0z/": igPostPage() });
  await page.goto("https://www.instagram.com/p/DUtJS9QEt0z/");
  await install(page, script);
  await page.locator("article").hover();
  await pillOf(page.locator("article")).click();
  await expect(pillOf(page.locator("article"))).toHaveText("saved ✓");
  expect(JSON.parse((await calls(page))[0].data).url).toBe(IG_POST);

  // Profile tiles: the username in the link is dropped, and a click on the pill never opens the post.
  await page.unroute("**/*");
  await serveSites(page, { "https://www.instagram.com/nasa/": igProfile() });
  await page.goto("https://www.instagram.com/nasa/");
  await install(page, script);
  const tiles = page.locator(".tile");
  await expect(page.locator(".loom-pill--tile")).toHaveCount(3);
  await tiles.nth(1).hover();
  await expect(pillOf(tiles.nth(1))).toHaveCSS("opacity", "1");
  await pillOf(tiles.nth(1)).click();
  await expect(pillOf(tiles.nth(1))).toHaveText("saved ✓");
  expect(page.url()).toBe("https://www.instagram.com/nasa/");
  expect(JSON.parse((await calls(page))[0].data).url).toBe(IG_REEL);
});

test("screenshots: the pill on X and Instagram posts, light and dark", async ({ page, request }) => {
  const script = await servedScript(request);
  mkdirSync("out/shots", { recursive: true });
  for (const scheme of ["light", "dark"]) {
    const dark = scheme === "dark";
    await page.unroute("**/*");
    await serveSites(page, { "https://x.com/home": xTimeline({ dark }), "https://www.instagram.com/": igFeed({ dark }) });
    await page.goto("https://x.com/home");
    await install(page, script);
    const post = page.locator("article").first();
    await post.hover();
    await expect(pillOf(post)).toHaveCSS("opacity", "1");
    await post.screenshot({ path: `out/shots/userscript-x-${scheme}.png` });
    await pillOf(post).click();
    await expect(pillOf(post)).toHaveText("saved ✓");
    await page.mouse.move(0, 0);
    await post.screenshot({ path: `out/shots/userscript-x-saved-${scheme}.png` });

    await page.goto("https://www.instagram.com/");
    await install(page, script);
    const ig = page.locator("article").first();
    await ig.hover();
    await expect(pillOf(ig)).toHaveCSS("opacity", "1");
    await ig.screenshot({ path: `out/shots/userscript-ig-${scheme}.png` });
    await pillOf(ig).click();
    await expect(pillOf(ig)).toHaveText("saved ✓");
    await ig.screenshot({ path: `out/shots/userscript-ig-saved-${scheme}.png` });
  }
});

// The real round trip. Needs the API keys and library features (separate PRs); skipped until both exist.
test("a click with a real key puts the post in the library", async ({ page, request }) => {
  await login(page);
  const probe = await page.request.get("/api/library/items");
  test.skip(probe.status() === 404, "GET /api/library/items is not on this build yet (library)");
  const minted = await page.request.post("/api/me/keys", { data: { name: "userscript e2e", scopes: ["library:write", "library:read"] } });
  test.skip(minted.status() === 404, "POST /api/me/keys is not on this build yet (api-keys)");
  expect(minted.status()).toBe(201);
  const { key, token } = await minted.json();
  expect(token).toMatch(/^loom_/);

  const script = await servedScript(request);
  await bridge(page, request); // the cookie-free context: a cookie next to a bearer is refused
  await serveSites(page, { "https://x.com/home": xTimeline(), "https://www.instagram.com/": igFeed() });
  const auth = { Authorization: "Bearer " + token };
  const ids = [];
  try {
    await page.goto("https://x.com/home");
    await install(page, script, { key: token, fake: null });
    await page.evaluate(() => window.__loom.menu["Test connection"]());
    await expect.poll(() => page.evaluate(() => window.__loom.notes)).toEqual([expect.stringContaining("Your key works")]);

    const post = page.locator("article").first();
    await post.hover();
    await pillOf(post).click();
    await expect(pillOf(post)).toHaveText("saved ✓", { timeout: 30_000 });
    await pillOf(post).click();
    await expect(pillOf(post)).toHaveText("in library ✓", { timeout: 30_000 });

    await page.goto("https://www.instagram.com/");
    await install(page, script, { key: token, fake: null });
    const ig = page.locator("article").first();
    await ig.hover();
    await pillOf(ig).click();
    await expect(pillOf(ig)).toHaveText("saved ✓", { timeout: 30_000 });

    const list = await request.get("/api/library/items", { headers: auth });
    expect(list.status()).toBe(200);
    const { items } = await list.json();
    const x = items.find((i) => i.source === "x" && i.url.includes("2041707173428748594"));
    const insta = items.find((i) => i.source === "instagram" && i.url.includes("DUtJS9QEt0z"));
    expect(x, JSON.stringify(items)).toBeTruthy();
    expect(insta, JSON.stringify(items)).toBeTruthy();
    ids.push(x.id, insta.id);

    // A bad key says so on the pill.
    await page.evaluate(() => (window.__loom.store.loomKey = "loom_" + "0".repeat(43)));
    const reel = page.locator('article[data-fixture="reel"]');
    await reel.hover();
    await pillOf(reel).click();
    await expect(pillOf(reel)).toHaveText("bad key");
  } finally {
    for (const id of ids) await page.request.delete(`/api/library/items/${id}`);
    if (key?.id) await page.request.delete(`/api/me/keys/${key.id}`);
  }
});
