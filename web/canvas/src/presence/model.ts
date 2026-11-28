// Pure presence logic: what we publish, how peers collapse into people, where things land on screen, and when a
// cursor counts as idle. No DOM, CSS or kit imports, so node:test can drive all of it.
import type { PresenceState, PresenceUser } from "@loom/docschema";
import type { Point } from "../geom/rect.ts";
import type { View } from "../geom/viewport.ts";

/** Cursor publish interval (about 20 Hz). */
export const CURSOR_MS = 50;
/** View publish interval; only follow and jump read it. */
export const VIEW_MS = 150;
/** A cursor fades after this long without moving. */
export const IDLE_MS = 5000;
/** Time to glide from the shown cursor position to a new target; a little over one publish interval. */
export const LERP_MS = 90;

const HEX = /^#[0-9a-fA-F]{6}$/;
export const FALLBACK_COLOR = "#5b564c";
/** Only #rrggbb ever reaches style.setProperty. */
export const safeColor = (c: unknown): string => (typeof c === "string" && HEX.test(c) ? c : FALLBACK_COLOR);

export const isGuest = (u: Pick<PresenceUser, "id"> | null | undefined) => !u || !u.id || u.id.startsWith("anon:");
export const displayName = (u: PresenceUser | null | undefined): string =>
  isGuest(u) ? "Guest" : (u!.name || "").trim() || "Someone";

/** Only a same-origin avatar URL from the server ever reaches an img src: /avatars/{userId}/{64|256}?v={hash}. */
const AVATAR = /^\/avatars\/[a-z2-7]{16}\/(64|256)\?v=[0-9a-f]{16}$/;
export const safeAvatar = (a: unknown): string => (typeof a === "string" && AVATAR.test(a) ? a : "");

/** One or two uppercase letters for the avatar: first and last word initials, or one letter for a single word. */
export function initials(name: string): string {
  const p = name.trim().split(/[\s._@-]+/).filter(Boolean);
  const first = (w: string | undefined) => (w ? [...w][0] : "") ?? "";
  const s = p.length > 1 ? first(p[0]) + first(p[p.length - 1]) : first(p[0]) || "?";
  return s.toUpperCase();
}

/** A published view: the world-to-screen mapping plus the world point at the centre of the sender's viewport. */
export interface SharedView extends View {
  center?: Point;
}

const finitePoint = (c: unknown): c is Point => !!c && typeof c === "object" && Number.isFinite((c as Point).x) && Number.isFinite((c as Point).y);

/** What we publish for view `v` in a `size` viewport (rounded, so tiny jitters do not republish). */
export function sharedView(v: View, size: Size): SharedView {
  const r = (n: number, k: number) => Math.round(n * k) / k;
  const out: SharedView = { x: r(v.x, 10), y: r(v.y, 10), zoom: r(v.zoom, 1e4) };
  if (size.w > 0 && size.h > 0) out.center = { x: r((size.w / 2 - v.x) / v.zoom, 10), y: r((size.h / 2 - v.y) / v.zoom, 10) };
  return out;
}

/** The view that centres what `shared` centres in our `size` viewport, at the same zoom. */
export function followView(shared: SharedView, size: Size): View {
  const c = shared.center;
  if (!finitePoint(c) || size.w <= 0 || size.h <= 0) return { x: shared.x, y: shared.y, zoom: shared.zoom }; // older sender: align corners
  return { x: size.w / 2 - c.x * shared.zoom, y: size.h / 2 - c.y * shared.zoom, zoom: shared.zoom };
}

/** What this client is doing, before the share switch decides how much of it goes out. */
export interface LocalActivity {
  cursor: Point | null;
  sel: string[];
  drag: { ids: string[] } | null;
  typing: string | null;
  view: SharedView | null;
}

export const emptyActivity = (): LocalActivity => ({ cursor: null, sel: [], drag: null, typing: null, view: null });

/** The awareness state to publish. With sharing off it is exactly {user, hidden: true}. */
export function publishedState(user: PresenceUser, a: LocalActivity, share: boolean): PresenceState {
  if (!share) return { user, hidden: true };
  return { user, cursor: a.cursor, sel: [...a.sel], drag: a.drag ? { ids: [...a.drag.ids] } : null, typing: a.typing, view: a.view };
}

// ---- interpolation -----------------------------------------------------------------------------------------------

const easeOut = (t: number) => 1 - (1 - t) * (1 - t);

/** Position `now` ms into a glide from `from` (at `start`) to `to` over `dur` ms. */
export function interpolate(from: Point, to: Point, start: number, now: number, dur = LERP_MS): Point {
  if (dur <= 0 || now >= start + dur) return { x: to.x, y: to.y };
  if (now <= start) return { x: from.x, y: from.y };
  const k = easeOut((now - start) / dur);
  return { x: from.x + (to.x - from.x) * k, y: from.y + (to.y - from.y) * k };
}

/** One remote cursor's glide. `retarget` starts from wherever the cursor is shown now, so updates never jump. */
export class Glide {
  private from: Point;
  private to: Point;
  private start = 0;
  constructor(p: Point, private dur = LERP_MS) {
    this.from = { ...p };
    this.to = { ...p };
  }
  at(now: number): Point {
    return interpolate(this.from, this.to, this.start, now, this.dur);
  }
  retarget(p: Point, now: number) {
    this.from = this.at(now);
    this.to = { ...p };
    this.start = now;
  }
  /** Jump without gliding (first sighting, or back from hidden). */
  snap(p: Point) {
    this.from = { ...p };
    this.to = { ...p };
    this.start = 0;
  }
  moving(now: number) {
    return now < this.start + this.dur;
  }
  get target(): Point {
    return this.to;
  }
}

