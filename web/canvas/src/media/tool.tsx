// Toolbar "Add media": a file picker whose files land in the middle of the view. Toolbar.tsx mounts it with one
// line; at merge it can move onto M2's registerTool({id: "media", run: () => pickFiles(...)}).
import { useRef } from "preact/hooks";
import { screenToWorld } from "../geom/viewport.ts";
import type { BoardStore } from "../store/board.ts";
import type { UIState } from "../store/ui.ts";
import { addFiles } from "./ingest.ts";

function centre(ui: UIState) {
  const { w, h } = ui.size.get();
  return screenToWorld(ui.view.get(), { x: w / 2, y: h / 2 });
}

/** Opens a picker without a mounted input (for registerTool's run()). */
export function pickFiles(store: BoardStore, ui: UIState) {
  const input = document.createElement("input");
  input.type = "file";
  input.multiple = true;
  input.addEventListener("change", () => addFiles([...(input.files ?? [])], centre(ui), { store, ui, boardId: store.session.boardId }), { once: true });
  input.click();
}

export function MediaTool({ store, ui }: { store: BoardStore; ui: UIState }) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <button
        type="button"
        class="pb-btn pb-btn--sm"
        data-tool="media"
        onClick={() => {
          ui.tool.set("select");
          input.current?.click();
        }}
        title="Add images, video, audio or files (or drop them on the board)"
      >
        <span class="pb-icon pb-icon--image" aria-hidden="true"></span>
        Media
      </button>
      <input
        ref={input}
        type="file"
        multiple
        hidden
        data-media-input=""
        aria-label="Add media"
        onChange={() => {
          const el = input.current;
          if (!el) return;
          const files = [...(el.files ?? [])];
          el.value = "";
          addFiles(files, centre(ui), { store, ui, boardId: store.session.boardId });
        }}
      />
    </>
  );
}
