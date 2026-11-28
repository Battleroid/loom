import { mkdirSync } from "node:fs";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";

// Email: the share dialog's "Email this link" and "Notify them by email". The stack's loom
// sends to Mailpit (deploy/e2e/compose.yml), which this spec reads through its API. run.sh
// joins the runner to the internal network, so MAILPIT_URL is only set there.
const MAILPIT = process.env.MAILPIT_URL;
const SHOTS = "out/shots";

async function mails(request, query) {
  const res = await request.get(`${MAILPIT}/api/v1/search`, { params: { query } });
  expect(res.ok()).toBeTruthy();
  const { messages } = await res.json();
  return messages;
}

// Waits for a message matching query, then returns it in full (Text, HTML, Subject, To).
async function mailTo(request, query) {
  let found;
  await expect
    .poll(async () => (found = (await mails(request, query))[0]), { timeout: 20_000, message: `mail for ${query}` })
    .toBeTruthy();
  const res = await request.get(`${MAILPIT}/api/v1/message/${found.ID}`);
  return res.json();
}

async function openShare(page) {
  const dlg = page.locator("#share-dialog");
  if (await dlg.isVisible()) await dlg.getByRole("button", { name: "Done" }).click();
  await page.locator("button[data-share-open]").click();
  await expect(dlg).toBeVisible();
  await expect(dlg.locator("[data-members] [data-member-row]").first()).toBeVisible();
  return dlg;
}

test.skip(!MAILPIT, "needs the e2e stack's Mailpit (MAILPIT_URL)");

test("email a share link, then follow it", async ({ browser, request }) => {
  test.setTimeout(120_000);
  mkdirSync(SHOTS, { recursive: true });
  const { pageA: admin, pageB: guest } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  const friend = `friend-${Math.random().toString(36).slice(2, 8)}@e2e.invalid`;

  const dlg = await openShare(admin);
  // Mail is on here, so the options show.
  await expect(dlg.locator("[data-member-notify]")).toBeVisible();
  await expect(dlg.locator("[data-mail-open]")).toHaveCount(1);
  await expect(dlg.locator("[data-mail-form]")).toBeHidden();

  await dlg.locator("[data-link-label]").fill("client review");
  await dlg.locator("select[data-link-kind]").selectOption("view");
  await dlg.locator("[data-link-create]").click();
  const url = dlg.locator("[data-link-url]");
  await expect(url).toHaveValue(/\/s\/[A-Za-z0-9_-]{43}$/);
  const link = await url.inputValue();

  await dlg.locator("[data-mail-open]").click();
  await expect(dlg.locator("[data-mail-form]")).toBeVisible();
  // Nothing typed: a sentence, not a request.
  await dlg.locator("[data-mail-send]").click();
  await expect(dlg.locator("[data-mail-err]")).toContainText("at least one email address");
  await dlg.locator("[data-mail-to]").fill(`${friend}, not-an-address`);
  await dlg.locator("[data-mail-note]").fill("Have a look at the <b>spring</b> shoot.\nNo rush.");
  await dlg.locator("[data-mail-send]").click();
  await expect(dlg.locator("[data-mail-err]")).toContainText("is not an email address");
  await dlg.locator("[data-mail-to]").fill(friend);
  await dlg.locator("[data-mail-err]").evaluate((el) => { el.hidden = true; }); // for the screenshots: the page hides it on the next try
  for (const scheme of ["light", "dark"]) {
    await admin.emulateMedia({ colorScheme: scheme });
    await admin.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await dlg.locator("[data-mail-form]").scrollIntoViewIfNeeded();
    await dlg.screenshot({ path: `${SHOTS}/mail-share-dialog-link-${scheme}.png` });
  }
  await dlg.locator("[data-mail-send]").click();
  await expect(dlg.locator("[data-mail-form]")).toBeHidden();

  // The message arrives, with the link, the board and the note (escaped in the HTML part).
  const msg = await mailTo(request, `to:${friend}`);
  expect(msg.To.map((t) => t.Address)).toEqual([friend]);
  expect(msg.Subject).toContain(board.boardName);
  expect(msg.Text).toContain(link);
  expect(msg.Text).toContain("Have a look at the <b>spring</b> shoot.");
  expect(msg.HTML).toContain(`href="${link}"`);
  expect(msg.HTML).toContain("&lt;b&gt;spring&lt;/b&gt;");
  expect(msg.HTML).not.toContain("<b>spring</b>");

  // The rendered email, as Mailpit shows it.
  // (Email is light-only by design: <meta name="color-scheme" content="light">, so one picture.)
  await guest.setViewportSize({ width: 760, height: 620 });
  await guest.goto(`${MAILPIT}/view/${msg.ID}.html`);
  await guest.screenshot({ path: `${SHOTS}/mail-email.png` });

  // Following the emailed link, with no account, opens the board.
  await guest.setViewportSize({ width: 1280, height: 900 });
  await guest.goto(link);
  await guest.waitForURL(`**/b/${board.id}`);
  await expect(connected(guest)).toHaveText("connected");
  await expect(guest.locator("#board-chrome [data-view-only]")).toBeVisible();

  // The link made in this dialog can be emailed again from its row.
  const row = dlg.locator("[data-link-row]");
  await expect(row.locator("[data-link-email]")).toHaveCount(1);
  await row.locator("[data-link-email]").click();
  await expect(dlg.locator("[data-mail-form]")).toBeVisible();
});

