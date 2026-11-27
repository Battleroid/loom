// Screen-space selection frame with resize and rotate handles, plus the marquee. It lives inside .lc-viewport, so a
// press on a handle reaches the controller, which finds it by [data-handle] before hit testing. Positions go through
// CSSOM (Preact object style) and follow the view by subscription, without re-rendering the board.
import { boundsOf, centerOf, HANDLES, type Geom } from "../geom/transform.ts";
import { worldToScreen } from "../geom/viewport.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";

const HANDLE_LABEL: Record<string, string> = {
  nw: "Resize from the top left",
  n: "Resize from the top",
  ne: "Resize from the top right",
  e: "Resize from the right",
  se: "Resize from the bottom right",
  s: "Resize from the bottom",
  sw: "Resize from the bottom left",
  w: "Resize from the left",
};

export function SelectionLayer({ store, ui, readOnly }: { store: BoardStore; ui: UIState; readOnly: boolean }) {
  const view = useSignal(ui.view);
  const selection = useSignal(ui.selection);
  const drag = useSignal(ui.drag);
  const gesture = useSignal(ui.gesture);
  const marquee = useSignal(ui.marquee);
  useSignal(store.version);

  const recs = [...selection].map((id) => store.records.get(id)).filter((r): r is NodeRec => !!r);
  const geoms: Geom[] = recs.map((r) => drag?.get(r.id) ?? { x: r.x, y: r.y, w: r.w, h: r.h, rot: r.rot });
  const z = view.zoom;

  let frame = null;
  if (geoms.length && gesture !== "marquee") {
    const single = geoms.length === 1;
    const g = single ? geoms[0] : { ...boundsOf(geoms)!, rot: 0 };
    const c = worldToScreen(view, centerOf(g));
    const w = g.w * z;
    const h = g.h * z;
    const canTransform = !readOnly && !recs.some((r) => r.locked) && gesture !== "move";
    const small = Math.min(w, h) < 28;
    frame = (
      <div
        class={`lc-frame${single ? " lc-frame--single" : ""}${gesture ? " is-active" : ""}`}
        data-selection-frame=""
        style={{ width: `${w}px`, height: `${h}px`, transform: `translate(${c.x - w / 2}px, ${c.y - h / 2}px) rotate(${g.rot}deg)` }}
      >
        {canTransform && (
          <>
            {HANDLES.filter((hd) => !small || hd.length === 2).map((hd) => (
              <span key={hd} class="lc-handle" data-handle={hd} aria-label={HANDLE_LABEL[hd]} title={HANDLE_LABEL[hd]}></span>
            ))}
            <span class="lc-handle__stem" aria-hidden="true"></span>
            <span class="lc-handle lc-handle--rot" data-handle="rot" aria-label="Rotate (Shift snaps to 15°)" title="Rotate (Shift snaps to 15°)"></span>
          </>
        )}
      </div>
    );
  }

  let box = null;
  if (marquee) {
    const a = worldToScreen(view, { x: marquee.x, y: marquee.y });
    box = <div class="lc-marquee" data-marquee="" style={{ width: `${marquee.w * z}px`, height: `${marquee.h * z}px`, transform: `translate(${a.x}px, ${a.y}px)` }}></div>;
  }

  return (
    <div class="lc-interact">
      {frame}
      {box}
    </div>
  );
}
