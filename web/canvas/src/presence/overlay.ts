// Remote activity drawn into the screen-space .lc-overlay: a cursor arrow with a name per remote client, and an
// outline with a name tag (plus a "typing…" or "moving" badge) on every node a remote client has selected, is
// editing or is dragging. Everything is placed from world coordinates through the current view with CSSOM
// transforms, so pan and zoom move it without touching the Preact tree.
//
// Structure (`awareness` change, "Show others' activity") is synced in `sync()`. Positions are laid out in one rAF
// frame that keeps running only while a cursor is still gliding.
import type { Awareness } from "y-protocols/awareness";
import type { PresenceState } from "@loom/docschema";
import type { View } from "../geom/viewport.ts";
import type { BoardStore } from "../store/board.ts";
import type { ReadSignal } from "../store/signal.ts";
import { Glide, IdleTimer, boxVisible, displayName, isGuest, placeBox, placePoint, safeColor, type Size } from "./model.ts";

const SVG = "http://www.w3.org/2000/svg";

interface CursorEl {
  el: HTMLElement;
  name: HTMLElement;
  glide: Glide;
  idle: IdleTimer;
  key: string;
}

interface BoxEl {
  el: HTMLElement;
  name: HTMLElement;
  badge: HTMLElement;
  client: number;
  node: string;
  stack: number;
}

export interface OverlayDeps {
  overlay: HTMLElement;
  awareness: Awareness;
  selfId: number;
  view: ReadSignal<View>;
  size: ReadSignal<Size>;
  store: BoardStore;
  showOthers: ReadSignal<boolean>;
  now?: () => number;
}

const personKey = (s: PresenceState, client: number) => (isGuest(s.user) ? `anon:${s.user.id || client}` : s.user.id);

function cursorEl(): { el: HTMLElement; name: HTMLElement } {
  const el = document.createElement("div");
  el.className = "lc-pr-cursor";
  el.setAttribute("data-presence-cursor", "");
  const svg = document.createElementNS(SVG, "svg");
  svg.setAttribute("class", "lc-pr-cursor__arrow");
  svg.setAttribute("viewBox", "0 0 16 20");
  svg.setAttribute("width", "16");
  svg.setAttribute("height", "20");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(SVG, "path");
  path.setAttribute("d", "M1.5 1.5 L1.5 16.2 L5.4 12.6 L8.1 18.4 L10.6 17.2 L7.9 11.5 L13.2 11.2 Z");
  svg.appendChild(path);
  const name = document.createElement("span");
  name.className = "lc-pr-cursor__name";
  el.append(svg, name);
  return { el, name };
}

function boxEl(): { el: HTMLElement; name: HTMLElement; badge: HTMLElement } {
  const el = document.createElement("div");
  el.className = "lc-pr-sel";
  el.setAttribute("data-presence-sel", "");
  const tag = document.createElement("span");
  tag.className = "lc-pr-sel__tag";
  const name = document.createElement("span");
  name.className = "lc-pr-sel__name";
  const badge = document.createElement("span");
  badge.className = "lc-pr-sel__badge";
  badge.hidden = true;
  tag.append(name, badge);
  el.appendChild(tag);
  return { el, name, badge };
}

export class PresenceOverlay {
  private cursors = new Map<number, CursorEl>();
  private boxes = new Map<string, BoxEl>();
  private raf = 0;
  private offs: (() => void)[] = [];
  private now: () => number;
  private layer: HTMLElement;

  constructor(private d: OverlayDeps) {
    this.now = d.now ?? (() => performance.now());
    this.layer = document.createElement("div");
    this.layer.className = "lc-pr-layer";
    this.layer.setAttribute("data-presence-layer", "");
    d.overlay.appendChild(this.layer);
    const onChange = () => this.sync();
    d.awareness.on("change", onChange);
    this.offs.push(
      () => d.awareness.off("change", onChange),
      d.view.subscribe(() => this.schedule()),
      d.size.subscribe(() => this.schedule()),
      d.store.version.subscribe(() => this.schedule()),
      d.showOthers.subscribe(() => this.sync()),
    );
    this.sync();
  }

