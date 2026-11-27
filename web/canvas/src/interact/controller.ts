// Pointer, wheel and keyboard handling for the viewport.
//
//   wheel / ctrl+wheel / pinch        zoom around the cursor (0.05 to 8)
//   space+drag, middle drag, hand tool  pan
//   press a node                       select it; drag past 4 px moves the selection (doc writes at ~30 Hz)
//   click a selected note, double-click a note, Enter   edit it
//   double-click empty board           new note there, editor focused (editors only)
//   Delete / Backspace                 delete the selection (not while typing)
//   ctrl/cmd+z, ctrl/cmd+shift+z, ctrl+y   undo / redo of this client's edits
//   Escape                             leave the editor, then clear the selection
//
// Hit testing uses the spatial index and hitTest(), not DOM targets, so it is independent of what is rendered.
import { hitTest } from "../geom/hit.ts";
import type { Point } from "../geom/rect.ts";
import { panBy, screenToWorld, wheelZoomFactor, zoomAt } from "../geom/viewport.ts";
import { getNodeDef } from "../nodes/registry.ts";
import { addNodeAt, deleteSelection, type Canvas } from "../store/actions.ts";
import type { NodeRec } from "../store/board.ts";
import type { PresencePublisher } from "../presence/presence.ts";

const DRAG_SLOP = 4; // screen px before a press becomes a drag
const DOUBLE_MS = 450;
const DOUBLE_PX = 8;
const WRITE_MS = 33; // ~30 Hz doc writes while dragging

type Press = {
  kind: "press";
  id: number;
  start: Point;
  hit: NodeRec | null;
  wasSelected: boolean;
  moving: boolean;
  orig: Map<string, Point>;
  delta: Point;
  lastWrite: number;
  timer: ReturnType<typeof setTimeout> | null;
  panning: boolean;
  last: Point;
};
type Pan = { kind: "pan"; id: number; last: Point };

export function isTyping(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  return el.isContentEditable || el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement;
}

export class Interaction {
  private g: Press | Pan | null = null;
  private space = false;
  private lastTap: { t: number; p: Point } | null = null;

  constructor(
    private el: HTMLElement,
    private c: Canvas,
    private presence: PresencePublisher,
  ) {
    el.addEventListener("pointerdown", this.onDown);
    el.addEventListener("pointermove", this.onMove);
    el.addEventListener("pointerup", this.onUp);
    el.addEventListener("pointercancel", this.onCancel);
    el.addEventListener("pointerleave", this.onLeave);
    el.addEventListener("mousedown", this.onMouseDown);
    el.addEventListener("wheel", this.onWheel, { passive: false });
    el.addEventListener("auxclick", this.onAux);
    addEventListener("keydown", this.onKeyDown);
    addEventListener("keyup", this.onKeyUp);
    addEventListener("blur", this.onBlur);
  }

  destroy() {
    const el = this.el;
    el.removeEventListener("pointerdown", this.onDown);
    el.removeEventListener("pointermove", this.onMove);
    el.removeEventListener("pointerup", this.onUp);
    el.removeEventListener("pointercancel", this.onCancel);
    el.removeEventListener("pointerleave", this.onLeave);
    el.removeEventListener("mousedown", this.onMouseDown);
    el.removeEventListener("wheel", this.onWheel);
    el.removeEventListener("auxclick", this.onAux);
    removeEventListener("keydown", this.onKeyDown);
    removeEventListener("keyup", this.onKeyUp);
    removeEventListener("blur", this.onBlur);
  }

  /** Pointer capture throws for pointers the browser does not know (synthetic events); the gesture works without it. */
  private capture(id: number) {
    try {
      this.el.setPointerCapture(id);
    } catch {
      /* not an active pointer */
    }
  }

  private release(id: number) {
    try {
      if (this.el.hasPointerCapture(id)) this.el.releasePointerCapture(id);
    } catch {
      /* not an active pointer */
    }
  }

  private local(e: { clientX: number; clientY: number }): Point {
    const r = this.el.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  }

  private world(s: Point) {
    return screenToWorld(this.c.ui.view.get(), s);
  }

