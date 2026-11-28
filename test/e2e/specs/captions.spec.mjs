// Notes on media and link cards (captions): each style syncs to the other session, a "below" image keeps its
// aspect while resized (and one undo takes the resize back), viewers read but never edit, export and import keep
// the note, and screenshots of every style in light and dark (out/shots/captions-*.png). The picture is a busy
// fixture (white sky, hard stripes, dark speckle) so the overlays are judged where they are hardest to read.
import { mkdirSync, writeFileSync, mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";
import { busyPng } from "./media-fixtures.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const SHOTS = process.env.SHOTS_DIR || path.join(here, "../out/shots");
const LINK = "https://journal.example/field-notes";
const NOTE = "Morning light through the old orchard, the last frame before the fog rolled in.";

const images = (page) => page.locator("[data-node-id][data-node-type=image]");
const menu = (page) => page.locator("[data-node-menu]");
const action = (page, id) => menu(page).locator(`[data-node-action=${id}]`);

let busy;
test.beforeAll(() => {
  const dir = mkdtempSync(path.join(tmpdir(), "loom-captions-"));
  busy = [1, 2, 3].map((i) => {
    const f = path.join(dir, `orchard-${i}.png`);
    writeFileSync(f, busyPng());
    return f;
  });
});

async function paste(page, text) {
  await page.evaluate((t) => {
    const dt = new DataTransfer();
    dt.setData("text/plain", t);
    document.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  }, text);
}

/** The node's record: geometry and caption fields, read from the store. */
const rec = (page, id) =>
  page.evaluate((id) => {
    const r = window.__loomCanvas.store.records.get(id);
    const c = r?.map.get("caption");
    return r ? { w: r.w, h: r.h, data: r.data, caption: c ? c.toString() : null } : null;
  }, id);

/** Selects a node by clicking near its top-left (clear of any bottom overlay). */
async function select(page, node) {
  const b = await node.boundingBox();
  await page.mouse.click(b.x + 24, b.y + 24);
  await expect(node).toHaveClass(/is-selected/);
}

/** Adds a note to the selected node through the node menu and types `text`. */
async function addNote(page, node, text) {
  await select(page, node);
  await action(page, "caption-add").click();
  const ed = node.locator("[data-caption-editor]");
  await expect(ed).toBeFocused();
  await page.keyboard.type(text);
  await page.keyboard.press("Escape");
  await expect(ed).toHaveCount(0);
}

async function upload(page, files) {
  await page.locator("input[data-media-input]").setInputFiles(files);
  await expect(images(page).locator("[data-media-state=ready]")).toHaveCount(files.length, { timeout: 20_000 });
}

async function shoot(page, name) {
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(300);
    await page.screenshot({ path: path.join(SHOTS, `${name}-${scheme}.png`) });
  }
  await page.emulateMedia({ colorScheme: "light" });
}

