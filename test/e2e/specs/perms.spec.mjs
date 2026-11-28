import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, expectEditorText, connected, menuItem } from "../helpers.mjs";

const TEXT = "for your eyes only";

// Opens the share dialog (re-opening it reloads members and links).
async function openShare(page) {
  const dlg = page.locator("#share-dialog");
  if (await dlg.isVisible()) await dlg.getByRole("button", { name: "Done" }).click();
  await page.locator("button[data-share-open]").click();
  await expect(dlg).toBeVisible();
  await expect(dlg.locator("[data-members] [data-member-row]").first()).toBeVisible();
  return dlg;
}

async function createLink(dlg, kind) {
  const url = dlg.locator("[data-link-url]");
  const before = await url.inputValue();
  await dlg.locator("select[data-link-kind]").selectOption(kind);
  await dlg.locator("[data-link-create]").click();
  await expect(url).toHaveValue(/\/s\/[A-Za-z0-9_-]{43}$/);
  await expect(url).not.toHaveValue(before);
  return url.inputValue();
}

const notes = (page) => page.locator("[data-node-id][data-node-type=note]");

test("view links, edit links, revoke and demote", async ({ browser }) => {
  test.setTimeout(150_000);
  const { pageA: admin, pageB: guest } = await twoContexts(browser);
  const { pageA: bob } = await twoContexts(browser);

  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  await expect(admin.locator("[data-view-only]")).toHaveCount(0);

  // The admin writes a note.
  await admin.locator(".lc-viewport").dblclick({ position: { x: 300, y: 250 } });
  await expect(notes(admin)).toHaveCount(1);
  await notes(admin).locator("[data-note-editor]").click();
  await admin.keyboard.type(TEXT);
  await admin.locator(".lc-viewport").click({ position: { x: 900, y: 700 } });

  // 1. A view link, opened by an anonymous browser, shows the note.
  let dlg = await openShare(admin);
  const viewURL = await createLink(dlg, "view");
  await expect(dlg.locator("[data-link-row][data-link-kind=view]")).toHaveCount(1);

  await guest.goto(viewURL);
  await guest.waitForURL(`**/b/${board.id}`);
  await expect(connected(guest)).toHaveText("connected");
  await expect(notes(guest)).toHaveCount(1);
  await expectEditorText(notes(guest).locator("[data-note-editor]"), TEXT);

  // 2. The guest sees "View only", and double-clicking adds nothing.
  await expect(guest.locator("#board-chrome [data-view-only]")).toBeVisible();
  await expect(guest.getByText(/^view only$/i)).toHaveCount(1); // the chrome badge only, not a second one in the canvas
  await expect(guest.locator("#board-chrome button[data-share-open]")).toHaveCount(0);
  await expect(guest.locator("[data-tool=note]")).toHaveCount(0);
  await guest.locator(".lc-viewport").dblclick({ position: { x: 700, y: 450 } });
  await guest.waitForTimeout(500);
  await expect(notes(guest)).toHaveCount(1);
  await expect(notes(admin)).toHaveCount(1);

  // 3. Revoking the link shuts the guest out.
  await dlg.locator("[data-link-row][data-link-kind=view] [data-link-revoke]").click();
  await admin.getByRole("button", { name: "Revoke link" }).click();
  await expect(dlg.locator("[data-link-row]")).toHaveCount(0);
  await expect(connected(guest)).toHaveText("forbidden", { timeout: 15_000 });
  await guest.reload();
  await expect(guest.locator("#canvas-root")).toHaveCount(0); // the page itself is refused now

  // 4. bob opens an edit link and signs in. The link only asks: he joins with
  // the Join button, lands on the board and adds a note.
  const editURL = await createLink(dlg, "edit");
  await bob.goto(editURL);
  await bob.locator("[data-edit-signin] a[data-join-signin]").click();
  await bob.waitForURL(/\/login\?next=/);
  const form = bob.locator("form[data-form=login]");
  await form.locator("input[name=username]").fill(BOB.username);
  await form.locator("input[name=password]").fill(BOB.password);
  await form.locator("button[type=submit]").click();
  const join = bob.locator("form[data-form=join]");
  await expect(join).toBeVisible();
  await expect(join).toContainText(board.boardName);
  await expect(join).toContainText(board.projectName);
  expect(bob.url()).toContain("/s/"); // nothing joined yet
  await bob.goto("/");
  await expect(bob.locator(`a[data-board-link][data-board-id="${board.id}"]`)).toHaveCount(0);
  await bob.goto(editURL);
  await bob.locator("form[data-form=join] button[data-join]").click();
  await bob.waitForURL(`**/b/${board.id}`);
  await expect(connected(bob)).toHaveText("connected");
  await expect(bob.locator("[data-view-only]")).toHaveCount(0);
  await expect(bob.locator("[data-tool=note]")).toBeVisible();
  await bob.locator(".lc-viewport").dblclick({ position: { x: 700, y: 450 } });
  await expect(notes(bob)).toHaveCount(2);
  await expect(notes(admin)).toHaveCount(2);

  // 5. The admin demotes bob to viewer: his socket reconnects (4012) read-only.
  dlg = await openShare(admin);
  const row = dlg.locator(`[data-member-row][data-username="${BOB.username}"]`);
  await expect(row).toHaveAttribute("data-role", "editor");
  await row.locator("select[data-member-role]").selectOption("viewer");
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toHaveAttribute("data-role", "viewer");
  await expect(bob.locator("[data-tool=note]")).toHaveCount(0, { timeout: 15_000 });
  await expect(connected(bob)).toHaveText("connected");
  // The chrome follows without a reload: one "View only" badge, in the chrome.
  await expect(bob.locator("#board-chrome [data-view-only]")).toBeVisible();
  await expect(bob.locator("#canvas-root")).toHaveAttribute("data-role", "viewer");
  await expect(bob.getByText(/^view only$/i)).toHaveCount(1);
  await bob.locator(".lc-viewport").dblclick({ position: { x: 500, y: 600 } });
  await bob.waitForTimeout(500);
  await expect(notes(bob)).toHaveCount(2);
  await expect(notes(admin)).toHaveCount(2);
  // His editor is read-only now.
  const editable = await notes(bob).first().locator("[data-note-editor]").evaluate((el) => ("readOnly" in el ? !el.readOnly : el.isContentEditable));
  expect(editable).toBe(false);
});

