// Pointer, wheel and keyboard handling for the viewport.
//
//   wheel / ctrl+wheel / pinch          zoom around the cursor (0.05 to 8)
//   space+drag, middle drag, hand tool  pan (viewers also pan with a plain drag)
//   press a node                        select it; drag past 4 px moves the selection (doc writes at ~30 Hz)
//   shift/ctrl/cmd + press a node       toggle it in the selection
//   drag on empty board                 marquee select (shift/ctrl adds to the selection)
//   handle drag ([data-handle])         resize (shift: aspect lock toggle, alt: from centre) or rotate (shift: 15°)
//   click a selected note, double-click a note, Enter   edit it
//   double-click empty board            new note there, editor focused (editors only)
//   right-click                         context menu (editors)
//   keys: see ../ui/shortcuts.ts
//
// Hit testing uses the spatial index and hitTest(), not DOM targets, so it is independent of what is rendered.
// Handles are the one exception: they are found by DOM target before the geometric hit test.
import { boxesIn, hitTest } from "../geom/hit.ts";
import type { Point, Rect } from "../geom/rect.ts";
import { angleTo, boundsOf, centerOf, normDeg, rectFrom, resizeGeom, rotateGeom, scaleGeom, snapAngle, toggleId, type Geom, type Handle } from "../geom/transform.ts";
import { panBy, screenToWorld, wheelZoomFactor, zoomAt } from "../geom/viewport.ts";
import { getNodeDef, keepsAspect } from "../nodes/registry.ts";
import {
  addNodeAtCenter,
  addNodeAt,
  bringSelectionToFront,
  deleteSelection,
  duplicateSelection,
  nudgeSelection,
  resetZoom,
  selectAll,
  sendSelectionToBack,
  toggleLock,
  zoomToFit,
  zoomToSelection,
  type Canvas,
} from "../store/actions.ts";
import type { NodeRec } from "../store/board.ts";
import type { PresencePublisher } from "../presence/presence.ts";

const DRAG_SLOP = 4; // screen px before a press becomes a drag
const DOUBLE_MS = 450;
const DOUBLE_PX = 8;
const WRITE_MS = 33; // ~30 Hz doc writes while dragging
const GROUP_MIN = { w: 8, h: 8 };

type Press = {
  kind: "press";
  id: number;
  start: Point;
  startW: Point;
  hit: NodeRec | null;
  wasSelected: boolean;
  /** A modifier click that toggled the hit node in or out of the selection. */
  toggled: boolean;
  /** Selection kept under a marquee (modifier held), else empty. */
  base: ReadonlySet<string>;
  mode: null | "move" | "marquee" | "pan";
  orig: Map<string, Geom>;
  last: Point;
  delta: Point;
  lastWrite: number;
  timer: ReturnType<typeof setTimeout> | null;
};
type Xform = {
  kind: "xform";
  id: number;
  op: "resize" | "rotate";
  handle: Handle | "rot";
  startW: Point;
  orig: Map<string, Geom>;
  bounds: Rect;
  single: NodeRec | null;
  started: boolean;
  last: PointerEvent | null;
  preview: Map<string, Geom>;
  lastWrite: number;
  timer: ReturnType<typeof setTimeout> | null;
};
type Pan = { kind: "pan"; id: number; last: Point };

/** Focus is in a text field (not a radio, checkbox or button). */
export function isTyping(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el instanceof HTMLInputElement) return !/^(radio|checkbox|button|submit|reset|range|color|file)$/i.test(el.type);
  return el.isContentEditable || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement;
}

const geomOf = (r: NodeRec): Geom => ({ x: r.x, y: r.y, w: r.w, h: r.h, rot: r.rot });

export class Interaction {
  private g: Press | Pan | Xform | null = null;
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
    el.addEventListener("contextmenu", this.onContext);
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
    el.removeEventListener("contextmenu", this.onContext);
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