test("a note on an image in each style reaches the other session; a 'below' image keeps its aspect", async ({ browser }) => {
  test.setTimeout(120_000);
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await upload(pageA, busy.slice(0, 1));
  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  const imgA = images(pageA).first();
  const id = await imgA.getAttribute("data-node-id");
  const imgB = pageB.locator(`[data-node-id="${id}"]`);
  await expect(imgB.locator("[data-media-state=ready]")).toHaveCount(1, { timeout: 20_000 });

  // Translucent, at the bottom: the default.
  await addNote(pageA, imgA, NOTE);
  await expect(imgA.locator("[data-caption=overlay][data-caption-pos=bottom]")).toContainText(NOTE);
  await expect(imgB.locator("[data-caption=overlay][data-caption-pos=bottom]")).toContainText(NOTE, { timeout: 10_000 });
  // The other editor sees "typing…" while A edits it again (double-click on the note).
  await imgA.locator("[data-caption]").dblclick();
  await expect(imgA.locator("[data-caption-editor]")).toBeFocused();
  await expect(pageB.locator(`[data-presence-sel][data-presence-node="${id}"] [data-presence-badge=typing]`)).toBeVisible({ timeout: 10_000 });
  await pageA.keyboard.press("End");
  await pageA.keyboard.type(" Kept.");
  await pageA.keyboard.press("Escape");
  await expect(imgB.locator("[data-caption]")).toContainText("Kept.", { timeout: 10_000 });

  // Solid, then moved to the top.
  await select(pageA, imgA);
  await action(pageA, "caption-style-solid").click();
  await expect(imgB.locator("[data-caption=overlay-solid]")).toBeVisible({ timeout: 10_000 });
  await action(pageA, "caption-top").click();
  await expect(imgB.locator("[data-caption=overlay-solid][data-caption-pos=top]")).toBeVisible({ timeout: 10_000 });

  // Below: the card grows by the note's height and the picture keeps its size.
  const before = await rec(pageA, id);
  await action(pageA, "caption-style-below").click();
  await expect(imgB.locator("[data-caption=below]")).toContainText("Kept.", { timeout: 10_000 });
  await expect.poll(async () => (await rec(pageA, id)).data.captionH ?? 0).toBeGreaterThan(20);
  const grown = await rec(pageA, id);
  expect(grown.w).toBe(before.w);
  expect(grown.h).toBeCloseTo(before.h + grown.data.captionH, 0);
  await expect.poll(async () => (await rec(pageB, id)).h).toBe(grown.h);

  // Resize from the corner: the picture's aspect holds; the note re-wraps and the card fits it.
  const aspect = (r) => r.w / (r.h - r.data.captionH);
  const a0 = aspect(grown);
  const se = pageA.locator("[data-selection-frame] [data-handle=se]");
  const hb = await se.boundingBox();
  await pageA.mouse.move(hb.x + hb.width / 2, hb.y + hb.height / 2);
  await pageA.mouse.down();
  await pageA.mouse.move(hb.x - 120, hb.y - 40, { steps: 8 });
  await pageA.mouse.up();
  const small = await rec(pageA, id);
  expect(small.w).toBeLessThan(grown.w - 60);
  expect(Math.abs(aspect(small) - a0) / a0).toBeLessThan(0.01);
  // Narrower, so the note wraps onto more lines: the block grew with it.
  expect(small.data.captionH).toBeGreaterThan(grown.data.captionH);
  // The other client renders the same split.
  await expect.poll(async () => (await rec(pageB, id)).w).toBeCloseTo(small.w, 1);
  // One undo takes the whole resize back, fit included.
  await pageA.keyboard.press("Control+z");
  await expect.poll(async () => (await rec(pageA, id)).w).toBeCloseTo(grown.w, 1);
  expect((await rec(pageA, id)).data.captionH).toBe(grown.data.captionH);

  // Remove note: the card shrinks back to the picture.
  await select(pageA, imgA);
  await action(pageA, "caption-remove").click();
  await expect(imgB.locator("[data-caption]")).toHaveCount(0, { timeout: 10_000 });
  const gone = await rec(pageA, id);
  expect(gone.caption).toBeNull();
  expect(gone.h).toBeCloseTo(before.h, 0);
});

test("viewers read notes but can't edit them; export and import keep them", async ({ browser }) => {
  test.setTimeout(150_000);
  const { pageA: admin, pageB: bob } = await twoContexts(browser);
  await login(admin, ADMIN);
  const board = await newBoard(admin);
  await expect(connected(admin)).toHaveText("connected");
  await upload(admin, busy.slice(0, 1));
  const img = images(admin).first();
  const id = await img.getAttribute("data-node-id");
  await addNote(admin, img, NOTE);
  await select(admin, img);
  await action(admin, "caption-style-below").click();
  await expect.poll(async () => (await rec(admin, id)).data.captionH ?? 0).toBeGreaterThan(20);

  // Bob, a viewer, sees the note and its style. Double-click and Enter open no editor, and he has no node menu.
  const r = await admin.request.post(`/api/boards/${board.id}/members`, { data: { user: BOB.username, role: "viewer" } });
  expect(r.ok()).toBeTruthy();
  await login(bob, BOB);
  await bob.goto(board.url);
  await expect(connected(bob)).toHaveText("connected");
  const seen = bob.locator(`[data-node-id="${id}"]`);
  await expect(seen.locator("[data-caption=below]")).toContainText(NOTE);
  await seen.locator("[data-caption]").dblclick();
  await bob.keyboard.press("Enter");
  await expect(bob.locator("[data-caption-editor]")).toHaveCount(0);
  await expect(menu(bob)).toHaveCount(0);
  expect((await rec(bob, id)).caption).toBe(NOTE);

  // Export the project, import it as bob: the note, its style and its block come along.
  const srcH = (await rec(admin, id)).data.captionH;
  await admin.goto("/");
  const pid = await admin.locator("[data-project-id]").filter({ hasText: board.projectName }).first().getAttribute("data-project-id");
  const ex = await admin.request.get(`/api/projects/${pid}/export`);
  expect(ex.status()).toBe(200);
  const zip = await ex.body();
  const im = await bob.request.post("/api/import", { headers: { "Content-Type": "application/zip", Accept: "application/json" }, data: zip });
  expect(im.status()).toBe(201);
  const out = await im.json();
  const nb = out.boards.find((b) => b.source === board.id);
  await bob.goto(nb.url);
  await expect(connected(bob)).toHaveText("connected");
  const copy = bob.locator("[data-node-id][data-node-type=image]");
  await expect(copy.locator("[data-caption=below]")).toContainText(NOTE);
  const cid = await copy.getAttribute("data-node-id");
  const back = await rec(bob, cid);
  expect(back.caption).toBe(NOTE);
  expect(back.data.captionStyle).toBe("below");
  expect(back.data.captionH).toBe(srcH);
});

