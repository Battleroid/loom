// Edit links sent to people who already hold a view link (the "endless sign-in" report). Edit links need an account
// and loom has no sign-up, so an anonymous visitor used to land on a bare sign-in form every time they tried the
// link. Now they get a page that says what the link needs and whom to ask, with Sign in (back to the link) and,
// when they hold a view grant, the way back to the board. Every sequence also checks where the person ends up.
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";

async function api(page, method, url, body) {
  return page.evaluate(
    async ({ method, url, body }) => {
      const r = await fetch(url, { method, headers: { "content-type": "application/json", accept: "application/json" }, body: body ? JSON.stringify(body) : undefined });
      return { status: r.status, json: await r.json().catch(() => null) };
    },
    { method, url, body },
  );
}

async function shoot(page, name) {
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `out/shots/invite-loop-${name}-${scheme}.png` });
  }
  await page.evaluate(() => document.documentElement.removeAttribute("data-theme"));
}

/** Every document the page loads, as "METHOD path status", for the redirect chain in a failure message. */
function chain(page) {
  const seen = [];
  page.on("response", (res) => {
    const req = res.request();
    if (req.resourceType() === "document") seen.push(`${req.method()} ${new URL(req.url()).pathname} ${res.status()}`);
  });
  return seen;
}

const signInPage = (page) => page.locator("[data-edit-signin]");
const loginForm = (page) => page.locator("form[data-form=login]");

async function signIn(page, user) {
  const form = loginForm(page);
  await form.locator("input[name=username]").fill(user.username);
  await form.locator("input[name=password]").fill(user.password);
  await form.locator("button[type=submit]").click();
  await expect(form).toHaveCount(0);
}

async function expectBoard(page, board, role) {
  await page.waitForURL(`**/b/${board.id}`);
  await expect(connected(page)).toHaveText("connected");
  await expect(page.locator("#canvas-root")).toHaveAttribute("data-role", role);
}

async function setup(browser) {
  const { pageA: admin } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  const view = await api(admin, "POST", `/api/boards/${board.id}/links`, { kind: "view", label: "guests" });
  const edit = await api(admin, "POST", `/api/boards/${board.id}/links`, { kind: "edit", label: "crew" });
  expect(view.status).toBe(201);
  expect(edit.status).toBe(201);
  return { admin, board, viewURL: view.json.url, editURL: edit.json.url, editPath: new URL(edit.json.url).pathname };
}

test("no account: the edit link explains itself and the board keeps working", async ({ browser }) => {
  test.setTimeout(90_000);
  const { board, viewURL, editURL, editPath } = await setup(browser);
  const { pageA: guest, pageB: stranger } = await twoContexts(browser);
  const seen = chain(guest);

  await guest.goto(viewURL);
  await expectBoard(guest, board, "viewer");
  // The chrome's Sign in comes back to this board.
  await expect(guest.locator("#board-chrome a[data-guest-signin]")).toHaveAttribute("href", `/login?next=%2Fb%2F${board.id}`);

  // The edit link, three times: the explanation each time, never the bare sign-in form.
  for (let i = 0; i < 3; i++) {
    await guest.goto(editURL);
    await expect(signInPage(guest), seen.join(" → ")).toBeVisible();
    await expect(loginForm(guest)).toHaveCount(0);
    expect(new URL(guest.url()).pathname).toBe(editPath);
    await expect(signInPage(guest)).toContainText(board.boardName);
    await expect(signInPage(guest)).toContainText(board.projectName);
    await expect(signInPage(guest).locator("[data-join-noaccount]")).toContainText(`Ask ${ADMIN.username} for an invite`);
    if (i === 0) await shoot(guest, "edit-link-signed-out");
    await guest.locator("a[data-join-view]").click();
    await expectBoard(guest, board, "viewer");
    await expect(guest.locator("#board-chrome [data-view-only]")).toBeVisible();
  }

  // Sign in leads to the form, which would come back to the link.
  await guest.goto(editURL);
  await guest.locator("a[data-join-signin]").click();
  await guest.waitForURL(/\/login\?next=/);
  await expect(loginForm(guest).locator("input[name=next]")).toHaveValue(editPath);

  // Without a view grant there is no way back to offer, only the explanation.
  await stranger.goto(editURL);
  await expect(signInPage(stranger)).toBeVisible();
  await expect(stranger.locator("a[data-join-view]")).toHaveCount(0);
  await expect(stranger.locator("a[data-join-signin]")).toBeVisible();
});

