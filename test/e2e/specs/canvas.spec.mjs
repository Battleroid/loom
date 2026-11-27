import { test, expect, ADMIN, login, newBoard, twoContexts, expectEditorText, connected } from "../helpers.mjs";

// Canvas core (M2): marquee and multi-move, resize handles, clipboard, delete + undo, lock.

const num = async (loc, attr) => Number(await loc.getAttribute(attr));

/** Double-clicks empty board at a viewport position, types `text`, and leaves the editor (the note stays selected). */
async function addNote(page, pos, text) {
  const notes = page.locator("[data-node-id][data-node-type=note]");
  const before = await notes.count();
  await page.locator(".lc-viewport").dblclick({ position: pos });
  await expect(notes).toHaveCount(before + 1);
  const editor = page.locator(".lc-node.is-editing [data-note-editor]");
  await expect(editor).toBeFocused();
  await editor.fill(text);
  await page.keyboard.press("Escape");
  await expect(page.locator(".lc-node.is-editing")).toHaveCount(0);
  return notes.nth(before);
}

/** Drags with the mouse from a page point by (dx, dy) in small steps. */
async function drag(page, from, dx, dy) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + dx / 2, from.y + dy / 2, { steps: 8 });
  await page.mouse.move(from.x + dx, from.y + dy, { steps: 8 });
  await page.mouse.up();
}

async function emptyClick(page) {
  await page.locator(".lc-viewport").click({ position: { x: 1150, y: 640 } });
}

async function openBoard(page) {
  await login(page, ADMIN);
  const board = await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  return board;
}

test("marquee selects two notes and they move together for the other session", async ({ browser }) => {
  const { pageA, pageB } = await twoContexts(browser);
  const board = await openBoard(pageA);
  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  const n1 = await addNote(pageA, { x: 300, y: 260 }, "first");
  const n2 = await addNote(pageA, { x: 620, y: 300 }, "second");
  await emptyClick(pageA);
  await expect(pageA.locator(".lc-node.is-selected")).toHaveCount(0);

  // Marquee from empty space around both notes.
  const vp = await pageA.locator(".lc-viewport").boundingBox();
  await drag(pageA, { x: vp.x + 120, y: vp.y + 80 }, 700, 400);
  await expect(pageA.locator(".lc-node.is-selected")).toHaveCount(2);

  const nodesB = pageB.locator("[data-node-id][data-node-type=note]");
  await expect(nodesB).toHaveCount(2);
  const id1 = await n1.getAttribute("data-node-id");
  const id2 = await n2.getAttribute("data-node-id");
  const b1 = pageB.locator(`[data-node-id="${id1}"]`);
  const b2 = pageB.locator(`[data-node-id="${id2}"]`);
  await expectEditorText(b2.locator("[data-note-editor]"), "second");
  const start = { x1: await num(b1, "data-x"), y1: await num(b1, "data-y"), x2: await num(b2, "data-x"), y2: await num(b2, "data-y") };

  // Drag the first note: both move by the same amount.
  const box = await n1.boundingBox();
  await drag(pageA, { x: box.x + 30, y: box.y + 30 }, 150, 80);
  await expect.poll(async () => (await num(b1, "data-x")) - start.x1, { timeout: 10_000 }).toBeGreaterThan(130);
  await expect.poll(async () => (await num(b2, "data-x")) - start.x2, { timeout: 10_000 }).toBeGreaterThan(130);
  expect(Math.abs((await num(b1, "data-x")) - start.x1 - ((await num(b2, "data-x")) - start.x2))).toBeLessThanOrEqual(1);
  expect(Math.abs((await num(b1, "data-y")) - start.y1 - ((await num(b2, "data-y")) - start.y2))).toBeLessThanOrEqual(1);
  expect((await num(b2, "data-y")) - start.y2).toBeGreaterThan(60);
});

test("resizing a note through its handle changes data-w and data-h", async ({ page }) => {
  await openBoard(page);
  const note = await addNote(page, { x: 400, y: 300 }, "resize me");
  await expect(note).toHaveClass(/is-selected/);
  const w0 = await num(note, "data-w");
  const h0 = await num(note, "data-h");
  const handle = page.locator("[data-selection-frame] [data-handle=se]");
  await expect(handle).toBeVisible();
  const hb = await handle.boundingBox();
  await drag(page, { x: hb.x + hb.width / 2, y: hb.y + hb.height / 2 }, 90, 70);
  await expect.poll(() => num(note, "data-w")).toBeGreaterThan(w0 + 70);
  expect(await num(note, "data-h")).toBeGreaterThan(h0 + 50);
  // One undo step restores the size.
  await page.keyboard.press("Control+z");
  await expect.poll(() => num(note, "data-w")).toBe(w0);
  expect(await num(note, "data-h")).toBe(h0);
});

