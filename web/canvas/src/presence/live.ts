// The real presence (M3): publishes what this client is doing, collapses peers into people for the avatar strip,
// and drives jump/follow. Drawing lives in overlay.ts (cursors, outlines, badges) and strip.tsx (avatars, switches).
//
// One canonical LocalActivity is kept here and the awareness state is derived from it on every publish, so turning
// "Share my activity" off replaces the state with exactly {user, hidden: true} and nothing stale can leak back in.
import type { Awareness } from "y-protocols/awareness";
import type { Point } from "../geom/rect.ts";
import type { View } from "../geom/viewport.ts";
import type { BoardStore } from "../store/board.ts";
import type { Session } from "../store/session.ts";
import { Signal } from "../store/signal.ts";
import type { UIState } from "../store/ui.ts";
import { CURSOR_MS, VIEW_MS, collapsePeople, followView, sharedView, type SharedView, emptyActivity, publishedState, samePeople, type LocalActivity, type Person } from "./model.ts";
import { loadPrefs, savePrefs, type PrefStore } from "./prefs.ts";
import type { Presence, PresenceMountArgs } from "./presence.ts";
import { mountPresence } from "./mount.ts";

export interface PresenceDeps {
  store: BoardStore;
  ui: UIState;
  /** Storage for the switches; defaults to localStorage. Tests pass a fake (or null). */
  prefs?: PrefStore | null;
}

export interface LivePresence extends Presence {
  readonly showOthers: Signal<boolean>;
  readonly shareMine: Signal<boolean>;
  /** Everyone else on the board, one entry per user. */
  readonly people: Signal<Person[]>;
  /** Key of the person whose view we track, or null. */
  readonly following: Signal<string | null>;
  /** Jumps to that person's view and keeps following it until the local view changes some other way. */
  follow(key: string | null): void;
  readonly awareness: Awareness;
  readonly deps: PresenceDeps;
}

/** A trailing-edge throttle that also fires on the leading edge, so the first move goes out at once. */
function throttle(ms: number, fn: () => void) {
  let t: ReturnType<typeof setTimeout> | null = null;
  let dirty = false;
  const run = () => {
    if (t) {
      dirty = true;
      return;
    }
    fn();
    t = setTimeout(function tick() {
      t = null;
      if (dirty) {
        dirty = false;
        run();
      }
    }, ms);
  };
  run.cancel = () => {
    if (t) clearTimeout(t);
    t = null;
    dirty = false;
  };
  return run;
}

const round = (p: Point): Point => ({ x: Math.round(p.x), y: Math.round(p.y) });

export function createPresence(awareness: Awareness, session: Session, deps: PresenceDeps): LivePresence {
  const { ui } = deps;
  const prefStore = deps.prefs;
  const userId = () => session.user.get().id;
  const initial = loadPrefs(userId(), prefStore);
  const showOthers = new Signal(initial.showOthers);
  const shareMine = new Signal(initial.shareMine);
  const people = new Signal<Person[]>([], samePeople);
  const following = new Signal<string | null>(null);

  const act: LocalActivity = emptyActivity();
  act.view = sharedView(ui.view.get(), ui.size.get());
  let last = "";

  const publish = (force = false) => {
    const state = publishedState(session.presenceUser(), act, shareMine.get());
    const json = JSON.stringify(state);
    if (!force && json === last && awareness.getLocalState() !== null) return;
    last = json;
    awareness.setLocalState(state);
  };
  publish(true);

  const pubCursor = throttle(CURSOR_MS, () => publish());
  const pubView = throttle(VIEW_MS, () => publish());

  const remember = () => savePrefs(userId(), { showOthers: showOthers.get(), shareMine: shareMine.get() }, prefStore);
  const offs: (() => void)[] = [
    session.user.subscribe(() => publish()),
    session.role.subscribe(() => publish()),
    shareMine.subscribe(() => {
      remember();
      pubCursor.cancel();
      publish();
    }),
    showOthers.subscribe(remember),
  ];

  // ---- people and follow ----
  // A depth, not a flag: applying a view publishes it, which can re-enter refresh() and applyView().
  let applying = 0;
  // Centre on the followed person's view centre at their zoom, whatever our screen size.
  const applyView = (v: SharedView) => {
    applying++;
    try {
      ui.view.set(followView(v, ui.size.get()));
    } finally {
      applying--;
    }
  };
  const refresh = () => {
    const list = collapsePeople(awareness.getStates(), awareness.clientID, userId());
    people.set(list);
    const f = following.get();
    if (f) {
      const p = list.find((q) => q.key === f);
      if (!p || p.hidden || !p.view) following.set(null);
      else applyView(p.view);
    }
  };
  awareness.on("change", refresh);
  offs.push(() => awareness.off("change", refresh));
  refresh();

  offs.push(
    ui.view.subscribe((v) => {
      act.view = sharedView(v, ui.size.get());
      pubView();
      // Any view change we did not apply ourselves (pan, zoom, keyboard) ends follow.
      if (!applying && following.get()) following.set(null);
    }),
    // The centre moves with our viewport size: republish it, and re-centre while following.
    ui.size.subscribe((size) => {
      act.view = sharedView(ui.view.get(), size);
      pubView();
      const f = following.get();
      // Fresh, not people.get(): that signal ignores view-only changes.
      const p = f ? collapsePeople(awareness.getStates(), awareness.clientID, userId()).find((q) => q.key === f) : undefined;
      if (p?.view) applyView(p.view);
    }),
  );

  const onShow = (e: PageTransitionEvent) => {
    if (e.persisted) publish(true); // back from bfcache: pagehide removed our state
  };
  const hasWindow = typeof addEventListener === "function";
  if (hasWindow) addEventListener("pageshow", onShow);

  const self: LivePresence = {
    awareness,
    deps,
    showOthers,
    shareMine,
    people,
    following,
    setCursor(p) {
      const next = p && Number.isFinite(p.x) && Number.isFinite(p.y) ? round(p) : null;
      if (next === act.cursor || (next && act.cursor && next.x === act.cursor.x && next.y === act.cursor.y)) return;
      act.cursor = next;
      pubCursor();
    },
    setSelection(ids) {
      act.sel = [...ids];
      publish();
    },
    setDrag(ids) {
      act.drag = ids && ids.length ? { ids: [...ids] } : null;
      publish();
    },
    setTyping(id) {
      act.typing = id;
      publish();
    },
    setView(v) {
      act.view = v ? sharedView(v, ui.size.get()) : null;
      pubView();
    },
    follow(key) {
      if (!key) return following.set(null);
      // Fresh, not people.get(): that signal ignores view-only changes so the strip does not re-render on pans.
      const p = collapsePeople(awareness.getStates(), awareness.clientID, userId()).find((q) => q.key === key);
      if (!p || p.hidden || !p.view) return;
      following.set(key);
      applyView(p.view);
    },
    mount(args: PresenceMountArgs) {
      return mountPresence(self, args);
    },
    destroy() {
      pubCursor.cancel();
      pubView.cancel();
      offs.forEach((f) => f());
      if (hasWindow) removeEventListener("pageshow", onShow);
    },
  };
  return self;
}