test("screenshots: each style over a busy image, and a link card with a note", async ({ browser }) => {
  test.setTimeout(150_000);
  const { pageA: page } = await twoContexts(browser);
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await upload(page, busy);
  await page.keyboard.press("Escape");
  await paste(page, LINK);
  const card = page.locator("[data-node-id][data-node-type=link]");
  await expect(card.locator(".lc-link")).toHaveAttribute("data-state", "ready", { timeout: 15_000 });

  const imgs = images(page);
  const ids = await imgs.evaluateAll((els) => els.map((e) => e.getAttribute("data-node-id")));
  const lid = await card.getAttribute("data-node-id");
  // Left to right: translucent at the bottom, solid at the top, below; then the link card.
  await page.evaluate(([ids, lid]) => {
    const { store } = window.__loomCanvas;
    store.transact(() => {
      // A 2 x 2 grid around the origin, shown at 100% so the type is judged at its real size.
      const at = [[-400, -390], [40, -390], [-400, -110], [40, -110]];
      ids.forEach((id, i) => {
        const m = store.nodes.get(id);
        m.set("x", at[i][0]);
        m.set("y", at[i][1]);
        m.set("w", 360);
        m.set("h", 236);
      });
      const l = store.nodes.get(lid);
      l.set("x", at[3][0]);
      l.set("y", at[3][1]);
    });
  }, [ids, lid]);
  await page.keyboard.press("Escape");
  const home = () => page.evaluate(() => {
    const { ui } = window.__loomCanvas;
    const { w, h } = ui.size.get();
    ui.view.set({ x: Math.round(w / 2), y: Math.round(h / 2) + 50, zoom: 1 });
  });
  await home();
  const notes = [
    "Morning light through the *old orchard*: the last frame before the fog rolled in from the bay.",
    "Use the stripe band as the *rug* palette.",
    "Shot on the 14th, north field. The white sky is blown out on purpose; keep it for the print.",
  ];
  for (let i = 0; i < 3; i++) await addNote(page, page.locator(`[data-node-id="${ids[i]}"]`), notes[i]);
  // Markdown-lite renders as DOM: the italic run is an <em>.
  await expect(page.locator(`[data-node-id="${ids[0]}"] [data-caption] em`)).toHaveText("old orchard");
  const node = (i) => page.locator(`[data-node-id="${ids[i]}"]`);
  await select(page, node(1));
  await action(page, "caption-style-solid").click();
  await action(page, "caption-top").click();
  await select(page, node(2));
  await action(page, "caption-style-below").click();
  await expect.poll(async () => (await rec(page, ids[2])).data.captionH ?? 0).toBeGreaterThan(20);

  await addNote(page, card, "Palette for the *lobby* mural. Ask Sam about licensing before we print.");
  await expect(card.locator("[data-caption=below]")).toBeVisible();
  await expect.poll(async () => (await rec(page, lid)).data.captionH ?? 0).toBeGreaterThan(20);

  await page.keyboard.press("Escape");
  await home();
  await page.mouse.move(4, 600); // no hover: overlays show their clamped form
  await page.waitForTimeout(400);
  await shoot(page, "captions-styles");

  // A closer look at the translucent overlay over the white sky (top) and the stripes (bottom).
  await select(page, node(0));
  await action(page, "caption-top").click();
  await page.keyboard.press("Shift+2"); // zoom to the selection
  await page.keyboard.press("Escape");
  await page.mouse.move(4, 600);
  await page.waitForTimeout(400);
  await shoot(page, "captions-overlay-top");

  // Card level of detail: only a small mark that a note is there.
  await page.evaluate(() => window.__loomCanvas.ui.view.set({ x: 640, y: 450, zoom: 0.3 }));
  await expect(page.locator("[data-caption-badge]")).toHaveCount(4);
  await expect(page.locator("[data-caption]")).toHaveCount(0);
  // Editing still works out there: the editor stays mounted while in use, and Escape leaves it.
  await select(page, node(1));
  await action(page, "caption-edit").click();
  await expect(node(1).locator("[data-caption-editor]")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(page.locator("[data-caption-editor]")).toHaveCount(0);
  await expect(page.locator("[data-caption-badge]")).toHaveCount(4);
});
