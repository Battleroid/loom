import { test, expect, ADMIN, login, newBoard, twoContexts, connected } from "../helpers.mjs";

// Arrows, snapping and themes (M7). Every check that matters is made from a second session, so it proves the
// change reached the doc and came back through sync.

const num = async (loc, attr) => Number(await loc.getAttribute(attr));

async function addNote(page, pos, text) {
  const notes = page.locator("[data-node-id][data-node-type=note]");
  const before = await notes.count();
  await page.locator(".lc-viewport").dblclick({ position: pos });
  await expect(notes).toHaveCount(before + 1);
  const editor = page.locator(".lc-node.is-editing [data-note-editor]");
  await expect(editor).toBeFocused();
  await editor.fill(text);
  await page.keyboard.press("Escape");
  await expect(page.locator(".lc-node.is-editing")).toHaveCount(0);
  const id = await notes.nth(before).getAttribute("data-node-id");
  return { id, loc: page.locator(`[data-node-id="${id}"]`) };
}

async function drag(page, from, to) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move((from.x + to.x) / 2, (from.y + to.y) / 2, { steps: 10 });
  await page.mouse.move(to.x, to.y, { steps: 10 });
  await page.mouse.up();
}

const centre = (b) => ({ x: b.x + b.width / 2, y: b.y + b.height / 2 });

async function emptyClick(page) {
  await page.locator(".lc-viewport").click({ position: { x: 1180, y: 720 } });
}

/** Hovers a node and returns its connector on `side`. */
async function connector(page, node, side) {
  await emptyClick(page);
  const b = await node.loc.boundingBox();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  const c = page.locator(`[data-connector=${side}][data-connector-node="${node.id}"]`);
  await expect(c).toBeVisible();
  return c;
}

/** Screen point of an edge's midpoint, from its [data-mx]/[data-my] world point and the view (debug handle, read only). */
function pointOnEdge(page, id) {
  return page.evaluate((id) => {
    const el = document.querySelector(`[data-edge-id="${id}"]`);
    const v = window.__loomCanvas.ui.view.get();
    const r = document.querySelector(".lc-viewport").getBoundingClientRect();
    return { x: r.left + Number(el.dataset.mx) * v.zoom + v.x, y: r.top + Number(el.dataset.my) * v.zoom + v.y };
  }, id);
}

async function twoOnOneBoard(browser) {
  const { pageA, pageB } = await twoContexts(browser);
  await login(pageA, ADMIN);
  const board = await newBoard(pageA);
  await expect(connected(pageA)).toHaveText("connected");
  await login(pageB, ADMIN);
  await pageB.goto(board.url);
  await expect(connected(pageB)).toHaveText("connected");
  return { pageA, pageB };
}

test("an arrow drawn from a connector reaches the other session, follows its note, restyles and goes with the note", async ({ browser }) => {
  const { pageA, pageB } = await twoOnOneBoard(browser);
  const one = await addNote(pageA, { x: 300, y: 300 }, "one");
  const two = await addNote(pageA, { x: 820, y: 340 }, "two");

  // Drag from the east connector of "one" onto "two".
  const c = await connector(pageA, one, "e");
  await drag(pageA, centre(await c.boundingBox()), centre(await two.loc.boundingBox()));
  const edgeB = pageB.locator(`[data-edge-id][data-from="${one.id}"][data-to="${two.id}"]`);
  await expect(edgeB).toHaveCount(1);
  const id = await edgeB.getAttribute("data-edge-id");
  await expect(edgeB).toHaveAttribute("data-from-side", "e");
  await expect(edgeB).toHaveAttribute("data-to-side", "w");

  // Move "two" down: the edge's end follows, on both sides.
  const y2 = await num(edgeB, "data-y2");
  const tb = await two.loc.boundingBox();
  await drag(pageA, { x: tb.x + 40, y: tb.y + 40 }, { x: tb.x + 40, y: tb.y + 280 });
  await expect.poll(() => num(edgeB, "data-y2"), { timeout: 10_000 }).toBeGreaterThan(y2 + 150);

  // Select the edge by clicking its line and restyle it from the menu.
  await emptyClick(pageA);
  const mid = await pointOnEdge(pageA, id);
  await pageA.mouse.click(mid.x, mid.y);
  const menu = pageA.locator(`[data-edge-menu="${id}"]`);
  await expect(menu).toBeVisible();
  await menu.locator("[data-edge-color=red]").click();
  await menu.locator("[data-edge-action=dash]").click();
  await menu.locator("[data-edge-curve=straight]").click();
  await menu.locator("[data-edge-action=head]").click();
  await expect(edgeB).toHaveAttribute("data-color", "red");
  await expect(edgeB).toHaveAttribute("data-dash", "");
  await expect(edgeB).toHaveAttribute("data-curve", "straight");
  await expect(edgeB).toHaveAttribute("data-head", "none");

  // An inline label (Enter edits it), then undo takes it off again.
  await pageA.keyboard.press("Enter");
  const input = pageA.locator(`[data-edge-label="${id}"] [data-edge-label-editor]`);
  await expect(input).toBeFocused();
  await input.fill("leads to");
  await pageA.keyboard.press("Enter");
  await expect(pageB.locator(`[data-edge-label="${id}"]`)).toHaveText("leads to");
  await pageA.keyboard.press("Control+z");
  await expect(pageB.locator(`[data-edge-label="${id}"]`)).toHaveCount(0);
  await pageA.keyboard.press("Control+z"); // the head comes back
  await expect(edgeB).toHaveAttribute("data-head", "arrow");

  // Deleting "two" removes the edge in the same change; undo brings both back.
  await emptyClick(pageA);
  const tb2 = await two.loc.boundingBox();
  await pageA.mouse.click(tb2.x + 30, tb2.y + 30);
  await pageA.keyboard.press("Delete");
  await expect(pageB.locator(`[data-node-id="${two.id}"]`)).toHaveCount(0);
  await expect(pageB.locator(`[data-edge-id="${id}"]`)).toHaveCount(0);
  await pageA.keyboard.press("Control+z");
  await expect(pageB.locator(`[data-edge-id="${id}"]`)).toHaveCount(1);

  // Selected, Delete removes just the edge.
  const m2 = await pointOnEdge(pageA, id);
  await emptyClick(pageA);
  await pageA.mouse.click(m2.x, m2.y);
  await expect(pageA.locator(`[data-edge-id="${id}"].is-selected`)).toHaveCount(1);
  await pageA.keyboard.press("Delete");
  await expect(pageB.locator(`[data-edge-id="${id}"]`)).toHaveCount(0);
  await expect(pageB.locator("[data-node-type=note]")).toHaveCount(2);
});

