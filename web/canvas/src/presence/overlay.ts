// Remote activity drawn into the screen-space .lc-overlay: a cursor arrow with a name per remote client, and an
// outline with a name tag (plus a "typing…" or "moving" badge) on every node a remote client has selected, is
// editing or is dragging. Everything is placed from world coordinates through the current view with CSSOM
// transforms, so pan and zoom move it without touching the Preact tree.
//
// A cursor that is off screen gets an edge marker instead (offscreen.ts): an arrow in the person's colour pinned to
// the nearest viewport edge, pointing at them; clicking it glides the view to their cursor. Markers live in their
// own layer, which is not aria-hidden, since they are buttons with labels.
//
// Structure (`awareness` change, "Show others' activity") is synced in `sync()`. Positions are laid out in one rAF
// frame that keeps running only while a cursor is still gliding.
import type { Awareness } from "y-protocols/awareness";
import type { PresenceState } from "@loom/docschema";
import type { View } from "../geom/viewport.ts";
import type { BoardStore } from "../store/board.ts";
import type { ReadSignal } from "../store/signal.ts";
import type { Point } from "../geom/rect.ts";
import { Glide, IdleTimer, boxVisible, displayName, initials, placeBox, placePoint, safeColor, type Size } from "./model.ts";
import { layoutMarkers, markerLabel, type Box } from "./offscreen.ts";

const SVG = "http://www.w3.org/2000/svg";

interface MarkerEl {
  el: HTMLButtonElement;
  letters: HTMLElement;
  name: HTMLElement;
  label: string;
}

interface CursorEl {
  el: HTMLElement;
  name: HTMLElement;
  /** The edge marker, made the first time the cursor is off screen. */
  marker: MarkerEl | null;
  client: number;
  display: string;
  color: string;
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
  /** Glides the view so world point `w` is centred at `zoom`. */
  goto?: (w: Point, zoom: number) => void;
  now?: () => number;
}

/** Floating chrome markers keep clear of: the toolbar dock, zoom and minimap, the avatar strip, the connection pill. */
const CHROME = ".lc-dock, .lc-navdock, .lc-pr-host, .lc-corner";
/** How long cached chrome boxes are trusted while nothing resizes. */
const CHROME_MS = 1000;

const personKey = (s: PresenceState, client: number) => s.user.id || `anon:${client}`;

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

// The marker pin in a 36 × 24 box: a disc of radius 11 centred at (12, 12) whose outline runs out along the
// tangents (60° either side) to a tip at (34, 12), pointing right before rotation; and the solid tail, from the disc
// edge at ±45° to the tip.
const PIN = "M34 12 L17.5 2.47 A11 11 0 1 0 17.5 21.53 Z";
const TAIL = "M34 12 L19.78 4.22 Q21.6 12 19.78 19.78 Z";

