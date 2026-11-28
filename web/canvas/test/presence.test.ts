import { after, test, mock } from "node:test";
import assert from "node:assert/strict";
import * as Y from "yjs";
import { Awareness } from "y-protocols/awareness";
import type { PresenceState, PresenceUser } from "@loom/docschema";
import { Glide, IDLE_MS, IdleTimer, collapsePeople, displayName, followView, initials, interpolate, sharedView, placeBox, placePoint, publishedState, safeColor, safeAvatar, emptyActivity } from "../src/presence/model.ts";
import { loadPrefs, savePrefs } from "../src/presence/prefs.ts";
import { createPresence } from "../src/presence/live.ts";
import { Session } from "../src/store/session.ts";
import { UIState } from "../src/store/ui.ts";
import { BoardStore } from "../src/store/board.ts";

const user = (id: string, name = id, role: PresenceUser["role"] = "editor"): PresenceUser => ({ id, name, color: "#3366aa", avatar: "", role });

test("interpolate glides from start to target and clamps at both ends", () => {
  const a = { x: 0, y: 0 };
  const b = { x: 100, y: 50 };
  assert.deepEqual(interpolate(a, b, 1000, 900, 100), a);
  assert.deepEqual(interpolate(a, b, 1000, 1100, 100), b);
  assert.deepEqual(interpolate(a, b, 1000, 5000, 100), b);
  const mid = interpolate(a, b, 1000, 1050, 100);
  assert.ok(mid.x > 50 && mid.x < 100, `ease-out passes the midpoint early: ${mid.x}`);
  assert.equal(mid.y, mid.x / 2);
});

test("Glide retargets from where it is shown, without jumping", () => {
  const g = new Glide({ x: 0, y: 0 }, 100);
  g.retarget({ x: 100, y: 0 }, 0);
  const shown = g.at(50);
  g.retarget({ x: 100, y: 100 }, 50);
  assert.deepEqual(g.at(50), shown);
  assert.ok(g.moving(120));
  assert.deepEqual(g.at(150), { x: 100, y: 100 });
  assert.ok(!g.moving(150));
});

test("placePoint maps world to screen through the view and flags off-screen", () => {
  const v = { x: 100, y: -50, zoom: 2 };
  const size = { w: 800, h: 600 };
  assert.deepEqual(placePoint(v, { x: 10, y: 40 }, size), { x: 120, y: 30, inside: true });
  assert.equal(placePoint(v, { x: -100, y: 40 }, size).inside, false);
  assert.equal(placePoint(v, { x: 400, y: 0 }, size).inside, false); // x = 900
  assert.equal(placePoint(v, { x: 400, y: 0 }, size, 200).inside, true);
});

test("placeBox scales size by zoom and offsets by the view", () => {
  assert.deepEqual(placeBox({ x: 10, y: 20, zoom: 0.5 }, { x: 100, y: 100, w: 200, h: 80 }), { x: 60, y: 70, w: 100, h: 40 });
});

test("collapsePeople merges one user's tabs, keeps guests apart, and skips our own client", () => {
  const states = new Map<number, unknown>([
    [1, { user: user("me", "Me") }],
    [2, { user: user("sam", "Sam Okafor"), hidden: true }],
    [3, { user: user("sam", "Sam Okafor"), view: { x: 1, y: 2, zoom: 1 } }],
    [4, { user: { id: "anon:L:4", name: "Guest", color: "#aa3300", avatar: "", role: "viewer" } }],
    [5, { user: { id: "anon:L:5", name: "Guest", color: "#00aa33", avatar: "", role: "viewer" }, hidden: true }],
    [6, { user: user("me", "Me") }],
    [7, { cursor: { x: 1, y: 1 } }], // not stamped yet
  ]);
  const people = collapsePeople(states, 1, "me");
  assert.deepEqual(
    people.map((p) => [p.key, p.clients, p.hidden, p.viewer, p.self]),
    [
      ["sam", [2, 3], false, false, false],
      ["anon:L:4", [4], false, true, false],
      ["anon:L:5", [5], true, true, false],
      ["me", [6], false, false, true],
    ],
  );
  assert.deepEqual(people[0].view, { x: 1, y: 2, zoom: 1 });
  assert.equal(people[0].viewClient, 3);
  assert.equal(people[1].name, "Guest");
  assert.equal(people[1].color, "#aa3300");
});

