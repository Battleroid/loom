// The app shell: the header user menu, the create-project dialog, the
// "Show archived" switch, the settings Sign-in section and deleting a
// project. The e2e stack has no OIDC provider, so SSO linking itself is
// covered by Go tests (internal/accounts/ssolink_test.go); here only the
// not-configured state shows.
import { test, expect, ADMIN, login, newBoard, twoContexts, connected, menuItem, signOut } from "../helpers.mjs";

async function shoot(page, name, target, opts = {}) {
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(400); // let the theme transition settle
    await (target || page).screenshot({ path: `out/shots/ui-shell-${name}-${scheme}.png`, ...opts });
  }
  await page.emulateMedia({ colorScheme: "light" });
  await page.evaluate(() => document.documentElement.setAttribute("data-theme", "light"));
}

test("the user menu holds settings, admin, the theme and sign out", async ({ page }) => {
  await login(page, ADMIN);
  await page.goto("/");
  const button = page.locator("button[data-user-menu]");
  await expect(button.locator(".loom-bar__user")).toHaveText(ADMIN.username);
  await expect(button.locator(".pb-avatar[data-name]")).toBeVisible();
  const menu = page.locator("#user-menu");
  await expect(menu).toBeHidden();
  await button.click();
  await expect(menu).toBeVisible();
  await expect(menu.locator("a[data-nav-settings]")).toHaveAttribute("href", "/settings");
  await expect(menu.locator("a[data-nav-admin]")).toHaveAttribute("href", "/admin");
  await expect(menu.locator("[data-theme-switch] input")).toHaveCount(3);
  await expect(menu.locator("[data-version]")).toHaveText(/^loom \S+ · \S+$/);
  await shoot(page, "user-menu", page, { clip: { x: 760, y: 0, width: 520, height: 300 } });
  await page.keyboard.press("Escape");

  // With a profile picture, the menu button shows it instead of initials.
  const up = await page.evaluate(async () => {
    const c = document.createElement("canvas");
    c.width = c.height = 128;
    const g = c.getContext("2d");
    g.fillStyle = "#3a6ea5";
    g.fillRect(0, 0, 128, 128);
    g.fillStyle = "#f4c95d";
    g.beginPath();
    g.arc(64, 54, 26, 0, Math.PI * 2);
    g.fill();
    g.fillRect(24, 92, 80, 36);
    const blob = await new Promise((r) => c.toBlob(r, "image/png"));
    const res = await fetch("/api/me/avatar", { method: "POST", headers: { Accept: "application/json", "Content-Type": "application/octet-stream" }, body: blob });
    return res.status;
  });
  expect(up).toBeLessThan(300);
  try {
    await page.reload();
    await expect(button.locator("img[data-avatar-img]")).toHaveAttribute("src", /^\/avatars\//);
    await button.click();
    await expect(menu).toBeVisible();
    await shoot(page, "user-menu-photo", page, { clip: { x: 760, y: 0, width: 520, height: 300 } });
    await page.keyboard.press("Escape");
  } finally {
    await page.request.delete("/api/me/avatar").catch(() => {});
  }
  await button.click();

  await menu.locator("a[data-nav-settings]").click();
  await page.waitForURL(/\/settings/);
  await signOut(page);
  await page.goto("/");
  await expect(page).toHaveURL(/\/login/);
});

test("New project opens a dialog; Cancel closes it and Enter creates", async ({ page }) => {
  await login(page, ADMIN);
  await page.goto("/");
  const dlg = page.locator("#new-project-dialog");
  await expect(page.locator("form[data-form=new-project]")).toBeHidden();
  await page.locator("button[data-project-new]").click();
  await expect(dlg).toBeVisible();
  await expect(dlg.locator("input[name=name]")).toBeFocused();
  await dlg.getByRole("button", { name: "Cancel" }).click();
  await expect(dlg).toBeHidden();

  const name = `dialog project ${Math.random().toString(36).slice(2, 8)}`;
  await page.locator("button[data-project-new]").click();
  await expect(dlg.locator("input[name=name]")).toHaveValue("");
  await dlg.locator("input[name=name]").fill(name);
  await shoot(page, "new-project-dialog");
  await dlg.locator("input[name=name]").press("Enter");
  const section = page.locator("[data-project-id]").filter({ hasText: name });
  await expect(section).toBeVisible();

  // New board works the same way inside the project.
  await section.locator("button[data-board-new]").click();
  const boardDlg = section.locator("dialog[id^=new-board-]");
  await expect(boardDlg).toBeVisible();
  await boardDlg.locator("input[name=name]").fill("first board");
  await boardDlg.getByRole("button", { name: "Create" }).click();
  const card = page.locator("[data-project-id]").filter({ hasText: name }).locator("li.pb-coll[data-board-item]");
  await expect(card).toHaveCount(1);
  // A kit CollectionCard: a cover (the board stand-in or empty cover until a preview exists), the title link, the
  // meta line with its date, and the owner's menu outside the link. The last tile makes another board.
  await expect(card.locator(".pb-coll__cover")).toHaveCount(1);
  await expect(card.locator("h3.pb-coll__title a.pb-coll__link[data-board-link]")).toHaveText("first board");
  await expect(card.locator(".pb-coll__meta time")).toHaveAttribute("datetime", /^\d{4}-\d\d-\d\dT/);
  await expect(card.locator("button.pb-coll__menu[data-board-more]")).toHaveAttribute("aria-label", "More for first board");
  await expect(card.locator("a [data-board-more]")).toHaveCount(0);
  await expect(page.locator("[data-project-id]").filter({ hasText: name }).locator("li.pb-coll--new button[data-board-new]")).toHaveCount(1);
  await shoot(page, "projects-cards", page.locator("[data-project-id]").filter({ hasText: name }));
});

test("Show archived is a switch that lists archived projects", async ({ page }) => {
  await login(page, ADMIN);
  const board = await newBoard(page);
  await page.goto("/");
  const section = page.locator("[data-project-id]").filter({ hasText: board.projectName });
  await menuItem(section, "[data-project-more]", "[data-project-archive]");
  await page.getByRole("button", { name: "Archive project" }).click();
  await expect(section).toHaveCount(0);

  const toggle = page.getByRole("switch", { name: "Show archived" });
  await expect(toggle).not.toBeChecked();
  await expect(page.locator("[data-archived]")).toHaveCount(0);
  await toggle.click();
  await page.waitForURL(/archived=1/);
  await expect(page.getByRole("switch", { name: "Show archived" })).toBeChecked();
  const row = page.locator("[data-archived-project-id]").filter({ hasText: board.projectName });
  await expect(row).toBeVisible();
  await page.getByRole("switch", { name: "Show archived" }).click();
  await page.waitForURL((u) => !u.search.includes("archived"));
  await expect(page.locator("[data-archived]")).toHaveCount(0);
});

test("settings: Sign-in lists password, two-factor and single sign-on", async ({ page }) => {
  await login(page, ADMIN);
  await page.goto("/settings");
  const signin = page.locator("#settings-signin");
  await expect(signin.locator("[data-signin-row=password] [data-signin-state=password-set]")).toBeVisible();
  await expect(signin.locator("[data-signin-row=password] a[href='#settings-password']")).toHaveText("Change");
  await expect(signin.locator("[data-signin-row=mfa] a[href='#settings-2fa']")).toBeVisible();
  const sso = signin.locator("[data-signin-row=sso]");
  await expect(sso).toHaveAttribute("data-sso-state", "off");
  await expect(sso).toContainText("Single sign-on isn't set up on this server");
  await expect(sso).toContainText("LOOM_OIDC_");
  await expect(sso.locator("a[href='/admin/sso']")).toBeVisible();
  await expect(sso.locator("[data-sso-link]")).toHaveCount(0);
  // Every row lines up: the icons in one column, the title and its sentence
  // on one left edge, the status badge centred on the title's line.
  const geo = await signin.locator(".loom-signin .pb-item").evaluateAll((items) =>
    items.map((it) => {
      const r = (s) => it.querySelector(s).getBoundingClientRect();
      const t = r(".pb-item__title"), b = r(".pb-badge");
      return { lead: r(".pb-item__lead").x, title: t.x, desc: r(".pb-item__desc").x, off: Math.abs(b.y + b.height / 2 - (t.y + t.height / 2)) };
    }),
  );
  expect(geo).toHaveLength(3);
  for (const g of geo) {
    expect(g.lead).toBe(geo[0].lead);
    expect(g.desc).toBe(g.title);
    expect(g.off).toBeLessThan(1);
  }
  await shoot(page, "settings-signin", signin);
});

// The same section at 2x, for checking the alignment up close.
test("settings: Sign-in at 2x", async ({ browser }) => {
  const { baseURL, ignoreHTTPSErrors } = test.info().project.use;
  const context = await browser.newContext({ baseURL, ignoreHTTPSErrors, viewport: { width: 1280, height: 900 }, deviceScaleFactor: 2 });
  try {
    const page = await context.newPage();
    await login(page, ADMIN);
    await page.goto("/settings");
    await shoot(page, "settings-signin-2x", page.locator("#settings-signin"));
  } finally {
    await context.close();
  }
});

// Deleting a project takes its boards with it: the board URL answers 404
// and a socket open on it closes (4004, shown as "forbidden").
test("delete a project: its board 404s and open sockets close", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA, ADMIN);
  await login(pageB, ADMIN);
  const board = await newBoard(pageA);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  await pageA.goto("/");
  const section = pageA.locator("[data-project-id]").filter({ hasText: board.projectName });
  await menuItem(section, "[data-project-more]", "[data-project-delete]");
  const confirm = pageA.getByRole("dialog", { name: /Delete/ });
  await expect(confirm).toContainText("Every board in it will be deleted, with its media and its share links");
  const go = confirm.getByRole("button", { name: "Delete project" });
  await expect(go).toBeDisabled();
  await confirm.locator("input").fill(board.projectName);
  await go.click();
  await expect(section).toHaveCount(0);

  await expect(connected(pageB)).toHaveText("forbidden", { timeout: 15_000 });
  const res = await pageA.goto(board.url);
  expect(res.status()).toBe(404);
  await pageA.goto("/?archived=1");
  await expect(pageA.locator("body")).not.toContainText(board.projectName);
});
