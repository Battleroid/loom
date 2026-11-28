import { test, expect, ADMIN, login, newBoard, connected } from "../helpers.mjs";

// Board previews (docs/contracts.md, "Board previews"): the editor's canvas draws the board for its card on the
// projects page, and the way back to the project waits for it, so the card shows the edit just made.

// Empty spots on the board, far enough apart that a new note never lands on an earlier one.
const SPOTS = [
  { x: 200, y: 200 },
  { x: 700, y: 420 },
  { x: 250, y: 560 },
];

async function addNote(page, text) {
  const notes = page.locator("[data-node-id][data-node-type=note]");
  const before = await notes.count();
  await page.locator(".lc-viewport").dblclick({ position: SPOTS[before] });
  await expect(notes).toHaveCount(before + 1);
  const editor = page.locator(".lc-node.is-editing [data-note-editor]");
  await expect(editor).toBeFocused();
  await editor.fill(text);
  await page.keyboard.press("Escape");
}

const coverOf = (page, id) => page.locator(`[data-board-item][data-board-id="${id}"] .pb-coll__cover`);

test("an edit shows on the board's card as soon as you go back to the project", async ({ page }) => {
  await login(page, ADMIN);
  const board = await newBoard(page);
  await expect(connected(page)).toHaveText("connected");

  // A new board has nothing on it: its card has the kit's empty cover, not a picture of an empty ground.
  await page.goto("/");
  await expect(coverOf(page, board.id)).toHaveClass(/pb-coll__cover--empty/);

  await page.goto(board.url);
  await expect(connected(page)).toHaveText("connected");
  await addNote(page, "first note");
  await page.locator("a[data-board-back]").click();
  await page.waitForURL((u) => u.pathname === "/");
  const img = coverOf(page, board.id).locator("img[data-board-preview]");
  await expect(img).toHaveAttribute("src", new RegExp(`^/b/${board.id}/preview\\?v=[0-9a-f]{16}$`));
  await expect.poll(() => img.evaluate((i) => i.complete && i.naturalWidth)).toBe(640);
  await expect(page.locator(`[data-board-item][data-board-id="${board.id}"] .pb-coll__meta`)).toContainText("1 item");
  const first = await img.getAttribute("src");

  // Another edit is another version of the picture.
  await page.goto(board.url);
  await expect(connected(page)).toHaveText("connected");
  await addNote(page, "second note");
  await page.locator("a[data-board-back]").click();
  await page.waitForURL((u) => u.pathname === "/");
  await expect(img).not.toHaveAttribute("src", first);
  await expect(page.locator(`[data-board-item][data-board-id="${board.id}"] .pb-coll__meta`)).toContainText("2 items");
  const second = await img.getAttribute("src");

  // The browser's Back right after an edit: the preview goes out as the page leaves, and the projects page looks
  // the cover up again even when Back shows it from the cache.
  await page.locator(`a[data-board-link][data-board-id="${board.id}"]`).click();
  await expect(connected(page)).toHaveText("connected");
  await addNote(page, "third note");
  await page.goBack();
  await page.waitForURL((u) => u.pathname === "/");
  await expect(img).not.toHaveAttribute("src", second);
});

test("a stranger can't fetch a board's preview", async ({ browser, page }) => {
  await login(page, ADMIN);
  const board = await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await addNote(page, "seen by everyone");
  await page.locator("a[data-board-back]").click();
  await page.waitForURL((u) => u.pathname === "/");
  const src = await coverOf(page, board.id).locator("img[data-board-preview]").getAttribute("src");
  expect(src).toBeTruthy();

  const { baseURL, ignoreHTTPSErrors } = test.info().project.use;
  const anon = await browser.newContext({ baseURL, ignoreHTTPSErrors });
  const res = await anon.request.get(src);
  expect(res.status()).toBe(404);
  await anon.close();
});
