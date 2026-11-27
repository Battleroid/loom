import { test, expect, ADMIN, login, loadState, expectEditorText, connected } from "../helpers.mjs";

// Runs after deploy/e2e/run.sh restarted sync: the board written by skeleton.spec.mjs
// must come back from the updates and snapshot stored by the Go server.
test("the note and its text survive a sync restart", async ({ page }) => {
  const state = loadState();
  await login(page, ADMIN);
  await page.goto(state.url);
  await expect(connected(page)).toHaveText("connected");
  const node = page.locator("[data-node-id][data-node-type=note]");
  await expect(node).toHaveCount(1);
  await expectEditorText(node.locator("[data-note-editor]"), state.text);
  expect(Math.abs(Number(await node.getAttribute("data-x")) - state.x)).toBeLessThanOrEqual(1);
  expect(Math.abs(Number(await node.getAttribute("data-y")) - state.y)).toBeLessThanOrEqual(1);
});
