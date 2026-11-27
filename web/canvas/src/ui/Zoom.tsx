import { centerOn, screenToWorld, zoomAt } from "../geom/viewport.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";

/** Zoom out / level / in, for everyone (viewers included). Clicking the level resets to 100 %. */
export function ZoomControls({ ui }: { ui: UIState }) {
  const v = useSignal(ui.view);
  const size = useSignal(ui.size);
  const mid = { x: size.w / 2, y: size.h / 2 };
  const step = (f: number) => ui.view.set(zoomAt(ui.view.get(), mid, ui.view.get().zoom * f));
  return (
    <div class="lc-zoom" role="group" aria-label="Zoom">
      <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" aria-label="Zoom out" onClick={() => step(1 / 1.25)}>
        <span class="pb-icon pb-icon--minus" aria-hidden="true"></span>
      </button>
      <button
        type="button"
        class="pb-btn pb-btn--sm pb-btn--ghost lc-zoom__level"
        title="Reset to 100%"
        onClick={() => ui.view.set(centerOn(screenToWorld(ui.view.get(), mid), size.w, size.h, 1))}
      >
        {Math.round(v.zoom * 100)}%
      </button>
      <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" aria-label="Zoom in" onClick={() => step(1.25)}>
        <span class="pb-icon pb-icon--plus" aria-hidden="true"></span>
      </button>
    </div>
  );
}
