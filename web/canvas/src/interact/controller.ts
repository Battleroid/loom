// Pointer, wheel and keyboard handling for the viewport.
//
//   wheel / ctrl+wheel / pinch          zoom around the cursor (0.05 to 8)
//   space+drag, middle drag, hand tool  pan (viewers also pan with a plain drag)
//   press a node                        select it; drag past 4 px moves the selection (doc writes at ~30 Hz)
//   shift/ctrl/cmd + press a node       toggle it in the selection
//   drag on empty board                 marquee select (shift/ctrl adds to the selection)
//   handle drag ([data-handle])         resize (shift: aspect lock toggle, alt: from centre) or rotate (shift: 15°)
//   mod+] / mod+[                       rotate the selection 15° either way (./rotate.ts; the node menu has it too)
//   click a selected note, double-click a note, Enter   edit it
//   double-click empty board            new note there, editor focused (editors only)
//   right-click                         context menu (editors)
//   drag a connector ([data-connector]) draw an arrow to another node; dropped on empty board, it makes a new note
//   arrow tool: press a node, then     drag or click to another node
//   click an edge                       select it (Delete removes it, Enter or double-click edits its label)
//   drag an edge end ([data-edge-end])  reattach it to another node
//   moves and resizes snap to other visible nodes' edges and centres (6 screen px; Alt turns it off), and to the
//   grid when the board draws one
//   keys: see ../ui/shortcuts.ts
//
// Hit testing uses the spatial index and hitTest(), not DOM targets, so it is independent of what is rendered.
// Handles, connectors, edge ends and edge labels are the exceptions: they are found by DOM target first. Edges
// themselves are hit geometrically (distance to the routed curve), below nodes.
import { boxesIn, hitTest } from "../geom/hit.ts";
import type { Point, Rect } from "../geom/rect.ts";
import { angleTo, boundsOf, centerOf, normDeg, rectFrom, resizeGeom, rotateGeom, scaleGeom, snapAngle, toggleId, type Geom, type Handle } from "../geom/transform.ts";
import { gridStep, panBy, screenToWorld, visibleWorldRect, wheelZoomFactor, zoomAt } from "../geom/viewport.ts";
import { CONNECTOR_OUT, distanceToPath, pathBounds, sidePoint, SIDES, type Side } from "../geom/edges.ts";
import { containsPoint, inflate } from "../geom/rect.ts";
import { snapMove, snapResize, snapTargets, type SnapTargets } from "../geom/snap.ts";
import { pointInGeom, rotatedAABB } from "../geom/transform.ts";
import { aspectExtraOf, createNodeJSON, getNodeDef, keepsAspect } from "../nodes/registry.ts";
import { pathOf } from "../render/edgepath.ts";
import { boardTheme, themePattern } from "../render/themes.ts";
import type { WireEnd } from "../store/ui.ts";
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
  deleteSelectedEdge,
  toggleLock,
  zoomToFit,
  zoomToSelection,
  type Canvas,
} from "../store/actions.ts";
import type { NodeRec } from "../store/board.ts";
import { ROTATE_STEP, rotateSelection } from "./rotate.ts";
import type { PresencePublisher } from "../presence/presence.ts";

const DRAG_SLOP = 4; // screen px before a press becomes a drag
const DOUBLE_MS = 450;
const DOUBLE_PX = 8;
const WRITE_MS = 33; // ~30 Hz doc writes while dragging
const GROUP_MIN = { w: 8, h: 8 };
const SNAP_PX = 6; // screen px within which moves and resizes snap
const EDGE_HIT_PX = 7; // screen px from a curve that still hits it
const HOVER_PX = 42; // screen px around a node that still counts as hovering it (the connectors sit out there)
const ANCHOR_PX = 20; // dropping within this of a side's connector pins the edge to that side
const NEW_NOTE_PX = 56; // a connector dragged at least this far onto empty board makes a new note there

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
  snap: SnapTargets | null;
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
  snap: SnapTargets | null;
};
type Pan = { kind: "pan"; id: number; last: Point };
/**
 * Drawing an edge (edge: null) or dragging one end of an existing one. `fixed` is the end that stays; the other
 * follows the pointer. `armed`: the arrow tool's first click landed, and the next press finishes it.
 */
