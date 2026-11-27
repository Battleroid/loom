import { addNodeAtCenter } from "../store/actions.ts";
import type { BoardStore } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { NOTE_COLORS, noteColor } from "../nodes/note.tsx";
import { MediaTool } from "../media/tool.tsx";

/** Floating toolbar (editors only). [data-tool=note] adds a note in the middle of the view. */
export function Toolbar({ store, ui }: { store: BoardStore; ui: UIState }) {
  const tool = useSignal(ui.tool);
  const selection = useSignal(ui.selection);
  useSignal(store.version);
  const notes = [...selection].map((id) => store.records.get(id)).filter((r) => r?.type === "note");
  const current = notes.length ? noteColor(notes[0]!.style.color) : null;
  return (
    <div class="lc-dock">
      {current && (
        <div class="lc-palette" role="group" aria-label="Note colour">
          {NOTE_COLORS.map((c) => (
            <button
              type="button"
              class={`lc-swatch lc-paper--${c}`}
              data-color={c}
              aria-label={c}
              aria-pressed={current === c}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => store.setStyle(notes.map((n) => n!.id), { color: c })}
            ></button>
          ))}
        </div>
      )}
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
      <button
        type="button"
        class="pb-btn pb-btn--sm pb-btn--primary"
        data-tool="note"
        onClick={() => {
          ui.tool.set("select");
          addNodeAtCenter({ store, ui }, "note");
        }}
        title="Add a note (or double-click the board)"
      >
        <span class="pb-icon pb-icon--plus" aria-hidden="true"></span>
        Note
      </button>
      <MediaTool store={store} ui={ui} />
      <span class="lc-toolbar__sep" aria-hidden="true"></span>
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
