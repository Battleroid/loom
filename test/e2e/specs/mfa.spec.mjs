// Second factors end to end: an admin makes a user, who enrols an
// authenticator app (codes made here with node:crypto, RFC 6238), signs out
// and back in with password + code, sees a wrong code refused, spends a
// recovery code once, adds a passkey through Chrome's virtual authenticator
// (CDP WebAuthn) and signs in with it, and then an admin resets it all.
// e2e-admin and e2e-bob are never enrolled: later specs sign in as them.
import { createHmac } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, login, twoContexts } from "../helpers.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const SHOTS = process.env.SHOTS_DIR || path.join(here, "../out/shots");

// RFC 4648 base32 (no padding) and RFC 6238 TOTP, SHA-1, 6 digits, 30 s.
function base32(s) {
  const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = 0, value = 0;
  const out = [];
  for (const c of s.replace(/=+$/, "")) {
    value = (value << 5) | alpha.indexOf(c);
    bits += 5;
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 255);
      bits -= 8;
    }
  }
  return Buffer.from(out);
}
function totp(secret, step) {
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const mac = createHmac("sha1", secret).update(msg).digest();
  const off = mac[mac.length - 1] & 15;
  return String((mac.readUInt32BE(off) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}
// Codes for steps the server has not taken yet. The server takes the
// current step ±1, and each step once; the smallest unused one in the
// window is picked, so enrolling with the previous step leaves two more.
function codes(secret) {
  let last = -Infinity;
  return {
    async next() {
      for (;;) {
        const cur = Math.floor(Date.now() / 1000 / 30);
        const step = Math.max(last + 1, cur - 1);
        // The previous step leaves the window at the next rollover: not
        // within 3 s of it.
        const left = 30 - ((Date.now() / 1000) % 30);
        if (step <= cur + 1 && !(step === cur - 1 && left < 3)) {
          last = step;
          return totp(secret, step);
        }
        await new Promise((r) => setTimeout(r, 1000));
      }
    },
    wrong() {
      const cur = Math.floor(Date.now() / 1000 / 30);
      const taken = new Set([-2, -1, 0, 1, 2].map((d) => totp(secret, cur + d)));
      for (let i = 0; ; i++) {
        const c = String(i).padStart(6, "0");
        if (!taken.has(c)) return c;
      }
    },
  };
}

async function shoot(page, name, target) {
  mkdirSync(SHOTS, { recursive: true });
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(250);
    await (target || page).screenshot({ path: path.join(SHOTS, `${name}-${scheme}.png`) });
  }
  await page.emulateMedia({ colorScheme: "light" });
  await page.evaluate(() => document.documentElement.setAttribute("data-theme", "light"));
}

async function signOut(page) {
  await page.goto("/settings");
  await page.locator("button[data-user-menu]").click();
  await page.locator("form[action='/logout'] button[type=submit]").first().click();
  await page.waitForURL(/\/login/);
}

async function password(page, user) {
  await page.goto("/login");
  const form = page.locator("form[data-form=login]");
  await form.locator("input[name=username]").fill(user.username);
  await form.locator("input[name=password]").fill(user.password);
  await form.locator("button[type=submit]").click();
}

test("TOTP, recovery codes and passkeys as a second factor; an admin resets them", async ({ browser }) => {
  test.skip(!ADMIN.password, "run through make e2e-isolated");
  test.setTimeout(180_000);
  const { pageA: admin, pageB: page } = await twoContexts(browser);
  const user = { username: `mfa-${Math.random().toString(36).slice(2, 8)}`, password: `first ${Math.random().toString(36)}` };

  await test.step("an admin makes the user; they choose a password", async () => {
    await login(admin, ADMIN);
    await admin.goto("/admin/users");
    const status = await admin.evaluate(async (u) => {
      const res = await fetch("/api/admin/users", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(u) });
      return res.status;
    }, { username: user.username, password: user.password });
    expect(status).toBe(201);
    await password(page, user);
    await page.waitForURL(/\/password/);
    const change = page.locator("form[data-form=password-change]");
    await change.locator("input[name=current]").fill(user.password);
    user.password = `mine ${Math.random().toString(36)}`;
    await change.locator("input[name=new]").fill(user.password);
    await change.locator("button[type=submit]").first().click();
    await page.waitForURL((u) => !u.pathname.startsWith("/password"));
  });

  let gen, recovery;
  await test.step("enrol an authenticator app from settings", async () => {
    await page.goto("/settings#settings-2fa");
    await expect(page.locator("[data-mfa-state=totp-off]")).toBeVisible();
    await page.locator("[data-mfa-totp-setup]").click();
    const proof = page.locator("dialog#mfa-proof");
    await expect(proof).toBeVisible();
    await proof.locator("input[name=current]").fill(user.password);
    await proof.locator("[data-mfa-proof-go]").click();
    const dlg = page.locator("dialog#mfa-totp");
    await expect(dlg).toBeVisible();
    await expect(dlg.locator("[data-mfa-qr] svg path")).toHaveCount(1);
    const secret = await dlg.locator("[data-mfa-secret]").inputValue();
    expect(secret).toMatch(/^[A-Z2-7]{32}$/);
    gen = codes(base32(secret));
    await shoot(page, "mfa-enrol-totp");
    await dlg.locator("input[name=code]").fill(await gen.next());
    await dlg.locator("[data-mfa-totp-confirm]").click();
    const codesDlg = page.locator("dialog#mfa-codes");
    await expect(codesDlg).toBeVisible();
    recovery = await codesDlg.locator("[data-mfa-codes] li").allTextContents();
    expect(recovery).toHaveLength(10);
    await shoot(page, "mfa-recovery-codes");
    // Saving them: the download and the copy carry every code, one per line.
    const [download] = await Promise.all([page.waitForEvent("download"), codesDlg.locator("[data-mfa-codes-download]").click()]);
    const saved = await download.path().then((p) => readFileSync(p, "utf8"));
    expect(download.suggestedFilename()).toMatch(/^loom-recovery-codes-.*\.txt$/);
    for (const c of recovery) expect(saved).toContain(c);
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    await codesDlg.locator("[data-mfa-codes-copy]").click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(recovery.join("\n"));
    await codesDlg.locator("[data-mfa-codes-done]").click();
    await expect(page.locator("[data-mfa-state=totp-on]")).toBeVisible();
    await expect(page.locator("[data-mfa-recovery-left='10']")).toBeVisible();
    await page.locator("#settings-2fa").scrollIntoViewIfNeeded();
    await shoot(page, "mfa-settings");
  });

  await test.step("sign out; password plus code signs in, a wrong code doesn't", async () => {
    await signOut(page);
    await password(page, user);
    await page.waitForURL(/\/login\/2fa$/);
    await expect(page.locator("[data-mfa-step]")).toBeVisible();
    await shoot(page, "mfa-login-step");
    const form = page.locator("form[data-form=mfa-totp]");
    await form.locator("input[name=code]").fill(gen.wrong());
    await form.locator("button[type=submit]").click();
    await expect(page.locator("[data-mfa-step] .pb-notice[data-status=down]")).toContainText("didn't work");
    await expect(page).toHaveURL(/\/login\/2fa$/);
    await form.locator("input[name=code]").fill(await gen.next());
    await form.locator("button[type=submit]").click();
    await page.waitForURL((u) => u.pathname === "/");
    await expect(page.locator(".loom-bar__user")).toHaveText(user.username);
  });

  await test.step("a recovery code works once", async () => {
    await signOut(page);
    await password(page, user);
    await page.waitForURL(/\/login\/2fa$/);
    await page.locator("[data-mfa-recovery] summary").click();
    const form = page.locator("form[data-form=mfa-recovery]");
    await form.locator("input[name=code]").fill(recovery[0]);
    await form.locator("button[type=submit]").click();
    await page.waitForURL((u) => u.pathname === "/");
    await signOut(page);
    await password(page, user);
    await page.waitForURL(/\/login\/2fa$/);
    await page.locator("[data-mfa-recovery] summary").click();
    await form.locator("input[name=code]").fill(recovery[0]);
    await form.locator("button[type=submit]").click();
    await expect(page.locator("[data-mfa-step] .pb-notice[data-status=down]")).toContainText("didn't work");
    await expect(page.locator(".loom-bar__user")).toHaveCount(0);
    // Finish this sign-in with another code.
    await page.locator("[data-mfa-recovery] summary").click();
    await form.locator("input[name=code]").fill(recovery[1]);
    await form.locator("button[type=submit]").click();
    await page.waitForURL((u) => u.pathname === "/");
  });

  await test.step("add a passkey (virtual authenticator) and sign in with it", async () => {
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("WebAuthn.enable");
    await cdp.send("WebAuthn.addVirtualAuthenticator", {
      options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true },
    });
    await page.goto("/settings#settings-2fa");
    await page.locator("[data-mfa-passkey-add]").click();
    const proof = page.locator("dialog#mfa-proof");
    await proof.locator("input[name=current]").fill(user.password);
    await proof.locator("input[name=code]").fill(recovery[2]);
    await proof.locator("[data-mfa-proof-go]").click();
    await expect(page.locator("[data-mfa-passkey-row]")).toHaveCount(1);
    await expect(page.locator("[data-mfa-state=passkeys-on]")).toBeVisible();

    // Without a password.
    await signOut(page);
    await page.locator("button[data-webauthn=login]").click();
    await page.waitForURL((u) => u.pathname === "/");
    await expect(page.locator(".loom-bar__user")).toHaveText(user.username);
    // As the second step after the password.
    await signOut(page);
    await password(page, user);
    await page.waitForURL(/\/login\/2fa$/);
    await shoot(page, "mfa-login-step-passkey");
    await page.locator("button[data-webauthn=mfa]").click();
    await page.waitForURL((u) => u.pathname === "/");
    await expect(page.locator(".loom-bar__user")).toHaveText(user.username);

    // Rename it, then turn the app off with the passkey as the proof.
    await page.goto("/settings#settings-2fa");
    await page.locator("[data-mfa-passkey-row] [data-mfa-passkey-more]").click();
    await page.locator("[data-mfa-passkey-row] [data-mfa-passkey-rename]").click();
    const rename = page.locator("dialog#mfa-rename");
    await rename.locator("input[name=name]").fill("Test laptop");
    await rename.locator("[data-mfa-rename-go]").click();
    await expect(page.locator("[data-mfa-passkey-row][data-passkey-name='Test laptop']")).toBeVisible();
    await page.locator("[data-mfa-totp-remove]").click();
    const offProof = page.locator("dialog#mfa-proof");
    await offProof.locator("input[name=current]").fill(user.password);
    await offProof.locator("[data-mfa-proof-passkey]").click();
    await expect(page.locator("[data-mfa-state=totp-off]")).toBeVisible();
    await expect(page.locator("[data-mfa-state=passkeys-on]")).toBeVisible();
  });

  await test.step("an admin resets the user's two-factor authentication", async () => {
    await admin.goto("/admin/users");
    const row = admin.locator(`[data-user-row][data-username="${user.username}"]`);
    await expect(row.locator("[data-mfa-state=on]")).toBeVisible();
    await shoot(admin, "mfa-admin-users");
    await row.locator("[data-user-actions]").click();
    await row.locator("[data-user-mfa-reset]").click();
    const dlg = admin.locator("dialog#mfa-reset-dialog");
    await expect(dlg).toBeVisible();
    await dlg.locator("input[name=current]").fill(ADMIN.password);
    await dlg.locator("[data-mfa-reset-go]").click();
    await expect(admin.locator(`[data-user-row][data-username="${user.username}"] [data-mfa-state=off]`)).toBeVisible();
    // The user's session is gone; the password alone signs in again.
    await page.goto("/");
    await page.waitForURL(/\/login/);
    await password(page, user);
    await page.waitForURL((u) => u.pathname === "/");
    await page.goto("/settings#settings-2fa");
    await expect(page.locator("[data-mfa-state=totp-off]")).toBeVisible();
  });
});
