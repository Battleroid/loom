// Guests see collaborators anonymised (docs/contracts.md §Awareness handling): an anonymous view-link guest sees
// the admin's cursor as "Collaborator" with a hashed id, while bob, an editor, sees the admin's real name.
import { mkdirSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const SHOTS = process.env.SHOTS_DIR || path.join(here, "../out/shots");

/** Same-origin JSON call from the page, so cookies and the CSRF check behave as they do for the UI. */
const api = (page, method, url, body) =>
  page.evaluate(
    async ({ method, url, body }) => {
      const r = await fetch(url, { method, headers: { "content-type": "application/json", accept: "application/json" }, body: body ? JSON.stringify(body) : undefined });
      return { status: r.status, json: await r.json().catch(() => null) };
    },
    { method, url, body },
  );

test("a view-link guest sees cursors as Collaborator; an editor sees real names", async ({ browser }) => {
  test.setTimeout(120_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  const { pageA: guest } = await twoContexts(browser);

  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");

  // bob becomes an editor through the members API; the guest gets a view link.
  const add = await api(admin, "POST", `/api/boards/${board.id}/members`, { user: BOB.username, role: "editor" });
  expect(add.status).toBe(201);
  const link = await api(admin, "POST", `/api/boards/${board.id}/links`, { kind: "view", label: "guests" });
  expect(link.status).toBe(201);

  await login(bob, BOB);
  await bob.goto(board.url);
  await expect(connected(bob)).toHaveText("connected");
  await expect(bob.locator("#canvas-root")).toHaveAttribute("data-role", "editor");

  await guest.goto(link.json.url);
  await guest.waitForURL(`**/b/${board.id}`);
  await expect(connected(guest)).toHaveText("connected");
  await expect(guest.locator("#canvas-root")).toHaveAttribute("data-role", "viewer");
  // One "view only" badge: the template chrome's, not a second one from the canvas.
  await expect(guest.getByText(/view only/i)).toHaveCount(1);
  await expect(guest.locator("#board-chrome [data-view-only]")).toBeVisible();

  // The admin and bob move their pointers (bob's goes on the other side of the board).
  const vpAdmin = admin.locator(".lc-viewport");
  await vpAdmin.hover({ position: { x: 380, y: 260 } });
  await vpAdmin.hover({ position: { x: 420, y: 280 }, force: true });
  const vpBob = bob.locator(".lc-viewport");
  await vpBob.hover({ position: { x: 820, y: 520 } });
  await vpBob.hover({ position: { x: 860, y: 540 }, force: true });

  await test.step("bob sees the admin by name", async () => {
    const cursors = bob.locator("[data-presence-cursor]");
    await expect(cursors.filter({ hasText: "e2e-admin" })).toHaveCount(1, { timeout: 10_000 });
    await expect(bob.locator(`[data-presence-avatar][data-user-id^="p:"]`)).toHaveCount(0);
  });

  await test.step("the guest sees both as Collaborator, with opaque ids", async () => {
    const cursors = guest.locator("[data-presence-cursor]");
    await expect(cursors).toHaveCount(2, { timeout: 10_000 });
    await expect(cursors.filter({ hasText: "Collaborator" })).toHaveCount(2);
    for (const id of await cursors.evaluateAll((els) => els.map((e) => e.getAttribute("data-user-id")))) expect(id).toMatch(/^p:[A-Za-z0-9_-]{16}$/);
    const text = await guest.locator("#canvas-root").innerText();
    expect(text).not.toContain("e2e-admin");
    expect(text).not.toContain(BOB.username);
    // Nothing the guest holds in awareness names anyone.
    const states = await guest.evaluate(() => JSON.stringify([...window.__loomCanvas.awareness.getStates().values()]));
    expect(states).not.toContain("e2e-admin");
    expect(states).not.toContain(BOB.username);
    expect(states).not.toMatch(/"avatar":"[^"]/);
    const avatars = guest.locator("[data-presence-avatar]");
    await expect(avatars).toHaveCount(2);
    await expect(avatars.locator(".lc-pr-avatar__letters").first()).toHaveText("C");
  });

  await test.step("bob sees the guest as Guest", async () => {
    await guest.locator(".lc-viewport").hover({ position: { x: 600, y: 300 } });
    await guest.locator(".lc-viewport").hover({ position: { x: 620, y: 320 }, force: true });
    await expect(bob.locator("[data-presence-cursor]").filter({ hasText: "Guest" })).toHaveCount(1, { timeout: 10_000 });
  });

  await test.step("screenshots of the guest's view, light and dark", async () => {
    mkdirSync(SHOTS, { recursive: true });
    for (const scheme of ["light", "dark"]) {
      await guest.emulateMedia({ colorScheme: scheme });
      await vpAdmin.hover({ position: { x: 400, y: 270 }, force: true });
      await vpBob.hover({ position: { x: 840, y: 530 }, force: true });
      await expect(guest.locator("[data-presence-cursor]").filter({ hasText: "Collaborator" })).toHaveCount(2);
      await guest.waitForTimeout(300);
      await guest.screenshot({ path: path.join(SHOTS, `guest-collaborators-${scheme}.png`) });
      await guest.locator("[data-presence-strip]").screenshot({ path: path.join(SHOTS, `avatar-strip-guest-${scheme}.png`) });
      // bob's strip: two-letter initials ("EA" for e2e-admin) clear of the status dot.
      await bob.emulateMedia({ colorScheme: scheme });
      await expect(bob.locator(".lc-pr-avatar__letters").filter({ hasText: /^EA$/ })).toHaveCount(1);
      await bob.locator("[data-presence-strip]").screenshot({ path: path.join(SHOTS, `avatar-strip-${scheme}.png`) });
    }
  });
});

test("a role change reaches #canvas-root[data-role] and switches edit mode live", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  const add = await api(admin, "POST", `/api/boards/${board.id}/members`, { user: BOB.username, role: "viewer" });
  expect(add.status).toBe(201);
  const bobId = add.json.members.find((m) => m.username === BOB.username).id;

  await login(bob, BOB);
  await bob.goto(board.url);
  await expect(connected(bob)).toHaveText("connected");
  const root = bob.locator("#canvas-root");
  await expect(root).toHaveAttribute("data-role", "viewer");
  await expect(bob.locator("[data-tool=note]")).toHaveCount(0);

  // Promoted: the 4012 reconnect brings the editor ticket, and the canvas becomes editable without a reload.
  expect((await api(admin, "PUT", `/api/boards/${board.id}/members/${bobId}`, { role: "editor" })).status).toBe(200);
  await expect(root).toHaveAttribute("data-role", "editor", { timeout: 15_000 });
  await expect(connected(bob)).toHaveText("connected");
  await expect(bob.locator("[data-tool=note]")).toHaveCount(1);
  await bob.locator(".lc-viewport").dblclick({ position: { x: 400, y: 300 } });
  await expect(admin.locator("[data-node-id][data-node-type=note]")).toHaveCount(1, { timeout: 10_000 });
  await bob.keyboard.press("Escape");

  // Demoted again: read-only at once.
  expect((await api(admin, "PUT", `/api/boards/${board.id}/members/${bobId}`, { role: "viewer" })).status).toBe(200);
  await expect(root).toHaveAttribute("data-role", "viewer", { timeout: 15_000 });
  await expect(bob.locator("[data-tool=note]")).toHaveCount(0);
  await bob.locator(".lc-viewport").dblclick({ position: { x: 700, y: 450 } });
  await bob.waitForTimeout(500);
  await expect(admin.locator("[data-node-id][data-node-type=note]")).toHaveCount(1);
});
