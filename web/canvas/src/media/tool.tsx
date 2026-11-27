// Toolbar "Media": a registered tool that opens a file picker. Picked files land in the middle of the view.
// The picker input stays mounted, hidden, through an overlay, so tests can target input[data-media-input]
// with setInputFiles.
import { screenToWorld } from "../geom/viewport.ts";
import type { UIState } from "../store/ui.ts";
import { registerOverlay, registerTool, type ChromeContext } from "../ui/registry.ts";
import { addFiles } from "./ingest.ts";

function centre(ui: UIState) {
  const { w, h } = ui.size.get();
  return screenToWorld(ui.view.get(), { x: w / 2, y: h / 2 });
}

function MediaInput({ store, ui, readOnly }: ChromeContext) {
  if (readOnly) return null;
  return (
    <input
      type="file"
      multiple
      hidden
      data-media-input=""
      aria-label="Add media"
      onChange={(e) => {
        const el = e.currentTarget;
        const files = [...(el.files ?? [])];
        el.value = "";
        addFiles(files, centre(ui), { store, ui, boardId: store.session.boardId });
      }}
    />
  );
}

registerOverlay(MediaInput);
registerTool({
  id: "media",
  label: "Media",
  icon: "image",
  order: 10,
  run: ({ ui }) => {
    ui.tool.set("select");
    document.querySelector<HTMLInputElement>("input[data-media-input]")?.click();
  },
});
