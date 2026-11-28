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

// Takes target (default: the page) in light and dark. Toasts are not part of the picture, and the kit fades
// colours when the theme changes.
async function shot(page, name, target = page, { hover = false } = {}) {
  mkdirSync(SHOTS, { recursive: true });
  await page.evaluate(() => document.querySelectorAll(".pb-toast").forEach((t) => t.remove()));
  if (!hover) await page.mouse.move(0, 0); // no stray hover state in the picture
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
    b.y += await page.evaluate(() => window.scrollY); // boundingBox is viewport-relative, the clip is page-relative
    const pad = 24;
    const vp = page.viewportSize();
    const x = Math.max(0, b.x - pad);
    await page.screenshot({ path, clip: { x, y: Math.max(0, b.y - pad), width: Math.min(vp.width - x, b.width + 2 * pad), height: b.height + 2 * pad }, fullPage: true });
  }
}

// A file drag over / drop on locator, as the browser delivers them.
async function drag(locator, type, file) {
  await locator.evaluate(
    (el, { type, file }) => {
      const dt = new DataTransfer();
      if (file) dt.items.add(new File([Uint8Array.from(atob(file.b64), (c) => c.charCodeAt(0))], file.name, { type: file.mime }));
      else dt.items.add(new File(["x"], "x.png", { type: "image/png" }));
      el.dispatchEvent(new DragEvent(type, { dataTransfer: dt, bubbles: true, cancelable: true }));
    },
    { type, file: file && { name: file.name, mime: file.mime, b64: file.buffer.toString("base64") } },
  );
}