  /** Topmost node under a world point. */
  hitAt(w: Point): NodeRec | null {
    const { store } = this.c;
    const ids = store.index.query({ x: w.x - 1, y: w.y - 1, w: 2, h: 2 });
    const cands: NodeRec[] = [];
    for (const r of store.records.values()) if (ids.has(r.id)) cands.push(r); // records order = paint order
    return hitTest(w, cands);
  }

  /** The press is on the focused editor of the node being edited: leave it to the browser (caret, selection). */
  private inLiveEditor(e: PointerEvent | MouseEvent) {
    const t = e.target as HTMLElement | null;
    const ed = t?.closest?.("[data-note-editor]");
    return !!ed && ed === document.activeElement;
  }

  private onMouseDown = (e: MouseEvent) => {
    // Keep focus where it is when a press starts a select/drag on a node (pointerdown alone does not stop focus).
    if (e.button === 0 && !this.inLiveEditor(e) && this.hitAt(this.world(this.local(e)))) e.preventDefault();
    if (e.button === 1) e.preventDefault(); // no autoscroll
  };

  private onAux = (e: MouseEvent) => {
    if (e.button === 1) e.preventDefault();
  };

  private onDown = (e: PointerEvent) => {
    if (this.g) return;
    const { ui, store } = this.c;
    const s = this.local(e);
    const panTrigger = e.button === 1 || (e.button === 0 && (this.space || ui.tool.get() === "hand"));
    if (panTrigger) {
      e.preventDefault();
      this.g = { kind: "pan", id: e.pointerId, last: s };
      this.capture(e.pointerId);
      ui.panning.set(true);
      return;
    }
    if (e.button !== 0) return;
    if (this.inLiveEditor(e)) return;
    const hit = this.hitAt(this.world(s));
    const active = document.activeElement as HTMLElement | null;
    if (active && active !== document.body && this.el.contains(active) && (!hit || ui.editing.get() !== hit.id)) active.blur();
    const sel = ui.selection.get();
    const wasSelected = !!hit && sel.has(hit.id);
    if (hit && !wasSelected) ui.select([hit.id]);
    const orig = new Map<string, Point>();
    if (hit) for (const id of ui.selection.get()) {
      const r = store.records.get(id);
      if (r && !r.locked) orig.set(id, { x: r.x, y: r.y });
    }
    this.g = { kind: "press", id: e.pointerId, start: s, hit, wasSelected, moving: false, orig, delta: { x: 0, y: 0 }, lastWrite: 0, timer: null, panning: false, last: s };
  };

  private onMove = (e: PointerEvent) => {
    const { ui } = this.c;
    const s = this.local(e);
    this.presence.setCursor(this.world(s));
    const g = this.g;
    if (!g || g.id !== e.pointerId) return;
    if (g.kind === "pan") {
      ui.view.set(panBy(ui.view.get(), s.x - g.last.x, s.y - g.last.y));
      g.last = s;
      return;
    }
    if (!g.moving && !g.panning) {
      if (Math.hypot(s.x - g.start.x, s.y - g.start.y) < DRAG_SLOP) return;
      this.capture(e.pointerId);
      if (g.hit && this.c.store.canEdit() && g.orig.size) this.beginMove(g);
      else if (g.hit || !this.c.store.canEdit()) {
        // Viewers (and locked nodes) pan instead; empty-board drags are reserved for marquee select (M2).
        g.panning = true;
        ui.panning.set(true);
      } else return;
    }
    if (g.panning) {
      ui.view.set(panBy(ui.view.get(), s.x - g.last.x, s.y - g.last.y));
      g.last = s;
      return;
    }
    const z = ui.view.get().zoom;
    g.delta = { x: (s.x - g.start.x) / z, y: (s.y - g.start.y) / z };
    ui.drag.set(this.dragPositions(g));
    this.scheduleWrite(g);
  };

  private beginMove(g: Press) {
    const { store } = this.c;
    g.moving = true;
    store.stopCapturing(); // one undo step per drag
    store.bringToFront(g.orig.keys());
    this.presence.setDrag([...g.orig.keys()]);
  }

  private dragPositions(g: Press) {
    const out = new Map<string, Point>();
    for (const [id, p] of g.orig) out.set(id, { x: p.x + g.delta.x, y: p.y + g.delta.y });
    return out;
  }