// ---- placement ---------------------------------------------------------------------------------------------------

export interface Size {
  w: number;
  h: number;
}

/** Screen position of a world point and whether it is inside the viewport (grown by `margin` px). */
export function placePoint(v: View, w: Point, size: Size, margin = 0): { x: number; y: number; inside: boolean } {
  const x = w.x * v.zoom + v.x;
  const y = w.y * v.zoom + v.y;
  const inside = x >= -margin && y >= -margin && x <= size.w + margin && y <= size.h + margin;
  return { x, y, inside };
}

/** Screen rectangle of a world box. */
export function placeBox(v: View, b: { x: number; y: number; w: number; h: number }): { x: number; y: number; w: number; h: number } {
  return { x: b.x * v.zoom + v.x, y: b.y * v.zoom + v.y, w: b.w * v.zoom, h: b.h * v.zoom };
}

/** True when a screen rectangle overlaps the viewport (grown by `margin` px). */
export const boxVisible = (r: { x: number; y: number; w: number; h: number }, size: Size, margin = 0) =>
  r.x + r.w >= -margin && r.y + r.h >= -margin && r.x <= size.w + margin && r.y <= size.h + margin;

// ---- people ------------------------------------------------------------------------------------------------------

export interface Person {
  /** user.id; guests are keyed per client, since their id carries the client id. */
  key: string;
  user: PresenceUser;
  name: string;
  color: string;
  /** A validated avatar URL, or "" for initials. */
  avatar: string;
  clients: number[];
  /** Every client of this person has sharing off. */
  hidden: boolean;
  viewer: boolean;
  /** Another tab of the signed-in user. */
  self: boolean;
  /** The view of the most recent sharing client, for jump and follow. */
  view: SharedView | null;
  /** The client whose view `view` is. */
  viewClient: number | null;
}

const validView = (v: unknown): v is View =>
  !!v &&
  typeof v === "object" &&
  Number.isFinite((v as View).x) &&
  Number.isFinite((v as View).y) &&
  Number.isFinite((v as View).zoom) &&
  (v as View).zoom > 0;

/**
 * Collapses awareness states into people: one entry per user id, skipping our own client. Clients without a user
 * (not yet stamped by the sidecar) are left out. Order is stable: by first (lowest) client id.
 */
export function collapsePeople(states: ReadonlyMap<number, unknown>, selfClient: number, selfUserId: string): Person[] {
  const byKey = new Map<string, Person>();
  const ids = [...states.keys()].sort((a, b) => a - b);
  for (const id of ids) {
    if (id === selfClient) continue;
    const s = states.get(id) as PresenceState | null | undefined;
    if (!s || typeof s !== "object" || !s.user || typeof s.user !== "object") continue;
    const u = s.user;
    const key = u.id || `anon:${id}`;
    let p = byKey.get(key);
    if (!p) {
      p = {
        key,
        user: u,
        name: displayName(u),
        color: safeColor(u.color),
        avatar: isGuest(u) ? "" : safeAvatar(u.avatar),
        clients: [],
        hidden: true,
        viewer: true,
        self: !isGuest(u) && !!selfUserId && u.id === selfUserId,
        view: null,
        viewClient: null,
      };
      byKey.set(key, p);
    }
    p.clients.push(id);
    if (u.role !== "viewer") p.viewer = false;
    if (!s.hidden) {
      p.hidden = false;
      if (validView(s.view)) {
        p.view = { x: s.view.x, y: s.view.y, zoom: s.view.zoom };
        if (finitePoint(s.view.center)) p.view.center = { x: s.view.center.x, y: s.view.center.y };
        p.viewClient = id;
      }
    }
  }
  return [...byKey.values()];
}

/** Stable equality for the strip, so it re-renders only when something it shows changes. */
export const samePeople = (a: readonly Person[], b: readonly Person[]) =>
  a.length === b.length &&
  a.every((p, i) => {
    const q = b[i];
    return p.key === q.key && p.name === q.name && p.color === q.color && p.avatar === q.avatar && p.hidden === q.hidden && p.viewer === q.viewer && p.self === q.self && p.clients.join() === q.clients.join() && !!p.view === !!q.view;
  });

// ---- idle ---------------------------------------------------------------------------------------------------------

/** Calls `onChange(true)` after `ms` without a `bump()`, and `onChange(false)` on the first bump after that. */
export class IdleTimer {
  private t: ReturnType<typeof setTimeout> | null = null;
  idle = false;
  constructor(
    private onChange: (idle: boolean) => void,
    private ms = IDLE_MS,
  ) {}
  bump() {
    if (this.t) clearTimeout(this.t);
    if (this.idle) {
      this.idle = false;
      this.onChange(false);
    }
    this.t = setTimeout(() => {
      this.t = null;
      this.idle = true;
      this.onChange(true);
    }, this.ms);
  }
  stop() {
    if (this.t) clearTimeout(this.t);
    this.t = null;
  }
}