  /** Topmost node under a world point (rotation-aware). */
  hitAt(w: Point): NodeRec | null {
    const { store } = this.c;
    const ids = store.index.query({ x: w.x - 1, y: w.y - 1, w: 2, h: 2 });
    const cands: NodeRec[] = [];
    for (const id of ids) {
      const r = store.records.get(id);
      if (r) cands.push(r);
    }
    // Paint order on equal z is records order.
    if (cands.length > 1) {
      const order = new Map<string, number>();
      let i = 0;
      for (const id of store.records.keys()) if (ids.has(id)) order.set(id, i++);
      cands.sort((a, b) => order.get(a.id)! - order.get(b.id)!);
    }
    return hitTest(w, cands);
  }

  /** The press is on the focused editor of the node being edited: leave it to the browser (caret, selection). */
  private inLiveEditor(e: PointerEvent | MouseEvent) {
    const t = e.target as HTMLElement | null;
    const ed = t?.closest?.("[data-note-editor]");
    return !!ed && ed === document.activeElement;
  }

  private handleAt(e: Event): Handle | "rot" | null {
    const t = e.target as HTMLElement | null;
    const h = t?.closest?.("[data-handle]") as HTMLElement | null;
    return (h?.dataset.handle as Handle | "rot" | undefined) ?? null;
  }

  private onMouseDown = (e: MouseEvent) => {
    // Keep focus where it is when a press starts a select/drag on a node (pointerdown alone does not stop focus).
    if (e.button === 0 && !this.inLiveEditor(e) && (this.handleAt(e) || this.hitAt(this.world(this.local(e))))) e.preventDefault();
    if (e.button === 1) e.preventDefault(); // no autoscroll
    if (e.button === 2 && !this.inLiveEditor(e) && this.c.store.canEdit()) e.preventDefault(); // the context menu, not the editor, gets the press
  };

  private onAux = (e: MouseEvent) => {
    if (e.button === 1) e.preventDefault();
  };

  private onContext = (e: MouseEvent) => {
    const { ui, store } = this.c;
    if (!store.canEdit()) return; // viewers keep the browser's menu
    if (this.inLiveEditor(e)) return; // spelling suggestions and paste in the editor
    e.preventDefault();
    const s = this.local(e);
    const w = this.world(s);
    const hit = this.hitAt(w);
    if (hit && !ui.selection.get().has(hit.id)) ui.select([hit.id]);
    if (!hit) ui.select([]);
    const board = this.el.parentElement?.getBoundingClientRect();
    ui.contextMenu.set({ x: e.clientX - (board?.left ?? 0), y: e.clientY - (board?.top ?? 0), world: w });
  };

  private onDown = (e: PointerEvent) => {
    if (this.g) return;
    const { ui, store } = this.c;
    if (ui.contextMenu.get()) ui.contextMenu.set(null);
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
    const handle = this.handleAt(e);
    if (handle) {
      if (store.canEdit()) this.beginXform(e, handle);
      return;
    }
    if (this.inLiveEditor(e)) return;
    const startW = this.world(s);
    const hit = this.hitAt(startW);
    const active = document.activeElement as HTMLElement | null;
    if (active && active !== document.body && (this.el.contains(active) || this.el.parentElement?.contains(active)) && (!hit || ui.editing.get() !== hit.id)) active.blur();
    const mod = e.shiftKey || e.ctrlKey || e.metaKey;
    const sel = ui.selection.get();
    const wasSelected = !!hit && sel.has(hit.id);
    let toggled = false;
    if (hit && mod) {
      ui.selection.set(toggleId(sel, hit.id));
      toggled = true;
    } else if (hit && !wasSelected) ui.select([hit.id]);
    const orig = new Map<string, Geom>();
    if (hit && ui.selection.get().has(hit.id))
      for (const id of ui.selection.get()) {
        const r = store.records.get(id);
        if (r && !r.locked) orig.set(id, geomOf(r));
      }
    this.g = {
      kind: "press",
      id: e.pointerId,
      start: s,
      startW,
      hit,
      wasSelected,
      toggled,
      base: !hit && mod ? new Set(sel) : new Set(),
      mode: null,
      orig,
      last: s,
      delta: { x: 0, y: 0 },
      lastWrite: 0,
      timer: null,
    };
  };