test("existing account: view link, then edit link, sign in, join, editor", async ({ browser }) => {
  test.setTimeout(90_000);
  const { board, viewURL, editURL, editPath } = await setup(browser);
  const { pageA: bob, a } = await twoContexts(browser);
  const seen = chain(bob);

  await bob.goto(viewURL);
  await expectBoard(bob, board, "viewer");
  await bob.goto(editURL);
  await bob.locator("a[data-join-signin]").click();
  await signIn(bob, BOB);
  // Back on the link, signed in: the Join page.
  const join = bob.locator("form[data-form=join]");
  await expect(join, seen.join(" → ")).toBeVisible();
  expect(new URL(bob.url()).pathname).toBe(editPath);
  await join.locator("button[data-join]").click();
  await expectBoard(bob, board, "editor");
  await expect(bob.locator("[data-view-only]")).toHaveCount(0);
  await expect(bob.locator("[data-tool=note]")).toBeVisible();
  // The guest grant is gone: it would only ever be ignored.
  expect((await a.context.cookies()).filter((c) => c.name === "loom_view")).toEqual([]);

  // A member opening either link goes straight to the board as themselves.
  await bob.goto(editURL);
  await expectBoard(bob, board, "editor");
  await bob.goto(viewURL);
  await expectBoard(bob, board, "editor");
  expect((await a.context.cookies()).filter((c) => c.name === "loom_view")).toEqual([]);
  await bob.reload();
  await expectBoard(bob, board, "editor");
});

test("signed in from the guest board, then the edit link", async ({ browser }) => {
  test.setTimeout(90_000);
  const { board, viewURL, editURL } = await setup(browser);
  const { pageA: bob } = await twoContexts(browser);

  // A guest signs in from the board chrome and comes back to the board, still a guest (no role of their own).
  await bob.goto(viewURL);
  await expectBoard(bob, board, "viewer");
  await bob.locator("#board-chrome a[data-guest-signin]").click();
  await signIn(bob, BOB);
  await expectBoard(bob, board, "viewer");
  await expect(bob.locator("#board-chrome a[data-guest-signin]")).toHaveCount(0);

  // Then the edit link, while still holding the view grant: the Join page, then an editor.
  await bob.goto(editURL);
  await expect(signInPage(bob)).toHaveCount(0);
  await bob.locator("form[data-form=join] button[data-join]").click();
  await expectBoard(bob, board, "editor");
  await bob.reload();
  await expectBoard(bob, board, "editor");
});

test("a new account with a temporary password comes back to the link", async ({ browser }) => {
  test.setTimeout(90_000);
  const { admin, board, viewURL, editURL, editPath } = await setup(browser);
  const suffix = Math.random().toString(36).slice(2, 8);
  const ivy = { username: `ivy-${suffix}`, password: `temporary-${suffix}` };
  expect((await api(admin, "POST", "/api/admin/users", ivy)).status).toBe(201);
  const { pageA: page } = await twoContexts(browser);
  const seen = chain(page);

  await page.goto(viewURL);
  await expectBoard(page, board, "viewer");
  await page.goto(editURL);
  await page.locator("a[data-join-signin]").click();
  await signIn(page, ivy);
  // The password gate keeps where they were going.
  const pw = page.locator("form[data-form=password-change]");
  await expect(pw, seen.join(" → ")).toBeVisible();
  await page.locator("#pw-current").fill(ivy.password);
  await page.locator("#pw-new").fill(`${ivy.password}-own`);
  await pw.locator("button[type=submit]").first().click();
  await expect(page.locator("form[data-form=join]"), seen.join(" → ")).toBeVisible();
  expect(new URL(page.url()).pathname).toBe(editPath);
  await page.locator("form[data-form=join] button[data-join]").click();
  await expectBoard(page, board, "editor");
});