test("upload in settings, then another person's strip shows the picture", async ({ browser }) => {
  test.setTimeout(120_000);
  const { pageA: ann, pageB: bob } = await twoContexts(browser);
  await login(ann, ADMIN);
  try {
    await test.step("settings: the avatar is the focus, a drop highlights it, a pick previews in it", async () => {
      await ann.goto("/settings");
      const sec = ann.locator("[data-avatar-settings]");
      await expect(sec).toBeVisible();
      const now = sec.locator("[data-avatar-now]");
      const stage = sec.locator("[data-avatar-drop]");

      // Empty: big initials (uppercase, centred) on the ring, who this is, and one Upload button.
      await expect(sec.locator("[data-avatar-name]")).toHaveText(/\S/);
      await expect(sec.locator("[data-avatar-user]")).toHaveText("@" + ADMIN.username);
      await expect(now).toHaveText(/\S/);
      await expect(now).toHaveCSS("text-transform", "uppercase");
      const box = await now.boundingBox();
      expect(Math.round(box.width)).toBe(128);
      expect(Math.round(box.height)).toBe(128);
      await expect(now).toHaveCSS("border-radius", /999px|50%|64px/);
      await expect(now.locator("img")).toHaveCount(0);
      await expect(sec.locator("[data-avatar-pick-label]")).toHaveText("Upload photo");
      await expect(sec.locator("[data-avatar-remove]")).toBeHidden();
      await sec.scrollIntoViewIfNeeded();
      await shot(ann, "settings-empty", sec);

      // A file dragged over the avatar highlights it and says so on the avatar.
      await drag(stage, "dragenter");
      await expect(stage).toHaveAttribute("data-state", "over");
      await expect(sec.locator(".loom-avset__veil--drop")).toBeVisible();
      await expect(sec.locator(".loom-avset__veil--drop")).toHaveText("Drop to upload");
      await shot(ann, "settings-drop", sec);
      await drag(stage, "dragleave");
      await expect(stage).toHaveAttribute("data-state", "idle");

      // Wrong type and too big: a kit field error under the buttons, nothing changes.
      await sec.locator("[data-avatar-input]").setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("hello") });
      await expect(sec.locator("[data-avatar-error]")).toContainText("PNG, JPEG, WebP or GIF");
      await expect(sec.locator("[data-avatar-error]")).toHaveClass(/pb-field__error/);
      await expect(sec.locator("[data-avatar-pending]")).toBeHidden();
      await sec.locator("[data-avatar-input]").setInputFiles({ name: "huge.png", mimeType: "image/png", buffer: Buffer.alloc(5 * 1024 * 1024 + 1) });
      await expect(sec.locator("[data-avatar-error]")).toContainText("too large");

      // A text file renamed .png passes the browser's type check but not the server's sniffing.
      await sec.locator("[data-avatar-input]").setInputFiles({ name: "page.png", mimeType: "image/png", buffer: Buffer.from("<html><script>alert(1)</script></html>") });
      await expect(sec.locator("[data-avatar-pending]")).toBeVisible();
      await sec.locator("[data-avatar-save]").click();
      await expect(sec.locator("[data-avatar-error]")).toContainText("PNG, JPEG, WebP or GIF");
      await sec.locator("[data-avatar-cancel]").click();
      await expect(now.locator("img")).toHaveCount(0);
      await expect(sec.locator("[data-avatar-error]")).toBeHidden();

      // Dropping a real picture on the avatar previews it IN the large avatar; Save photo and Cancel replace Upload.
      const me = { name: "me.png", mime: "image/png", buffer: makePng(600, 300) };
      await drag(stage, "drop", me);
      const preview = sec.locator("[data-avatar-now] img");
      await expect(preview).toHaveAttribute("src", /^blob:/);
      await expect.poll(() => preview.evaluate((i) => i.complete && i.naturalWidth)).toBe(600);
      const pb = await preview.boundingBox();
      expect(Math.round(pb.width)).toBe(128); // the crop fills the large circular avatar itself
      expect(Math.round(pb.height)).toBe(128);
      await expect(preview).toHaveCSS("border-radius", /999px|50%|64px/); // clipped to the circle
      await expect(stage).toHaveAttribute("data-state", "picked");
      await expect(sec.locator("[data-avatar-save]")).toHaveText("Save photo");
      await expect(sec.locator("[data-avatar-cancel]")).toBeVisible();
      await expect(sec.locator("[data-avatar-idle]")).toBeHidden();
      await expect(sec.locator("[data-avatar-error]")).toBeHidden();
      await shot(ann, "settings-preview", sec);

      // Save: the toast, then the saved image (256 px from the server) replaces the preview.
      await sec.locator("[data-avatar-save]").click();
      await expect(ann.locator(".pb-toast")).toContainText("Profile picture updated");
      const img = sec.locator("[data-avatar-now] img");
      await expect(img).toHaveAttribute("src", /^\/avatars\/[a-z2-7]{16}\/256\?v=[0-9a-f]{16}$/);
      await expect.poll(() => img.evaluate((i) => i.complete && i.naturalWidth)).toBe(256);
      await expect(stage).toHaveAttribute("data-state", "idle");
      await expect(sec.locator("[data-avatar-pending]")).toBeHidden();
      await expect(sec.locator("[data-avatar-pick-label]")).toHaveText("Change photo");
      await expect(sec.locator("[data-avatar-remove]")).toBeVisible();
      await shot(ann, "settings-set", sec);

      // Hovering the avatar shows the edit overlay.
      await sec.locator("[data-avatar-frame]").hover();
      await expect(sec.locator(".loom-avset__veil--edit")).toHaveCSS("opacity", "1");
      await shot(ann, "settings-hover", sec, { hover: true });

      // At phone width the avatar sits above the text, centred.
      await ann.setViewportSize({ width: 390, height: 844 });
      const [ab, nb] = [await now.boundingBox(), await sec.locator("[data-avatar-name]").boundingBox()];
      expect(nb.y).toBeGreaterThan(ab.y + ab.height - 1);
      expect(Math.abs(ab.x + ab.width / 2 - 195)).toBeLessThan(40);
      await sec.scrollIntoViewIfNeeded();
      await shot(ann, "settings-phone", sec);
      await ann.setViewportSize({ width: 1280, height: 900 });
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
