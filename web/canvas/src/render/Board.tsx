// The canvas tree:
//
//   .lc-board
//     .lc-viewport                pointer/wheel surface, dotted grid background (CSS vars set through CSSOM)
//       .lc-world                 transform: translate(x,y) scale(z), set with style.setProperty on view change
//         svg.lc-edges            world-space edge layer (M3 draws edges here)
//         .lc-nodes               culled nodes, each .lc-node absolutely positioned by transform
//       .lc-overlay               screen-space layer for remote presence (M3), pointer-events: none
//     toolbar, zoom, connection status, notice
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Awareness } from "y-protocols/awareness";
import { gridStep, visibleWorldRect, worldTransform } from "../geom/viewport.ts";
import { Interaction } from "../interact/controller.ts";
import type { Presence } from "../presence/presence.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { Session } from "../store/session.ts";
import type { UIState } from "../store/ui.ts";
import { ConnStatus, BoardNoticeView } from "../ui/Status.tsx";
import { Toolbar } from "../ui/Toolbar.tsx";
import { ZoomControls } from "../ui/Zoom.tsx";
import { overlays } from "../ui/registry.ts";
import { NodeView } from "./NodeView.tsx";

export interface BoardProps {
  store: BoardStore;
  ui: UIState;
  session: Session;
  presence: Presence;
  awareness: Awareness;
}

const CULL_MARGIN = 400; // screen px rendered beyond each edge

/** Records to mount: those in (or near) the viewport, plus anything selected, edited or dragged. */
function useVisible(store: BoardStore, ui: UIState): NodeRec[] {
  const compute = () => {
    const { w, h } = ui.size.get();
    const ids = store.index.query(visibleWorldRect(ui.view.get(), w || innerWidth, h || innerHeight, CULL_MARGIN));
    for (const id of ui.selection.get()) ids.add(id);
    const ed = ui.editing.get();
    if (ed) ids.add(ed);
    const out: NodeRec[] = [];
    for (const r of store.records.values()) if (ids.has(r.id)) out.push(r);
    return out;
  };
  const [list, setList] = useState(compute);
  useEffect(() => {
    let prev = list;
    const run = () => {
      const next = compute();
      if (next.length !== prev.length || next.some((r, i) => r !== prev[i])) setList((prev = next));
    };
    const offs = [store.version.subscribe(run), ui.view.subscribe(run), ui.size.subscribe(run), ui.selection.subscribe(run), ui.editing.subscribe(run)];
    run();
    return () => offs.forEach((f) => f());
  }, [store, ui]);
  return list;
}

export function Board({ store, ui, session, presence, awareness }: BoardProps) {
  const viewport = useRef<HTMLDivElement>(null);
  const world = useRef<HTMLDivElement>(null);
  const overlay = useRef<HTMLDivElement>(null);
  const role = useSignal(session.role);
  const status = useSignal(session.status);
  const readOnly = role === "viewer" || status === "forbidden";
  const selection = useSignal(ui.selection);
  const editing = useSignal(ui.editing);
  const autoFocus = useSignal(ui.autoFocus);
  const drag = useSignal(ui.drag);
  const panning = useSignal(ui.panning);
  const tool = useSignal(ui.tool);
  const lod = useSignal(ui.lod);
  const extraOverlays = useSignal(overlays);
  const visible = useVisible(store, ui);

  // World transform and grid follow the view without re-rendering the tree.
  useLayoutEffect(() => {
    const vp = viewport.current!;
    const wl = world.current!;
    const apply = () => {
      const v = ui.view.get();
      wl.style.setProperty("transform", worldTransform(v));
      const step = gridStep(v.zoom);
      vp.style.setProperty("--lc-grid-step", `${step}px`);
      vp.style.setProperty("--lc-grid-x", `${((v.x % step) + step) % step}px`);
      vp.style.setProperty("--lc-grid-y", `${((v.y % step) + step) % step}px`);
    };
    apply();
    return ui.view.subscribe(apply);
  }, [ui]);

  useLayoutEffect(() => {
    const vp = viewport.current!;
    const measure = () => ui.size.set({ w: vp.clientWidth, h: vp.clientHeight });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(vp);
    return () => ro.disconnect();
  }, [ui]);

  useEffect(() => {
    const it = new Interaction(viewport.current!, { store, ui }, presence);
    const unmount = presence.mount({ overlay: overlay.current!, view: ui.view, awareness, selfId: awareness.clientID });
    return () => {
      it.destroy();
      unmount();
    };
  }, [store, ui, presence, awareness]);

  // Drop selection entries whose nodes were deleted (here or remotely).
  useEffect(
    () =>
      store.version.subscribe(() => {
        const sel = ui.selection.get();
        if ([...sel].some((id) => !store.records.has(id))) ui.select([...sel].filter((id) => store.records.has(id)));
        const ed = ui.editing.get();
        if (ed && !store.records.has(ed)) ui.editing.set(null);
      }),
    [store, ui],
  );

  // Role can change mid-session (4012): a new viewer drops out of edit mode and tools.
  useEffect(() => {
    if (readOnly) {
      ui.tool.set("select");
      ui.drag.set(null);
    }
  }, [readOnly, ui]);

  const empty = store.records.size === 0;
  const vpClass = `lc-viewport${panning ? " is-panning" : ""}${tool === "hand" ? " is-hand" : ""}${drag ? " is-dragging" : ""}`;
  return (
    <div class="lc-board" data-readonly={readOnly ? "" : undefined}>
      <div ref={viewport} class={vpClass} aria-label="Board" role="application">
        <div ref={world} class="lc-world">
          <svg class="lc-edges" aria-hidden="true" width="1" height="1">
            <g data-edges=""></g>
          </svg>
          <div class="lc-nodes">
            {visible.map((r) => {
              const p = drag?.get(r.id);
              return (
                <NodeView
                  key={r.id}
                  rec={r}
                  x={p ? p.x : r.x}
                  y={p ? p.y : r.y}
                  selected={selection.has(r.id)}
                  editing={editing === r.id}
                  autoFocus={autoFocus === r.id}
                  readOnly={readOnly}
                  lod={lod}
                  store={store}
                  ui={ui}
                />
              );
            })}
          </div>
        </div>
        <div ref={overlay} class="lc-overlay" aria-hidden="true"></div>
        {empty && (
          <p class="lc-empty">{readOnly ? "Nothing on this board yet." : "Double-click anywhere to add a note."}</p>
        )}
      </div>
      <Toolbar store={store} ui={ui} session={session} readOnly={readOnly} />
      {extraOverlays.map((O, i) => (
        <O key={i} store={store} ui={ui} session={session} readOnly={readOnly} />
      ))}
      <div class="lc-corner">
        {role === "viewer" && <span class="lc-viewonly">view only</span>}
        <ConnStatus session={session} />
      </div>
      <ZoomControls ui={ui} />
      <BoardNoticeView session={session} />
    </div>
  );
}
