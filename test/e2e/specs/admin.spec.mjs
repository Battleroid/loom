// The admin panel: a link invite made on /admin/invites and redeemed in a
// fresh browser, the New user dialog's layout, and the audit log showing what
// happened. It also takes the panel's screenshots (out/shots/admin-*).
import { test, expect, login, twoContexts, ADMIN } from "../helpers.mjs";

// The stack's loom sends to Mailpit (deploy/e2e/compose.yml); run.sh sets MAILPIT_URL.
const MAILPIT = process.env.MAILPIT_URL;
async function mailTo(request, query) {
  let found;
  await expect.poll(async () => {
    const res = await request.get(`${MAILPIT}/api/v1/search`, { params: { query } });
    return (found = res.ok() ? (await res.json()).messages[0] : undefined);
  }, { timeout: 20_000, message: `mail for ${query}` }).toBeTruthy();
  return (await request.get(`${MAILPIT}/api/v1/message/${found.ID}`)).json();
}

async function shoot(page, name, { fullPage = true } = {}) {
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    // Let dialog fades and theme transitions finish (finite ones only).
    await page.evaluate(() => Promise.all(document.getAnimations()
      .filter((a) => a.effect?.getTiming().iterations !== Infinity)
      .map((a) => a.finished.catch(() => {}))));
    await page.screenshot({ path: `out/shots/${name}-${scheme}.png`, fullPage });
  }
}

// Boxes overlap when they share any area (touching edges don't count).
const overlaps = (a, b) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;