test("an arrow dropped on empty board makes a new connected note; the Arrow tool connects two clicks; no self-loops", async ({ browser }) => {
  const { pageA, pageB } = await twoOnOneBoard(browser);
  const one = await addNote(pageA, { x: 320, y: 260 }, "source");
  const s = await connector(pageA, one, "s");
  const sb = centre(await s.boundingBox());
  await drag(pageA, sb, { x: sb.x + 20, y: sb.y + 260 });
  // The new note's editor has focus: type straight into it.
  const editing = pageA.locator(".lc-node.is-editing [data-note-editor]");
  await expect(editing).toBeFocused();
  await pageA.keyboard.type("made by an arrow");
  await pageA.keyboard.press("Escape");
  const notesB = pageB.locator("[data-node-id][data-node-type=note]");
  await expect(notesB).toHaveCount(2);
  const madeId = await pageA.locator(".lc-node.is-selected").getAttribute("data-node-id");
  expect(madeId).not.toBe(one.id);
  await expect(pageB.locator(`[data-edge-id][data-from="${one.id}"][data-to="${madeId}"]`)).toHaveCount(1);
  // Undo: first the typing, then the note and its edge together.
  await pageA.keyboard.press("Control+z");
  await expect(pageB.locator(`[data-node-id="${madeId}"] [data-note-editor]`)).toHaveValue("");
  await expect(notesB).toHaveCount(2);
  await pageA.keyboard.press("Control+z");
  await expect(notesB).toHaveCount(1);
  await expect(pageB.locator("[data-edge-id]")).toHaveCount(0);

  // Arrow tool: click the source, click the target.
  const two = await addNote(pageA, { x: 860, y: 300 }, "target");
  await pageA.locator("[data-tool=arrow]").click();
  await expect(pageA.locator("[data-tool=arrow]")).toHaveAttribute("aria-pressed", "true");
  const ob = await one.loc.boundingBox();
  const tb = await two.loc.boundingBox();
  await pageA.mouse.click(ob.x + 40, ob.y + 40);
  await pageA.mouse.move(tb.x + 60, tb.y + 60, { steps: 6 });
  await expect(pageA.locator("[data-wire]")).toHaveCount(1);
  await pageA.mouse.click(tb.x + 60, tb.y + 60);
  await expect(pageB.locator(`[data-edge-id][data-from="${one.id}"][data-to="${two.id}"]`)).toHaveCount(1);
  await expect(pageA.locator("[data-tool=select]")).toHaveAttribute("aria-pressed", "true");

  // A connector dragged back onto its own note makes nothing.
  const e = await connector(pageA, two, "e");
  const eb = centre(await e.boundingBox());
  await drag(pageA, eb, { x: tb.x + tb.width / 2, y: tb.y + tb.height / 2 });
  await pageA.waitForTimeout(300);
  await expect(pageB.locator("[data-edge-id]")).toHaveCount(1);
});