// Screenshots for the record (test/e2e/out/shots/, not committed): the share
// dialog, a guest's view, the projects page, the admin's users page and
// settings, in light and dark.
test("perms screens", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: admin, pageB: guest } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  await admin.locator(".lc-viewport").dblclick({ position: { x: 420, y: 300 } });
  await notes(admin).locator("[data-note-editor]").click();
  await admin.keyboard.type("moodboard for the spring shoot");
  await admin.locator(".lc-viewport").click({ position: { x: 900, y: 700 } });
  const dlg = await openShare(admin);
  await dlg.locator("[data-member-add]").fill(BOB.username);
  await dlg.locator("[data-member-add-btn]").click();
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toBeVisible();
  await dlg.locator("[data-link-label]").fill("client review");
  const viewURL = await createLink(dlg, "view");
  await createLink(dlg, "edit");
  await guest.goto(viewURL);
  await expect(connected(guest)).toHaveText("connected");
  for (const scheme of ["light", "dark"]) {
    for (const p of [admin, guest]) await p.emulateMedia({ colorScheme: scheme });
    await admin.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await guest.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await admin.screenshot({ path: `out/shots/share-dialog-${scheme}.png` });
    await guest.screenshot({ path: `out/shots/guest-view-${scheme}.png` });
  }
  await dlg.getByRole("button", { name: "Done" }).click();
  for (const [path, name] of [["/", "home"], ["/admin/users", "admin-users"], ["/settings", "settings"]]) {
    await admin.goto(path);
    for (const scheme of ["light", "dark"]) {
      await admin.emulateMedia({ colorScheme: scheme });
      await admin.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
      await admin.screenshot({ path: `out/shots/${name}-${scheme}.png`, fullPage: true });
    }
  }
  expect(board.id).toBeTruthy();
});

