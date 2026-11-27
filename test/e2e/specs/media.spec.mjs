// M4 media: uploads through the picker and by drop, media access, aspect-locked resize, inline video, and
// screenshots of every media kind in light and dark. Fixtures are generated at test time (see the end of
// this file): PNG via node:zlib, GIF from a tiny LZW writer, WAV, text, and a WebM recorded in the page.
import { mkdirSync } from "node:fs";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";
import { writeFixtures, recordWebm } from "./media-fixtures.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const SHOTS = process.env.SHOTS_DIR || path.join(here, "../out/shots");

const ready = (page, type) => page.locator(`[data-node-id][data-node-type=${type}] [data-media-state=ready]`);
const nodeOf = (page, type) => page.locator(`[data-node-id][data-node-type=${type}]`);

async function pick(page, files) {
  await page.locator("input[data-media-input]").setInputFiles(files);
}

/** Drops files (path or {name, mimeType, buffer}) on the board at a viewport point, as a real drag would. */
async function drop(page, files, at = { x: 640, y: 420 }) {
  const payload = await Promise.all(
    files.map(async (f) => (typeof f === "string" ? { name: path.basename(f), type: "", b64: (await readFile(f)).toString("base64") } : { name: f.name, type: f.mimeType, b64: f.buffer.toString("base64") })),
  );
  const vp = page.locator(".lc-viewport");
  const box = await vp.boundingBox();
  await page.evaluate(
    ({ payload, x, y }) => {
      const dt = new DataTransfer();
      for (const f of payload) {
        const bin = atob(f.b64);
        const u = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) u[i] = bin.charCodeAt(i);
        dt.items.add(new File([u], f.name, { type: f.type }));
      }
      const el = document.querySelector(".lc-viewport");
      const opts = { bubbles: true, cancelable: true, dataTransfer: dt, clientX: x, clientY: y };
      el.dispatchEvent(new DragEvent("dragover", opts));
      el.dispatchEvent(new DragEvent("drop", opts));
    },
    { payload, x: box.x + at.x, y: box.y + at.y },
  );
}

async function mediaId(node) {
  return node.locator("[data-media-id]").first().getAttribute("data-media-id");
}

let fx;
test.beforeAll(() => {
  fx = writeFixtures();
});

test("a PNG picked from the toolbar reaches the other session, and only board viewers can load it", async ({ browser }) => {
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");

  await pick(pageA, fx.png);
  await expect(ready(pageA, "image")).toHaveCount(1, { timeout: 20_000 });
  const node = nodeOf(pageB, "image");
  await expect(ready(pageB, "image")).toHaveCount(1, { timeout: 20_000 });
  const id = await mediaId(node);
  expect(id).toMatch(/^[a-z2-7]{16}$/);
  // The node took the picture's 640x400 aspect ratio.
  const box = await node.boundingBox();
  expect(Math.abs(box.width / box.height - 1.6)).toBeLessThan(0.02);
  // The image actually decoded in B's page.
  await expect.poll(() => node.locator("img").first().evaluate((img) => img.complete && img.naturalWidth)).toBeGreaterThan(0);

  // Small on screen it shows the 512 px thumbnail; zoomed in past ~600 device px, the original.
  await expect(node.locator("[data-src]")).toHaveAttribute("data-src", "thumb");
  for (let i = 0; i < 4; i++) await pageB.getByRole("button", { name: "Zoom in" }).click();
  await expect(node.locator("[data-src]")).toHaveAttribute("data-src", "full");
  await expect(node.locator("img")).toHaveCount(1);
  expect(await node.locator("img").getAttribute("src")).toBe(`/m/${id}`);

  // A board viewer (B's session) can load it; an anonymous context and a non-member can't.
  const ok = await pageB.request.get(`/m/${id}`);
  expect(ok.status()).toBe(200);
  expect(ok.headers()["content-type"]).toBe("image/png");
  expect(ok.headers()["content-security-policy"]).toMatch(/^sandbox;/);
  expect((await pageB.request.get(`/m/${id}/thumb`)).status()).toBe(200);
  const { baseURL, ignoreHTTPSErrors } = test.info().project.use;
  const anon = await browser.newContext({ baseURL, ignoreHTTPSErrors });
  try {
    expect([403, 404]).toContain((await anon.request.get(`/m/${id}`, { maxRedirects: 0 })).status());
    expect([403, 404]).toContain((await anon.request.get(`/m/${id}/thumb`, { maxRedirects: 0 })).status());
  } finally {
    await anon.close();
  }
  if (BOB.password) {
    const bob = await browser.newContext({ baseURL, ignoreHTTPSErrors });
    try {
      const p = await bob.newPage();
      await login(p, BOB);
      expect([403, 404]).toContain((await p.request.get(`/m/${id}`, { maxRedirects: 0 })).status());
    } finally {
      await bob.close();
    }
  }
});

