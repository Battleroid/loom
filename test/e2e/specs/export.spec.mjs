// M6 export and import, the plan's cross-instance check. The e2e stack is one loom, so the import runs
// on the same instance as a different user (e2e-bob), who can see nothing of the source project: every
// id is new, the PNG comes back through the import's own media rows, and the link card through its
// doc_refs. The true two-instance round trip (fresh database, new unfurl and asset rows) is the Go test
// TestRoundTripAcrossInstances. Link previews come from fixtures (LOOM_UNFURL_FIXTURES).
import { mkdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected, expectEditorText, menuItem } from "../helpers.mjs";
import { writeFixtures } from "./media-fixtures.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const SHOTS = process.env.SHOTS_DIR || path.join(here, "../out/shots");
const LINK = "https://journal.example/field-notes";
const NOTE = "tide pools at dusk, exported";

async function paste(page, text) {
  await page.evaluate((t) => {
    const dt = new DataTransfer();
    dt.setData("text/plain", t);
    document.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  }, text);
}

const loaded = (loc) => loc.evaluateAll((imgs) => imgs.length > 0 && imgs.every((i) => i.complete && i.naturalWidth > 0));

async function shoot(page, name) {
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(250);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${scheme}.png`) });
  }
  await page.emulateMedia({ colorScheme: "light" });
}

let fx;
test.beforeAll(() => {
  fx = writeFixtures();
});

test("a project exported from the projects page imports for another user with its note, image and link card", async ({ browser }) => {
  test.setTimeout(120_000);
  const { pageA, pageB } = await twoContexts(browser);

  // The source: a note, an uploaded PNG and a link preview, as the admin.
  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await pageA.locator("[data-tool=note]").click();
  const editor = pageA.locator("[data-node-type=note] [data-note-editor]").first();
  await editor.focus();
  await pageA.keyboard.type(NOTE);
  await expectEditorText(editor, NOTE);
  await pageA.keyboard.press("Escape");
  await pageA.locator("input[data-media-input]").setInputFiles(fx.png);
  await expect(pageA.locator("[data-node-type=image] [data-media-state=ready]")).toHaveCount(1, { timeout: 20_000 });
  const srcMedia = await pageA.locator("[data-node-type=image] [data-media-id]").first().getAttribute("data-media-id");
  await pageA.keyboard.press("Escape"); // nothing selected, so the paste adds a node
  await paste(pageA, LINK);
  const srcCard = pageA.locator("[data-node-id][data-node-type=link]");
  await expect(srcCard.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });
  await expect.poll(() => loaded(srcCard.locator("img"))).toBe(true);
  // Let the canvas write data.unfurlId before the export flushes the doc.
  await expect.poll(() => pageA.evaluate(() => {
    const { store } = window.__loomCanvas;
    for (const [, m] of store.nodes) if (m.get("type") === "link") return !!m.get("data")?.unfurlId;
    return false;
  })).toBe(true);
  // Side by side, so the screenshots of the copy show all three.
  await pageA.evaluate(() => {
    const { store } = window.__loomCanvas;
    const at = { note: [-560, -90], image: [-250, -120], link: [200, -160] };
    store.transact(() => {
      for (const [, m] of store.nodes) {
        const p = at[m.get("type")];
        if (p) {
          m.set("x", p[0]);
          m.set("y", p[1]);
        }
      }
    });
  });
  const pngBytes = readFileSync(fx.png);

  // Export through the UI: the dialog, then a real download.
  await pageA.goto("/");
  const section = pageA.locator("[data-project-id]").filter({ hasText: board.projectName });
  await menuItem(section, "[data-project-more]", "[data-project-export]");
  const dlg = pageA.locator("#export-dialog");
  await expect(dlg).toBeVisible();
  await dlg.locator("[data-export-perms]").check();
  await shoot(pageA, "export-dialog");
  const [download] = await Promise.all([pageA.waitForEvent("download"), dlg.locator("[data-export-download]").click()]);
  expect(download.suggestedFilename()).toMatch(/^loom-export-v1-e2e-project-[a-z0-9]+\.zip$/);
  const zip = readFileSync(await download.path());
  expect(zip.subarray(0, 2).toString()).toBe("PK");

  // Import it as bob.
  await login(pageB, BOB);
  await pageB.locator("[data-import-open]").click();
  const idlg = pageB.locator("#import-dialog");
  await expect(idlg).toBeVisible();
  // First something that is not an export: a clear message, nothing created.
  await idlg.locator("[data-import-input]").setInputFiles({ name: "notes.zip", mimeType: "application/zip", buffer: Buffer.from("just some text") });
  await expect(idlg.locator("[data-import-result] .pb-notice[data-status=down]")).toContainText("This file is not a loom export.");
  await idlg.locator("[data-import-input]").setInputFiles({ name: "export.zip", mimeType: "application/zip", buffer: zip });
  const result = idlg.locator("[data-import-done]");
  await expect(result).toBeVisible({ timeout: 30_000 });
  await expect(result).toContainText(board.projectName);
  await expect(idlg.locator("[data-import-progress-value]")).toHaveText("done");
  await shoot(pageB, "import-done");
  const boardLink = result.locator("[data-import-board]").filter({ hasText: board.boardName });
  const newBoardId = await boardLink.getAttribute("data-board-id");
  expect(newBoardId).not.toBe(board.id);

  // Open the imported board: the note text, the image and the link card render.
  await boardLink.click();
  await pageB.waitForURL(`**/b/${newBoardId}`);
  await expect(connected(pageB)).toHaveText("connected");
  await expectEditorText(pageB.locator("[data-node-type=note] [data-note-editor]").first(), NOTE);
  const image = pageB.locator("[data-node-type=image]");
  await expect(image.locator("[data-media-state=ready]")).toHaveCount(1, { timeout: 20_000 });
  await expect.poll(() => loaded(image.locator("img"))).toBe(true);
  const newMedia = await image.locator("[data-media-id]").first().getAttribute("data-media-id");
  expect(newMedia).not.toBe(srcMedia);
  const card = pageB.locator("[data-node-id][data-node-type=link]");
  await expect(card.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });
  await expect(card).toContainText("tide pools at dusk");
  // Its picture loads for bob: /u/* is gated on the new board's doc_refs.
  await expect.poll(() => loaded(card.locator("img"))).toBe(true);
  await pageB.keyboard.press("Escape");
  await pageB.locator("[data-zoom=fit]").click();
  await shoot(pageB, "import-board");

  // /m/{newId} serves the same bytes; bob still can't reach the original.
  const got = await pageB.request.get(`/m/${newMedia}`);
  expect(got.status()).toBe(200);
  expect(Buffer.compare(await got.body(), pngBytes)).toBe(0);
  expect((await pageB.request.get(`/m/${srcMedia}`)).status()).toBe(404);

  // Bob owns the new project; the admin's list is unchanged.
  await pageB.goto("/");
  const mine = pageB.locator("[data-project-id]").filter({ hasText: board.projectName });
  await expect(mine).toHaveCount(1);
  await expect(mine.locator("[data-project-export]")).toHaveCount(1);
});

test("export failures and refusals answer in words", async ({ page }) => {
  await login(page, BOB);
  // An unknown project.
  const res = await page.request.get("/api/projects/aaaaaaaaaaaaaaaa/export", { headers: { Accept: "application/json" } });
  expect(res.status()).toBe(404);
  expect((await res.json()).error).toBe("No such project.");
  // A valid but empty zip has no manifest.
  const r2 = await page.request.post("/api/import", { headers: { "Content-Type": "application/zip", Accept: "application/json" }, data: Buffer.from("PK\u0005\u0006" + "\0".repeat(18), "binary") });
  expect(r2.status()).toBe(422);
  expect((await r2.json()).error).toBe("This file is not a loom export.");
});
