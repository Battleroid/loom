// Screen-space selection frame with resize and rotate handles, plus the marquee. It lives inside .lc-viewport, so a
// press on a handle reaches the controller, which finds it by [data-handle] before hit testing. Positions go through
// CSSOM (Preact object style) and follow the view by subscription, without re-rendering the board.
import { CONNECTOR_OUT, sidePoint, SIDES, type Box } from "../geom/edges.ts";
import { boundsOf, centerOf, HANDLES, type Geom } from "../geom/transform.ts";
import { worldToScreen, type View } from "../geom/viewport.ts";
import { boxOf, pathOf, wirePath } from "../render/edgepath.ts";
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
  const hover = useSignal(ui.hover);
  const edgeSel = useSignal(ui.edgeSel);
  const wire = useSignal(ui.wire);
  const guides = useSignal(ui.guides);
  const tool = useSignal(ui.tool);
  useSignal(store.version);
  useSignal(store.edgeVersion);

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
            <span class="lc-handle lc-handle--rot" data-handle="rot" aria-label="Rotate (Shift snaps to 15°)" title="Rotate (Shift snaps to 15°)">
              <span class="pb-icon pb-icon--refresh" aria-hidden="true"></span>
            </span>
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

  // Connector dots on the hovered node (or the one selected node), and on the target of an edge being drawn.
  let connectors = null;
  const singleSel = recs.length === 1 && !readOnly ? recs[0] : null;
  const connNode = wire ? hover : (hover ?? singleSel?.id ?? null);
  const showConn = !readOnly && !!connNode && tool !== "hand" && (wire ? true : !gesture);
  if (showConn && connNode) {
    const g = boxOf(store, drag, connNode);
    if (g) {
      const knob = !wire && singleSel?.id === connNode && !singleSel.locked; // the rotate knob sits where "n" would
      const pinned = wire && "node" in (wire.end === "to" ? wire.to : wire.from) ? (wire.end === "to" ? wire.to : wire.from) : null;
      const pinnedSide = pinned && "node" in pinned && pinned.node === connNode ? pinned.anchor : null;
      connectors = (
        <div class={`lc-connectors${wire ? " is-target" : ""}`} data-connectors={connNode}>
          {wire && <TargetFrame g={g} view={view} />}
          {SIDES.filter((sd) => !(knob && sd === "n")).map((sd) => {
            const p = worldToScreen(view, sidePoint(g, sd, CONNECTOR_OUT / z));
            return (
              <span
                key={sd}
                class={`lc-connector${pinnedSide === sd ? " is-pinned" : ""}`}
                data-connector={sd}
                data-connector-node={connNode}
                title="Drag to connect"
                aria-label={`Connect from the ${SIDE_NAME[sd]} side`}
                style={{ transform: `translate(${p.x}px, ${p.y}px)` }}
              ></span>
            );
          })}
        </div>
      );
    }
  }

  // Ends of the selected edge, for reattaching.
  let ends = null;
  const er = edgeSel ? store.edgeRecords.get(edgeSel) : null;
  if (er && !readOnly) {
    const p = wire?.edge === er.id ? wirePath(store, drag, wire) : pathOf(store, drag, er);
    if (p) {
      const a = worldToScreen(view, p.p0);
      const b = worldToScreen(view, p.p3);
      ends = (
        <>
          <span class="lc-edge-end" data-edge-end="from" data-edge-id={er.id} title="Drag to reattach" aria-label="Arrow start" style={{ transform: `translate(${a.x}px, ${a.y}px)` }}></span>
          <span class="lc-edge-end" data-edge-end="to" data-edge-id={er.id} title="Drag to reattach" aria-label="Arrow end" style={{ transform: `translate(${b.x}px, ${b.y}px)` }}></span>
        </>
      );
    }
  }

  const lines = guides.map((gd, i) => {
    if (gd.axis === "x") {
      const a = worldToScreen(view, { x: gd.at, y: gd.from });
      return <span key={i} class="lc-guide lc-guide--x" data-guide="x" style={{ height: `${(gd.to - gd.from) * z}px`, transform: `translate(${a.x}px, ${a.y}px)` }}></span>;
    }
    const a = worldToScreen(view, { x: gd.from, y: gd.at });
    return <span key={i} class="lc-guide lc-guide--y" data-guide="y" style={{ width: `${(gd.to - gd.from) * z}px`, transform: `translate(${a.x}px, ${a.y}px)` }}></span>;
  });

  return (
    <div class="lc-interact">
      {lines}
      {/* Connectors before the frame, so a resize handle wins wherever the two hit areas meet. */}
      {connectors}
      {frame}
      {box}
      {ends}
    </div>
  );
}

const SIDE_NAME = { n: "top", e: "right", s: "bottom", w: "left" } as const;

/** Outline of the node an edge being drawn would attach to. */
function TargetFrame({ g, view }: { g: Box; view: View }) {
  const z = view.zoom;
  const c = worldToScreen(view, centerOf(g));
  const w = g.w * z;
  const h = g.h * z;
  return <div class="lc-wire-target" data-wire-target="" style={{ width: `${w}px`, height: `${h}px`, transform: `translate(${c.x - w / 2}px, ${c.y - h / 2}px) rotate(${g.rot ?? 0}deg)` }}></div>;
}