test("a link invite makes an account that lands signed in", async ({ browser }) => {
  test.setTimeout(60_000);
  const { pageA: admin, pageB: invitee } = await twoContexts(browser);
  await login(admin, ADMIN);

  await admin.goto("/admin/invites");
  await expect(admin.locator("[data-admin-section=invites][aria-current=page]")).toBeVisible();
  // SMTP is on in the e2e stack (Mailpit): link or email; a link is the default.
  await expect(admin.locator("[data-invite-kind] input[value=link]")).toBeChecked();
  await admin.locator("[data-invite-new]").click();
  const dlg = admin.locator("#invite-dialog");
  await expect(dlg).toBeVisible();
  const email = `e2e-inv-${Math.random().toString(36).slice(2, 7)}@example.com`;
  await dlg.locator("input[name=email]").fill(email);
  await dlg.locator("select[name=expiresIn]").selectOption("86400");
  await dlg.locator("[data-invite-create]").click();
  const urlField = dlg.locator("[data-invite-url]");
  await expect(urlField).toBeVisible();
  await expect(urlField).toHaveValue(/\/invite\//);
  const inviteURL = await urlField.inputValue();
  expect(inviteURL).toMatch(/\/invite\/[A-Za-z0-9_-]{43}$/);
  await shoot(admin, "admin-invite-dialog", { fullPage: false });
  await dlg.locator("[data-invite-done]").click();
  await expect(dlg).toBeHidden();
  const row = admin.locator("[data-invite-row]").filter({ hasText: email });
  await expect(row).toHaveAttribute("data-invite-state", "pending");

  // The invitee opens it in a browser of their own and makes the account.
  const name = `e2e-i${Math.random().toString(36).slice(2, 7)}`;
  await invitee.goto(new URL(inviteURL).pathname);
  const form = invitee.locator("form[data-form=invite]");
  await expect(form.locator("input[name=email]")).toHaveValue(email);
  await form.locator("input[name=username]").fill(name);
  await form.locator("input[name=displayName]").fill("Invited Person");
  await form.locator("input[name=password]").fill("an invited password");
  await shoot(invitee, "admin-invite-redeem");
  await form.locator("button[data-invite-create]").click();
  await invitee.waitForURL((u) => u.pathname === "/");
  // Signed in as the new account: settings shows its display name.
  await invitee.goto("/settings");
  await expect(invitee.locator("[data-settings-profile] input[name=displayName]")).toHaveValue("Invited Person");

  // The link works once.
  const again = await invitee.request.get(new URL(inviteURL).pathname);
  expect(again.status()).toBe(410);
  await admin.reload();
  await expect(admin.locator("[data-invite-row]").filter({ hasText: email })).toHaveAttribute("data-invite-state", "used");

  // A second invite, revoked through the row menu and the kit confirm.
  await admin.locator("[data-invite-new]").click();
  await dlg.locator("[data-invite-create]").click();
  await expect(dlg.locator("[data-invite-url]")).toHaveValue(/\/invite\//);
  const revokeURL = await dlg.locator("[data-invite-url]").inputValue();
  await dlg.locator("[data-invite-done]").click();
  // Done reloads the list: the new invite is the only pending one.
  await expect(admin.locator("[data-invite-row][data-invite-state=pending]")).toHaveCount(1);
  const pending = admin.locator("[data-invite-row][data-invite-state=pending]").first();
  await pending.locator("[data-invite-menu]").click();
  await pending.locator("[data-invite-revoke]").click();
  await admin.getByRole("button", { name: "Revoke invite" }).click();
  await expect(admin.locator("[data-invite-row][data-invite-state=revoked]")).toHaveCount(1);
  expect((await invitee.request.get(new URL(revokeURL).pathname)).status()).toBe(410);


  // The audit log shows all of it.
  await admin.goto("/admin/audit?action=invite");
  for (const a of ["invite.create", "invite.redeem", "invite.revoke"]) {
    await expect(admin.locator(`[data-audit-row][data-action="${a}"]`).first()).toBeVisible();
  }
  // A removal reads red.
  await expect(admin.locator('[data-audit-row][data-action="invite.revoke"] .pb-scope').first()).toHaveClass(/pb-scope--admin/);
  await admin.goto(`/admin/audit?actor=${name}`);
  await expect(admin.locator('[data-audit-row][data-action="user.register"]')).toHaveCount(1);
  await expect(admin.locator('[data-audit-row][data-action="auth.login"]')).toHaveCount(1);
  await admin.goto("/admin/audit");
  await expect(admin.locator('[data-audit-row][data-action="auth.login"]').first()).toBeVisible();

  // Rows are one line each; the invite's row opens to readable details.
  await admin.goto("/admin/audit?action=invite.create");
  const rows = admin.locator("[data-audit-row]");
  await expect(rows.first()).toBeVisible();
  for (const hgt of await rows.evaluateAll((trs) => trs.map((tr) => tr.getBoundingClientRect().height))) {
    expect(hgt, "an audit row wraps").toBeLessThan(60);
  }
  const entry = admin.locator("[data-audit-row]", { has: admin.locator('td[data-k=target]', { hasText: email }) });
  await expect(entry).toHaveCount(1);
  await expect(entry.locator("td[data-k=actor]")).toContainText(`@${ADMIN.username}`);
  await expect(entry.locator("td[data-k=at] time[datetime]")).toBeVisible();
  // The action is a kit scope token: resource | verb, tinted by kind.
  const scope = entry.locator("td[data-k=action] .pb-scope[data-audit-action='invite.create']");
  await expect(scope.locator("b")).toHaveText("invite");
  await expect(scope.locator("span")).toHaveText("create");
  await expect(scope).toHaveAttribute("data-access", "write");
  await expect(scope).not.toHaveClass(/pb-scope--admin/);
  // Initials are capitals even for a lowercase name.
  const initials = entry.locator("td[data-k=actor] .pb-avatar");
  expect(await initials.evaluate((el) => getComputedStyle(el).textTransform)).toBe("uppercase");
  // Enter on the row's chevron opens it, the kit's TableTools pattern.
  await entry.locator(".pb-dt__exp").focus();
  await admin.keyboard.press("Enter");
  const detail = admin.locator("[data-audit-detail]");
  await expect(detail).toHaveCount(1);
  const pair = (label) => detail.locator(".pb-dl > div", { has: admin.locator("dt", { hasText: new RegExp(`^${label}$`) }) }).locator("dd");
  await expect(pair("Expires in")).toHaveText("1 day");
  await expect(pair("Role")).toHaveText("user");
  await expect(pair("Kind")).toHaveText("link");
  await expect(pair("Email")).toHaveText(email);
  await expect(pair("Target")).toContainText(`invite for ${email} (invite:`);
  // Raw JSON only behind its toggle.
  const raw = detail.locator("[data-audit-raw]");
  await expect(raw.locator("pre")).toBeHidden();
  await raw.locator("summary").click();
  await expect(raw.locator("pre")).toContainText('"expiresIn": 86400');
  const sideways = await admin.locator(".pb-tablescroll").evaluate((s) => s.scrollWidth > s.clientWidth + 1);
  expect(sideways, "the open row makes the table scroll sideways").toBe(false);
  await shoot(admin, "admin-audit-expanded");
  await admin.keyboard.press("Escape");
  await entry.locator(".pb-dt__exp").click();
  await expect(admin.locator("[data-audit-detail]")).toHaveCount(0);
});


// An email invite goes out through the real SMTP sender (Mailpit here); its
// link makes an account with that address, verified.
test("an email invite arrives and its link makes the account", async ({ browser }) => {
  test.skip(!MAILPIT, "needs the e2e stack's Mailpit (MAILPIT_URL)");
  const { pageA: admin, pageB: invitee } = await twoContexts(browser);
  await login(admin, ADMIN);
  await admin.goto("/admin/invites");
  await admin.locator("[data-invite-new]").click();
  const dlg = admin.locator("#invite-dialog");
  await dlg.locator("[data-invite-kind] label", { hasText: "Send by email" }).click();
  await expect(dlg.locator("[data-invite-create]")).toHaveText("Send invite");
  const email = `e2e-mail-${Math.random().toString(36).slice(2, 7)}@example.com`;
  await dlg.locator("input[name=email]").fill(email);
  await dlg.locator("[data-invite-create]").click();
  await expect(dlg.locator("[data-invite-sent]")).toContainText(`Invite sent to ${email}`);
  await dlg.locator("[data-invite-done]").click();
  await expect(admin.locator("[data-invite-row][data-invite-kind=email]").filter({ hasText: email })).toHaveAttribute("data-invite-state", "pending");

  const msg = await mailTo(admin.request, `to:${email}`);
  expect(msg.Subject).toContain("invited you to loom");
  const link = msg.Text.match(/https:\/\/\S+\/invite\/[A-Za-z0-9_-]{43}/)[0];
  await invitee.goto(new URL(link).pathname);
  const form = invitee.locator("form[data-form=invite]");
  await expect(invitee.locator("#inv-email")).toHaveValue(email);
  await expect(invitee.locator("#inv-email")).toHaveAttribute("readonly", "");
  const name = `e2e-m${Math.random().toString(36).slice(2, 7)}`;
  await form.locator("input[name=username]").fill(name);
  await form.locator("input[name=password]").fill("an emailed password");
  await form.locator("button[data-invite-create]").click();
  await invitee.waitForURL((u) => u.pathname === "/");
  await admin.goto("/admin/users");
  await expect(admin.locator(`[data-user-row][data-username="${name}"]`)).toContainText(email);
});
test("the New user dialog lays its admin checkbox out beside one-line text", async ({ page }) => {
  await login(page, ADMIN);
  await page.goto("/admin/users");
  await page.locator("[data-user-new]").click();
  const dlg = page.locator("#new-user-dialog");
  await expect(dlg).toBeVisible();

  const box = await dlg.locator("[data-user-admin]").boundingBox();
  const geo = await dlg.evaluate((d) => {
    const label = d.querySelector("[data-user-admin-label]");
    const range = document.createRange();
    range.selectNodeContents(label.firstChild); // the text "Site admin", without the hint
    const lines = [...range.getClientRects()];
    const r = (el) => el && el.getBoundingClientRect().toJSON();
    return {
      lines: lines.length,
      text: lines[0] && lines[0].toJSON(),
      choice: r(d.querySelector("[data-user-admin-choice]")),
      help: r(d.querySelector("#nu-password-help")),
      password: r(d.querySelector("#nu-password")?.closest(".pb-field")),
      checks: [...d.querySelectorAll("input[type=checkbox]")].length,
      styledLabels: [...d.querySelectorAll("label.pb-check")].length,
    };
  });
  expect(geo.lines, "the label wraps").toBe(1);
  expect(geo.checks).toBe(1);
  expect(geo.styledLabels, "a label drawn as a second checkbox").toBe(0);
  // The box sits to the left of its text, on the same line.
  expect(box.x + box.width).toBeLessThanOrEqual(geo.text.x);
  expect(box.y).toBeLessThan(geo.text.y + geo.text.height);
  expect(geo.text.y).toBeLessThan(box.y + box.height);
  // Nothing overlaps the password field or its help line.
  if (geo.help) {
    expect(overlaps(geo.choice, geo.help), "choice over the password help").toBe(false);
    expect(overlaps(geo.choice, geo.password), "choice over the password field").toBe(false);
    expect(overlaps(box, geo.help)).toBe(false);
  }
  await shoot(page, "admin-new-user-dialog", { fullPage: false });
  await dlg.getByRole("button", { name: "Cancel" }).click();
  await expect(dlg).toBeHidden();
});

test("every admin section renders", async ({ page }) => {
  await login(page, ADMIN);
  for (const [path, section] of [["/admin", "overview"], ["/admin/users", "users"], ["/admin/invites", "invites"], ["/admin/audit", "audit"], ["/admin/sso", "sso"]]) {
    await page.goto(path);
    await expect(page.locator(`[data-admin-section=${section}][aria-current=page]`)).toBeVisible();
    // At desktop width the tables fit: the actions column is never cut off.
    for (const el of await page.locator(".pb-tablescroll").all()) {
      const clipped = await el.evaluate((s) => s.scrollWidth > s.clientWidth + 1);
      expect(clipped, `${path}: a table scrolls sideways`).toBe(false);
    }
    await shoot(page, `admin-${section}`);
  }
  await page.goto("/admin");
  // The stack mails to Mailpit: the overview offers a test email, and it arrives.
  await expect(page.locator("[data-admin-mail=on]")).toBeVisible();
  if (MAILPIT) {
    await page.locator("[data-mail-test]").click();
    await expect(page.locator("[data-mail-test-result]")).toContainText("Sent to");
    const to = (await page.locator("[data-mail-test-result]").textContent()).match(/Sent to (.+?)\. If/)[1];
    const msg = await mailTo(page.request, `to:${to}`);
    expect(msg.Subject.toLowerCase()).toContain("test");
  }
  await page.goto("/admin/sso");
  await expect(page.locator("[data-sso-status=off]")).toBeVisible();
  await expect(page.locator("[data-sso-callback]")).toHaveValue(/\/auth\/oidc\/callback$/);
  // A phone width: the section nav becomes a row that scrolls inside itself,
  // and the table stacks, so the panel never runs off the side.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/admin/users");
  const wide = await page.evaluate(() => {
    const a = document.querySelector(".loom-admin");
    return a.scrollWidth > a.clientWidth + 1;
  });
  expect(wide, "the admin panel overflows at phone width").toBe(false);
});

// The overview's "Recent activity" is a compact feed: rows like the audit log's (avatar and name, a scope token, a
// target, a relative time) with every column no wider than its content, and a link into the full log.
test("the overview's recent activity is a compact feed", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await login(page, ADMIN);
  await page.goto("/admin");
  const feed = page.locator("[data-recent]");
  const rows = feed.locator("tbody tr[data-recent-row]");
  // Signing in logged an entry, so the feed is not empty; it never lists more than ten.
  expect(await rows.count()).toBeGreaterThan(0);
  expect(await rows.count()).toBeLessThanOrEqual(10);
  await expect(page.getByRole("link", { name: "Open the audit log" })).toHaveAttribute("href", "/admin/audit");

  // Every row: a scope token (not the old badge), an avatar and @name or "system", a target, no IP, no expansion.
  await expect(feed.locator(".pb-badge")).toHaveCount(0);
  for (const row of await rows.all()) {
    await expect(row.locator(".pb-scope")).toHaveCount(1);
    await expect(row.locator(".pb-scope b")).not.toBeEmpty();
    await expect(row.locator(".pb-scope")).toHaveAttribute("data-audit-action", /^[\w.]+$/);
    await expect(row.locator("td").nth(0)).toContainText(/@\S+|system/);
    expect(await row.locator("td").count()).toBe(4); // who, action, target, when: no IP column
    // The row links into the audit log: its actor, and its action on its day.
    const hrefs = await row.locator("a").evaluateAll((as) => as.map((a) => a.getAttribute("href")));
    expect(hrefs.length).toBeGreaterThanOrEqual(2);
    for (const h of hrefs) expect(h).toMatch(/^\/admin\/audit\?([\w.]+=[^&]*&)*actor=/);
    expect(hrefs.some((h) => h.includes("action="))).toBe(true);
  }
  // Admin's own sign-in is on the list: an avatar, @name and a plain token for a sign-in.
  const login_ = feed.locator('tr[data-recent-row][data-action="auth.login"][data-actor="' + ADMIN.username + '"]').first();
  await expect(login_.locator(".pb-avatar")).toBeVisible();
  await expect(login_.locator(".pb-scope b")).toHaveText("auth");
  await expect(login_.locator(".pb-scope span")).toHaveText("login");
  // The time becomes relative, with the exact UTC time as its tooltip.
  const when = login_.locator("time.pb-reltime");
  await expect(when).not.toHaveText(/^\d{4}-\d\d-\d\d/);
  await expect(when).toHaveAttribute("datetime", /Z$/);
  await expect(when).toHaveAttribute("data-tip", /UTC$/);

  // No column is wider than its content needs (plus its padding and a few pixels): in particular the time stays narrow.
  const fit = () => feed.evaluate((t) => {
    const ths = [...t.querySelectorAll("thead th")];
    return ths.map((th, i) => {
      const cells = [...t.querySelectorAll("tbody tr[data-recent-row]")].map((tr) => tr.cells[i]);
      const cs = getComputedStyle(cells[0]);
      const pad = parseFloat(cs.paddingLeft) + parseFloat(cs.paddingRight);
      const content = Math.max(...cells.map((td) => {
        const r = document.createRange();
        r.selectNodeContents(td);
        return r.getBoundingClientRect().width;
      }));
      return { name: th.textContent, width: th.getBoundingClientRect().width, need: content + pad };
    });
  });
  for (const c of await fit()) {
    if (c.name === "Target") continue; // takes the rest, cut with an ellipsis
    expect(c.width, `${c.name} column is ${c.width}px for ${c.need}px of content`).toBeLessThanOrEqual(c.need + 6);
  }
  const whenCol = (await fit()).find((c) => c.name === "When");
  expect(whenCol.width, "the time column").toBeLessThanOrEqual(150);

  // One very long target can't stretch the table or widen another column: it is cut with an ellipsis.
  const before = await fit();
  await feed.locator("tbody tr[data-recent-row] td").nth(2).evaluate((td) => { td.textContent = "https://gitea.example.com/" + "very-long-path/".repeat(40); });
  const after = await fit();
  for (const i of [0, 1, 3]) expect(after[i].width, `${after[i].name} after a long target`).toBeLessThanOrEqual(before[i].width + 1);
  const clipped = await page.locator(".loom-recent").evaluate((t) => t.closest(".pb-tablescroll").scrollWidth > t.closest(".pb-tablescroll").clientWidth + 1);
  expect(clipped, "the feed scrolls sideways").toBe(false);
  expect(await feed.locator("tbody tr[data-recent-row] td").nth(2).evaluate((td) => getComputedStyle(td).textOverflow)).toBe("ellipsis");
});
