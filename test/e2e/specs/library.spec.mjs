// The personal library (docs/library.md): save a link through the API, see it on /library as unused, drag it from
// the canvas Library panel onto a board (a second context sees the node), save a board node into the library and
// place it on another board, and "Place on a board…" from the page. Link previews come from
// internal/unfurl/testdata/fixtures (LOOM_UNFURL_FIXTURES); nothing reaches the network. The last test writes the
// PR screenshots to out/shots/library-*.png (gitignored).
import { mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { test, expect, login, newBoard, connected, twoContexts } from "../helpers.mjs";

const SHOTS = new URL("../out/shots/", import.meta.url);
// The fixture answers any URL under this prefix; the query makes each run's link its own item.
const webLink = () => `https://journal.example/field-notes?run=${Math.random().toString(36).slice(2, 10)}`;

async function saveURL(page, url) {
  const r = await page.evaluate(async (u) => {
    const res = await fetch("/api/library/items", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ url: u }),
    });
    return { status: res.status, body: await res.json() };
  }, url);
  expect(r.status, JSON.stringify(r.body)).toBe(201);
  return r.body;
}

async function paste(page, text) {
  await page.evaluate((t) => {
    const dt = new DataTransfer();
    dt.setData("text/plain", t);
    document.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  }, text);
}

async function openPanel(page) {
  await page.locator("[data-tool=library]").click();
  await expect(page.locator("[data-library-panel]")).toBeVisible();
}

test("a saved link is unused on /library until it is dragged onto a board from the panel", async ({ browser }) => {
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA);
  await login(pageB);
  const item = await saveURL(pageA, webLink());
  expect(item.kind).toBe("link");
  expect(item.thumb).toMatch(/^\/u\//);

  await pageA.goto("/library");
  const row = pageA.locator(`[data-library-item][data-item-id="${item.id}"]`);
  await expect(row).toBeVisible();
  await expect(row.locator("[data-item-used]")).toHaveText("Unused");
  await pageA.locator("[data-library-unused]").check();
  await expect(pageA).toHaveURL(/unused=1/);
  await expect(row).toBeVisible();

  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  await openPanel(pageA);
  const tile = pageA.locator(`[data-library-tile][data-item-id="${item.id}"]`);
  await expect(tile).toBeVisible();
  await tile.dragTo(pageA.locator(".lc-viewport"), { targetPosition: { x: 760, y: 420 } });

  const nodeA = pageA.locator("[data-node-type=link]");
  await expect(nodeA).toHaveCount(1);
  await expect(nodeA.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });
  await expect(pageB.locator("[data-node-type=link]")).toHaveCount(1);
  await expect(pageB.locator("[data-node-type=link] [data-link-media] img").first()).toBeVisible({ timeout: 15_000 });
  // The drop placed the card, and nothing else (no link node of the thumbnail's URL).
  await expect(pageA.locator("[data-node-type]")).toHaveCount(1);
  await expect(tile.locator("[data-item-used]")).toHaveText("Used on 1 board");

  await pageA.goto("/library");
  await expect(pageA.locator(`[data-item-id="${item.id}"] [data-item-used]`)).toHaveText("Used on 1 board");
  await pageA.goto("/library?unused=1");
  await expect(pageA.locator(`[data-item-id="${item.id}"]`)).toHaveCount(0);
});