test("a user is muted only when every one of their clients is hidden", () => {
  const both = collapsePeople(new Map([[2, { user: user("a"), hidden: true }], [3, { user: user("a"), hidden: true }]]), 1, "");
  assert.equal(both[0].hidden, true);
  assert.equal(both[0].view, null);
});

test("names, initials and colours are sanitised", () => {
  assert.equal(displayName({ id: "anon:x:1", name: "Mallory", color: "", role: "viewer" }), "Guest");
  assert.equal(displayName(user("u", "  ")), "Someone");
  assert.equal(initials("Sam Okafor"), "SO");
  assert.equal(initials("Ada María de la Cruz"), "AC");
  assert.equal(initials("riley"), "R");
  assert.equal(initials("e2e-admin"), "EA");
  assert.equal(initials("Collaborator"), "C");
  assert.equal(initials("  "), "?");
  assert.equal(safeColor("#12ab9F"), "#12ab9F");
  assert.equal(safeColor("red; background:url(x)"), "#5b564c");
});

test("sharedView publishes the view centre, and followView centres on it at the sender's zoom", () => {
  const v = { x: 100, y: 50, zoom: 2 };
  const shared = sharedView(v, { w: 1600, h: 900 });
  assert.deepEqual(shared, { x: 100, y: 50, zoom: 2, center: { x: 350, y: 200 } });
  // A smaller screen lands on the same world centre, at the same zoom.
  const mine = followView(shared, { w: 800, h: 600 });
  assert.equal(mine.zoom, 2);
  assert.deepEqual({ x: (400 - mine.x) / mine.zoom, y: (300 - mine.y) / mine.zoom }, { x: 350, y: 200 });
  // No size yet: nothing to centre, publish without a centre.
  assert.equal(sharedView(v, { w: 0, h: 0 }).center, undefined);
  // An older sender without a centre: corners align, as before.
  assert.deepEqual(followView({ x: 1, y: 2, zoom: 3 }, { w: 800, h: 600 }), { x: 1, y: 2, zoom: 3 });
  // Junk centres are ignored.
  assert.deepEqual(followView({ x: 1, y: 2, zoom: 3, center: { x: NaN, y: 0 } }, { w: 800, h: 600 }), { x: 1, y: 2, zoom: 3 });
});

test("publishedState with sharing off is exactly {user, hidden: true}", () => {
  const a = { ...emptyActivity(), cursor: { x: 1, y: 2 }, sel: ["n1"], typing: "n1", drag: { ids: ["n1"] }, view: { x: 0, y: 0, zoom: 1 } };
  const u = user("me");
  assert.deepEqual(publishedState(u, a, false), { user: u, hidden: true });
  assert.deepEqual(publishedState(u, a, true), { user: u, cursor: { x: 1, y: 2 }, sel: ["n1"], drag: { ids: ["n1"] }, typing: "n1", view: { x: 0, y: 0, zoom: 1 } });
});

// Awareness runs a renewal interval; destroy every one so the test process can exit.
const live: Awareness[] = [];
after(() => live.forEach((a) => a.destroy()));
const track = (a: Awareness) => (live.push(a), a);

function fakeStorage() {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), m };
}

function setup(prefs = fakeStorage()) {
  const doc = new Y.Doc();
  const awareness = track(new Awareness(doc));
  const session = new Session("b1", "Board", "editor", { id: "me", name: "Me", color: "#112233" });
  const ui = new UIState();
  const store = new BoardStore(doc, session);
  const presence = createPresence(awareness, session, { store, ui, prefs });
  return { doc, awareness, session, ui, store, presence, prefs };
}