test("dragging an edge end reattaches it, pinned to the side it was dropped by", async ({ browser }) => {
  const { pageA, pageB } = await twoOnOneBoard(browser);
  const one = await addNote(pageA, { x: 280, y: 280 }, "a");
  const two = await addNote(pageA, { x: 760, y: 260 }, "b");
  const three = await addNote(pageA, { x: 700, y: 620 }, "c");
  const c = await connector(pageA, one, "e");
  await drag(pageA, centre(await c.boundingBox()), centre(await two.loc.boundingBox()));
  const edgeB = pageB.locator(`[data-edge-id][data-from="${one.id}"]`);
  await expect(edgeB).toHaveAttribute("data-to", two.id);
  // The new edge is selected: drag its "to" end onto the top side of "c".
  const end = pageA.locator("[data-edge-end=to]");
  await expect(end).toBeVisible();
  const tb = await three.loc.boundingBox();
  await drag(pageA, centre(await end.boundingBox()), { x: tb.x + tb.width / 2, y: tb.y + 4 });
  await expect(edgeB).toHaveAttribute("data-to", three.id);
  await expect(edgeB).toHaveAttribute("data-to-anchor", "n");
  await pageA.keyboard.press("Control+z");
  await expect(edgeB).toHaveAttribute("data-to", two.id);
});

test("a move snaps to another note's edge and shows a guide; Alt turns it off", async ({ page }) => {
  await login(page, ADMIN);
  await newBoard(page);
  await expect(connected(page)).toHaveText("connected");
  const one = await addNote(page, { x: 300, y: 260 }, "anchor");
  const two = await addNote(page, { x: 700, y: 560 }, "mover");
  const x1 = await num(one.loc, "data-x");
  const x2 = await num(two.loc, "data-x");
  await emptyClick(page);
  const b = await two.loc.boundingBox();
  // Aim 3 px right of the first note's left edge.
  const target = x1 + 3 - x2;
  await page.mouse.move(b.x + 40, b.y + 40);
  await page.mouse.down();
  await page.mouse.move(b.x + 40 + target / 2, b.y + 40, { steps: 6 });
  await page.mouse.move(b.x + 40 + target, b.y + 40, { steps: 6 });
  await expect(page.locator("[data-guide=x]").first()).toBeVisible();
  await page.mouse.up();
  await expect(page.locator("[data-guide]")).toHaveCount(0);
  await expect.poll(() => num(two.loc, "data-x")).toBe(x1);
  // With Alt held the same kind of move lands exactly where the pointer put it.
  const b2 = await two.loc.boundingBox();
  await page.keyboard.down("Alt");
  await page.mouse.move(b2.x + 40, b2.y + 40);
  await page.mouse.down();
  await page.mouse.move(b2.x + 44, b2.y + 40, { steps: 4 });
  await page.mouse.move(b2.x + 43, b2.y + 40, { steps: 2 });
  await expect(page.locator("[data-guide]")).toHaveCount(0);
  await page.mouse.up();
  await page.keyboard.up("Alt");
  await expect.poll(() => num(two.loc, "data-x")).toBe(x1 + 3);
});

test("switching the theme reaches the other session, and the menu works from the keyboard", async ({ browser }) => {
  const { pageA, pageB } = await twoOnOneBoard(browser);
  await addNote(pageA, { x: 400, y: 300 }, "themed");
  await expect(pageB.locator(".lc-board")).toHaveAttribute("data-theme", "paper");
  await pageA.locator("[data-board-menu-button]").click();
  const menu = pageA.locator("[data-board-menu]");
  await expect(menu.locator("[data-theme-option=paper]")).toHaveAttribute("aria-checked", "true");
  await menu.locator("[data-theme-option=blueprint]").click();
  await expect(pageB.locator(".lc-board")).toHaveAttribute("data-theme", "blueprint");
  // Blueprint draws its grid for the default dotted background.
  await expect(pageB.locator(".lc-viewport")).toHaveAttribute("data-pattern", "grid");
  // Keyboard: open, the checked item has focus, arrow down to Riso, Enter.
  await pageA.locator("[data-board-menu-button]").focus();
  await pageA.keyboard.press("Enter");
  await expect(menu.locator("[data-theme-option=blueprint]")).toBeFocused();
  await pageA.keyboard.press("ArrowDown");
  await expect(menu.locator("[data-theme-option=riso]")).toBeFocused();
  await pageA.keyboard.press("Enter");
  await expect(pageB.locator(".lc-board")).toHaveAttribute("data-theme", "riso");
  // Undo is one step per theme change.
  await pageA.keyboard.press("Control+z");
  await expect(pageB.locator(".lc-board")).toHaveAttribute("data-theme", "blueprint");
});
