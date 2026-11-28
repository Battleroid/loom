// Link cards with several pictures, and the default layout for new cards (board, then personal, then "post").
// Provider answers come from internal/unfurl/testdata/fixtures (LOOM_UNFURL_FIXTURES): a four-photo X post
// (syndication JSON) and a six-item Instagram carousel (embed page with contextJSON). Nothing reaches the network.
// The last test also writes the PR screenshots to out/shots/ (gitignored).
import { test, expect, login, newBoard, connected } from "../helpers.mjs";

const X_GRID = "https://x.com/SpaceX/status/2125342179216261600";
const IG_SIDE = "https://www.instagram.com/p/DLoomSide6x/";
const X_PHOTO = "https://x.com/NASA/status/2041707173428748594";
const YT = "https://youtu.be/dQw4w9WgXcQ";

async function paste(page, text) {
  await page.evaluate((t) => {
    const dt = new DataTransfer();
    dt.setData("text/plain", t);
    document.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  }, text);
}

const loaded = (loc) => loc.evaluateAll((imgs) => imgs.length > 0 && imgs.every((i) => i.complete && i.naturalWidth > 0));

async function setPrefs(page, prefs) {
  const status = await page.evaluate(
    (p) => fetch("/api/me/prefs", { method: "PUT", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(p) }).then((r) => r.status),
    prefs,
  );
  expect(status).toBe(200);
}

async function chooseShow(page, card, show) {
  await card.click({ position: { x: 14, y: 14 } });
  const menu = page.locator("[data-node-menu]");
  await expect(menu).toBeVisible();
  await menu.locator(`[data-action-group=show] [data-node-action="show-${show}"]`).click();
  await page.keyboard.press("Escape");
}

async function boardDefault(page, option) {
  const button = page.locator("[data-board-menu-button]");
  const item = page.locator(`[data-board-setting="link-show"][data-board-setting-option="${option}"]`);
  await button.click({ timeout: 5000 });
  await item.click({ timeout: 5000 });
  await expect(page.locator("[data-board-menu]")).toHaveCount(0, { timeout: 5000 });
  await button.click({ timeout: 5000 });
  await expect(item).toHaveAttribute("aria-checked", "true", { timeout: 5000 });
  await button.click({ timeout: 5000 });
  await expect(page.locator("[data-board-menu]")).toHaveCount(0, { timeout: 5000 });
}

// Moves every link node into a row so each can be photographed on its own.
async function spread(page) {
  await page.evaluate(() => {
    const { store } = window.__loomCanvas;
    // Three to a row, in the order they were pasted.
    const links = [...store.nodes.values()].filter((m) => m.get("type") === "link").sort((a, b) => a.get("z") - b.get("z"));
    store.transact(() => {
      links.forEach((m, i) => {
        m.set("x", 40 + (i % 3) * 420);
        m.set("y", 40 + Math.floor(i / 3) * 540);
      });
    });
    window.__loomCanvas.ui.view.set({ x: 0, y: 0, zoom: 1 });
  });
}

test("a multi-image post renders four tiles, and Media only gives a carousel", async ({ page }) => {
  await login(page);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");

  await paste(page, X_GRID);
  const x = page.locator("[data-node-type=link]").nth(0);
  await expect(x.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });
  await expect(x.locator("[data-link-tile]")).toHaveCount(4);
  await expect(x.locator(".lc-link__grid--4")).toHaveCount(1);
  await expect.poll(() => loaded(x.locator("[data-link-media] img"))).toBe(true);
  // Four distinct re-hosted pictures, at the fixtures' sizes.
  const sizes = await x.locator("[data-link-media] img").evaluateAll((imgs) => imgs.map((i) => [i.naturalWidth, i.naturalHeight, i.src]));
  expect(sizes.map((s) => s.slice(0, 2))).toEqual([
    [400, 600],
    [400, 600],
    [600, 400],
    [600, 400],
  ]);
  expect(new Set(sizes.map((s) => s[2])).size).toBe(4);
  // Photos are clean; the live post is a small tag.
  await expect(x.locator("[data-link-play]")).toHaveCount(0);
  await expect(x.locator("[data-link-live]")).toHaveCount(1);
  await expect(x.locator("[data-link-text]")).toContainText("Falcon 9 launches");

  await paste(page, IG_SIDE);
  const ig = page.locator("[data-node-type=link]").nth(1);
  await expect(ig.locator("[data-link-tile]")).toHaveCount(4, { timeout: 15_000 });
  await expect(ig.locator("[data-link-more]")).toHaveText("+2");
  await expect(ig.locator("[data-link-text]")).toContainText("Six frames from the pad");

  await chooseShow(page, ig, "media");
  const car = ig.locator("[data-link-carousel]");
  await expect(car).toHaveAttribute("data-count", "6");
  await expect(car).toHaveAttribute("data-index", "0");
  await expect(ig.locator("[data-link-text]")).toHaveCount(0);
  await expect.poll(() => loaded(car.locator("[data-link-slide='0'] img"))).toBe(true);
  await ig.hover();
  await car.locator("[data-carousel-next]").click();
  await expect(car).toHaveAttribute("data-index", "1");
  await expect(car.locator("[data-carousel-count]")).toHaveText("2 / 6");
  // The carousel has focus now: the arrow keys step through it and leave the node where it is.
  const before = await ig.boundingBox();
  await page.keyboard.press("ArrowRight");
  await expect(car).toHaveAttribute("data-index", "2");
  // The third item is a video Instagram did not give loom a file for: it plays through the live embed.
  await expect(car.locator("[data-link-play]")).toHaveCount(1);
  await page.keyboard.press("End");
  await expect(car).toHaveAttribute("data-index", "5");
  await expect(car.locator("[data-link-play]")).toHaveCount(0);
  await car.locator("[data-carousel-dot='0']").click();
  await expect(car).toHaveAttribute("data-index", "0");
  expect(await ig.boundingBox()).toEqual(before);
  await expect(page.locator("#canvas-root iframe")).toHaveCount(0);

  // The live tag opens the provider's player; its close button brings the card back. (The player itself is the
  // real provider and is not loaded here: the fixture stack has no network, so only the frame is checked.)
  await page.route("https://www.instagram.com/**", (r) => r.fulfill({ status: 204, body: "" }));
  await ig.locator("[data-link-live]").click();
  await expect(ig.locator("iframe")).toHaveCount(1);
  await ig.locator(".lc-link__close").click();
  await expect(ig.locator("iframe")).toHaveCount(0);
  await expect(ig.locator("[data-link-live]")).toHaveCount(1);
});

