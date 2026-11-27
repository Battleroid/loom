import { test, expect, ADMIN, login, newBoard, twoContexts, connected } from "../helpers.mjs";

// Both contexts sign in as the same user (one account, two tabs): the strip collapses by user, and our own client
// is skipped by awareness client id, so B still sees A's cursor, outline and avatar.

async function openToggles(page) {
  const pop = page.locator("#lc-pr-pop");
  if (!(await pop.isVisible())) await page.locator("[data-presence-settings]").click();
  await expect(pop).toBeVisible();
}

async function setToggle(page, which, on) {
  await openToggles(page);
  const sw = page.locator(`[data-presence-toggle=${which}]`);
  if ((await sw.isChecked()) !== on) await sw.click();
  await expect(sw).toBeChecked({ checked: on });
  await page.keyboard.press("Escape");
}

const view = (page) => page.evaluate(() => window.__loomCanvas.ui.view.get());

test("remote cursors, selections and the two activity switches", async ({ browser }) => {
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  const vpA = pageA.locator(".lc-viewport");
  const vpB = pageB.locator(".lc-viewport");
  const cursorOnB = pageB.locator("[data-presence-cursor][data-user-id]");
  const selOnB = pageB.locator("[data-presence-sel]");
  const avatarOnB = pageB.locator("[data-presence-avatar]");

  await test.step("B sees A's cursor label where A's pointer is", async () => {
    await vpA.hover({ position: { x: 300, y: 220 } });
    await vpA.hover({ position: { x: 420, y: 260 }, force: true });
    await expect(cursorOnB).toHaveCount(1);
    await expect(cursorOnB).toContainText(/\S/);
    const [va, vb] = [await view(pageA), await view(pageB)];
    const world = { x: (420 - va.x) / va.zoom, y: (260 - va.y) / va.zoom };
    const want = { x: world.x * vb.zoom + vb.x, y: world.y * vb.zoom + vb.y };
    const boxVp = await vpB.boundingBox();
    await expect
      .poll(async () => {
        const b = await cursorOnB.boundingBox();
        return b ? Math.hypot(b.x - boxVp.x - want.x, b.y - boxVp.y - want.y) : 1e9;
      }, { timeout: 10_000 })
      .toBeLessThan(4);
    await expect(avatarOnB).toHaveCount(1);
    await expect(avatarOnB).not.toHaveAttribute("data-muted", /.*/);
  });

  let nodeId;
  await test.step("A selects a note and B sees the outline", async () => {
    await pageA.locator("[data-tool=note]").click();
    const note = pageA.locator("[data-node-id][data-node-type=note]");
    await expect(note).toHaveCount(1);
    await pageA.keyboard.type("presence");
    await pageA.keyboard.press("Escape"); // leaves the editor, keeps the selection
    nodeId = await note.getAttribute("data-node-id");
    await expect(pageB.locator(`[data-node-id="${nodeId}"][data-node-type]`)).toHaveCount(1);
    await expect(pageB.locator(`[data-presence-sel][data-presence-node="${nodeId}"]`)).toBeVisible();
  });

  await test.step("A stops sharing: the cursor and outline go, the avatar stays muted", async () => {
    await vpA.hover({ position: { x: 600, y: 420 } });
    await expect(cursorOnB).toHaveCount(1);
    await setToggle(pageA, "share-mine", false);
    await expect(cursorOnB).toHaveCount(0);
    await expect(selOnB).toHaveCount(0);
    await expect(avatarOnB).toHaveCount(1);
    await expect(avatarOnB).toHaveAttribute("data-muted", "");
    // Moving on A publishes nothing now.
    await vpA.hover({ position: { x: 640, y: 440 } });
    await pageB.waitForTimeout(300);
    await expect(cursorOnB).toHaveCount(0);
  });

  await test.step("A's choice survives a reload", async () => {
    await pageA.reload();
    await expect(connected(pageA)).toHaveText("connected");
    await openToggles(pageA);
    await expect(pageA.locator("[data-presence-toggle=share-mine]")).not.toBeChecked();
    await pageA.keyboard.press("Escape");
    await vpA.hover({ position: { x: 610, y: 430 } });
    await expect(avatarOnB).toHaveCount(1);
    await expect(avatarOnB).toHaveAttribute("data-muted", "");
    await pageB.waitForTimeout(300);
    await expect(cursorOnB).toHaveCount(0);
  });

  await test.step("B hides others' activity: the overlay is empty", async () => {
    await setToggle(pageA, "share-mine", true);
    await vpA.hover({ position: { x: 500, y: 360 } });
    await expect(cursorOnB).toHaveCount(1);
    await expect(avatarOnB).not.toHaveAttribute("data-muted", /.*/);
    await setToggle(pageB, "show-others", false);
    await expect(pageB.locator(".lc-overlay [data-presence-cursor], .lc-overlay [data-presence-sel]")).toHaveCount(0);
    await vpA.hover({ position: { x: 520, y: 380 } });
    await pageB.waitForTimeout(300);
    await expect(pageB.locator(".lc-overlay [data-presence-cursor], .lc-overlay [data-presence-sel]")).toHaveCount(0);
    // Document changes still apply.
    await pageA.locator("[data-tool=note]").click();
    await pageA.keyboard.press("Escape");
    await expect(pageB.locator("[data-node-id][data-node-type=note]")).toHaveCount(2);
    await expect(pageB.locator(".lc-overlay [data-presence-sel]")).toHaveCount(0);
    await expect(avatarOnB).toHaveCount(1);
  });
});
