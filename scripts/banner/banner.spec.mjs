// Makes docs/assets/banner-light.png and banner-dark.png: a seeded board, captured from a real stack.
// Run it with scripts/banner/run.sh (see scripts/banner/README.md). Link previews come from the e2e
// fixtures (LOOM_UNFURL_FIXTURES), the picture is generated here, and the two collaborators are
// throwaway accounts, so no real person or post appears.
import { test, expect } from "@playwright/test";
import { mkdirSync } from "node:fs";
import path from "node:path";
import { landscapePng } from "../specs/media-fixtures.mjs";

const OUT = process.env.BANNER_OUT || "/out";
const PASSWORD = process.env.BANNER_PASSWORD || "";
const SIZE = { width: 1600, height: 560 };

async function login(page, username) {
  await page.goto("/login");
  const form = page.locator("form[data-form=login]");
  await form.locator("input[name=username]").fill(username);
  await form.locator("input[name=password]").fill(PASSWORD);
  await form.locator("button[type=submit]").click();
  await expect(form).toHaveCount(0);
}

async function newBoard(page, project, name) {
  await page.goto("/");
  const pin = page.locator("form[data-form=new-project] input[name=name]");
  await pin.fill(project);
  await pin.press("Enter");
  const card = page.locator("[data-project-id]").filter({ hasText: project });
  const board = card.locator("form[data-form=new-board] input[name=name]").first();
  await board.fill(name);
  await board.press("Enter");
  const link = card.locator("a[data-board-link]").filter({ hasText: name });
  await Promise.race([page.waitForURL(/\/b\/[a-z2-7]+/), link.waitFor({ state: "visible" })]);
  if (!/\/b\//.test(page.url())) await link.click();
  await page.waitForURL(/\/b\/[a-z2-7]+/);
  await expect(page.locator("[data-conn-status]")).toHaveText("connected");
  return page.url();
}

const NOTES = [
  { x: 70, y: 40, rot: -2.5, color: "yellow", font: "hand", size: 22, text: "cabin moodboard\nwarm light, raw wood" },
  { x: 440, y: 130, rot: 1.5, color: "mint", font: "serif", size: 20, text: "palette: moss, rust, bone" },
  { x: 130, y: 270, rot: 0, color: "paper", font: "mono", size: 16, text: "ref: field notes,\nthe quiet porch" },
  { x: 640, y: 30, rot: -1.5, color: "red", font: "sans", size: 18, text: "ask Ines about the stove" },
  { x: 900, y: 290, rot: 2, color: "blue", font: "hand", size: 22, text: "evening porch light" },
  { x: 1230, y: 40, rot: -2.5, color: "slate", font: "serif", size: 20, text: "Sam: sketches by Friday" },
  { x: 610, y: 270, rot: 1, color: "yellow", font: "serif", size: 19, text: "materials:\noak, linen, brass" },
];

async function seed(page, theme) {
  const picture = landscapePng(640, 400);
  await page.evaluate(
    ({ notes, theme }) => {
      const { store } = window.__loomCanvas;
      const by = store.session.user.get().id;
      const list = notes.map((n, i) => ({
        type: "note", x: n.x, y: n.y, w: 220, h: 130, z: i + 1, rot: n.rot, locked: false,
        style: { color: n.color, font: n.font, size: n.size, sized: true }, by, at: Date.now(), text: n.text,
      }));
      window.__bannerNotes = store.addNodes(list);
      store.setMeta("theme", theme);
    },
    { notes: NOTES, theme },
  );
  // The picture goes in through the picker, like a user's upload.
  const nodes = page.locator("[data-node-id]");
  const before = await nodes.count();
  await page.locator("input[data-media-input]").setInputFiles({ name: "dusk.png", mimeType: "image/png", buffer: picture });
  await expect(page.locator("[data-node-type=image] [data-media-state=ready]")).toHaveCount(1, { timeout: 30_000 });
  // The link goes in as a paste. The fixtures answer for journal.example; nothing reaches the network.
  await page.evaluate(() => {
    const dt = new DataTransfer();
    dt.setData("text/plain", "https://journal.example/field-notes");
    document.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  });
  await expect(page.locator("[data-node-type=link] .lc-link")).toHaveAttribute("data-state", "ready", { timeout: 20_000 });
  await expect(nodes).toHaveCount(before + 2);

  await page.evaluate(() => {
    const { store, ui } = window.__loomCanvas;
    const n = window.__bannerNotes;
    const img = [...store.records.values()].find((r) => r.type === "image");
    const link = [...store.records.values()].find((r) => r.type === "link");
    store.setGeometry(
      new Map([
        [img.id, { x: 920, y: 40, w: 280, h: 175, rot: -1 }],
        [link.id, { x: 1250, y: 225, w: 290, h: 245, rot: 1 }],
      ]),
    );
    const A = (node) => ({ node, anchor: "auto" });
    store.action(() => {
      store.addEdge(A(n[0]), A(n[1]), { curve: true }, "sets the mood");
      store.addEdge(A(n[2]), A(n[6]), { curve: true });
      store.addEdge(A(n[3]), A(img.id), { curve: true, color: "red" });
      store.addEdge(A(n[6]), A(n[4]), { curve: true });
    });
    ui.select([]);
    ui.view.set({ x: 0, y: 0, zoom: 1 });
  });
}

async function shoot(browser, scheme, theme) {
  const opts = { baseURL: test.info().project.use.baseURL, ignoreHTTPSErrors: true, viewport: SIZE, colorScheme: scheme };
  const main = await browser.newContext(opts);
  const page = await main.newPage();
  await login(page, "banner");
  const url = await newBoard(page, scheme === "light" ? "Cabin" : "Lakehouse", "Moodboard");
  await seed(page, theme);

  // Two collaborators with their cursors on the board. Each sets the same view, so screen points agree.
  const guests = [];
  for (const [name, at] of [["Sam", { x: 780, y: 215 }], ["Ines", { x: 520, y: 395 }]]) {
    const ctx = await browser.newContext(opts);
    const p = await ctx.newPage();
    await login(p, name);
    await p.goto(url);
    await expect(p.locator("[data-conn-status]")).toHaveText("connected");
    await p.evaluate(() => window.__loomCanvas.ui.view.set({ x: 0, y: 0, zoom: 1 }));
    const box = await p.locator(".lc-viewport").boundingBox();
    await p.mouse.move(box.x + at.x - 30, box.y + at.y - 20);
    await p.mouse.move(box.x + at.x, box.y + at.y, { steps: 8 });
    guests.push(ctx);
  }
  await expect(page.locator("[data-presence-cursor]")).toHaveCount(2, { timeout: 15_000 });
  await page.mouse.move(1200, 548);
  await page.waitForTimeout(1500);
  mkdirSync(OUT, { recursive: true });
  await page.screenshot({ path: path.join(OUT, `banner-${scheme}.png`), clip: { x: 0, y: 0, ...SIZE } });
  for (const g of guests) await g.close();
  await main.close();
}

test("banner", async ({ browser }) => {
  await shoot(browser, "light", "paper");
  await shoot(browser, "dark", "darkroom");
});