  /** Reconciles elements with the awareness states. */
  sync() {
    const { awareness, selfId } = this.d;
    if (!this.d.showOthers.get()) return this.clear();
    const now = this.now();
    const liveCursors = new Set<number>();
    const liveBoxes = new Set<string>();
    const stacks = new Map<string, number>();
    for (const [client, raw] of awareness.getStates()) {
      if (client === selfId) continue;
      const s = raw as PresenceState;
      if (!s || !s.user || s.hidden) continue;
      const key = personKey(s, client);
      const color = safeColor(s.user.color);
      const name = displayName(s.user);

      const c = s.cursor;
      if (c && Number.isFinite(c.x) && Number.isFinite(c.y)) {
        liveCursors.add(client);
        let cur = this.cursors.get(client);
        if (!cur) {
          const { el, name: nameEl } = cursorEl();
          const idle = new IdleTimer((on) => el.classList.toggle("is-idle", on));
          cur = { el, name: nameEl, glide: new Glide(c), idle, key: "" };
          this.cursors.set(client, cur);
          this.layer.appendChild(el);
          idle.bump();
        } else if (cur.glide.target.x !== c.x || cur.glide.target.y !== c.y) {
          cur.glide.retarget(c, now);
          cur.idle.bump();
        }
        if (cur.key !== key) {
          cur.key = key;
          cur.el.setAttribute("data-user-id", key);
        }
        cur.el.setAttribute("data-client", String(client));
        cur.el.style.setProperty("--lc-pr-color", color);
        if (cur.name.textContent !== name) cur.name.textContent = name;
      }

      const ids = new Set<string>(Array.isArray(s.sel) ? s.sel.filter((x) => typeof x === "string") : []);
      const typing = typeof s.typing === "string" ? s.typing : null;
      const dragging = new Set<string>(s.drag && Array.isArray(s.drag.ids) ? s.drag.ids.filter((x) => typeof x === "string") : []);
      if (typing) ids.add(typing);
      for (const id of dragging) ids.add(id);
      for (const node of ids) {
        const bk = `${client}|${node}`;
        liveBoxes.add(bk);
        let b = this.boxes.get(bk);
        if (!b) {
          b = { ...boxEl(), client, node, stack: 0 };
          b.el.setAttribute("data-presence-node", node);
          this.boxes.set(bk, b);
          this.layer.appendChild(b.el);
        }
        b.stack = stacks.get(node) ?? 0;
        stacks.set(node, b.stack + 1);
        b.el.setAttribute("data-user-id", key);
        b.el.style.setProperty("--lc-pr-color", color);
        b.el.style.setProperty("--lc-pr-stack", String(b.stack));
        if (b.name.textContent !== name) b.name.textContent = name;
        const badge = node === typing ? "typing" : dragging.has(node) ? "drag" : null;
        b.badge.hidden = !badge;
        if (badge) {
          b.badge.setAttribute("data-presence-badge", badge);
          b.badge.textContent = badge === "typing" ? "typing…" : "moving";
        } else b.badge.removeAttribute("data-presence-badge");
      }
    }
    for (const [client, cur] of this.cursors) if (!liveCursors.has(client)) this.dropCursor(client, cur);
    for (const [k, b] of this.boxes)
      if (!liveBoxes.has(k)) {
        b.el.remove();
        this.boxes.delete(k);
      }
    this.schedule();
  }

  private dropCursor(client: number, cur: CursorEl) {
    cur.idle.stop();
    cur.el.remove();
    this.cursors.delete(client);
  }

  private clear() {
    for (const [client, cur] of this.cursors) this.dropCursor(client, cur);
    for (const b of this.boxes.values()) b.el.remove();
    this.boxes.clear();
  }

  private schedule() {
    if (this.raf) return;
    this.raf = requestAnimationFrame(() => {
      this.raf = 0;
      this.layout();
    });
  }

  /** Places every element for the current view. Keeps scheduling frames while a cursor glides. */
  layout() {
    const v = this.d.view.get();
    const size = this.d.size.get();
    const vs = { w: size.w || this.d.overlay.clientWidth, h: size.h || this.d.overlay.clientHeight };
    const now = this.now();
    let moving = false;
    for (const cur of this.cursors.values()) {
      const p = placePoint(v, cur.glide.at(now), vs);
      if (cur.glide.moving(now)) moving = true;
      cur.el.hidden = !p.inside;
      if (p.inside) cur.el.style.setProperty("transform", `translate(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px)`);
    }
    for (const b of this.boxes.values()) {
      const rec = this.d.store.records.get(b.node);
      const r = rec ? placeBox(v, rec) : null;
      const show = !!r && boxVisible(r, vs, 40);
      b.el.hidden = !show;
      if (!show || !r || !rec) continue;
      const rot = rec.rot ? ` rotate(${rec.rot}deg)` : "";
      b.el.style.setProperty("transform", `translate(${r.x.toFixed(1)}px, ${r.y.toFixed(1)}px)${rot}`);
      b.el.style.setProperty("width", `${r.w.toFixed(1)}px`);
      b.el.style.setProperty("height", `${r.h.toFixed(1)}px`);
    }
    if (moving) this.schedule();
  }

  destroy() {
    if (this.raf) cancelAnimationFrame(this.raf);
    this.raf = 0;
    this.offs.forEach((f) => f());
    this.clear();
    this.layer.remove();
  }
}