type WireG = { kind: "wire"; id: number; start: Point; moved: boolean; armed: boolean; fixed: { node: string; anchor: "auto" | Side }; edge: string | null; end: "from" | "to"; color?: string };
type EdgePress = { kind: "edge"; id: number; edge: string; start: Point };

/** Focus is in a text field (not a radio, checkbox or button). */
export function isTyping(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el instanceof HTMLInputElement) return !/^(radio|checkbox|button|submit|reset|range|color|file)$/i.test(el.type);
  return el.isContentEditable || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement;
}

const geomOf = (r: NodeRec): Geom => ({ x: r.x, y: r.y, w: r.w, h: r.h, rot: r.rot });

export class Interaction {
  private g: Press | Pan | Xform | WireG | EdgePress | null = null;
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

  /** Topmost node within `slop` world px of `w` (rotation-aware), skipping `except`. */
  private nodeNear(w: Point, slop: number, except?: string): NodeRec | null {
    const { store } = this.c;
    const ids = store.index.query({ x: w.x - slop, y: w.y - slop, w: 2 * slop, h: 2 * slop });
    let best: NodeRec | null = null;
    let order = -1;
    let i = 0;
    for (const id of store.records.keys()) {
      i++;
      if (!ids.has(id) || id === except) continue;
      const r = store.records.get(id)!;
      // Exact hits beat near misses; then the highest z, then paint order.
      if (pointInGeom(w, r, 0) || pointInGeom(w, r, slop)) {
        const exact = pointInGeom(w, r, 0);
        const bestExact = !!best && pointInGeom(w, best, 0);
        if (!best || (exact && !bestExact) || (exact === bestExact && (r.z > best.z || (r.z === best.z && i > order)))) {
          best = r;
          order = i;
        }
      }
    }
    return best;
  }

  /** The edge whose curve passes within EDGE_HIT_PX of `w` (the nearest one), or null. */
  edgeAt(w: Point): string | null {
    const { store, ui } = this.c;
    const tol = EDGE_HIT_PX / ui.view.get().zoom;
    let best: string | null = null;
    let bestD = tol;
    for (const rec of store.edgeRecords.values()) {
      const a = store.records.get(rec.from.node);
      const b = store.records.get(rec.to.node);
      if (!a || !b) continue;
      // Cheap reject: the curve stays inside the union of its two nodes' bounds grown by its bend.
      const ra = rotatedAABB(a);
      const rb = rotatedAABB(b);
      const x0 = Math.min(ra.x, rb.x) - 240;
      const y0 = Math.min(ra.y, rb.y) - 240;
      if (w.x < x0 || w.y < y0 || w.x > Math.max(ra.x + ra.w, rb.x + rb.w) + 240 || w.y > Math.max(ra.y + ra.h, rb.y + rb.h) + 240) continue;
      const path = pathOf(store, null, rec);
      if (!path || !containsPoint(inflate(pathBounds(path), tol), w)) continue;
      const d = distanceToPath(path, w);
      if (d <= bestD) {
        bestD = d;
        best = rec.id;
      }
    }
    return best;
  }

  /** The side whose connector (or side midpoint) is within ANCHOR_PX of `w`, else "auto". */
  private anchorNear(r: NodeRec, w: Point): "auto" | Side {
    const z = this.c.ui.view.get().zoom;
    const tol = ANCHOR_PX / z;
    let best: "auto" | Side = "auto";
    let bestD = tol;
    for (const side of SIDES) {
      for (const out of [0, CONNECTOR_OUT / z]) {
        const p = sidePoint(r, side, out);
        const d = Math.hypot(p.x - w.x, p.y - w.y);
        if (d < bestD) {
          bestD = d;
          best = side;
        }
      }
    }
    return best;
  }

