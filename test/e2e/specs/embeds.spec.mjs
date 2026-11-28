// Link embeds (M5). The e2e stack serves provider responses from internal/unfurl/testdata/fixtures
// (LOOM_UNFURL_FIXTURES), so nothing here reaches the network; a URL without a fixture fails closed.
// Nothing presses play: the live players load from the real providers.
import { test, expect, ADMIN, login, newBoard, twoContexts, connected } from "../helpers.mjs";

const X_POST = "https://x.com/NASA/status/2041707173428748594";
const X_TEXT = "Sky full of stars.";

async function paste(page, text) {
  await page.evaluate((t) => {
    const dt = new DataTransfer();
    dt.setData("text/plain", t);
    document.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  }, text);
}

const imagesLoaded = (card) =>
  card.locator("[data-link-media] img").evaluateAll((imgs) => imgs.length > 0 && imgs.every((i) => i.complete && i.naturalWidth > 0));

// Picks "Post" or "Media only" for the selected link node through the node menu's segmented "show" group.
async function chooseShow(page, card, show) {
  await card.click({ position: { x: 14, y: 14 } });
  const menu = page.locator("[data-node-menu]");
  await expect(menu).toBeVisible();
  const choice = menu.locator(`[data-action-group=show] [data-node-action="show-${show}"]`);
  await choice.click();
  await expect(choice.locator("input[type=radio]")).toBeChecked();
}

test("a pasted link becomes a card, and Media only hides its text for everyone", async ({ browser }) => {
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  await paste(pageA, X_POST);
  const cardA = pageA.locator("[data-node-id][data-node-type=link]");
  await expect(cardA).toHaveCount(1);
  await expect(cardA.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });
  await expect(cardA.locator("[data-link-text]")).toContainText(X_TEXT);
  await expect(cardA.locator(".lc-link__by")).toContainText("NASA");
  await expect.poll(() => imagesLoaded(cardA)).toBe(true);
  // The fixture's 600x400 stand-in, not the live 2048 px photo: proof the stack served fixtures.
  expect(await cardA.locator("[data-link-media] img").first().evaluate((i) => [i.naturalWidth, i.naturalHeight])).toEqual([600, 400]);
  // A photo post carries no play button, only the quiet live tag; the player is not mounted until it is pressed.
  await expect(cardA.locator("[data-link-play]")).toHaveCount(0);
  await expect(cardA.locator("[data-link-live]")).toHaveCount(1);
  await expect(cardA.locator("iframe")).toHaveCount(0);
  const open = cardA.locator("a[data-link-open]");
  await expect(open).toHaveAttribute("href", X_POST);
  await expect(open).toHaveAttribute("rel", "noopener noreferrer");

  // The other context gets the preview by id and may load its re-hosted image.
  const cardB = pageB.locator("[data-node-id][data-node-type=link]");
  await expect(cardB.locator("[data-link-text]")).toContainText(X_TEXT, { timeout: 15_000 });
  await expect.poll(() => imagesLoaded(cardB)).toBe(true);

  await chooseShow(pageA, cardA, "media");
  await expect(cardA.locator(".lc-link")).toHaveAttribute("data-show", "media");
  await expect(cardA.locator("[data-link-text]")).toHaveCount(0);
  await expect(cardA.locator(".lc-link__by")).toHaveCount(0);
  await expect.poll(() => imagesLoaded(cardA)).toBe(true);

  await expect(cardB.locator(".lc-link")).toHaveAttribute("data-show", "media");
  await expect(cardB.locator("[data-link-text]")).toHaveCount(0);
  await expect.poll(() => imagesLoaded(cardB)).toBe(true);

  await chooseShow(pageA, cardA, "post");
  await expect(cardB.locator("[data-link-text]")).toContainText(X_TEXT);

  // At low zoom the card is a still thumbnail: no player, no play button, nothing framed.
  await pageB.evaluate(() => window.__loomCanvas.ui.view.set({ x: 40, y: 40, zoom: 0.2 }));
  await expect(cardB.locator(".lc-link--lod")).toHaveCount(1);
  await expect(cardB.locator("iframe")).toHaveCount(0);
  await expect(cardB.locator("[data-link-play]")).toHaveCount(0);
  await expect(pageB.locator("#canvas-root iframe")).toHaveCount(0);
});

test("Instagram, YouTube and a page with no preview", async ({ page }) => {
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");

  await paste(page, "https://www.instagram.com/p/DUtJS9QEt0z/");
  const ig = page.locator("[data-node-type=link]").nth(0);
  await expect(ig.locator("[data-link-text]")).toContainText("Soar long, Crew-12", { timeout: 15_000 });
  await expect(ig.locator(".lc-link")).toHaveAttribute("data-provider", "instagram");
  await expect.poll(() => imagesLoaded(ig)).toBe(true);

  // Only the card is tested here. The live player for this video (and other label music videos) shows "This video
  // is unavailable" when the board is served from an IP address or localhost origin. It plays with the same src and
  // iframe attributes from a hostname origin; checked 2026-11 in Chrome, while "Me at the zoo" played from both.
  // YouTube restricts these videos by embedding origin, so loom changes nothing. Use a real hostname to see them play.
  await paste(page, "https://youtu.be/dQw4w9WgXcQ?t=43");
  const yt = page.locator("[data-node-type=link]").nth(1);
  await expect(yt.locator("[data-link-text]")).toContainText("Never Gonna Give You Up", { timeout: 15_000 });
  await expect(yt.locator("[data-link-play]")).toHaveCount(1);

  // No fixture: the server answers with a card built from the URL alone.
  await paste(page, "https://gone.example/notes/a-quiet-place");
  const plain = page.locator("[data-node-type=link]").nth(2);
  await expect(plain.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });
  await expect(plain.locator("[data-link-text]")).toContainText("a quiet place");
  await expect(plain.locator("[data-link-media] img")).toHaveCount(0);
  await expect(plain.locator("[data-link-play]")).toHaveCount(0);
});

// Real providers, for a manual check only: LOOM_E2E_NET=1 against a loom without LOOM_UNFURL_FIXTURES, e.g.
//   LOOM_E2E_NET=1 BASE_URL=http://127.0.0.1:8080 npx playwright test specs/embeds.spec.mjs -g "real providers"
test("real providers (LOOM_E2E_NET=1 only)", async ({ page }) => {
  test.skip(process.env.LOOM_E2E_NET !== "1", "network test; set LOOM_E2E_NET=1");
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  const cases = [
    ["https://www.youtube.com/watch?v=jNQXAC9IVRw", "Me at the zoo"],
    [X_POST, X_TEXT],
    ["https://www.instagram.com/p/DUtJS9QEt0z/", "Crew-12"],
  ];
  for (const [i, [url, text]] of cases.entries()) {
    await paste(page, url);
    const card = page.locator("[data-node-type=link]").nth(i);
    await expect(card.locator("[data-link-text]")).toContainText(text, { timeout: 30_000 });
    await expect.poll(() => imagesLoaded(card), { timeout: 15_000 }).toBe(true);
  }
});