test("adding a member can notify them by email", async ({ browser, request }) => {
  test.setTimeout(120_000);
  mkdirSync(SHOTS, { recursive: true });
  const { pageA: admin } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  const dlg = await openShare(admin);
  const bobMail = `e2e-bob@e2e.invalid`;
  const before = (await mails(request, `to:${bobMail} subject:"${board.boardName}"`)).length;

  // Checked by default: Bob gets a message with the way in.
  await expect(dlg.locator("[data-member-notify]")).toBeChecked();
  for (const scheme of ["light", "dark"]) {
    await admin.emulateMedia({ colorScheme: scheme });
    await admin.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await dlg.locator("[data-member-notify]").scrollIntoViewIfNeeded();
    await dlg.screenshot({ path: `${SHOTS}/mail-share-dialog-member-${scheme}.png` });
  }
  await dlg.locator("[data-member-add]").fill(BOB.username);
  await dlg.locator("[data-member-add-role]").selectOption("editor");
  await dlg.locator("[data-member-add-btn]").click();
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toBeVisible();
  const msg = await mailTo(request, `to:${bobMail} subject:"${board.boardName}"`);
  expect(msg.Text).toContain(new URL(admin.url()).origin + `/b/${board.id}`);
  expect(msg.Text).toContain("edit the board");
  expect(msg.Subject).toContain("shared");
  expect(before).toBe(0);

  // Unchecked: added, and nothing more is sent.
  await dlg.locator(`[data-member-row][data-username="${BOB.username}"] [data-member-remove]`).click();
  await admin.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toHaveCount(0);
  await dlg.locator("[data-member-notify]").uncheck();
  await dlg.locator("[data-member-add]").fill(BOB.username);
  await dlg.locator("[data-member-add-btn]").click();
  await expect(dlg.locator(`[data-member-row][data-username="${BOB.username}"]`)).toBeVisible();
  // A person with no address is added quietly, whether or not the box is checked.
  await dlg.locator("[data-member-notify]").check();
  await dlg.locator("[data-member-add]").fill(process.env.E2E_CAROL_USER || "e2e-carol");
  await dlg.locator("[data-member-add-btn]").click();
  await expect(dlg.locator(`[data-member-row][data-username="${process.env.E2E_CAROL_USER || "e2e-carol"}"]`)).toBeVisible();
  await expect(dlg.locator("[data-member-err]")).toBeHidden();
  await admin.waitForTimeout(1500); // a stray message would have landed by now
  expect((await mails(request, `subject:"${board.boardName}"`)).length).toBe(1);
});