  private onMove = (e: PointerEvent) => {
    const { ui, store } = this.c;
    const s = this.local(e);
    this.presence.setCursor(this.world(s));
    const g = this.g;
    if (!g || g.id !== e.pointerId) return;
    if (g.kind === "pan") {
      ui.view.set(panBy(ui.view.get(), s.x - g.last.x, s.y - g.last.y));
      g.last = s;
      return;
    }
    if (g.kind === "xform") return this.moveXform(g, e);
    if (!g.mode) {
      if (Math.hypot(s.x - g.start.x, s.y - g.start.y) < DRAG_SLOP) return;
      this.capture(e.pointerId);
      if (g.hit && store.canEdit() && g.orig.size) this.beginMove(g);
      else if (g.hit || !store.canEdit()) {
        // Viewers, and presses on locked or deselected nodes, pan instead.
        g.mode = "pan";
        ui.panning.set(true);
      } else {
        g.mode = "marquee";
        ui.gesture.set("marquee");
        if (!g.base.size) ui.select([]);
      }
    }
    if (g.mode === "pan") {
      ui.view.set(panBy(ui.view.get(), s.x - g.last.x, s.y - g.last.y));
      g.last = s;
      return;
    }
    if (g.mode === "marquee") {
      const r = rectFrom(g.startW, this.world(s));
      ui.marquee.set(r);
      const ids = store.index.query(r);
      const cands: NodeRec[] = [];
      for (const id of ids) {
        const rec = store.records.get(id);
        if (rec) cands.push(rec);
      }
      const next = new Set(g.base);
      for (const b of boxesIn(r, cands)) next.add(b.id);
      ui.selection.set(next);
      return;
    }
    const z = ui.view.get().zoom;
    g.delta = { x: (s.x - g.start.x) / z, y: (s.y - g.start.y) / z };
    ui.drag.set(this.dragPositions(g));
    this.scheduleWrite(g);
  };

  private beginMove(g: Press) {
    const { store, ui } = this.c;
    g.mode = "move";
    store.beginGesture(); // one undo step per drag, however long it pauses
    store.bringToFront(g.orig.keys());
    ui.gesture.set("move");
    this.presence.setDrag([...g.orig.keys()]);
  }

  private dragPositions(g: Press) {
    const out = new Map<string, Geom>();
    for (const [id, p] of g.orig) out.set(id, { ...p, x: p.x + g.delta.x, y: p.y + g.delta.y });
    return out;
  }

  private scheduleWrite(g: Press | Xform) {
    const now = performance.now();
    const due = g.lastWrite + WRITE_MS - now;
    if (due <= 0) return this.flush(g);
    if (!g.timer) g.timer = setTimeout(() => this.flush(g), due);
  }

  private flush(g: Press | Xform, final = false) {
    if (g.timer) clearTimeout(g.timer);
    g.timer = null;
    g.lastWrite = performance.now();
    if (g.kind === "press") {
      if (g.mode === "move") this.c.store.setGeometry(this.dragPositions(g));
      return;
    }
    if (!g.started) return;
    // A note resized by hand stops growing with its text.
    const style = final && g.op === "resize" ? new Map([...g.preview.keys()].filter((id) => this.c.store.records.get(id)?.type === "note").map((id) => [id, { sized: true }])) : undefined;
    this.c.store.setGeometry(g.preview, style);
  }

  // ---- resize and rotate ----------------------------------------------------------------------

  private beginXform(e: PointerEvent, handle: Handle | "rot") {
    const { ui, store } = this.c;
    const recs = [...ui.selection.get()].map((id) => store.records.get(id)).filter((r): r is NodeRec => !!r);
    if (!recs.length || recs.some((r) => r.locked)) return;
    e.preventDefault();
    e.stopPropagation();
    this.capture(e.pointerId);
    const orig = new Map(recs.map((r) => [r.id, geomOf(r)]));
    this.g = {
      kind: "xform",
      id: e.pointerId,
      op: handle === "rot" ? "rotate" : "resize",
      handle,
      startW: this.world(this.local(e)),
      orig,
      bounds: boundsOf(orig.values())!,
      single: recs.length === 1 ? recs[0] : null,
      started: false,
      last: null,
      preview: new Map(orig),
      lastWrite: 0,
      timer: null,
    };
  }

