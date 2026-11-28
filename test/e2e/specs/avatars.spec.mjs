import { mkdirSync } from "node:fs";
import { deflateSync } from "node:zlib";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, BOB, login, newBoard, twoContexts, connected } from "../helpers.mjs";

// Avatars: upload in settings, then two people on one board see each other's picture in the presence strip
// (the other has none, so initials). Screenshots go to test/e2e/out/shots/avatars-*.png, light and dark.

const SHOTS = new URL("../out/shots/", import.meta.url);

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

async function shot(page, name) {
  mkdirSync(SHOTS, { recursive: true });
  // Toasts are not part of the picture, and the kit fades colours when the theme changes.
  await page.evaluate(() => document.querySelectorAll(".pb-toast").forEach((t) => t.remove()));
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(600);
    await page.screenshot({ path: new URL(`avatars-${name}-${scheme}.png`, SHOTS).pathname.replace(/^\/([A-Za-z]:)/, "$1") });
  }
}

test("upload in settings, then another person's strip shows the picture", async ({ browser }) => {
  test.setTimeout(90_000);
  const { pageA: ann, pageB: bob } = await twoContexts(browser);
  await login(ann, ADMIN);
  try {
    await test.step("settings: a wrong file is refused, a picture is cropped and shown", async () => {
      await ann.goto("/settings");
      const sec = ann.locator("[data-avatar-settings]");
      await expect(sec).toBeVisible();
      await expect(sec.locator("[data-avatar-now] img")).toHaveCount(0);
      await expect(sec.locator("[data-avatar-remove]")).toBeHidden();

      await sec.locator("[data-avatar-input]").setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("hello") });
      await expect(sec.locator("[data-avatar-error]")).toContainText("PNG, JPEG, WebP or GIF");

      // A text file renamed .png passes the browser's type check but not the server's sniffing.
      await sec.locator("[data-avatar-input]").setInputFiles({ name: "page.png", mimeType: "image/png", buffer: Buffer.from("<html><script>alert(1)</script></html>") });
      await expect(sec.locator("[data-avatar-pending]")).toBeVisible();
      await sec.locator("[data-avatar-save]").click();
      await expect(sec.locator("[data-avatar-error]")).toContainText("PNG, JPEG, WebP or GIF");
      await sec.locator("[data-avatar-cancel]").click();

      await sec.locator("[data-avatar-input]").setInputFiles({ name: "me.png", mimeType: "image/png", buffer: makePng(600, 300) });
      await expect(sec.locator("[data-avatar-pending]")).toBeVisible();
      await expect(sec.locator("[data-avatar-error]")).toBeHidden();
      await shot(ann, "settings-preview");
      await sec.locator("[data-avatar-save]").click();
      const img = sec.locator("[data-avatar-now] img");
      await expect(img).toHaveAttribute("src", /^\/avatars\/[a-z2-7]{16}\/256\?v=[0-9a-f]{16}$/);
      await expect.poll(() => img.evaluate((i) => i.complete && i.naturalWidth)).toBe(256);
      await expect(sec.locator("[data-avatar-pending]")).toBeHidden();
      await expect(sec.locator("[data-avatar-remove]")).toBeVisible();
      await shot(ann, "settings");
    });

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
      await expect(img).toHaveAttribute("src", /^\/avatars\/[a-z2-7]{16}\/64\?v=[0-9a-f]{16}$/);
      await expect.poll(() => img.evaluate((i) => i.complete && i.naturalWidth)).toBe(64);
      await expect(annOnBob.locator(".lc-pr-avatar__letters")).toHaveCount(0);

      // ann sees bob, who has no picture: initials, in his colour ring.
      const bobOnAnn = ann.locator("[data-presence-avatar]");
      await expect(bobOnAnn).toHaveCount(1);
      await expect(bobOnAnn.locator("img")).toHaveCount(0);
      await expect(bobOnAnn.locator(".lc-pr-avatar__letters")).toHaveText(/\S/);
    });

    await test.step("the share dialog's member list shows the picture too", async () => {
      const dlg = ann.locator("#share-dialog");
      await ann.locator("button[data-share-open]").click();
      await expect(dlg).toBeVisible();
      const row = dlg.locator("[data-member-row]").filter({ hasText: ADMIN.username });
      await expect(row.locator("img")).toHaveAttribute("src", /^\/avatars\/[a-z2-7]{16}\/64\?v=/);
      await expect(dlg.locator("[data-member-row]").filter({ hasText: BOB.username }).locator("img")).toHaveCount(0);
      await dlg.getByRole("button", { name: "Done" }).click();
    });

    await shot(bob, "board-strip");
    await shot(ann, "board-strip-other");

    await test.step("removing the picture brings the initials back", async () => {
      await ann.goto("/settings");
      await ann.locator("[data-avatar-remove]").click();
      await expect(ann.locator("[data-avatar-now] img")).toHaveCount(0);
      await expect(ann.locator("[data-avatar-remove]")).toBeHidden();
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