  /** World grid step when the board draws a grid (snap target), else 0. */
  private gridSnap(): number {
    const { store, ui } = this.c;
    const pattern = themePattern(boardTheme(store.getMeta("theme")), String(store.getMeta("bg") ?? "dots"));
    if (pattern !== "grid") return 0;
    const z = ui.view.get().zoom;
    return gridStep(z) / z;
  }

  /** Snap lines from the visible nodes outside `moving` (built once per gesture). */
  private buildSnap(moving: ReadonlySet<string>): SnapTargets {
    const { store, ui } = this.c;
    const { w, h } = ui.size.get();
    const ids = store.index.query(visibleWorldRect(ui.view.get(), w || innerWidth, h || innerHeight, 0));
    const boxes = [];
    for (const id of ids) {
      if (moving.has(id)) continue;
      const r = store.records.get(id);
      if (r) boxes.push(rotatedAABB(r));
      if (boxes.length >= 400) break;
    }
    return snapTargets(boxes);
  }

  /** The press is on the focused editor of the node or edge label being edited: leave it to the browser. */
  private inLiveEditor(e: PointerEvent | MouseEvent) {
    const t = e.target as HTMLElement | null;
    const ed = t?.closest?.("[data-note-editor],[data-edge-label-editor],[data-caption-editor]");
    return !!ed && ed === document.activeElement;
  }

  private connectorAt(e: Event): { node: string; side: Side } | null {
    const el = (e.target as HTMLElement | null)?.closest?.("[data-connector]") as HTMLElement | null;
    const node = el?.dataset.connectorNode;
    return el && node ? { node, side: el.dataset.connector as Side } : null;
  }

  private edgeEndAt(e: Event): { edge: string; end: "from" | "to" } | null {
    const el = (e.target as HTMLElement | null)?.closest?.("[data-edge-end]") as HTMLElement | null;
    const edge = el?.dataset.edgeId;
    return el && edge ? { edge, end: el.dataset.edgeEnd === "from" ? "from" : "to" } : null;
  }

  private edgeLabelAt(e: Event): string | null {
    const el = (e.target as HTMLElement | null)?.closest?.("[data-edge-label]") as HTMLElement | null;
    return el?.dataset.edgeLabel ?? null;
  }

  private handleAt(e: Event): Handle | "rot" | null {
    const t = e.target as HTMLElement | null;
    const h = t?.closest?.("[data-handle]") as HTMLElement | null;
    return (h?.dataset.handle as Handle | "rot" | undefined) ?? null;
  }

