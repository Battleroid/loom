// Local view and interaction state. None of it is in the doc; presence publishes some of it.
import { HOME, type View } from "../geom/viewport.ts";
import type { Point, Rect } from "../geom/rect.ts";
import type { Geom } from "../geom/transform.ts";
import { sameSet, Signal } from "./signal.ts";
import { LOD_ZOOM, type NodeLod } from "../nodes/registry.ts";

export type Tool = "select" | "hand";
export type Gesture = "move" | "resize" | "rotate" | "marquee" | null;

/** An open context menu: where (px relative to .lc-board) and the world point it was opened on. */
export interface MenuAt {
  x: number;
  y: number;
  world: Point;
}

const sameView = (a: View, b: View) => a.x === b.x && a.y === b.y && a.zoom === b.zoom;

export class UIState {
  /** World -> screen mapping of the viewport. */
  readonly view = new Signal<View>(HOME, sameView);
  /** Viewport size in CSS px. */
  readonly size = new Signal<{ w: number; h: number }>({ w: 0, h: 0 }, (a, b) => a.w === b.w && a.h === b.h);
  readonly selection = new Signal<ReadonlySet<string>>(new Set(), sameSet);
  /** Node whose editor has focus. */
  readonly editing = new Signal<string | null>(null);
  /** Node created by this client whose editor should take focus once it mounts. */
  readonly autoFocus = new Signal<string | null>(null);
  readonly tool = new Signal<Tool>("select");
  /** Geometry shown while a move, resize or rotate runs, ahead of the throttled doc writes. */
  readonly drag = new Signal<ReadonlyMap<string, Geom> | null>(null);
  /** The pointer gesture in progress. */
  readonly gesture = new Signal<Gesture>(null);
  /** World rect of the marquee being drawn. */
  readonly marquee = new Signal<Rect | null>(null);
  /** True while a pan gesture (space, middle button, hand tool) is in progress or armed. */
  readonly panning = new Signal(false);
  /** Level of detail for node rendering; flips only when the zoom crosses LOD_ZOOM. */
  readonly lod = new Signal<NodeLod>("full");
  readonly contextMenu = new Signal<MenuAt | null>(null);
  readonly helpOpen = new Signal(false);
  readonly minimap = new Signal(false);
  /** Notes that should re-measure their auto height now (bumped by local font and size changes). */
  readonly grow = new Signal<{ ids: ReadonlySet<string> } | null>(null);

  constructor() {
    this.view.subscribe((v) => this.lod.set(v.zoom < LOD_ZOOM ? "card" : "full"));
  }

  select(ids: Iterable<string>) {
    this.selection.set(new Set(ids));
  }
}