test("Save to library from a node, then place it on another board", async ({ page }) => {
  await login(page);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  const words = `library note ${Math.random().toString(36).slice(2, 8)}`;
  await paste(page, words);
  const note = page.locator("[data-node-type=note]");
  await expect(note).toHaveCount(1);
  await page.keyboard.press("Escape");
  await note.click({ position: { x: 10, y: 10 } });
  const menu = page.locator("[data-node-menu]");
  await expect(menu).toBeVisible();
  await menu.locator("[data-node-action=save-library]").click();
  await expect(page.locator(".pb-toast").filter({ hasText: "Saved to your library" })).toBeVisible();
  await expect(page.locator("[data-library-toast-link]")).toHaveAttribute("href", "/library");

  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await openPanel(page);
  const search = page.locator("[data-library-panel] [data-library-search]");
  await search.fill(words);
  const tiles = page.locator("[data-library-tile][data-item-kind=note]");
  await expect(tiles).toHaveCount(1);
  // A wheel over the panel scrolls it, and leaves the board's zoom alone.
  const zoom = () => page.evaluate(() => window.__loomCanvas.ui.view.get().zoom);
  const z0 = await zoom();
  await page.locator("[data-library-panel]").hover();
  await page.mouse.wheel(0, 400);
  expect(await zoom()).toBe(z0);
  // Keyboard: Enter on a tile places it in the middle of the view, selected.
  await tiles.focus();
  await page.keyboard.press("Enter");
  const placed = page.locator("[data-node-type=note]");
  await expect(placed).toHaveCount(1);
  await expect(placed).toContainText(words);
  // Typing in the panel's search never reaches the board's shortcuts: Backspace would delete the selected card.
  await search.click();
  await search.pressSequentially("xy");
  await search.press("Backspace");
  await search.press("Backspace");
  await expect(search).toHaveValue(words);
  await expect(placed).toHaveCount(1);
});

test("Place on a board… from the library page lands on that board", async ({ page }) => {
  await login(page);
  const item = await saveURL(page, webLink());
  const board = await newBoard(page);
  await page.goto("/library");
  await page.locator(`[data-item-id="${item.id}"] [data-item-place]`).click();
  const dlg = page.locator("#library-place-dialog");
  await expect(dlg).toBeVisible();
  await dlg.locator("[data-library-place-board]").selectOption(board.id);
  await dlg.locator("[data-library-place-go]").click();
  await page.waitForURL(new RegExp(`/b/${board.id}`));
  await expect(page.locator("[data-node-type=link]")).toHaveCount(1, { timeout: 15_000 });
  await expect.poll(() => page.evaluate(() => location.hash)).toBe("");
});

test("screenshots: the library page and the canvas panel, light and dark", async ({ page }) => {
  await login(page);
  await saveURL(page, "https://x.com/SpaceX/status/2125342179216261600");
  await saveURL(page, "https://www.instagram.com/p/DLoomSide6x/");
  await saveURL(page, webLink());
  const board = await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await paste(page, "Moodboard: warm light, film grain, quiet mornings.");
  await expect(page.locator("[data-node-type=note]")).toHaveCount(1);
  await page.keyboard.press("Escape");
  await page.locator("[data-node-type=note]").click({ position: { x: 10, y: 10 } });
  await page.locator("[data-node-menu] [data-node-action=save-library]").click();
  await expect(page.locator(".pb-toast").filter({ hasText: "Saved to your library" })).toBeVisible();

  mkdirSync(SHOTS, { recursive: true });
  const shot = async (name) => {
    await page.evaluate(() => document.querySelectorAll(".pb-toast").forEach((t) => t.remove()));
    await page.mouse.move(0, 0);
    await page.waitForTimeout(400);
    await page.screenshot({ path: fileURLToPath(new URL(`library-${name}.png`, SHOTS)) });
  };
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/library");
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await expect(page.locator("[data-library-item]").first()).toBeVisible();
    await expect.poll(() => page.locator("[data-library-list] img").evaluateAll((imgs) => imgs.every((i) => i.complete && i.naturalWidth > 0))).toBe(true);
    await shot(`page-${scheme}`);

    await page.goto(board.url);
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await expect(connected(page)).toHaveText("connected");
    await openPanel(page);
    await expect(page.locator("[data-library-tile]").first()).toBeVisible();
    await expect.poll(() => page.locator("[data-library-panel] img").evaluateAll((imgs) => imgs.length > 0 && imgs.every((i) => i.complete && i.naturalWidth > 0))).toBe(true);
    await shot(`panel-${scheme}`);
  }
});