test("the board default applies to a new link, and the personal default when the board has none", async ({ page }) => {
  await login(page);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  try {
    // Personal default, no board default.
    await setPrefs(page, { linkShow: "media" });
    await page.reload();
    await expect(connected(page)).toHaveText("connected");
    await paste(page, IG_SIDE);
    const first = page.locator("[data-node-type=link]").nth(0);
    await expect(first.locator(".lc-link")).toHaveAttribute("data-show", "media");
    await expect(first.locator("[data-link-carousel]")).toHaveAttribute("data-count", "6", { timeout: 15_000 });

    // The board's default wins over the personal one.
    await test.step("board default post", () => boardDefault(page, "post"));
    await paste(page, X_GRID);
    const second = page.locator("[data-node-type=link]").nth(1);
    await expect(second.locator(".lc-link")).toHaveAttribute("data-show", "post");
    await expect(second.locator("[data-link-tile]")).toHaveCount(4, { timeout: 15_000 });
    // Cards that already chose keep their layout.
    await expect(first.locator(".lc-link")).toHaveAttribute("data-show", "media");

    // "Each person's default" hands it back to the personal one.
    await test.step("clear the board default", () => boardDefault(page, "personal"));
    await setPrefs(page, { linkShow: "post" });
    await page.reload();
    await expect(connected(page)).toHaveText("connected");
    await test.step("paste with the personal default", () => paste(page, X_PHOTO));
    await expect(page.locator("[data-node-type=link]").nth(2).locator(".lc-link")).toHaveAttribute("data-show", "post", { timeout: 15_000 });
  } finally {
    await setPrefs(page, { linkShow: "" });
  }
});

test("screenshots: a photo post, a multi-photo grid, a carousel and a video, light and dark", async ({ page }) => {
  await page.setViewportSize({ width: 1340, height: 1120 });
  await login(page);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  for (const u of [X_PHOTO, X_GRID, IG_SIDE, IG_SIDE, YT]) {
    await paste(page, u);
    await expect(page.locator("[data-node-type=link] .lc-link[data-state=ready]")).toHaveCount(await page.locator("[data-node-type=link]").count(), { timeout: 15_000 });
  }
  const cards = page.locator("[data-node-type=link]");
  await spread(page);
  await chooseShow(page, cards.nth(3), "media");
  await page.evaluate(() => window.__loomCanvas.ui.select([]));
  await expect(cards.nth(4).locator("[data-link-play]")).toHaveCount(1); // YouTube: a real video
  await expect(cards.nth(0).locator("[data-link-play]")).toHaveCount(0); // X photo: clean
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => (document.documentElement.dataset.theme = s), scheme);
    await page.mouse.move(5, 890);
    await expect.poll(() => loaded(page.locator("[data-node-type=link] [data-link-media] img"))).toBe(true);
    const names = ["photo-post", "grid", "grid-6", "carousel", "video"];
    for (let i = 0; i < names.length; i++) await cards.nth(i).screenshot({ path: `out/shots/${names[i]}-${scheme}.png` });
    await cards.nth(3).hover();
    await cards.nth(3).screenshot({ path: `out/shots/carousel-hover-${scheme}.png` });
    await page.mouse.move(5, 890);
  }
});