test("dropping several files lays them out as separate nodes of the right kinds", async ({ page }) => {
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await drop(page, [fx.png, fx.gif, fx.wav, fx.txt]);
  await expect(ready(page, "image")).toHaveCount(2, { timeout: 20_000 });
  await expect(ready(page, "audio")).toHaveCount(1);
  await expect(ready(page, "file")).toHaveCount(1);
  // A loose grid: no two nodes overlap.
  const boxes = await page.locator("[data-node-id]").evaluateAll((els) => els.map((e) => e.getBoundingClientRect().toJSON()));
  for (let i = 0; i < boxes.length; i++)
    for (let j = i + 1; j < boxes.length; j++) {
      const a = boxes[i], b = boxes[j];
      const overlap = a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
      expect(overlap, `nodes ${i} and ${j} overlap`).toBe(false);
    }
  // The GIF is shown from its animated original; the file card's link downloads it.
  const gifImg = nodeOf(page, "image").locator("img[src$='/thumb']");
  await expect(page.locator("[data-node-type=image] img:not([src$='/thumb'])")).toHaveCount(1);
  expect(await gifImg.count()).toBe(1);
  // A real click on the card's link downloads the file (the controller's mousedown handling must not eat it).
  const [dl] = await Promise.all([page.waitForEvent("download"), nodeOf(page, "file").locator("a[download]").click()]);
  expect(dl.suggestedFilename()).toBe("reading-list.txt");
  const href = await nodeOf(page, "file").locator("a[download]").getAttribute("href");
  const res = await page.request.get(href);
  expect(res.status()).toBe(200);
  expect(res.headers()["content-disposition"]).toMatch(/^attachment/);
  expect(res.headers()["content-type"]).toBe("application/octet-stream");
});

test("resizing an image keeps its aspect ratio", async ({ page }) => {
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await pick(page, fx.png);
  const node = nodeOf(page, "image");
  await expect(ready(page, "image")).toHaveCount(1, { timeout: 20_000 });
  await node.click();
  const handle = page.locator('[data-selection-frame] [data-handle="se"]');
  await expect(handle).toBeVisible();
  const w0 = Number(await node.getAttribute("data-w"));
  const h0 = Number(await node.getAttribute("data-h"));
  const hb = await handle.boundingBox();
  await page.mouse.move(hb.x + hb.width / 2, hb.y + hb.height / 2);
  await page.mouse.down();
  await page.mouse.move(hb.x + 160, hb.y + 20, { steps: 12 });
  await page.mouse.up();
  await expect.poll(async () => Number(await node.getAttribute("data-w"))).toBeGreaterThan(w0 + 60);
  const w1 = Number(await node.getAttribute("data-w"));
  const h1 = Number(await node.getAttribute("data-h"));
  expect(Math.abs(w1 / h1 - w0 / h0)).toBeLessThan(0.02);
  expect(Math.abs(w1 / h1 - 640 / 400)).toBeLessThan(0.02); // the picture's own aspect
  // The rendered picture fills the node without letterboxing.
  const ib = await node.locator("img").first().boundingBox();
  expect(Math.abs(ib.width / ib.height - 640 / 400)).toBeLessThan(0.03);
});

