import type { ComponentChildren } from "preact";
import { addNodeAtCenter } from "../store/actions.ts";
import type { BoardStore } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { Session } from "../store/session.ts";
import type { UIState } from "../store/ui.ts";
import { tools, type ChromeContext, type ToolDef } from "./registry.ts";

export interface ToolbarProps {
  store: BoardStore;
  ui: UIState;
  session: Session;
  readOnly: boolean;
  /** The board background menu (editors). */
  boardMenu?: ComponentChildren;
}

/** A registered tool. It reads as pressed while ui.tool is its id (tools that are modes, such as Arrow). */
function ToolButton({ def, ctx, pressed }: { def: ToolDef; ctx: ChromeContext; pressed?: boolean }) {
  return (
    <button type="button" class="pb-btn pb-btn--sm" data-tool={def.id} title={def.label} aria-pressed={pressed || undefined} onClick={() => def.run(ctx)}>
      {def.icon && <span class={`pb-icon pb-icon--${def.icon}`} aria-hidden="true"></span>}
      {def.label}
    </button>
  );
}

/**
 * Floating toolbar. Editors get select/pan, Note ([data-tool=note]), registered tools and undo/redo. Viewers only see
 * it when a registered tool has editorsOnly: false.
 */
export function Toolbar({ store, ui, session, readOnly, boardMenu }: ToolbarProps) {
  const tool = useSignal(ui.tool);
  const registered = useSignal(tools);
  const ctx: ChromeContext = { store, ui, session, readOnly };
  const extra = registered.filter((t) => !readOnly || t.editorsOnly === false);
  if (readOnly) {
    if (!extra.length) return null;
    return (
      <div class="lc-dock">
        <div class="lc-toolbar" role="toolbar" aria-label="Board tools">
          {extra.map((t) => (
            <ToolButton key={t.id} def={t} ctx={ctx} pressed={tool === t.id} />
          ))}
        </div>
      </div>
    );
  }
  return (
    <div class="lc-dock">
      <div class="lc-toolbar" role="toolbar" aria-label="Board tools">
        <div class="lc-toolbar__group">
          <button type="button" class="pb-btn pb-btn--sm" data-tool="select" aria-pressed={tool === "select"} onClick={() => ui.tool.set("select")} title="Select (V)">
            Select
          </button>
          <button type="button" class="pb-btn pb-btn--sm" data-tool="hand" aria-pressed={tool === "hand"} onClick={() => ui.tool.set("hand")} title="Pan (H, or hold Space)">
            <span class="pb-icon pb-icon--grip" aria-hidden="true"></span>
            Pan
          </button>
        </div>
        <span class="lc-toolbar__sep" aria-hidden="true"></span>
        <div class="lc-toolbar__group">
          <button
            type="button"
            class="pb-btn pb-btn--sm pb-btn--primary"
            data-tool="note"
            onClick={() => {
              ui.tool.set("select");
              addNodeAtCenter({ store, ui }, "note");
            }}
            title="Add a note (N, or double-click the board)"
          >
            <span class="pb-icon pb-icon--plus" aria-hidden="true"></span>
            Note
          </button>
          {extra.map((t) => (
            <ToolButton key={t.id} def={t} ctx={ctx} pressed={tool === t.id} />
          ))}
        </div>
        <span class="lc-toolbar__sep" aria-hidden="true"></span>
        {boardMenu}
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost" onClick={() => store.undoLast()} title="Undo (Ctrl+Z)">
          Undo
        </button>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost" onClick={() => store.redoLast()} title="Redo (Ctrl+Shift+Z)">
          Redo
        </button>
      </div>
    </div>
  );
}