// The projects page, the admin's users page and settings, driven by hand.
test("projects, users and settings actions", async ({ page }) => {
  test.setTimeout(90_000);
  await login(page, ADMIN);
  const board = await newBoard(page);
  await page.goto("/");
  const section = page.locator("[data-project-id]").filter({ hasText: board.projectName });
  const item = section.locator(`[data-board-item][data-board-id="${board.id}"]`);

  // Rename a board; Enter in the field saves (it must not hit Close).
  await menuItem(item, "[data-board-more]", "[data-board-rename]");
  const rename = page.locator("#rename-dialog");
  await expect(rename).toBeVisible();
  await rename.locator("[data-rename-input]").fill(`${board.boardName} renamed`);
  await rename.locator("[data-rename-input]").press("Enter");
  await expect(rename).toBeHidden();
  await expect(item.locator(".loom-board__name")).toHaveText(`${board.boardName} renamed`);

  // Project members: add bob as a viewer.
  await menuItem(section, "[data-project-more]", "[data-project-members]");
  const members = page.locator("#members-dialog");
  await expect(members.locator(`[data-member-row]`).first()).toBeVisible();
  await members.locator("[data-member-add]").fill(BOB.username);
  await members.locator("[data-member-add-role]").selectOption("viewer");
  await members.locator("[data-member-add-btn]").click();
  const bobRow = members.locator(`[data-member-row][data-username="${BOB.username}"]`);
  await expect(bobRow).toHaveAttribute("data-role", "viewer");
  await bobRow.locator("select[data-member-role]").selectOption("editor");
  await expect(members.locator(`[data-member-row][data-username="${BOB.username}"]`)).toHaveAttribute("data-role", "editor");
  await members.locator(`[data-member-row][data-username="${BOB.username}"] [data-member-remove]`).click();
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(members.locator(`[data-member-row][data-username="${BOB.username}"]`)).toHaveCount(0);
  await members.getByRole("button", { name: "Done" }).click();

  // Delete the board (type-to-confirm), then archive the project.
  await menuItem(item, "[data-board-more]", "[data-board-delete]");
  const confirm = page.getByRole("dialog", { name: /Delete/ });
  await confirm.locator("input").fill(`${board.boardName} renamed`);
  await confirm.getByRole("button", { name: "Delete board" }).click();
  await expect(item).toHaveCount(0);
  await menuItem(section, "[data-project-more]", "[data-project-archive]");
  await page.getByRole("button", { name: "Archive project" }).click();
  await expect(section).toHaveCount(0);
  await page.reload();
  await expect(page.locator("[data-project-id]").filter({ hasText: board.projectName })).toHaveCount(0);

  // Users: Cancel closes an empty form; Enter creates; disable and enable.
  await page.goto("/admin/users");
  await page.locator("[data-user-new]").click();
  const nu = page.locator("#new-user-dialog");
  await expect(nu).toBeVisible();
  await nu.getByRole("button", { name: "Cancel" }).click();
  await expect(nu).toBeHidden();
  const name = `e2e-u${Math.random().toString(36).slice(2, 7)}`;
  await page.locator("[data-user-new]").click();
  await nu.locator("input[name=username]").fill(name);
  await nu.locator("input[name=password]").fill("a first password for e2e");
  await nu.locator("input[name=password]").press("Enter");
  const row = page.locator(`[data-user-row][data-username="${name}"]`);
  await expect(row).toHaveAttribute("data-status", "active");
  await row.locator("[data-user-actions]").click(); // row actions live in its menu
  await row.locator("button[data-user-status=disabled]").click();
  await page.getByRole("button", { name: "Disable user" }).click();
  await expect(page.locator(`[data-user-row][data-username="${name}"]`)).toHaveAttribute("data-status", "disabled");
  await page.locator(`[data-user-row][data-username="${name}"] [data-user-actions]`).click();
  await page.locator(`[data-user-row][data-username="${name}"] button[data-user-status=active]`).click();
  await page.getByRole("button", { name: "Enable user" }).click();
  await expect(page.locator(`[data-user-row][data-username="${name}"]`)).toHaveAttribute("data-status", "active");

  // Settings: the display name sticks, then goes back to the username.
  await page.goto("/settings");
  const display = page.locator("[data-settings-profile] input[name=displayName]");
  await display.fill("The Admin");
  await page.locator("[data-settings-profile] button[type=submit]").click();
  await expect(page.locator("[data-settings-profile] [data-status-line]")).toHaveText("saved");
  await page.reload();
  await expect(display).toHaveValue("The Admin");
  await display.fill("");
  await page.locator("[data-settings-profile] button[type=submit]").click();
  await expect(page.locator("[data-settings-profile] [data-status-line]")).toHaveText("saved");
});

