import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected, menuItem } from "../helpers.mjs";

async function shoot(page, name, fullPage = true) {
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(400); // let the theme transition settle
    await page.screenshot({ path: `out/shots/int-go-${name}-${scheme}.png`, fullPage });
  }
}

async function postJSON(page, url, body) {
  return page.evaluate(
    async ([url, body]) => {
      const r = await fetch(url, { method: "POST", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: JSON.stringify(body) });
      return { status: r.status, body: await r.json().catch(() => null) };
    },
    [url, body],
  );
}

// Site admins see everyone's projects; an owner archives a project, finds
// it behind "Show archived" and restores it.
test("all projects, archive and restore", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  await login(admin, ADMIN);
  await login(bob, BOB);
  const board = await newBoard(bob);

  await admin.goto("/");
  const listed = admin.locator("[data-admin-projects] [data-admin-project-id]").filter({ hasText: board.projectName });
  await expect(listed).toBeVisible();
  await expect(listed).toContainText(BOB.username);
  await expect(listed.locator(`a[href="/b/${board.id}"]`)).toBeVisible();
  await shoot(admin, "all-projects");
  await bob.goto("/");
  await expect(bob.locator("[data-admin-projects]")).toHaveCount(0);

  const section = bob.locator("[data-project-id]").filter({ hasText: board.projectName });
  await menuItem(section, "[data-project-more]", "[data-project-archive]");
  await bob.getByRole("button", { name: "Archive project" }).click();
  await expect(section).toHaveCount(0);
  await bob.getByRole("switch", { name: "Show archived" }).click();
  await bob.waitForURL(/archived=1/);
  const archived = bob.locator("[data-archived-project-id]").filter({ hasText: board.projectName });
  await expect(archived).toBeVisible();
  await shoot(bob, "archived");
  await bob.goto(`/b/${board.id}`);
  await expect(bob.locator("#canvas-root")).toHaveCount(0); // archived boards don't open
  await bob.goto("/?archived=1");
  await menuItem(archived, "[data-archived-more]", "[data-project-restore]");
  await expect(bob.locator("[data-project-id]").filter({ hasText: board.projectName })).toBeVisible();
  await expect(bob.locator("[data-archived-project-id]").filter({ hasText: board.projectName })).toHaveCount(0);
  await bob.goto(`/b/${board.id}`);
  await expect(connected(bob)).toHaveText("connected");
});

// The pages this branch adds, for the record: an edit link's Join page, the
// temporary-password page, and the board chrome after a promotion to owner.
test("join, password and live chrome screens", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  await login(admin, ADMIN);
  await login(bob, BOB);
  const board = await newBoard(admin);
  const link = await postJSON(admin, `/api/boards/${board.id}/links`, { kind: "edit", label: "spring crew" });
  expect(link.status).toBe(201);
  await bob.goto(link.body.url);
  await expect(bob.locator("form[data-form=join]")).toContainText("spring crew");
  await shoot(bob, "join", false);
  await bob.locator("a[data-join-cancel]").click();
  await bob.waitForURL((u) => u.pathname === "/");

  // bob is made a viewer, then an owner while the board is open: the badge
  // goes and the Share button appears, without a reload.
  const add = await postJSON(admin, `/api/boards/${board.id}/members`, { user: BOB.username, role: "viewer" });
  expect(add.status).toBe(201);
  await bob.goto(`/b/${board.id}`);
  await expect(connected(bob)).toHaveText("connected");
  await expect(bob.locator("#board-chrome [data-view-only]")).toBeVisible();
  await expect(bob.locator("#board-chrome button[data-share-open]")).toBeHidden();
  const users = await admin.evaluate(async () => (await fetch(`/api/users?q=${encodeURIComponent("e2e-bob")}`)).json());
  const bobID = users.users.find((u) => u.username === "e2e-bob").id;
  const promote = await admin.evaluate(
    async ([board, user]) => (await fetch(`/api/boards/${board}/members/${user}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ role: "owner" }) })).status,
    [board.id, bobID],
  );
  expect(promote).toBe(200);
  await expect(bob.locator("#canvas-root")).toHaveAttribute("data-role", "owner", { timeout: 15_000 });
  await expect(bob.locator("#board-chrome [data-view-only]")).toHaveCount(0);
  await expect(bob.locator("#board-chrome button[data-share-open]")).toBeVisible();
  await bob.locator("#board-chrome button[data-share-open]").click();
  await expect(bob.locator("#share-dialog [data-member-row]").first()).toBeVisible();
  await shoot(bob, "promoted-owner", false);

  const name = `e2e-p${Math.random().toString(36).slice(2, 7)}`;
  const made = await postJSON(admin, "/api/admin/users", { username: name, password: "a temporary password" });
  expect(made.status).toBe(201);
  expect(made.body.user.mustChangePassword).toBe(true);
  const { pageA: fresh } = await twoContexts(browser);
  await login(fresh, { username: name, password: "a temporary password" });
  await fresh.waitForURL(/\/password/);
  await shoot(fresh, "password", false);
});

// A signed-in guest (on a view link, no role of their own) who is made an
// editor gets the editor role on the open board, without a reload: their
// guest socket is nudged to fetch a fresh ticket.
test("a signed-in guest made an editor can edit without a reload", async ({ browser }) => {
  test.setTimeout(60_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  await login(admin, ADMIN);
  await login(bob, BOB);
  const board = await newBoard(admin);
  const view = await postJSON(admin, `/api/boards/${board.id}/links`, { kind: "view" });
  expect(view.status).toBe(201);
  await bob.goto(view.body.url);
  await bob.waitForURL(`**/b/${board.id}`);
  await expect(connected(bob)).toHaveText("connected");
  await expect(bob.locator("#board-chrome [data-view-only]")).toBeVisible();
  await expect(bob.locator("[data-tool=note]")).toHaveCount(0);
  const add = await postJSON(admin, `/api/boards/${board.id}/members`, { user: BOB.username, role: "editor" });
  expect(add.status).toBe(201);
  await expect(bob.locator("[data-tool=note]")).toBeVisible({ timeout: 15_000 });
  await expect(bob.locator("#canvas-root")).toHaveAttribute("data-role", "editor");
  await expect(bob.locator("#board-chrome [data-view-only]")).toHaveCount(0);
  await expect(connected(bob)).toHaveText("connected");
});
