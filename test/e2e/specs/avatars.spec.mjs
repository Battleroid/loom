import { mkdirSync } from "node:fs";
import { deflateSync } from "node:zlib";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";

// Avatars: the kit AvatarEditor in Settings (pick, crop dialog, save; remove and Undo), then two people on one
// board see each other's picture in the presence strip (the other has none, so initials). Screenshots go to
// test/e2e/out/shots/avatars-*.png, light and dark. Uploads stay under the limiter's burst of 5.

const SHOTS = new URL("../out/shots/", import.meta.url);
const URL256 = /^\/avatars\/[a-z2-7]{16}\/256\?v=[0-9a-f]{16}$/;
const URL64 = /^\/avatars\/[a-z2-7]{16}\/64\?v=[0-9a-f]{16}$/;

const CRC = new Uint32Array(256).map((_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});
const crc32 = (b) => {
  let c = 0xffffffff;
  for (const x of b) c = CRC[(c ^ x) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
};
function chunk(type, data) {
  const out = Buffer.alloc(12 + data.length);
  out.writeUInt32BE(data.length, 0);
  out.write(type, 4, "latin1");
  data.copy(out, 8);
  out.writeUInt32BE(crc32(out.subarray(4, 8 + data.length)), 8 + data.length);
  return out;
}

// A w x h PNG: a face-like picture in the middle square, flat red either side of it, so the crop shows.
function makePng(w, h) {
  const side = Math.min(w, h);
  const x0 = Math.floor((w - side) / 2);
  const raw = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) {
    raw[y * (w * 3 + 1)] = 0;
    for (let x = 0; x < w; x++) {
      const i = y * (w * 3 + 1) + 1 + x * 3;
      let rgb = [200, 60, 50];
      if (x >= x0 && x < x0 + side) {
        const dx = (x - x0) / side - 0.5;
        const dy = y / side - 0.5;
        rgb = dx * dx + dy * dy < 0.16 ? [250, 205, 90] : [40, 90, 150];
      }
      raw.set(rgb, i);
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr.set([8, 2, 0, 0, 0], 8);
  return Buffer.concat([Buffer.from("\x89PNG\r\n\x1a\n", "latin1"), chunk("IHDR", ihdr), chunk("IDAT", deflateSync(raw)), chunk("IEND", Buffer.alloc(0))]);
}

// Takes target (default: the page) in light and dark. Toasts are not part of the picture, and the kit fades
// colours when the theme changes.
async function shot(page, name, target = page, { pad = 24 } = {}) {
  mkdirSync(SHOTS, { recursive: true });
  await page.evaluate(() => document.querySelectorAll(".pb-toast").forEach((t) => t.remove()));
  await page.mouse.move(0, 0); // no stray hover state in the picture
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(600);
    const path = fileURLToPath(new URL("avatars-" + name + "-" + scheme + ".png", SHOTS));
    if (target === page) {
      await page.screenshot({ path });
      continue;
    }
    const b = await target.boundingBox();
    const vp = page.viewportSize();
    const x = Math.max(0, b.x - pad);
    const y = Math.max(0, b.y - pad);
    await page.screenshot({ path, clip: { x, y, width: Math.min(vp.width - x, b.width + 2 * pad), height: Math.min(vp.height - y, b.height + 2 * pad) } });
  }
}

test("the kit avatar editor in settings, then another person's strip shows the picture", async ({ browser }) => {
  test.setTimeout(120_000);
  const { pageA: ann, pageB: bob } = await twoContexts(browser);
  await login(ann, ADMIN);
  const field = ann.locator("[data-avatar-edit]");
  const pick = field.locator("[data-avatar-pick]");
  const fieldImg = field.locator(".pb-avatar > img");
  const headImg = ann.locator("[data-user-menu] [data-avatar] > img");
  const remove = field.locator("[data-avatar-remove]");
  const hint = field.locator(".pb-avfield__hint");
  const dlg = ann.locator("dialog.pb-avedit");
  try {
    await test.step("settings: the empty field, then wrong files are refused in the hint", async () => {
      await ann.goto("/settings");
      await expect(field).toBeVisible();
      // The Photo panel sits in the Profile section, above the display-name form and outside it.
      await expect(ann.locator("#settings-profile > fieldset.pb-fieldset > legend")).toHaveText("Photo");
      await expect(ann.locator("[data-settings-profile] [data-avatar-edit]")).toHaveCount(0);
      await expect(field.locator(".pb-avatar")).toHaveText(/\S/); // initials
      await expect(fieldImg).toHaveCount(0);
      await expect(field.locator("[data-label]")).toHaveText("Upload photo");
      await expect(remove).toBeHidden();
      await expect(hint).toHaveText("PNG, JPEG or WebP · at least 128 × 128 · up to 5 MB");
      await expect(pick).toHaveAttribute("accept", "image/png,image/jpeg,image/webp");
      await shot(ann, "field-empty", field);

      await pick.setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("hello") });
      await expect(hint).toHaveAttribute("data-state", "error");
      await expect(hint).toContainText("isn’t a PNG, JPEG or WebP image");
      await pick.setInputFiles({ name: "huge.png", mimeType: "image/png", buffer: Buffer.alloc(5 * 1024 * 1024 + 1) });
      await expect(hint).toContainText("Use one up to 5 MB");
      await expect(dlg).toHaveCount(0);
    });

    await test.step("a picked photo opens the crop dialog; a failed save keeps it open with the reason", async () => {
      await pick.setInputFiles({ name: "me.png", mimeType: "image/png", buffer: makePng(600, 300) });
      await expect(dlg).toBeVisible();
      await expect(hint).not.toHaveAttribute("data-state", "error");
      await expect(dlg.locator(".pb-dialog__title")).toHaveText("Edit photo");
      await expect(dlg.locator(".pb-avedit__previews canvas")).toHaveCount(4);
      await expect(dlg.locator(".pb-foot__status")).toHaveText("512 × 512 · from 600 × 300");
      await ann.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))); // previews paint on a frame
      await shot(ann, "crop-dialog", dlg, { pad: 0 });

      // The server's sentence lands in the dialog footer (one request answered here, not by the server).
      await ann.route("/api/me/avatar", (r) => (r.request().method() === "POST" ? r.fulfill({ status: 503, contentType: "application/json", body: '{"error":"The server is busy. Try again in a moment."}' }) : r.fallback()), { times: 1 });
      await dlg.locator("[data-save]").click();
      await expect(dlg.locator(".pb-foot__status")).toContainText("The server is busy.");
      await expect(dlg).toBeVisible();
    });

    await test.step("save: the photo shows in the field and, live, in the header", async () => {
      await dlg.locator("[data-save]").click();
      await expect(dlg).toBeHidden();
      await expect(ann.locator(".pb-toast")).toContainText("Photo updated");
      await expect(fieldImg).toHaveAttribute("src", URL256);
      await expect.poll(() => fieldImg.evaluate((i) => i.complete && i.naturalWidth)).toBe(256);
      await expect(headImg).toHaveAttribute("src", URL256);
      await expect(field.locator("[data-label]")).toHaveText("Change photo");
      await expect(remove).toBeVisible();
      await shot(ann, "field-set", field);
      await shot(ann, "profile-section", ann.locator("#settings-profile"));

      // Other pages render it in the header at 64 px; Settings renders 256 px in the field (and the kit syncs the
      // header to it).
      await ann.goto("/");
      await expect(headImg).toHaveAttribute("src", URL64);
      await ann.goto("/settings");
      await expect(fieldImg).toHaveAttribute("src", URL256);
      await expect(remove).toBeVisible();
    });

    await test.step("remove, then Undo puts the same picture back", async () => {
      await remove.click();
      await expect(fieldImg).toHaveCount(0);
      await expect(headImg).toHaveCount(0);
      await expect(remove).toBeHidden();
      expect((await ann.request.get("/api/me/avatar").then((r) => r.json())).avatar).toBeNull();
      const toast = ann.locator(".pb-toast").filter({ hasText: "Photo removed" });
      await toast.getByRole("button", { name: "Undo" }).click();
      await expect(ann.locator(".pb-toast").filter({ hasText: "Photo restored" })).toBeVisible();
      await expect(fieldImg).toHaveAttribute("src", URL256);
      await expect(headImg).toHaveAttribute("src", URL256);
      await expect(remove).toBeVisible();
      await expect.poll(() => fieldImg.evaluate((i) => i.complete && i.naturalWidth)).toBe(256); // re-uploaded from the bytes kept before the DELETE
    });

    // At phone width the field still fits on the page.
    await ann.setViewportSize({ width: 390, height: 844 });
    await field.scrollIntoViewIfNeeded();
    const fb = await field.boundingBox();
    expect(fb.x).toBeGreaterThanOrEqual(0);
    expect(fb.x + fb.width).toBeLessThanOrEqual(390);
    await ann.setViewportSize({ width: 1280, height: 900 });

    const board = await newBoard(ann);
    await expect(connected(ann)).toHaveText("connected");
    await ann.request.post(`/api/boards/${board.id}/members`, { data: { user: BOB.username, role: "editor" } }).then((r) => expect(r.ok()).toBeTruthy());

    await test.step("bob joins; each strip shows the other", async () => {
      await login(bob, BOB);
      await bob.goto(board.url);
      await expect(connected(bob)).toHaveText("connected");

      // bob sees ann's picture (a real, loaded image from the avatar route).
      const annOnBob = bob.locator("[data-presence-avatar]");
      await expect(annOnBob).toHaveCount(1);
      const img = annOnBob.locator("img.lc-pr-avatar__img");
      await expect(img).toHaveAttribute("src", URL64);
      await expect.poll(() => img.evaluate((i) => i.complete && i.naturalWidth)).toBe(64);
      await expect(annOnBob.locator(".lc-pr-avatar__letters")).toHaveCount(0);

      // ann sees bob, who has no picture: initials, in his colour ring.
      const bobOnAnn = ann.locator("[data-presence-avatar]");
      await expect(bobOnAnn).toHaveCount(1);
      await expect(bobOnAnn.locator("img")).toHaveCount(0);
      await expect(bobOnAnn.locator(".lc-pr-avatar__letters")).toHaveText(/\S/);
    });

    await test.step("the share dialog's member list shows the picture too", async () => {
      const share = ann.locator("#share-dialog");
      await ann.locator("button[data-share-open]").click();
      await expect(share).toBeVisible();
      const row = share.locator("[data-member-row]").filter({ hasText: ADMIN.username });
      await expect(row.locator("img")).toHaveAttribute("src", URL64);
      await expect(share.locator("[data-member-row]").filter({ hasText: BOB.username }).locator("img")).toHaveCount(0);
      await share.getByRole("button", { name: "Done" }).click();
    });

    await shot(bob, "board-strip");

    await test.step("removing the picture brings the initials back", async () => {
      await ann.goto("/settings");
      await remove.click();
      await expect(fieldImg).toHaveCount(0);
      await expect(remove).toBeHidden();
      // The next ticket carries no picture.
      await ann.goto(board.url);
      await expect(connected(ann)).toHaveText("connected");
      const annOnBob = bob.locator("[data-presence-avatar]");
      await expect(annOnBob).toHaveCount(1);
      await expect(annOnBob.locator("img")).toHaveCount(0);
      await expect(annOnBob.locator(".lc-pr-avatar__letters")).toHaveText(/\S/);
    });
  } finally {
    await ann.request.delete("/api/me/avatar").catch(() => {});
  }
});
