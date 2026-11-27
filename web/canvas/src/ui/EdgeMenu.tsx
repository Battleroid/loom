// The node menu for a selected edge (editors): ink, line shape (curve, straight, sketch), arrowhead, dash, label,
// reverse and delete. It floats above the edge like the node menu does above nodes, and keeps focus where it is.
import { useLayoutEffect, useRef } from "preact/hooks";
import { pathBounds } from "../geom/edges.ts";
import { worldToScreen } from "../geom/viewport.ts";
import { pathOf } from "../render/edgepath.ts";
import { EDGE_COLORS, edgeColor } from "../render/themes.ts";
import { deleteSelectedEdge, reverseSelectedEdge, styleSelectedEdge } from "../store/actions.ts";
import type { BoardStore } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { Seg } from "./NodeMenu.tsx";

const GAP = 14;
const EDGE = 8;

/** Small line glyphs drawn in SVG (the kit has no arrow or line-style icons). */
function Glyph({ kind }: { kind: "curve" | "straight" | "sketch" | "head" | "dash" | "reverse" }) {
  const d: Record<string, string> = {
    curve: "M3 14C7 14 7 4 15 4",
    straight: "M3 14L15 4",
    sketch: "M3 14C7 13.5 8 5 15 4M3.6 13.2C7.5 14.2 7.2 4.6 14.6 4.8",
    head: "M3 9H13M10 5.5L14 9L10 12.5",
    dash: "M2 9H5M7.5 9H10.5M13 9H16",
    reverse: "M4 6H14L11 3M14 12H4L7 15",
  };
  return (
    <svg class="lc-glyph" viewBox="0 0 18 18" width="18" height="18" aria-hidden="true">
      <path d={d[kind]} />
    </svg>
  );
}

export function EdgeMenu({ store, ui, readOnly }: { store: BoardStore; ui: UIState; readOnly: boolean }) {
  const view = useSignal(ui.view);
  const sel = useSignal(ui.edgeSel);
  const wire = useSignal(ui.wire);
  const gesture = useSignal(ui.gesture);
  const ctxMenu = useSignal(ui.contextMenu);
  const size = useSignal(ui.size);
  const drag = useSignal(ui.drag);
  useSignal(store.edgeVersion);
  useSignal(store.version);
  const ref = useRef<HTMLDivElement>(null);

  const rec = sel ? store.edgeRecords.get(sel) : null;
  const path = rec ? pathOf(store, drag, rec) : null;
  const hidden = readOnly || !rec || !path || !!wire || gesture != null || ctxMenu != null;

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !path) return;
    const b = pathBounds(path);
    const tl = worldToScreen(view, { x: b.x, y: b.y });
    const br = worldToScreen(view, { x: b.x + b.w, y: b.y + b.h });
    const mw = el.offsetWidth;
    const mh = el.offsetHeight;
    let top = tl.y - GAP - mh;
    if (top < EDGE) top = Math.min(br.y + GAP, size.h - mh - 88);
    top = Math.max(EDGE, top);
    const left = Math.min(Math.max(EDGE, (tl.x + br.x) / 2 - mw / 2), Math.max(EDGE, size.w - mw - EDGE));
    el.style.setProperty("transform", `translate(${Math.round(left)}px, ${Math.round(top)}px)`);
  });

  if (hidden || !rec) return null;
  const c = { store, ui };
  const st = rec.style;
  const color = edgeColor(st.color);
  const shape = st.curve === false ? "straight" : st.sketch ? "sketch" : "curve";
  const head = st.head !== "none";
  return (
    <div ref={ref} class="lc-nodemenu lc-edgemenu" data-node-menu="" data-edge-menu={rec.id} role="toolbar" aria-label="Arrow" onMouseDown={(e) => e.preventDefault()}>
      <div class="lc-nodemenu__row">
        <div class="lc-palette" role="group" aria-label="Arrow colour">
          {EDGE_COLORS.map((col) => (
            <button
              key={col}
              type="button"
              class={`lc-swatch lc-swatch--ink lc-ink--${col}`}
              data-edge-color={col}
              aria-label={col}
              title={col}
              aria-pressed={color === col}
              onClick={() => styleSelectedEdge(c, { color: col === "ink" ? undefined : col })}
            ></button>
          ))}
        </div>
        <span class="lc-nodemenu__sep" aria-hidden="true"></span>
        <Seg
          label="Line"
          name="lc-em-shape"
          group="shape"
          value={shape}
          options={(["curve", "straight", "sketch"] as const).map((v) => ({ value: v, label: <Glyph kind={v} />, title: v === "curve" ? "Curved" : v === "straight" ? "Straight" : "Sketched", attrs: { "data-edge-curve": v } }))}
          onPick={(v) => styleSelectedEdge(c, { curve: v !== "straight", sketch: v === "sketch" ? true : undefined })}
        />
        <span class="lc-nodemenu__sep" aria-hidden="true"></span>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" data-edge-action="head" aria-pressed={head} title="Arrowhead" aria-label="Arrowhead" onClick={() => styleSelectedEdge(c, { head: head ? "none" : "arrow" })}>
          <Glyph kind="head" />
        </button>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" data-edge-action="dash" aria-pressed={!!st.dash} title="Dashed" aria-label="Dashed" onClick={() => styleSelectedEdge(c, { dash: st.dash ? undefined : true })}>
          <Glyph kind="dash" />
        </button>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon" data-edge-action="reverse" title="Reverse direction" aria-label="Reverse direction" onClick={() => reverseSelectedEdge(c)}>
          <Glyph kind="reverse" />
        </button>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost" data-edge-action="label" title="Label (Enter)" onClick={() => ui.editingEdge.set(rec.id)}>
          Label
        </button>
        <span class="lc-nodemenu__sep" aria-hidden="true"></span>
        <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon lc-danger" data-edge-action="delete" title="Delete (Delete)" aria-label="Delete arrow" onClick={() => deleteSelectedEdge(c)}>
          <span class="pb-icon pb-icon--trash" aria-hidden="true"></span>
        </button>
      </div>
    </div>
  );
}
