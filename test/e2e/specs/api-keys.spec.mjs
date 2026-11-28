import { mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { test, expect, ADMIN, login } from "../helpers.mjs";

// Settings › API keys (kit ApiTokens, docs/api.md): make a key in the dialog, see it once, use it as a bearer from a
// cookie-less client (Playwright's own `request`, not page.request, which would carry the session cookie and be
// refused), revoke it, and the same request is 401. Screenshots go to test/e2e/out/shots/api-keys-*.png, light and
// dark.

const SHOTS = new URL("../out/shots/", import.meta.url);

async function shot(page, name, target) {
  mkdirSync(SHOTS, { recursive: true });
  await page.evaluate(() => document.querySelectorAll(".pb-toast").forEach((t) => t.remove()));
  await page.mouse.move(0, 0);
  for (const scheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme: scheme });
    await page.evaluate((s) => document.documentElement.setAttribute("data-theme", s), scheme);
    await page.waitForTimeout(600);
    await target.screenshot({ path: fileURLToPath(new URL(`api-keys-${name}-${scheme}.png`, SHOTS)) });
  }
  await page.evaluate(() => document.documentElement.removeAttribute("data-theme"));
}

test("make an API key in settings, use it as a bearer, revoke it", async ({ page, request }) => {
  test.setTimeout(90_000);
  await page.setViewportSize({ width: 1280, height: 1400 });
  await login(page, ADMIN);
  await page.goto("/settings#settings-keys");
  const section = page.locator("#settings-keys");
  await expect(page.locator('.pb-settings__nav a[href="#settings-keys"]')).toHaveText("API keys");
  await expect(section.locator("[data-keys-userscript]")).toHaveAttribute("href", "/userscript/loom.user.js");
  // Earlier runs may have left keys; the list or the empty state shows once loaded.
  await expect(section.locator("[data-keys-table]:not([hidden]), [data-keys-empty]:not([hidden])")).toHaveCount(1);

  const name = `e2e ${Math.random().toString(36).slice(2, 8)}`;
  await test.step("make a key: the dialog, then the token once", async () => {
    await section.locator("button[data-keys-new]:not([data-keys-preset])").click();
    const dlg = page.locator("dialog#keys-dialog");
    await expect(dlg).toBeVisible();
    await expect(dlg.locator("input[name=library][value=write]")).toBeChecked();
    await expect(dlg.locator("select[name=expiresIn]")).toHaveValue("7776000"); // 90 days, never is not the default
    // No name: the dialog stays open.
    await dlg.locator("[data-keys-create]").click();
    await expect(dlg).toBeVisible();
    await dlg.locator("input[name=name]").fill(name);
    await dlg.locator("label", { hasText: "read and write" }).click();
    await shot(page, "dialog", dlg);
    await dlg.locator("[data-keys-create]").click();
    await expect(dlg).toBeHidden();
    await expect(section.locator("[data-keys-once]")).toBeVisible();
  });
  const token = await section.locator("[data-keys-token]").inputValue();
  expect(token).toMatch(/^loom_[A-Za-z0-9_-]{43}$/);
  const row = section.locator("[data-key-row]").filter({ has: page.locator("[data-key-name]", { hasText: name }) });
  await expect(row).toHaveCount(1);
  await expect(row).toContainText(`loom_…${token.slice(-4)}`);
  await expect(row.locator(".pb-scope")).toHaveCount(2);
  await expect(row.locator("[data-key-unused]")).toHaveText("never used");
  await expect(row).toContainText("in 90 days");
  // The token in the picture is a stand-in: the repo is public, even if this key is revoked below.
  await section.locator("[data-keys-token]").evaluate((el) => { el.value = "loom_" + "x".repeat(39) + el.value.slice(-4); });
  await shot(page, "section", section);

  const bearer = { Authorization: `Bearer ${token}` };
  await test.step("the key works on scope routes only", async () => {
    // A key never stands in for a session: the keys API itself refuses it.
    const own = await request.get("/api/me/keys", { headers: bearer });
    expect(own.status()).toBe(403);
    expect((await own.json()).error).toBe("API keys can't use this route.");
    // With a cookie alongside it is refused outright.
    expect((await request.get("/api/me/keys", { headers: { ...bearer, Cookie: "x=1" } })).status()).toBe(400);
    // The library routes take it, when they exist (they land after this PR): an empty body is a 4xx about the body,
    // never 401 or 403, and the cross-origin check does not apply to a cookie-less bearer POST.
    const lib = await request.post("/api/library/items", { headers: { ...bearer, Origin: "https://elsewhere.example", "Sec-Fetch-Site": "cross-site" }, data: {} });
    if (lib.status() === 403 && (await lib.json()).error === "API keys can't use this route.") {
      test.info().annotations.push({ type: "skip", description: "no /api/library/items yet" });
    } else {
      expect([400, 422]).toContain(lib.status());
    }
  });

  await test.step("last used shows once the key has been used", async () => {
    await page.reload();
    await expect(row.locator("[data-key-used]")).toBeVisible();
  });

  await test.step("revoke: confirm, then the key is 401 at once", async () => {
    await row.locator("[data-keys-revoke]").click();
    const confirm = page.getByRole("dialog", { name: `Revoke ${name}?` });
    await expect(confirm).toBeVisible();
    await confirm.getByRole("button", { name: "Revoke" }).click();
    await expect(page.locator(".pb-toast")).toContainText("Key revoked");
    await expect(row).toHaveCount(0);
    const gone = await request.get("/api/me/keys", { headers: bearer });
    expect(gone.status()).toBe(401);
    expect(gone.headers()["www-authenticate"]).toContain("Bearer");
    expect((await gone.json()).error).toBe("Invalid API key.");
  });
});
