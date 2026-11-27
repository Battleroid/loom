import { test, expect, ADMIN, login, newBoard, twoContexts, expectEditorText, connected, saveState } from "../helpers.mjs";

const TEXT = "hello loom";

test("two sessions on one board see a note, its text and its moves", async ({ browser }) => {
  const { pageA, pageB } = await twoContexts(browser);

  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");

  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  // A double-clicks empty canvas: a note appears.
  const viewport = pageA.locator(".lc-viewport");
  await viewport.dblclick({ position: { x: 300, y: 250 } });
  const nodeA = pageA.locator("[data-node-id][data-node-type=note]");
  await expect(nodeA).toHaveCount(1);
  await nodeA.locator("[data-note-editor]").click();
  await pageA.keyboard.type(TEXT);

  // B sees the node with the text.
  const nodeB = pageB.locator("[data-node-id]");
  await expect(nodeB).toHaveCount(1);
  await expectEditorText(nodeB.locator("[data-note-editor]"), TEXT);

  // Leave edit mode, then drag the note about 200px right, grabbing its top-left corner.
  await viewport.click({ position: { x: 900, y: 700 } });
  const x0 = Number(await nodeB.getAttribute("data-x"));
  const y0 = Number(await nodeB.getAttribute("data-y"));
  const box = await nodeA.boundingBox();
  const grab = { x: box.x + 4, y: box.y + 4 };
  await pageA.mouse.move(grab.x, grab.y);
  await pageA.mouse.down();
  await pageA.mouse.move(grab.x + 100, grab.y, { steps: 10 });
  await pageA.mouse.move(grab.x + 200, grab.y, { steps: 10 });
  await pageA.mouse.up();

  await expect
    .poll(async () => Number(await nodeB.getAttribute("data-x")) - x0, { timeout: 10_000 })
    .toBeGreaterThan(170);
  expect(Number(await nodeB.getAttribute("data-x")) - x0).toBeLessThan(230);
  expect(Math.abs(Number(await nodeB.getAttribute("data-y")) - y0)).toBeLessThan(20);

  await expect(connected(pageA)).toHaveText("connected");
  await expect(connected(pageB)).toHaveText("connected");

  // persist.spec.mjs checks this board after run.sh restarts sync.
  await expect(async () => {
    expect(await nodeA.getAttribute("data-x")).toBe(await nodeB.getAttribute("data-x"));
  }).toPass();
  saveState({
    url: board.url,
    text: TEXT,
    x: Number(await nodeB.getAttribute("data-x")),
    y: Number(await nodeB.getAttribute("data-y")),
  });
  // Sync posts pending updates every second; let the last move reach loom before the restart.
  await pageA.waitForTimeout(2500);
});