test("turning sharing off publishes only {user, hidden}, even while the cursor keeps moving", () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const { awareness, presence } = setup();
    presence.setCursor({ x: 10.4, y: 20.6 });
    presence.setSelection(["a", "b"]);
    presence.setTyping("a");
    let s = awareness.getLocalState() as PresenceState;
    assert.deepEqual(s.cursor, { x: 10, y: 21 });
    assert.deepEqual(s.sel, ["a", "b"]);

    presence.shareMine.set(false);
    presence.setCursor({ x: 50, y: 50 });
    presence.setSelection(["c"]);
    mock.timers.tick(500);
    s = awareness.getLocalState() as PresenceState;
    assert.deepEqual(Object.keys(s).sort(), ["hidden", "user"]);
    assert.equal(s.hidden, true);
    assert.equal(s.user.id, "me");

    presence.shareMine.set(true);
    s = awareness.getLocalState() as PresenceState;
    assert.equal(s.hidden, undefined);
    assert.deepEqual(s.cursor, { x: 50, y: 50 });
    assert.deepEqual(s.sel, ["c"]);
    presence.destroy();
  } finally {
    mock.timers.reset();
  }
});

test("cursor publishes are throttled to one per interval, trailing edge included", () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const { awareness, presence } = setup();
    let n = 0;
    awareness.on("update", () => n++);
    presence.setCursor({ x: 1, y: 1 });
    presence.setCursor({ x: 2, y: 2 });
    presence.setCursor({ x: 3, y: 3 });
    assert.equal(n, 1);
    mock.timers.tick(50);
    assert.equal(n, 2);
    assert.deepEqual((awareness.getLocalState() as PresenceState).cursor, { x: 3, y: 3 });
    presence.setCursor(null);
    mock.timers.tick(50);
    assert.equal((awareness.getLocalState() as PresenceState).cursor, null);
    presence.destroy();
  } finally {
    mock.timers.reset();
  }
});

test("switches persist per user and survive broken storage", () => {
  const st = fakeStorage();
  const { presence } = setup(st);
  presence.showOthers.set(false);
  presence.shareMine.set(false);
  assert.deepEqual(loadPrefs("me", st), { showOthers: false, shareMine: false });
  assert.deepEqual(loadPrefs("someone-else", st), { showOthers: true, shareMine: true });
  const again = setup(st).presence;
  assert.equal(again.shareMine.get(), false);
  const broken = { getItem: () => { throw new Error("denied"); }, setItem: () => { throw new Error("denied"); } };
  assert.deepEqual(loadPrefs("me", broken), { showOthers: true, shareMine: true });
  assert.doesNotThrow(() => savePrefs("me", { showOthers: true, shareMine: true }, broken));
  st.m.set("loom.presence.me", "{not json");
  assert.deepEqual(loadPrefs("me", st), { showOthers: true, shareMine: true });
});

test("follow tracks a person's view until the local view changes some other way", () => {
  const { awareness, ui, presence } = setup();
  const other = track(new Awareness(new Y.Doc()));
  other.setLocalState({ user: user("sam", "Sam"), view: { x: 5, y: 5, zoom: 1 } });
  const apply = () => {
    const st = other.getLocalState();
    awareness.states.set(other.clientID, st as Record<string, unknown>);
    awareness.emit("change", [{ added: [], updated: [other.clientID], removed: [] }, "remote"]);
  };
  apply();
  // A view-only change does not re-render the strip, but follow must still jump to the latest view.
  other.setLocalState({ user: user("sam", "Sam"), view: { x: 10, y: 20, zoom: 2 } });
  apply();
  presence.follow("sam");
  assert.deepEqual(ui.view.get(), { x: 10, y: 20, zoom: 2 });
  other.setLocalState({ user: user("sam", "Sam"), view: { x: 30, y: 40, zoom: 1 } });
  apply();
  assert.deepEqual(ui.view.get(), { x: 30, y: 40, zoom: 1 });
  assert.equal(presence.following.get(), "sam");
  ui.view.set({ x: 0, y: 0, zoom: 1 }); // a pan
  assert.equal(presence.following.get(), null);
  other.setLocalState({ user: user("sam", "Sam"), view: { x: 99, y: 99, zoom: 1 } });
  apply();
  assert.deepEqual(ui.view.get(), { x: 0, y: 0, zoom: 1 });
  presence.destroy();
});