  private scheduleWrite(g: Press) {
    const now = performance.now();
    const due = g.lastWrite + WRITE_MS - now;
    if (due <= 0) return this.writeDrag(g);
    if (!g.timer) g.timer = setTimeout(() => this.writeDrag(g), due);
  }

  private writeDrag(g: Press) {
    if (g.timer) clearTimeout(g.timer);
    g.timer = null;
    g.lastWrite = performance.now();
    this.c.store.moveNodes(this.dragPositions(g));
  }

  private onUp = (e: PointerEvent) => {
    const g = this.g;
    if (!g || g.id !== e.pointerId) return;
    this.g = null;
    const { ui, store } = this.c;
    this.release(e.pointerId);
    ui.panning.set(this.space);
    if (g.kind === "pan") return;
    if (g.moving) {
      this.writeDrag(g);
      ui.drag.set(null);
      store.stopCapturing();
      this.presence.setDrag(null);
      return;
    }
    if (g.panning) return;
    // A click, not a drag.
    const s = this.local(e);
    const now = performance.now();
    const dbl = !!this.lastTap && now - this.lastTap.t < DOUBLE_MS && Math.hypot(s.x - this.lastTap.p.x, s.y - this.lastTap.p.y) < DOUBLE_PX;
    this.lastTap = dbl ? null : { t: now, p: s };
    if (g.hit) {
      const editable = !!getNodeDef(g.hit.type).editable;
      if (editable && (dbl || g.wasSelected)) ui.editing.set(g.hit.id);
      else if (!dbl) ui.select([g.hit.id]);
      return;
    }
    ui.select([]);
    if (dbl && store.canEdit()) addNodeAt(this.c, "note", this.world(s));
  };

  private onCancel = (e: PointerEvent) => {
    const g = this.g;
    if (!g || g.id !== e.pointerId) return;
    this.g = null;
    if (g.kind === "press" && g.moving) {
      this.writeDrag(g);
      this.c.ui.drag.set(null);
      this.c.store.stopCapturing();
      this.presence.setDrag(null);
    }
    this.c.ui.panning.set(this.space);
  };

  private onLeave = (e: PointerEvent) => {
    if (!this.g) this.presence.setCursor(null);
    void e;
  };

  private onWheel = (e: WheelEvent) => {
    e.preventDefault();
    const { ui } = this.c;
    const v = ui.view.get();
    const f = wheelZoomFactor(e.deltaY, e.deltaMode, e.ctrlKey, this.el.clientHeight || 800);
    ui.view.set(zoomAt(v, this.local(e), v.zoom * f));
  };

  private onKeyDown = (e: KeyboardEvent) => {
    const { ui, store } = this.c;
    if (isTyping(e.target)) return; // the note editor handles its own keys
    const inChrome = e.target instanceof HTMLElement && e.target !== document.body && !this.el.contains(e.target);
    const mod = e.ctrlKey || e.metaKey;
    const k = e.key.toLowerCase();
    if (e.key === " " && !inChrome) {
      if (e.target instanceof HTMLButtonElement) return; // Space presses toolbar buttons
      e.preventDefault();
      if (!this.space) {
        this.space = true;
        ui.panning.set(true);
      }
      return;
    }
    if (inChrome && !(e.target instanceof HTMLButtonElement && e.target.closest("#canvas-root"))) return;
    if ((e.key === "Delete" || e.key === "Backspace") && ui.selection.get().size) {
      e.preventDefault();
      deleteSelection(this.c);
    } else if (mod && k === "z") {
      e.preventDefault();
      if (e.shiftKey) store.redoLast();
      else store.undoLast();
    } else if (mod && k === "y") {
      e.preventDefault();
      store.redoLast();
    } else if (e.key === "Escape") {
      ui.select([]);
    } else if (e.key === "Enter" && ui.selection.get().size === 1) {
      const id = [...ui.selection.get()][0];
      const r = store.records.get(id);
      if (r && getNodeDef(r.type).editable) {
        e.preventDefault();
        ui.editing.set(id);
      }
    }
  };

  private onKeyUp = (e: KeyboardEvent) => {
    if (e.key === " " && this.space) {
      this.space = false;
      if (!this.g) this.c.ui.panning.set(false);
    }
  };

  private onBlur = () => {
    this.space = false;
    if (!this.g) this.c.ui.panning.set(false);
  };
}