  private onMouseDown = (e: MouseEvent) => {
    // Keep focus where it is when a press starts a select/drag on a node (pointerdown alone does not stop focus).
    if (e.button === 0 && !this.inLiveEditor(e) && (this.handleAt(e) || this.connectorAt(e) || this.edgeEndAt(e) || this.edgeLabelAt(e) || this.hitAt(this.world(this.local(e))))) e.preventDefault();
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
    const armed = this.g;
    if (armed?.kind === "wire" && armed.armed) {
      // The arrow tool's second click: finish where it landed (a node), or cancel (empty board, another button).
      if (e.button === 0) this.updateWire(armed, this.world(this.local(e)));
      this.g = null;
      this.finishWire(armed, e.button === 0);
      return;
    }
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
    const conn = this.connectorAt(e);
    if (conn) {
      if (store.canEdit()) this.beginWire(e, conn.node, null, "to");
      return;
    }
    const end = this.edgeEndAt(e);
    if (end) {
      if (store.canEdit()) this.beginWire(e, null, end.edge, end.end);
      return;
    }
    if (this.inLiveEditor(e)) return;
    const startW = this.world(s);
    const label = this.edgeLabelAt(e);
    const hit = label ? null : this.hitAt(startW);
    const active = document.activeElement as HTMLElement | null;
    if (active && active !== document.body && (this.el.contains(active) || this.el.parentElement?.contains(active)) && (!hit || ui.editing.get() !== hit.id)) active.blur();
    if (ui.tool.get() === "arrow" && store.canEdit()) {
      if (hit) this.beginWire(e, hit.id, null, "to");
      return;
    }
    const edge = label ?? (hit ? null : this.edgeAt(startW));
    if (edge) {
      ui.selectEdge(edge);
      this.g = { kind: "edge", id: e.pointerId, edge, start: s };
      return;
    }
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
      snap: null,
    };
  };

  private onMove = (e: PointerEvent) => {
    const { ui, store } = this.c;
    const s = this.local(e);
    this.presence.setCursor(this.world(s));
    const g = this.g;
    if (g?.kind === "wire" && (g.armed || g.id === e.pointerId)) return this.moveWire(g, s);
    if (!g) return this.trackHover(e, s);
    if (g.id !== e.pointerId) return;
    if (g.kind === "edge" || g.kind === "wire") return;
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
    if (g.snap && !e.altKey) {
      const b = boundsOf([...g.orig.values()].map((o) => ({ ...o, x: o.x + g.delta.x, y: o.y + g.delta.y })));
      if (b) {
        const r = snapMove(b, g.snap, SNAP_PX / z, this.gridSnap());
        g.delta = { x: g.delta.x + r.dx, y: g.delta.y + r.dy };
        ui.guides.set(r.guides);
      }
    } else if (ui.guides.get().length) ui.guides.set([]);
    ui.drag.set(this.dragPositions(g));
    this.scheduleWrite(g);
  };

  private beginMove(g: Press) {
    const { store, ui } = this.c;
    g.mode = "move";
    store.beginGesture(); // one undo step per drag, however long it pauses
    store.bringToFront(g.orig.keys());
    g.snap = this.buildSnap(new Set(g.orig.keys()));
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
    // Nodes that fit their height to their content (a caption under media) re-measure at the new width now, inside
    // the gesture, so the fit is part of the same undo step.
    if (final && g.op === "resize") this.c.ui.grow.set({ ids: new Set(g.preview.keys()) });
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
      snap: this.buildSnap(new Set(orig.keys())),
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
        const keep = keepsAspect(g.single) !== e.shiftKey;
        let ng = resizeGeom(g.orig.get(g.single.id)!, h, p, { keepAspect: keep, fromCenter: e.altKey, min: def.minSize, extraH: aspectExtraOf(g.single) });
        // Snap the moving edges of an unrotated box (not while the aspect is locked, nor with Alt).
        if (g.snap && !keep && !e.altKey && Math.abs(ng.rot) < 0.01) {
          const ex = h.includes("w") ? "min" : h.includes("e") ? "max" : null;
          const ey = h.includes("n") ? "min" : h.includes("s") ? "max" : null;
          const r = snapResize(ng, ex, ey, g.snap, SNAP_PX / ui.view.get().zoom, this.gridSnap(), def.minSize);
          ng = { ...r.box, rot: ng.rot };
          ui.guides.set(r.guides);
        } else if (ui.guides.get().length) ui.guides.set([]);
        out.set(g.single.id, ng);
      } else {
        const anyKeep = [...g.orig.keys()].some((id) => {
          const r = store.records.get(id);
          return !!r && keepsAspect(r);
        });
        const nb = resizeGeom({ ...g.bounds, rot: 0 }, h, p, { keepAspect: anyKeep !== e.shiftKey, fromCenter: e.altKey, min: GROUP_MIN });
        for (const [id, o] of g.orig) {
          const r = store.records.get(id);
          const ng = scaleGeom(o, g.bounds, nb, getNodeDef(r?.type ?? "").minSize);
          // A caption block under the media keeps its height; the media box above it keeps its aspect.
          const ex = r && keepsAspect(r) ? aspectExtraOf(r) : 0;
          if (ex && o.w > 0) ng.h = (o.h - ex) * (ng.w / o.w) + ex;
          out.set(id, ng);
        }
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
    if (ui.guides.get().length) ui.guides.set([]);
    ui.gesture.set(null);
  }

  private onUp = (e: PointerEvent) => {
    const g = this.g;
    if (!g || g.id !== e.pointerId || (g.kind === "wire" && g.armed)) return;
    this.g = null;
    const { ui, store } = this.c;
    this.release(e.pointerId);
    ui.panning.set(this.space);
    if (g.kind === "pan") return;
    if (g.kind === "wire") {
      if (!g.moved && !g.edge && ui.tool.get() === "arrow") {
        // Arrow tool, a click on the source: the line follows the pointer until the next click.
        g.armed = true;
        this.g = g;
        this.updateWire(g, this.world(this.local(e)));
        return;
      }
      return this.finishWire(g, g.moved);
    }
    if (g.kind === "edge") {
      const s = this.local(e);
      const now = performance.now();
      const dbl = !!this.lastTap && now - this.lastTap.t < DOUBLE_MS && Math.hypot(s.x - this.lastTap.p.x, s.y - this.lastTap.p.y) < DOUBLE_PX;
      this.lastTap = dbl ? null : { t: now, p: s };
      if (dbl && store.canEdit()) ui.editingEdge.set(g.edge);
      return;
    }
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
    if (g.kind === "wire") this.finishWire(g, false);
    else if (g.kind !== "pan" && g.kind !== "edge") this.endGesture(g);
    this.c.ui.panning.set(this.space);
  };

  private onLeave = (e: PointerEvent) => {
    if (!this.g) {
      this.presence.setCursor(null);
      this.c.ui.hover.set(null);
    }
    void e;
  };

  // ---- hover and edges --------------------------------------------------------------------------

  /** Keeps ui.hover on the node under (or just around) the pointer, for its connector handles. Editors only. */
  private trackHover(e: PointerEvent, s: Point) {
    const { ui, store } = this.c;
    if (!store.canEdit() || this.space || ui.tool.get() === "hand" || e.buttons) {
      if (ui.hover.get()) ui.hover.set(null);
      return;
    }
    const onConn = this.connectorAt(e);
    if (onConn) return ui.hover.set(onConn.node);
    const hit = this.nodeNear(this.world(s), HOVER_PX / ui.view.get().zoom);
    ui.hover.set(hit ? hit.id : null);
  }

  private beginWire(e: PointerEvent, node: string | null, edge: string | null, end: "from" | "to") {
    const { ui, store } = this.c;
    let fixed: WireG["fixed"];
    let color: string | undefined;
    if (edge) {
      const rec = store.edgeRecords.get(edge);
      if (!rec) return;
      fixed = end === "to" ? rec.from : rec.to;
      ui.selectEdge(edge);
    } else {
      const rec = node ? store.records.get(node) : null;
      if (!rec) return;
      fixed = { node: rec.id, anchor: "auto" };
      if (rec.type === "note") color = rec.style.color;
    }
    e.preventDefault();
    e.stopPropagation();
    this.capture(e.pointerId);
    this.g = { kind: "wire", id: e.pointerId, start: this.local(e), moved: false, armed: false, fixed, edge, end, color };
  }

  private moveWire(g: WireG, s: Point) {
    if (!g.moved && !g.armed) {
      if (Math.hypot(s.x - g.start.x, s.y - g.start.y) < DRAG_SLOP) return;
      g.moved = true;
    }
    this.updateWire(g, this.world(s));
  }

  /** Points the free end at `w`: onto the node under it (pinned to a side near its connector), else the point. */
  private updateWire(g: WireG, w: Point) {
    const { ui } = this.c;
    const target = this.nodeNear(w, 4 / ui.view.get().zoom, g.fixed.node);
    const free: WireEnd = target ? { node: target.id, anchor: this.anchorNear(target, w) } : { point: w };
    ui.hover.set(target ? target.id : null);
    ui.wire.set(g.end === "to" ? { from: g.fixed, to: free, edge: g.edge, end: g.end } : { from: free, to: g.fixed, edge: g.edge, end: g.end });
  }

  /** Ends a wire gesture: adds the edge, reattaches the end, or makes a note on empty board, as one undo step. */
  private finishWire(g: WireG, commit: boolean) {
    const { ui, store } = this.c;
    const w = ui.wire.get();
    ui.wire.set(null);
    ui.hover.set(null);
    this.release(g.id);
    if (ui.tool.get() === "arrow") ui.tool.set("select");
    if (!commit || !w) return;
    const free = g.end === "to" ? w.to : w.from;
    if (g.edge) {
      const edge = g.edge;
      if ("node" in free) store.action(() => store.setEdgeEnd(edge, g.end, free));
      ui.selectEdge(edge);
      return;
    }
    if ("node" in free) {
      let id: string | null = null;
      store.action(() => (id = store.addEdge(g.fixed, free)));
      if (id) ui.selectEdge(id);
      return;
    }
    // Empty board: a new note there, connected to the source (one undo step), with its editor focused.
    const src = store.records.get(g.fixed.node);
    if (!src || pointInGeom(free.point, src, NEW_NOTE_PX / ui.view.get().zoom)) return;
    const by = store.session.user.get().id;
    const size = createNodeJSON("note", 0, 0, 0, by);
    const c = { x: src.x + src.w / 2, y: src.y + src.h / 2 };
    const dx = free.point.x - c.x;
    const dy = free.point.y - c.y;
    // Put the new note's near side on the drop point, facing back at the source.
    const at = Math.abs(dx) > Math.abs(dy) ? { x: free.point.x + Math.sign(dx) * (size.w / 2), y: free.point.y } : { x: free.point.x, y: free.point.y + Math.sign(dy || 1) * (size.h / 2) };
    const n = createNodeJSON("note", at.x, at.y, store.maxZ() + 1, by);
    if (src.type === "note" && src.style.color) Object.assign(n.style, { color: src.style.color });
    let made: { node: string; edge: string } | null = null;
    store.action(() => (made = store.addNodeWithEdge(g.fixed, n)));
    const got = made as { node: string; edge: string } | null;
    if (!got) return;
    ui.select([got.node]);
    ui.autoFocus.set(got.node);
    setTimeout(() => ui.autoFocus.get() === got.node && ui.autoFocus.set(null), 1500);
  }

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
      const g = this.g;
      if (g?.kind === "wire") {
        this.g = null;
        return run(() => this.finishWire(g, false));
      }
      if (ui.tool.get() === "arrow") return run(() => ui.tool.set("select"));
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
    if ((e.key === "Delete" || e.key === "Backspace") && ui.edgeSel.get()) return run(() => deleteSelectedEdge(this.c));
    if (e.key === "Enter" && !mod && ui.edgeSel.get() && !hasSel) return run(() => ui.editingEdge.set(ui.edgeSel.get()));
    if (mod && k === "d" && hasSel) return run(() => void duplicateSelection(this.c));
    if (mod && e.shiftKey && k === "l" && hasSel) return run(() => toggleLock(this.c));
    // Mod+] / Mod+[ turn the selection 15°. By physical key, so it works on every layout.
    if (mod && !e.altKey && (e.code === "BracketRight" || e.code === "BracketLeft") && hasSel)
      return run(() => void rotateSelection(this.c, e.code === "BracketRight" ? ROTATE_STEP : -ROTATE_STEP));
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
    if (k === "a" && !e.shiftKey) return run(() => ui.tool.set(ui.tool.get() === "arrow" ? "select" : "arrow"));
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