test("follow centres on the followed view centre on a different screen size, and our centre is published", () => {
  const { awareness, ui, presence } = setup();
  ui.size.set({ w: 800, h: 600 });
  ui.view.set({ x: 0, y: 0, zoom: 1 });
  const other = track(new Awareness(new Y.Doc()));
  // Sam's 1600×900 screen at zoom 2 centres world (350, 200).
  other.setLocalState({ user: user("sam", "Sam"), view: { x: 100, y: 50, zoom: 2, center: { x: 350, y: 200 } } });
  awareness.states.set(other.clientID, other.getLocalState() as Record<string, unknown>);
  awareness.emit("change", [{ added: [other.clientID], updated: [], removed: [] }, "remote"]);
  presence.follow("sam");
  assert.deepEqual(ui.view.get(), { x: 400 - 700, y: 300 - 400, zoom: 2 });
  // Our own viewport resizes while following: still centred.
  ui.size.set({ w: 1000, h: 600 });
  assert.deepEqual(ui.view.get(), { x: 500 - 700, y: 300 - 400, zoom: 2 });
  assert.equal(presence.following.get(), "sam");
  presence.destroy();
});

test("the published view carries the centre of our viewport", () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const { awareness, ui, presence } = setup();
    ui.size.set({ w: 800, h: 600 });
    ui.view.set({ x: -100, y: 0, zoom: 2 });
    mock.timers.tick(1000);
    const v = (awareness.getLocalState() as PresenceState).view;
    assert.deepEqual(v, { x: -100, y: 0, zoom: 2, center: { x: 250, y: 150 } });
    presence.destroy();
  } finally {
    mock.timers.reset();
  }
});

test("IdleTimer fades after five quiet seconds and wakes on the next move", () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  try {
    const seen: boolean[] = [];
    const t = new IdleTimer((idle) => seen.push(idle));
    t.bump();
    mock.timers.tick(IDLE_MS - 1);
    assert.deepEqual(seen, []);
    t.bump(); // a move restarts the wait
    mock.timers.tick(IDLE_MS - 1);
    assert.deepEqual(seen, []);
    mock.timers.tick(1);
    assert.deepEqual(seen, [true]);
    assert.equal(t.idle, true);
    t.bump();
    assert.deepEqual(seen, [true, false]);
    t.stop();
    mock.timers.tick(IDLE_MS * 2);
    assert.deepEqual(seen, [true, false]);
  } finally {
    mock.timers.reset();
  }
});

test("safeAvatar lets only the server's avatar path through; guests never get one", () => {
  const ok = "/avatars/abcdefghijklmnop/64?v=0123456789abcdef";
  assert.equal(safeAvatar(ok), ok);
  assert.equal(safeAvatar("/avatars/abcdefghijklmnop/256?v=0123456789abcdef"), "/avatars/abcdefghijklmnop/256?v=0123456789abcdef");
  for (const bad of ["", null, undefined, 3, "https://evil.example/a.png", "//evil.example/a.png", "javascript:alert(1)", "data:image/png;base64,AAAA", "/avatars/abcdefghijklmnop/64", "/avatars/abcdefghijklmnop/512?v=0123456789abcdef", "/avatars/../x/64?v=0123456789abcdef", ok + "&x=1"]) {
    assert.equal(safeAvatar(bad), "", String(bad));
  }
  const states = new Map<number, unknown>([
    [2, { user: { ...user("sam", "Sam"), avatar: ok } }],
    [3, { user: { ...user("eve", "Eve"), avatar: "https://evil.example/x.png" } }],
    [4, { user: { id: "anon:L:4", name: "Guest", color: "#aa3300", avatar: ok, role: "viewer" } }],
  ]);
  assert.deepEqual(collapsePeople(states, 1, "me").map((p) => p.avatar), [ok, "", ""]);
});
