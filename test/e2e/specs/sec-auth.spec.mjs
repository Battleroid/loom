import { request as pwRequest } from "@playwright/test";
import { test, expect, twoContexts } from "../helpers.mjs";

// deploy/e2e/run.sh creates e2e-carol with E2E_CAROL_OLD_PASSWORD, then runs
// `loom-server admin reset-password` to E2E_CAROL_PASSWORD (a temporary one).
const CAROL = {
  username: process.env.E2E_CAROL_USER || "e2e-carol",
  password: process.env.E2E_CAROL_PASSWORD || "",
  old: process.env.E2E_CAROL_OLD_PASSWORD || "",
};

// A client that reaches loom directly on the stack's network, as a proxy
// would: loom trusts the private ranges, so X-Forwarded-For sets the client
// address. (Caddy replaces that header, so every browser looks alike there.)
async function fromAddress(addr) {
  return pwRequest.newContext({ baseURL: "http://loom:8080", extraHTTPHeaders: { "X-Forwarded-For": addr }, maxRedirects: 0 });
}

async function signIn(ctx, username, password) {
  const res = await ctx.post("/login", { form: { username, password }, maxRedirects: 0 });
  return res.status();
}

test("a stranger's failures lock only their own address; reset-password recovers", async ({ browser }) => {
  test.skip(!CAROL.password, "run through make e2e-isolated");
  const attacker = await fromAddress("203.0.113.66");
  try {
    const codes = [];
    for (let i = 0; i < 6; i++) codes.push(await signIn(attacker, CAROL.username, "not the password at all"));
    expect(codes.slice(0, 5)).toEqual([401, 401, 401, 401, 401]);
    expect(codes[5]).toBe(429);
    // Even the right password is refused from the locked address.
    expect(await signIn(attacker, CAROL.username, CAROL.password)).toBe(429);
    // The owner, from a second address, is not locked out.
    const elsewhere = await fromAddress("198.51.100.66");
    try {
      expect(await signIn(elsewhere, CAROL.username, CAROL.password)).toBe(303);
    } finally {
      await elsewhere.dispose();
    }
  } finally {
    await attacker.dispose();
  }

  // Carol, in a real browser through Caddy, still signs in: the old password
  // is gone, and the reset one is temporary, so she picks her own.
  const { pageA: carol } = await twoContexts(browser);
  const form = carol.locator("form[data-form=login]");
  await carol.goto("/login");
  await form.locator("input[name=username]").fill(CAROL.username);
  await form.locator("input[name=password]").fill(CAROL.old);
  await form.locator("button[type=submit]").click();
  await expect(carol.locator("form[data-form=login]")).toBeVisible();
  await expect(carol).toHaveURL(/\/login/);
  await form.locator("input[name=username]").fill(CAROL.username);
  await form.locator("input[name=password]").fill(CAROL.password);
  await form.locator("button[type=submit]").click();
  await carol.waitForURL(/\/password\?next=/);
  const change = carol.locator("form[data-form=password-change]");
  await change.locator("input[name=current]").fill(CAROL.password);
  await change.locator("input[name=new]").fill("carol's very own password");
  await change.locator("button[type=submit]").first().click();
  await carol.waitForURL((u) => u.pathname === "/");

  // The browser that changed it holds a fresh session; the attacker's address
  // is still locked for carol, even with the new password.
  const again = await fromAddress("203.0.113.66");
  try {
    expect(await signIn(again, CAROL.username, "carol's very own password")).toBe(429);
  } finally {
    await again.dispose();
  }
});