function markerEl(onGo: () => void): MarkerEl {
  const el = document.createElement("button");
  el.type = "button";
  el.className = "lc-pr-off";
  el.setAttribute("data-presence-offscreen", "");
  // One pointer shape, turned toward the person about the disc centre: a halo for contrast on any board, the disc
  // with a full-strength ring that runs out into the tail, and the tail itself filled solid.
  const pin = document.createElementNS(SVG, "svg");
  pin.setAttribute("class", "lc-pr-off__pin");
  pin.setAttribute("viewBox", "0 0 36 24");
  pin.setAttribute("width", "36");
  pin.setAttribute("height", "24");
  pin.setAttribute("aria-hidden", "true");
  for (const [cls, d] of [
    ["lc-pr-off__halo", PIN],
    ["lc-pr-off__body", PIN],
    ["lc-pr-off__tail", TAIL],
  ]) {
    const p = document.createElementNS(SVG, "path");
    p.setAttribute("class", cls);
    p.setAttribute("d", d);
    pin.appendChild(p);
  }
  const letters = document.createElement("span");
  letters.className = "lc-pr-off__letters";
  letters.setAttribute("aria-hidden", "true");
  const name = document.createElement("span");
  name.className = "lc-pr-off__name";
  name.setAttribute("aria-hidden", "true");
  el.append(pin, letters, name);
  // The marker sits inside the viewport: keep its presses from starting a pan, marquee or double-click note.
  const stop = (e: Event) => e.stopPropagation();
  el.addEventListener("pointerdown", stop);
  el.addEventListener("mousedown", stop);
  el.addEventListener("dblclick", stop);
  el.addEventListener("click", (e) => {
    e.stopPropagation();
    onGo();
  });
  return { el, letters, name, label: "" };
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
  private markers: HTMLElement;
  private chrome: Box[] = [];
  private chromeAt = -Infinity;
  private chromeSize = "";
  private ro: ResizeObserver | null = null;

  constructor(private d: OverlayDeps) {
    this.now = d.now ?? (() => performance.now());
    this.layer = document.createElement("div");
    this.layer.className = "lc-pr-layer";
    this.layer.setAttribute("data-presence-layer", "");
    this.layer.setAttribute("aria-hidden", "true");
    this.markers = document.createElement("div");
    this.markers.className = "lc-pr-layer lc-pr-offs";
    this.markers.setAttribute("data-presence-offscreen-layer", "");
    d.overlay.append(this.layer, this.markers);
    if (typeof ResizeObserver === "function") {
      const ro = new ResizeObserver(() => {
        this.chromeAt = -Infinity;
        this.schedule();
      });
      d.overlay.closest(".lc-board")?.querySelectorAll(CHROME).forEach((el) => ro.observe(el));
      this.ro = ro;
    }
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
          const idle = new IdleTimer((on) => {
            el.classList.toggle("is-idle", on);
            cur?.marker?.el.classList.toggle("is-idle", on);
          });
          cur = { el, name: nameEl, marker: null, client, display: name, color, glide: new Glide(c), idle, key: "" };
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
        cur.display = name;
        cur.color = color;
        if (cur.marker) this.paintMarker(cur, cur.marker);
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
    cur.marker?.el.remove();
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

  /** The marker for `cur`, made the first time it is off screen. */
  private marker(cur: CursorEl): MarkerEl {
    if (cur.marker) return cur.marker;
    const m = markerEl(() => this.go(cur));
    m.el.hidden = true;
    m.el.classList.toggle("is-idle", cur.idle.idle);
    cur.marker = m;
    this.paintMarker(cur, m);
    this.markers.appendChild(m.el);
    return m;
  }

  private paintMarker(cur: CursorEl, m: MarkerEl) {
    m.el.setAttribute("data-user-id", cur.key);
    m.el.setAttribute("data-client", String(cur.client));
    m.el.style.setProperty("--lc-pr-color", cur.color);
    if (m.name.textContent !== cur.display) {
      m.name.textContent = cur.display;
      m.letters.textContent = initials(cur.display);
      m.label = "";
    }
  }

  /** Glides to a cursor: centred, at the zoom its owner is looking at (or ours, if they publish no view). */
  private go(cur: CursorEl) {
    const s = this.d.awareness.getStates().get(cur.client) as PresenceState | undefined;
    const z = s?.view && Number.isFinite(s.view.zoom) && s.view.zoom > 0 ? s.view.zoom : this.d.view.get().zoom;
    this.d.goto?.(cur.glide.target, z);
  }

  /** Floating chrome boxes relative to the overlay, re-read on resize and at most once a second otherwise. */
  private chromeBoxes(vs: Size, now: number): Box[] {
    const key = `${vs.w}x${vs.h}`;
    if (key === this.chromeSize && now - this.chromeAt < CHROME_MS) return this.chrome;
    this.chromeSize = key;
    this.chromeAt = now;
    const o = this.d.overlay.getBoundingClientRect();
    const boxes: Box[] = [];
    this.d.overlay.closest(".lc-board")?.querySelectorAll(CHROME).forEach((el) => {
      const r = el.getBoundingClientRect();
      if (r.width > 0 && r.height > 0) boxes.push({ x: r.left - o.left, y: r.top - o.top, w: r.width, h: r.height });
    });
    this.chrome = boxes;
    return boxes;
  }

  /** Places every element for the current view. Keeps scheduling frames while a cursor glides. */
  layout() {
    const v = this.d.view.get();
    const size = this.d.size.get();
    const vs = { w: size.w || this.d.overlay.clientWidth, h: size.h || this.d.overlay.clientHeight };
    const now = this.now();
    let moving = false;
    const off: { cur: CursorEl; p: Point }[] = [];
    for (const cur of this.cursors.values()) {
      const p = placePoint(v, cur.glide.at(now), vs);
      if (cur.glide.moving(now)) moving = true;
      cur.el.hidden = !p.inside;
      if (p.inside) {
        cur.el.style.setProperty("transform", `translate(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px)`);
        if (cur.marker) cur.marker.el.hidden = true;
      } else off.push({ cur, p });
    }
    if (off.length) {
      const placed = layoutMarkers(vs, off, this.chromeBoxes(vs, now));
      off.forEach(({ cur }, i) => {
        const m = this.marker(cur);
        const at = placed[i];
        m.el.hidden = false;
        if (m.el.getAttribute("data-edge") !== at.edge) m.el.setAttribute("data-edge", at.edge);
        m.el.style.setProperty("transform", `translate(${at.x.toFixed(1)}px, ${at.y.toFixed(1)}px)`);
        m.el.style.setProperty("--lc-pr-angle", `${at.angle.toFixed(1)}deg`);
        m.el.style.setProperty("--lc-pr-fade", String(at.fade));
        const label = markerLabel(cur.display, at.angle);
        if (label !== m.label) {
          m.label = label;
          m.el.title = label;
          m.el.setAttribute("aria-label", label);
        }
      });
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
    this.ro?.disconnect();
    this.clear();
    this.layer.remove();
    this.markers.remove();
  }
}
