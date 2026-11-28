import { test as base, expect } from "@playwright/test";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";

export { expect };

export const ADMIN = {
  username: process.env.E2E_ADMIN_USER || "e2e-admin",
  password: process.env.E2E_ADMIN_PASSWORD || "",
};
export const BOB = {
  username: process.env.E2E_BOB_USER || "e2e-bob",
  password: process.env.E2E_BOB_PASSWORD || "",
};

export const STATE_FILE = new URL("./out/state.json", import.meta.url);
export function saveState(state) {
  mkdirSync(new URL("./out/", import.meta.url), { recursive: true });
  writeFileSync(STATE_FILE, JSON.stringify(state));
}
export function loadState() {
  return JSON.parse(readFileSync(STATE_FILE, "utf8"));
}

// Every page gets a securitypolicyviolation listener before any script runs. It
// reports through console.error with a marker, which the context relays here.
const MARK = "__loom_csp_violation__";
let violations = [];
let contexts = [];

function watch(context) {
  contexts.push(context);
  context.addInitScript((mark) => {
    document.addEventListener("securitypolicyviolation", (e) => {
      console.error(`${mark} ${e.violatedDirective} ${e.blockedURI} ${e.sourceFile}:${e.lineNumber}`);
    });
  }, MARK);
  context.on("console", (m) => {
    if (m.type() === "error" && m.text().startsWith(MARK)) violations.push(m.text().slice(MARK.length + 1));
  });
}

// test is Playwright's test plus an automatic check: any CSP violation fails the test.
// Contexts made by twoContexts() are closed afterwards.
export const test = base.extend({
  context: async ({ context }, use) => {
    watch(context);
    await use(context);
  },
  csp: [
    async ({}, use) => {
      violations = [];
      contexts = [];
      await use();
      const seen = violations;
      await Promise.all(contexts.map((c) => c.close().catch(() => {})));
      expect(seen, "CSP violations").toEqual([]);
    },
    { auto: true },
  ],
});

// Two independent browser contexts (separate cookies), each with one page.
export async function twoContexts(browser) {
  const { baseURL, ignoreHTTPSErrors, viewport } = test.info().project.use;
  const make = async () => {
    const context = await browser.newContext({ baseURL, ignoreHTTPSErrors, viewport });
    watch(context);
    return { context, page: await context.newPage() };
  };
  const a = await make();
  const b = await make();
  return { a, b, pageA: a.page, pageB: b.page };
}

export async function login(page, user = ADMIN) {
  await page.goto("/login");
  const form = page.locator("form[data-form=login]");
  await form.locator("input[name=username]").fill(user.username);
  await form.locator("input[name=password]").fill(user.password);
  await form.locator("button[type=submit]").click();
  await expect(form).toHaveCount(0);
}

// Creates a project and a board in it from the home page and opens the board.
// Returns {url, id, projectName, boardName}.
export async function newBoard(page) {
  const suffix = Math.random().toString(36).slice(2, 8);
  const projectName = `e2e project ${suffix}`;
  const boardName = `e2e board ${suffix}`;
  await page.goto("/");
  await page.locator("button[data-project-new]").click();
  const projectInput = page.locator("form[data-form=new-project] input[name=name]");
  await projectInput.fill(projectName);
  await projectInput.press("Enter");
  const project = page.locator("[data-project-id]").filter({ hasText: projectName });
  await expect(project).toBeVisible();
  await project.locator("button[data-board-new]").click();
  const boardInput = project.locator("form[data-form=new-board] input[name=name]");
  await boardInput.fill(boardName);
  await boardInput.press("Enter");
  // Creating a board may land on it directly or list it first.
  const link = project.locator("a[data-board-link]").filter({ hasText: boardName });
  await Promise.race([page.waitForURL(/\/b\/[a-z2-7]+/), link.waitFor({ state: "visible" })]);
  if (!/\/b\//.test(page.url())) await link.click();
  await page.waitForURL(/\/b\/[a-z2-7]+/);
  await expect(page.locator("#canvas-root[data-board][data-role]")).toBeVisible();
  const url = page.url();
  return { url, id: new URL(url).pathname.split("/").pop(), projectName, boardName };
}

// Text of a note editor, whether it is contenteditable or a textarea.
export function editorText(locator) {
  return locator.evaluate((el) => ("value" in el ? el.value : el.textContent) ?? "");
}
export async function expectEditorText(locator, text) {
  await expect.poll(() => editorText(locator), { timeout: 15_000 }).toContain(text);
}

export const connected = (page) => page.locator("[data-conn-status]");

// Opens the "more" menu that holds item (a locator inside a row or project
// section) and clicks it. Menu items stay hidden until their menu is open.
export async function menuItem(scope, more, item) {
  await scope.locator(more).first().click();
  const it = scope.locator(item).first();
  await expect(it).toBeVisible();
  await it.click();
}

// Signs out through the header user menu.
export async function signOut(page) {
  if (!(await page.locator("button[data-user-menu]").count())) await page.goto("/");
  await page.locator("button[data-user-menu]").click();
  await page.locator("#user-menu button[data-sign-out]").click();
  await page.waitForURL(/\/login/);
}