test("copy and paste a note", async ({ page }) => {
  await openBoard(page);
  const note = await addNote(page, { x: 400, y: 300 }, "copy me");
  const x0 = await num(note, "data-x");
  const y0 = await num(note, "data-y");
  await page.keyboard.press("Control+c");
  await page.keyboard.press("Control+v");
  const notes = page.locator("[data-node-id][data-node-type=note]");
  await expect(notes).toHaveCount(2);
  const pasted = page.locator(".lc-node.is-selected");
  await expect(pasted).toHaveCount(1);
  await expectEditorText(pasted.locator("[data-note-editor]"), "copy me");
  // Same board, original in view: 24 px down-right of it.
  expect(await num(pasted, "data-x")).toBe(x0 + 24);
  expect(await num(pasted, "data-y")).toBe(y0 + 24);
  expect(await pasted.getAttribute("data-node-id")).not.toBe(await note.getAttribute("data-node-id"));
});

test("delete, then undo brings the note back", async ({ page }) => {
  await openBoard(page);
  await addNote(page, { x: 400, y: 300 }, "keep me");
  const notes = page.locator("[data-node-id][data-node-type=note]");
  await page.keyboard.press("Delete");
  await expect(notes).toHaveCount(0);
  await page.keyboard.press("Control+z");
  await expect(notes).toHaveCount(1);
  await expectEditorText(notes.first().locator("[data-note-editor]"), "keep me");
});

test("a locked note cannot be dragged", async ({ page }) => {
  await openBoard(page);
  const note = await addNote(page, { x: 400, y: 300 }, "lock me");
  // Unlocked, the same drag moves it.
  const x0 = await num(note, "data-x");
  let box = await note.boundingBox();
  await drag(page, { x: box.x + 30, y: box.y + 30 }, 120, 0);
  await expect.poll(() => num(note, "data-x")).toBeGreaterThan(x0 + 100);

  await page.locator("[data-node-menu] [data-action=lock]").click();
  await expect(note).toHaveAttribute("data-locked", "");
  await expect(page.locator("[data-selection-frame] [data-handle]")).toHaveCount(0);
  const x1 = await num(note, "data-x");
  box = await note.boundingBox();
  await drag(page, { x: box.x + 30, y: box.y + 30 }, 120, 0);
  await page.waitForTimeout(300);
  expect(await num(note, "data-x")).toBe(x1);
  // Still selectable while locked.
  await emptyClick(page);
  await note.click({ position: { x: 30, y: 30 } });
  await expect(note).toHaveClass(/is-selected/);
});

test("one text-style button sets font and size, shows Mixed and works from the keyboard", async ({ page }) => {
  await openBoard(page);
  const n1 = await addNote(page, { x: 300, y: 300 }, "one");
  const n2 = await addNote(page, { x: 640, y: 300 }, "two");
  const menu = page.locator("[data-node-menu]");
  await menu.locator("[data-action=text]").click();
  const button = menu.locator("[data-text-style]");
  // Give the second note a different font, then select both.
  await button.click();
  const list = page.locator("[data-text-style-menu]");
  await expect(list.locator("[data-font=serif]")).toHaveAttribute("aria-checked", "true");
  await list.locator("[data-font=hand]").click();
  await expect(list).toHaveCount(0);
  await expect(n2.locator(".lc-note")).toHaveAttribute("data-font", "hand");
  await expect(button).toContainText("Hand");
  await page.keyboard.down("Shift");
  await n1.click({ position: { x: 30, y: 30 } });
  await page.keyboard.up("Shift");
  await expect(page.locator(".lc-node.is-selected")).toHaveCount(2);
  await expect(button).toContainText("Mixed");
  await expect(button).toContainText("M");
  // Mixed: no font is checked; pick Mono for both.
  await button.click();
  await expect(list.locator("[role=menuitemradio][aria-checked=true][data-font]")).toHaveCount(0);
  await list.locator("[data-font=mono]").click();
  await expect(n1.locator(".lc-note")).toHaveAttribute("data-font", "mono");
  await expect(n2.locator(".lc-note")).toHaveAttribute("data-font", "mono");
  // Keyboard: open with Enter, End moves to XL, Enter picks it, focus returns to the button.
  await button.focus();
  await page.keyboard.press("Enter");
  await expect(list).toBeVisible();
  await page.keyboard.press("End");
  await expect(list.locator("[data-size='32']")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(list).toHaveCount(0);
  await expect(button).toBeFocused();
  await expect(button).toContainText("XL");
  // Escape closes without changing anything and without clearing the selection.
  await page.keyboard.press("Enter");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Escape");
  await expect(list).toHaveCount(0);
  await expect(page.locator(".lc-node.is-selected")).toHaveCount(2);
});