test("a video plays from its own controls and the node does not move", async ({ page }) => {
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  const webm = await recordWebm(page);
  await pick(page, { name: "orbit.webm", mimeType: "video/webm", buffer: webm });
  const node = nodeOf(page, "video");
  await expect(ready(page, "video")).toHaveCount(1, { timeout: 20_000 });
  const video = node.locator("video");
  await expect.poll(() => video.evaluate((v) => v.readyState)).toBeGreaterThanOrEqual(1);
  // 320x180 from the recorded metadata.
  const nb = await node.boundingBox();
  expect(Math.abs(nb.width / nb.height - 16 / 9)).toBeLessThan(0.03);
  expect(await video.evaluate((v) => v.muted)).toBe(true);
  const x0 = await node.getAttribute("data-x");
  const y0 = await node.getAttribute("data-y");

  // The play button sits at the left end of the native control bar, above the timeline.
  const vb = await video.boundingBox();
  const at = { x: vb.x + 24, y: vb.y + vb.height - 48 };
  await page.mouse.move(at.x, at.y);
  await page.mouse.down();
  await page.mouse.move(at.x + 30, at.y - 6, { steps: 6 }); // a wobble that would drag a node
  await page.mouse.up();
  await page.mouse.click(at.x, at.y);
  await expect.poll(() => video.evaluate((v) => !v.paused), { timeout: 10_000 }).toBe(true);
  expect(await node.getAttribute("data-x")).toBe(x0);
  expect(await node.getAttribute("data-y")).toBe(y0);

  // A drag that starts on the picture still moves the node.
  await video.evaluate((v) => v.pause());
  const from = { x: vb.x + vb.width / 2, y: vb.y + 20 };
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 120, from.y + 40, { steps: 10 });
  await page.mouse.up();
  await expect.poll(async () => Number(await node.getAttribute("data-x")) - Number(x0)).toBeGreaterThan(80);

  // Selected: the controls still play without dragging, and the selection frame's handles still resize.
  await expect(page.locator("[data-selection-frame]")).toBeVisible();
  const x1 = await node.getAttribute("data-x");
  const y1 = await node.getAttribute("data-y");
  const vb2 = await video.boundingBox();
  const play2 = { x: vb2.x + 24, y: vb2.y + vb2.height - 48 };
  await page.mouse.move(play2.x, play2.y);
  await page.mouse.down();
  await page.mouse.move(play2.x + 30, play2.y - 6, { steps: 6 });
  await page.mouse.up();
  await page.mouse.click(play2.x, play2.y);
  await expect.poll(() => video.evaluate((v) => !v.paused), { timeout: 10_000 }).toBe(true);
  expect(await node.getAttribute("data-x")).toBe(x1);
  expect(await node.getAttribute("data-y")).toBe(y1);
  expect(await page.evaluate(() => window.__loomCanvas.ui.gesture.get())).toBe(null);
  await video.evaluate((v) => v.pause());

  const w0 = Number(await node.getAttribute("data-w"));
  const h0 = Number(await node.getAttribute("data-h"));
  const se = page.locator('[data-selection-frame] [data-handle="se"]');
  await expect(se).toBeVisible();
  const hb = await se.boundingBox();
  await page.mouse.move(hb.x + hb.width / 2, hb.y + hb.height / 2);
  await page.mouse.down();
  await page.mouse.move(hb.x + 140, hb.y + 30, { steps: 12 });
  await page.mouse.up();
  await expect.poll(async () => Number(await node.getAttribute("data-w"))).toBeGreaterThan(w0 + 60);
  const w1 = Number(await node.getAttribute("data-w"));
  const h1 = Number(await node.getAttribute("data-h"));
  expect(Math.abs(w1 / h1 - w0 / h0)).toBeLessThan(0.02);
  expect(await node.getAttribute("data-x")).toBe(x1); // a se resize keeps the top-left
});

test("screenshots: every media kind on one board, light and dark", async ({ page }) => {
  test.setTimeout(90_000);
  await page.setViewportSize({ width: 1440, height: 900 });
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  const webm = await recordWebm(page);
  await drop(page, [fx.png, fx.gif, { name: "orbit.webm", mimeType: "video/webm", buffer: webm }, fx.wav, fx.txt], { x: 720, y: 410 });
  await expect(page.locator("[data-media-state=ready]")).toHaveCount(5, { timeout: 30_000 });
  await expect.poll(() => page.locator("[data-node-type=image] img").evaluateAll((els) => els.every((i) => i.complete && i.naturalWidth > 0))).toBe(true);
  await expect.poll(() => page.locator("video").evaluate((v) => v.readyState >= 2)).toBe(true);
  // Show a real frame, not the buffering ring a fresh MediaRecorder file (no cues) starts with.
  await page.locator("video").evaluate(async (v) => {
    await v.play();
    await new Promise((r) => setTimeout(r, 500));
    v.pause();
  });
  await page.keyboard.press("Escape"); // clear the selection
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme); // what pb-theme-boot sets at load
    await page.waitForTimeout(250);
    await page.screenshot({ path: path.join(SHOTS, `media-board-${scheme}.png`) });
  }
});

test("a failed upload removes its placeholder and says why", async ({ page }) => {
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  await page.route("**/api/boards/*/media", (route) =>
    route.fulfill({ status: 413, contentType: "application/json", body: JSON.stringify({ error: "This board is full." }) }),
  );
  await pick(page, fx.png);
  await expect(page.getByText("Couldn't add dusk.png.")).toBeVisible();
  await expect(page.getByText("This board is full.")).toBeVisible();
  await expect(page.locator("[data-node-id]")).toHaveCount(0);
});
