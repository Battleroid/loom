// Extension seams for the canvas chrome. Feature modules (M4 media upload, M5 embeds, later milestones) call these
// from their own files, imported once from nodes/builtin.ts or main.tsx, and never edit Toolbar.tsx or Board.tsx.
//
//   registerTool({id, label, icon, run, editorsOnly})   a button in the bottom toolbar ([data-tool=<id>])
//   registerOverlay(Component)                           floating UI mounted inside .lc-board, above the viewport
//
// Both lists are signals, so a registration that lands after the first render still shows up.
import type { ComponentType } from "preact";
import type { BoardStore } from "../store/board.ts";
import type { Session } from "../store/session.ts";
import { Signal } from "../store/signal.ts";
import type { UIState } from "../store/ui.ts";

/** What a tool's `run` and an overlay receive. */
export interface ChromeContext {
  store: BoardStore;
  ui: UIState;
  session: Session;
  /** True for viewers and after access was lost (4003/4004). */
  readOnly: boolean;
}

export interface ToolDef {
  /** Stable id; the button carries data-tool=<id>. */
  id: string;
  label: string;
  /** Kit icon name without the prefix, e.g. "upload" for pb-icon--upload. Optional. */
  icon?: string;
  /** Called on click. The ctx is current at click time. */
  run(ctx: ChromeContext): void;
  /** Default true: hidden for viewers. Tools with editorsOnly: false show in the viewer toolbar too. */
  editorsOnly?: boolean;
  /** Sort key within the toolbar's tool group (default 100; the built-in Note is 0). */
  order?: number;
}

export type OverlayComponent = ComponentType<ChromeContext>;

export const tools = new Signal<readonly ToolDef[]>([]);
export const overlays = new Signal<readonly OverlayComponent[]>([]);

/** Adds (or replaces, by id) a toolbar button. */
export function registerTool(def: ToolDef) {
  const next = tools.get().filter((t) => t.id !== def.id);
  next.push(def);
  next.sort((a, b) => (a.order ?? 100) - (b.order ?? 100));
  tools.set(next);
}

/** Mounts a component in the board chrome layer. It positions itself (CSSOM only) and handles its own pointer events. */
export function registerOverlay(c: OverlayComponent) {
  if (overlays.get().includes(c)) return;
  overlays.set([...overlays.get(), c]);
}

/**
 * A board-wide choice in the Board menu (editors), stored in the doc's meta by the feature itself. M5 link cards
 * register "New link cards" (meta.linkShow). Options render as one radio group under the theme and background.
 */
export interface BoardSettingDef {
  /** Stable id; the group carries data-board-setting=<id>, each option data-board-setting-option=<option id>. */
  id: string;
  label: string;
  options: readonly { id: string; label: string; hint?: string }[];
  /** The option in effect for this board. */
  get(store: BoardStore): string;
  set(store: BoardStore, option: string): void;
  order?: number;
}

export const boardSettings = new Signal<readonly BoardSettingDef[]>([]);

/** Adds (or replaces, by id) a group in the Board menu. */
export function registerBoardSetting(def: BoardSettingDef) {
  const next = boardSettings.get().filter((s) => s.id !== def.id);
  next.push(def);
  next.sort((a, b) => (a.order ?? 100) - (b.order ?? 100));
  boardSettings.set(next);
}
