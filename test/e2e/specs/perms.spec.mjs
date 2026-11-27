import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, expectEditorText, connected } from "../helpers.mjs";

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
  await dlg.locator("[data-link-kind]").selectOption(kind);
  await dlg.locator("[data-link-create]").click();
  const url = dlg.locator("[data-link-url]");
  await expect(url).toHaveValue(/\/s\/[A-Za-z0-9_-]{43}$/);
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

  // 4. bob opens an edit link, signs in, lands on the board and adds a note.
  const editURL = await createLink(dlg, "edit");
  await bob.goto(editURL);
  await bob.waitForURL(/\/login\?next=/);
  const form = bob.locator("form[data-form=login]");
  await form.locator("input[name=username]").fill(BOB.username);
  await form.locator("input[name=password]").fill(BOB.password);
  await form.locator("button[type=submit]").click();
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
  await bob.locator(".lc-viewport").dblclick({ position: { x: 500, y: 600 } });
  await bob.waitForTimeout(500);
  await expect(notes(bob)).toHaveCount(2);
  await expect(notes(admin)).toHaveCount(2);
  // His editor is read-only now.
  const editable = await notes(bob).first().locator("[data-note-editor]").evaluate((el) => ("readOnly" in el ? !el.readOnly : el.isContentEditable));
  expect(editable).toBe(false);
});
