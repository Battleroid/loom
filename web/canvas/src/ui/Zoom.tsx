import { screenToWorld, zoomAt, centerOn } from "../geom/viewport.ts";
import { zoomToFit } from "../store/actions.ts";
import type { BoardStore } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { Minimap } from "./Minimap.tsx";
import { keyLabel } from "./shortcuts.ts";

/** Zoom out / level / in, fit, minimap and the shortcut sheet, for everyone (viewers included). */
export function ZoomControls({ ui, store }: { ui: UIState; store: BoardStore }) {
  const v = useSignal(ui.view);
  const size = useSignal(ui.size);
  const mini = useSignal(ui.minimap);
  const mid = { x: size.w / 2, y: size.h / 2 };
  const step = (f: number) => ui.view.set(zoomAt(ui.view.get(), mid, ui.view.get().zoom * f));
  return (
    <div class="lc-navdock">
      {mini && <Minimap store={store} ui={ui} />}
      <div class="lc-zoom" role="group" aria-label="Zoom">
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" aria-label="Zoom out" title="Zoom out" onClick={() => step(1 / 1.25)}>
          <span class="pb-icon pb-icon--minus" aria-hidden="true"></span>
        </button>
        <button
          type="button"
          class="pb-btn pb-btn--sm pb-btn--ghost lc-zoom__level"
          title={`Reset to 100% (${keyLabel("Mod")}+0)`}
          onClick={() => ui.view.set(centerOn(screenToWorld(ui.view.get(), mid), size.w, size.h, 1))}
        >
          {Math.round(v.zoom * 100)}%
        </button>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" aria-label="Zoom in" title="Zoom in" onClick={() => step(1.25)}>
          <span class="pb-icon pb-icon--plus" aria-hidden="true"></span>
        </button>
        <span class="lc-zoom__sep" aria-hidden="true"></span>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" data-zoom="fit" aria-label="Zoom to fit" title="Zoom to fit (Shift+1)" onClick={() => zoomToFit({ store, ui })}>
          <span class="pb-icon pb-icon--fullscreen" aria-hidden="true"></span>
        </button>
        <button
          type="button"
          class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon"
          data-zoom="minimap"
          aria-label="Minimap"
          title="Minimap"
          aria-pressed={mini}
          onClick={() => ui.minimap.set(!mini)}
        >
          <span class="pb-icon pb-icon--pip" aria-hidden="true"></span>
        </button>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" data-help="" aria-label="Keyboard shortcuts" title="Keyboard shortcuts (?)" onClick={() => ui.helpOpen.set(true)}>
          <span class="pb-icon pb-icon--keyboard" aria-hidden="true"></span>
        </button>
      </div>
    </div>
  );
}
