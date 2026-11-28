import { mkdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";

const SHOTS = process.env.SHOTS_DIR || path.join(path.dirname(fileURLToPath(import.meta.url)), "../out/shots");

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
    await expect(pageB.locator(".lc-overlay [data-presence-cursor], .lc-overlay [data-presence-sel], .lc-overlay [data-presence-offscreen]")).toHaveCount(0);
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

// ---- off-screen markers ---------------------------------------------------------------------------------------------

/** Same-origin JSON call from the page, so cookies and the CSRF check behave as they do for the UI. */
const api = (page, method, url, body) =>
  page.evaluate(
    async ({ method, url, body }) => {
      const r = await fetch(url, { method, headers: { "content-type": "application/json", accept: "application/json" }, body: body ? JSON.stringify(body) : undefined });
      return { status: r.status, json: await r.json().catch(() => null) };
    },
    { method, url, body },
  );

/** The world cursor that `page` sees for the remote user whose name is `name`. */
const remoteCursor = (page, name) =>
  page.evaluate((name) => {
    const { awareness } = window.__loomCanvas;
    for (const [id, s] of awareness.getStates()) {
      if (id !== awareness.clientID && s?.user?.name === name && s.cursor) return s.cursor;
    }
    return null;
  }, name);

test("markers point at collaborators who are off screen, and take you there", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  const { pageA: me } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  expect((await api(admin, "POST", `/api/boards/${board.id}/members`, { user: BOB.username, role: "editor" })).status).toBe(201);
  await login(bob, BOB);
  await bob.goto(board.url);
  await expect(connected(bob)).toHaveText("connected");
  // The observer is a second tab of the admin: its own client is skipped, the admin's first tab is not.
  await login(me, ADMIN);
  await me.goto(board.url);
  await expect(connected(me)).toHaveText("connected");

  const vpAdmin = admin.locator(".lc-viewport");
  const vpBob = bob.locator(".lc-viewport");
  // Small moves keep both cursors fresh (they fade after 5 s without one).
  let wiggle = 0;
  const nudge = async () => {
    wiggle = (wiggle + 1) % 4;
    await vpAdmin.hover({ position: { x: 360 + wiggle, y: 260 }, force: true });
    await vpBob.hover({ position: { x: 820 + wiggle, y: 520 }, force: true });
  };
  await nudge();
  await expect(me.locator("[data-presence-cursor][data-user-id]")).toHaveCount(2);
  await expect.poll(async () => !!(await remoteCursor(me, ADMIN.username)) && !!(await remoteCursor(me, BOB.username))).toBe(true);

  const markers = me.locator("[data-presence-offscreen][data-user-id]:visible");
  const adminMarker = me.locator(`[data-presence-offscreen][data-user-id][aria-label^="${ADMIN.username} "]:visible`);
  const adminCursor = me.locator("[data-presence-cursor][data-user-id]:visible").filter({ hasText: ADMIN.username });
  await expect(markers).toHaveCount(0); // everyone is on screen

  await test.step("panned far away, the admin's cursor becomes a marker on the left edge pointing at it", async () => {
    const v = await view(me);
    await me.evaluate((v) => window.__loomCanvas.ui.view.set({ x: v.x + 6000, y: v.y, zoom: v.zoom }), v);
    await nudge();
    await expect(markers).toHaveCount(2);
    await expect(me.locator("[data-presence-cursor]:visible")).toHaveCount(0);
    await expect(adminMarker).toHaveAttribute("data-edge", "left");
    await expect(adminMarker).toHaveAttribute("title", `${ADMIN.username} is off to the left — click to go there`);
    await expect(adminMarker).toHaveAttribute("aria-label", `${ADMIN.username} is off to the left — click to go there`);

    // It sits just inside the left edge, and its arrow points at the cursor's screen position.
    const vp = await me.locator(".lc-viewport").boundingBox();
    const box = await adminMarker.boundingBox();
    const mx = box.x + box.width / 2 - vp.x;
    const my = box.y + box.height / 2 - vp.y;
    expect(mx).toBeGreaterThan(0);
    expect(mx).toBeLessThan(60);
    const w = await remoteCursor(me, ADMIN.username);
    const nv = await view(me);
    const target = { x: w.x * nv.zoom + nv.x, y: w.y * nv.zoom + nv.y };
    const want = (Math.atan2(target.y - my, target.x - mx) * 180) / Math.PI;
    const got = parseFloat(await adminMarker.evaluate((el) => el.style.getPropertyValue("--lc-pr-angle")));
    const diff = Math.abs(((got - want + 540) % 360) - 180);
    expect(diff).toBeLessThan(5);
  });

  await test.step("clicking the marker glides there and the cursor comes back into view", async () => {
    await nudge();
    await adminMarker.click();
    await expect(adminCursor).toHaveCount(1, { timeout: 5_000 });
    await expect(adminMarker).toHaveCount(0);
    // Centred: the cursor tip ends near the middle of the viewport.
    const vp = await me.locator(".lc-viewport").boundingBox();
    await expect
      .poll(async () => {
        const b = await adminCursor.boundingBox();
        return b ? Math.hypot(b.x - vp.x - vp.width / 2, b.y - vp.y - vp.height / 2) : 1e9;
      }, { timeout: 5_000 })
      .toBeLessThan(40);
  });

  await test.step("two people on different edges, light and dark", async () => {
    // Zoomed right in between the two cursors: the admin falls off to the left, bob to the right.
    const a = await remoteCursor(me, ADMIN.username);
    const b = await remoteCursor(me, BOB.username);
    const size = await me.evaluate(() => window.__loomCanvas.ui.size.get());
    const zoom = 8;
    const c = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
    await me.evaluate((v) => window.__loomCanvas.ui.view.set(v), { x: size.w / 2 - c.x * zoom, y: size.h / 2 - c.y * zoom, zoom });
    await nudge();
    await expect(markers).toHaveCount(2);
    const edges = await markers.evaluateAll((els) => els.map((el) => el.getAttribute("data-edge")).sort());
    expect(edges).toEqual(["left", "right"]);
    mkdirSync(SHOTS, { recursive: true });
    for (const scheme of ["light", "dark"]) {
      await me.emulateMedia({ colorScheme: scheme });
      await nudge();
      await adminMarker.hover(); // shows the full name beside the initials
      await me.waitForTimeout(300);
      await me.screenshot({ path: path.join(SHOTS, `offscreen-markers-${scheme}.png`) });
    }
  });

  await test.step("hiding others' activity hides the markers too", async () => {
    await setToggle(me, "show-others", false);
    await expect(me.locator("[data-presence-offscreen]")).toHaveCount(0);
    await nudge();
    await me.waitForTimeout(300);
    await expect(me.locator("[data-presence-offscreen]")).toHaveCount(0);
    await setToggle(me, "show-others", true);
    await nudge();
    await expect(markers).toHaveCount(2);
  });

  await test.step("someone who stops sharing loses their marker", async () => {
    await setToggle(bob, "share-mine", false);
    await expect(markers).toHaveCount(1);
    await expect(adminMarker).toHaveCount(1);
    await setToggle(bob, "share-mine", true);
  });
});