  private moveXform(g: Xform, e: PointerEvent) {
    const { ui, store } = this.c;
    if (!g.started) {
      g.started = true;
      store.beginGesture();
      ui.gesture.set(g.op);
      this.presence.setDrag([...g.orig.keys()]);
    }
    g.last = e;
    const p = this.world(this.local(e));
    const out = new Map<string, Geom>();
    if (g.op === "resize") {
      const h = g.handle as Handle;
      if (g.single) {
        const def = getNodeDef(g.single.type);
        out.set(g.single.id, resizeGeom(g.orig.get(g.single.id)!, h, p, { keepAspect: keepsAspect(g.single) !== e.shiftKey, fromCenter: e.altKey, min: def.minSize }));
      } else {
        const anyKeep = [...g.orig.keys()].some((id) => {
          const r = store.records.get(id);
          return !!r && keepsAspect(r);
        });
        const nb = resizeGeom({ ...g.bounds, rot: 0 }, h, p, { keepAspect: anyKeep !== e.shiftKey, fromCenter: e.altKey, min: GROUP_MIN });
        for (const [id, o] of g.orig) out.set(id, scaleGeom(o, g.bounds, nb, getNodeDef(store.records.get(id)?.type ?? "").minSize));
      }
    } else {
      const about = g.single ? centerOf(g.orig.get(g.single.id)!) : centerOf(g.bounds);
      let delta = normDeg(angleTo(about, p) - angleTo(about, g.startW));
      if (g.single) {
        const o = g.orig.get(g.single.id)!;
        if (e.shiftKey) delta = snapAngle(o.rot + delta) - o.rot;
      } else if (e.shiftKey) delta = snapAngle(delta);
      for (const [id, o] of g.orig) out.set(id, rotateGeom(o, about, delta));
    }
    g.preview = out;
    ui.drag.set(out);
    this.scheduleWrite(g);
  }

  private endGesture(g: Press | Xform) {
    const { ui, store } = this.c;
    if (g.kind === "press" && g.mode === "move") {
      this.flush(g, true);
      ui.drag.set(null);
      store.endGesture();
      this.presence.setDrag(null);
    } else if (g.kind === "xform" && g.started) {
      this.flush(g, true);
      ui.drag.set(null);
      store.endGesture();
      this.presence.setDrag(null);
    } else if (g.kind === "press" && g.mode === "marquee") {
      ui.marquee.set(null);
    }
    ui.gesture.set(null);
  }

  private onUp = (e: PointerEvent) => {
    const g = this.g;
    if (!g || g.id !== e.pointerId) return;
    this.g = null;
    const { ui, store } = this.c;
    this.release(e.pointerId);
    ui.panning.set(this.space);
    if (g.kind === "pan") return;
    if (g.kind === "xform" || g.mode) return this.endGesture(g);
    // A click, not a drag.
    const s = this.local(e);
    const now = performance.now();
    const dbl = !!this.lastTap && now - this.lastTap.t < DOUBLE_MS && Math.hypot(s.x - this.lastTap.p.x, s.y - this.lastTap.p.y) < DOUBLE_PX;
    this.lastTap = dbl ? null : { t: now, p: s };
    if (g.toggled) return;
    if (g.hit) {
      const editable = !!getNodeDef(g.hit.type).editable;
      const single = ui.selection.get().size === 1;
      // A click on a link in a rendered note opens the link (the browser does that); it does not start editing.
      const onLink = !!(e.target as HTMLElement | null)?.closest?.(".lc-note__md a");
      if (editable && !onLink && (dbl || (g.wasSelected && single))) {
        ui.select([g.hit.id]);
        ui.editing.set(g.hit.id);
      } else ui.select([g.hit.id]);
      return;
    }
    if (!g.base.size) ui.select([]);
    if (dbl && store.canEdit()) addNodeAt(this.c, "note", this.world(s));
  };