// An expired edit link acts like a revoke: bob, who joined through it, is
// shut out when it expires (his socket's se is the link's expiry), and he
// leaves the member list.
test("an expired edit link removes bob", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  await login(admin, ADMIN);
  await login(bob, BOB);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  // The dialog offers a day at least; the API takes seconds.
  const res = await admin.evaluate(async (id) => {
    const r = await fetch(`/api/boards/${id}/links`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ kind: "edit", expiresIn: 12 }),
    });
    return { status: r.status, body: await r.json() };
  }, board.id);
  expect(res.status).toBe(201);
  const madeAt = Date.now();
  await bob.goto(res.body.url);
  await bob.locator("form[data-form=join] button[data-join]").click();
  await bob.waitForURL(`**/b/${board.id}`);
  await expect(connected(bob)).toHaveText("connected");
  await expect(bob.locator("#canvas-root")).toHaveAttribute("data-role", "editor");
  await expect(bob.locator("[data-tool=note]")).toBeVisible();
  const dlg = await openShare(admin);
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toHaveAttribute("data-role", "editor");

  // At expiry his socket closes and the next ticket is refused.
  await expect(connected(bob)).toHaveText("forbidden", { timeout: 30_000 });
  expect(Date.now() - madeAt).toBeGreaterThan(10_000);
  await openShare(admin);
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toHaveCount(0);
  await bob.reload();
  await expect(bob.locator("#canvas-root")).toHaveCount(0);
  await bob.goto(res.body.url);
  await expect(bob.locator("form[data-form=join]")).toHaveCount(0); // the link is dead
});

// A user an admin creates on /admin/users signs in with the temporary
// password and must choose their own before anything else.
test("a new user changes the temporary password first", async ({ browser }) => {
  test.setTimeout(60_000);
  const { pageA: admin, pageB: fresh } = await twoContexts(browser);
  await login(admin, ADMIN);
  await admin.goto("/admin/users");
  const name = `e2e-n${Math.random().toString(36).slice(2, 7)}`;
  await admin.locator("[data-user-new]").click();
  const nu = admin.locator("#new-user-dialog");
  await nu.locator("input[name=username]").fill(name);
  await nu.locator("input[name=password]").fill("a temporary password");
  await nu.locator("input[name=password]").press("Enter");
  const row = admin.locator(`[data-user-row][data-username="${name}"]`);
  await expect(row).toBeVisible();
  await expect(row.locator("[data-temp-password]")).toBeVisible();

  await login(fresh, { username: name, password: "a temporary password" });
  await fresh.waitForURL(/\/password\?next=/);
  const form = fresh.locator("form[data-form=password-change]");
  await expect(form).toBeVisible();
  // Every API refuses until then.
  const api = await fresh.evaluate(async () => {
    const r = await fetch("/api/users", { headers: { Accept: "application/json" } });
    return { status: r.status, body: await r.json() };
  });
  expect(api.status).toBe(403);
  expect(api.body.error).toContain("temporary password");
  await fresh.goto("/settings");
  await fresh.waitForURL(/\/password\?next=%2Fsettings/);
  // Same password again is refused; a new one goes on to where they were going.
  await form.locator("input[name=current]").fill("a temporary password");
  await form.locator("input[name=new]").fill("a temporary password");
  await form.locator("button[type=submit]").first().click();
  await expect(form.locator("[data-password-err]")).toBeVisible();
  await form.locator("input[name=new]").fill("my very own password");
  await form.locator("button[type=submit]").first().click();
  await fresh.waitForURL(/\/settings/);
  await expect(fresh.locator("[data-settings-profile]")).toBeVisible();
  await fresh.goto("/");
  await expect(fresh.locator("button[data-project-new]")).toBeVisible();
  await admin.reload();
  await expect(admin.locator(`[data-user-row][data-username="${name}"] [data-temp-password]`)).toHaveCount(0);
});