  private onCancel = (e: PointerEvent) => {
    const g = this.g;
    if (!g || g.id !== e.pointerId) return;
    this.g = null;
    if (g.kind !== "pan") this.endGesture(g);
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
    if (e.defaultPrevented || isTyping(e.target)) return; // the note editor handles its own keys
    const inBoard = e.target instanceof HTMLElement && !!e.target.closest("#canvas-root");
    const inChrome = e.target instanceof HTMLElement && e.target !== document.body && !inBoard;
    if (inChrome) return; // the page header, dialogs outside the canvas
    if (document.querySelector("dialog:modal")) return;
    const mod = e.ctrlKey || e.metaKey;
    const k = e.key.toLowerCase();
    const edit = store.canEdit();
    const onButton = e.target instanceof HTMLButtonElement || (e.target instanceof HTMLInputElement && e.target.type !== "text");
    if (e.key === " ") {
      if (onButton) return; // Space presses toolbar buttons
      e.preventDefault();
      if (!this.space) {
        this.space = true;
        ui.panning.set(true);
      }
      return;
    }
    // A note was just created and its editor is about to take focus: typed characters are text, not shortcuts.
    if (ui.autoFocus.get() && !mod && !e.altKey && e.key.length === 1) return;
    const hasSel = ui.selection.get().size > 0;
    const run = (fn: () => void) => {
      e.preventDefault();
      fn();
    };
    if (e.key === "Escape") {
      if (ui.contextMenu.get()) return run(() => ui.contextMenu.set(null));
      if (ui.tool.get() === "hand") return run(() => ui.tool.set("select"));
      return run(() => ui.select([]));
    }
    if (mod && k === "z") return run(() => (e.shiftKey ? store.redoLast() : store.undoLast()));
    if (mod && k === "y") return run(() => store.redoLast());
    if (mod && k === "a") return run(() => selectAll(this.c));
    if (mod && e.code === "Digit0") return run(() => resetZoom(this.c));
    if (e.shiftKey && !mod && !e.altKey && e.code === "Digit1") return run(() => zoomToFit(this.c));
    if (e.shiftKey && !mod && !e.altKey && e.code === "Digit2") return run(() => zoomToSelection(this.c));
    if (e.key === "?" && !mod) return run(() => ui.helpOpen.set(true));
    if (!edit) return;
    if (onButton && (e.key === "Enter" || e.key.startsWith("Arrow"))) return; // keys belong to the focused control
    if ((e.key === "Delete" || e.key === "Backspace") && hasSel) return run(() => deleteSelection(this.c));
    if (mod && k === "d" && hasSel) return run(() => void duplicateSelection(this.c));
    if (mod && e.shiftKey && k === "l" && hasSel) return run(() => toggleLock(this.c));
    if (!mod && e.key === "]" && hasSel) return run(() => bringSelectionToFront(this.c));
    if (!mod && e.key === "[" && hasSel) return run(() => sendSelectionToBack(this.c));
    if (e.key.startsWith("Arrow") && hasSel && !mod) {
      const step = e.shiftKey ? 10 : 1;
      const dx = e.key === "ArrowLeft" ? -step : e.key === "ArrowRight" ? step : 0;
      const dy = e.key === "ArrowUp" ? -step : e.key === "ArrowDown" ? step : 0;
      return run(() => nudgeSelection(this.c, dx, dy));
    }
    if (mod || e.altKey) return;
    if (k === "n" && !e.shiftKey) return run(() => void addNodeAtCenter(this.c, "note"));
    if (k === "v" && !e.shiftKey) return run(() => ui.tool.set("select"));
    if (k === "h" && !e.shiftKey) return run(() => ui.tool.set("hand"));
    if (e.key === "Enter" && ui.selection.get().size === 1) {
      const id = [...ui.selection.get()][0];
      const r = store.records.get(id);
      if (r && getNodeDef(r.type).editable) run(() => ui.editing.set(id));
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
