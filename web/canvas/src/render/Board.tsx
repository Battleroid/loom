// The canvas tree:
//
//   .lc-board
//     .lc-viewport[data-bg]       pointer/wheel surface and background (CSS vars set through CSSOM)
//       .lc-world.lc-world--edges the same transform: the edge canvas (Edges.tsx), a layer of its own under the nodes
//       .lc-world                 transform: translate(x,y) scale(z), set with style.setProperty on view change
//         .lc-edges               edge hooks ([data-edge-id], hidden) and the edge being drawn
//         .lc-edge-labels         edge labels at each curve's midpoint
//         .lc-nodes               culled nodes, each .lc-node absolutely positioned by transform
//       .lc-overlay               screen-space layer for remote presence (M3), pointer-events: none
//       .lc-interact              selection frame, handles and marquee (screen space; handles take pointer events)
//     node menu, context menu, toolbar, zoom and minimap, status, notice, help, registered overlays
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Awareness } from "y-protocols/awareness";
import { gridStep, visibleWorldRect, worldTransform } from "../geom/viewport.ts";
import { Interaction } from "../interact/controller.ts";
import { mountClipboard } from "../interact/clipboard.ts";
import { growListeners } from "../nodes/note.tsx";
import type { Presence } from "../presence/presence.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { Session } from "../store/session.ts";
import type { UIState } from "../store/ui.ts";
import { rememberView } from "../store/viewmemory.ts";
import { BoardMenu, useBoardBg, useBoardTheme } from "../ui/BoardMenu.tsx";
import "../ui/arrowtool.ts"; // toolbar "Arrow" tool
import { ContextMenu } from "../ui/ContextMenu.tsx";
import { HelpSheet } from "../ui/Help.tsx";
import { NodeMenu } from "../ui/NodeMenu.tsx";
import { EdgeMenu } from "../ui/EdgeMenu.tsx";
import { SelectionLayer } from "../ui/SelectionFrame.tsx";
import { ConnStatus, BoardNoticeView } from "../ui/Status.tsx";
import { Toolbar } from "../ui/Toolbar.tsx";
import { ZoomControls } from "../ui/Zoom.tsx";
import { overlays } from "../ui/registry.ts";
import { NodeView } from "./NodeView.tsx";
import { EdgeLayer } from "./Edges.tsx";
import { themePattern } from "./themes.ts";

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
    // Iterating records keeps a stable (insertion) order, so Preact never reorders DOM nodes on pan.
    for (const r of store.records.values()) if (ids.has(r.id)) out.push(r);
    return out;
  };
  const [list, setList] = useState(compute);
  useEffect(() => {
    let prev = list;
    let raf = 0;
    const run = () => {
      raf = 0;
      const next = compute();
      if (next.length !== prev.length || next.some((r, i) => r !== prev[i])) setList((prev = next));
    };
    // View changes arrive per pointer move; recompute the culled set at most once per frame.
    const soon = () => {
      if (!raf) raf = requestAnimationFrame(run);
    };
    const offs = [store.version.subscribe(run), ui.view.subscribe(soon), ui.size.subscribe(run), ui.selection.subscribe(run), ui.editing.subscribe(run)];
    run();
    return () => {
      offs.forEach((f) => f());
      if (raf) cancelAnimationFrame(raf);
    };
  }, [store, ui]);
  return list;
}

export function Board({ store, ui, session, presence, awareness }: BoardProps) {
  const viewport = useRef<HTMLDivElement>(null);
  const world = useRef<HTMLDivElement>(null);
  const edgeWorld = useRef<HTMLDivElement>(null);
  const edgeCanvas = useRef<HTMLCanvasElement>(null);
  const overlay = useRef<HTMLDivElement>(null);
  const role = useSignal(session.role);
  const status = useSignal(session.status);
  const readOnly = role === "viewer" || status === "forbidden";
  const selection = useSignal(ui.selection);
  const editing = useSignal(ui.editing);
  const autoFocus = useSignal(ui.autoFocus);
  const drag = useSignal(ui.drag);
  const gesture = useSignal(ui.gesture);
  const panning = useSignal(ui.panning);
  const tool = useSignal(ui.tool);
  const lod = useSignal(ui.lod);
  const extraOverlays = useSignal(overlays);
  const bg = useBoardBg(store);
  const theme = useBoardTheme(store);
  const visible = useVisible(store, ui);

  // World transform and background grid follow the view without re-rendering the tree.
  useLayoutEffect(() => {
    const vp = viewport.current!;
    const wl = world.current!;
    const el = edgeWorld.current!;
    // While the view moves, the world is its own compositor layer, so a pan only re-composites it. It drops back
    // to a normal layer once the view rests, so text is re-rastered crisp at the new zoom.
    let rest: ReturnType<typeof setTimeout> | null = null;
    const settle = () => {
      rest = null;
      wl.classList.remove("is-moving");
      el.classList.remove("is-moving");
    };
    let first = true;
    const apply = () => {
      const v = ui.view.get();
      const t = worldTransform(v);
      wl.style.setProperty("transform", t);
      el.style.setProperty("transform", t);
      if (!first) {
        wl.classList.add("is-moving");
        el.classList.add("is-moving");
        if (rest) clearTimeout(rest);
        rest = setTimeout(settle, 180);
      }
      first = false;
      const step = gridStep(v.zoom);
      // Plain (non-inherited) properties: a custom property here would restyle every node on each pan frame.
      vp.style.setProperty("background-size", `${step}px ${step}px`);
      vp.style.setProperty("background-position", `${((v.x % step) + step) % step}px ${((v.y % step) + step) % step}px`);
    };
    apply();
    const off = ui.view.subscribe(apply);
    return () => {
      off();
      if (rest) clearTimeout(rest);
    };
  }, [ui]);

  useLayoutEffect(() => {
    const vp = viewport.current!;
    const measure = () => ui.size.set({ w: vp.clientWidth, h: vp.clientHeight });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(vp);
    return () => ro.disconnect();
  }, [ui]);

  useLayoutEffect(() => rememberView(session.boardId, ui), [session, ui]);

  useEffect(() => {
    const it = new Interaction(viewport.current!, { store, ui }, presence);
    const unmount = presence.mount({ overlay: overlay.current!, view: ui.view, awareness, selfId: awareness.clientID });
    const unclip = mountClipboard(store, ui, session);
    const offGrow = ui.grow.subscribe((g) => g && growListeners.run(g.ids));
    return () => {
      it.destroy();
      unmount();
      unclip();
      offGrow();
    };
  }, [store, ui, presence, awareness, session]);

  // Drop selection entries whose nodes were deleted (here or remotely).
  useEffect(
    () =>
      store.version.subscribe(() => {
        const sel = ui.selection.get();
        if ([...sel].some((id) => !store.records.has(id))) ui.select([...sel].filter((id) => store.records.has(id)));
        const ed = ui.editing.get();
        if (ed && !store.records.has(ed)) ui.editing.set(null);
        const hv = ui.hover.get();
        if (hv && !store.records.has(hv)) ui.hover.set(null);
      }),
    [store, ui],
  );
  // The same for the selected edge and the label being edited.
  useEffect(
    () =>
      store.edgeVersion.subscribe(() => {
        const sel = ui.edgeSel.get();
        if (sel && !store.edgeRecords.has(sel)) ui.edgeSel.set(null);
        const ed = ui.editingEdge.get();
        if (ed && !store.edgeRecords.has(ed)) ui.editingEdge.set(null);
      }),
    [store, ui],
  );

  // Role can change mid-session (4012): a new viewer drops out of edit mode and tools.
  useEffect(() => {
    if (readOnly) {
      ui.tool.set("select");
      ui.drag.set(null);
      ui.contextMenu.set(null);
      ui.wire.set(null);
      ui.hover.set(null);
      ui.editingEdge.set(null);
    }
  }, [readOnly, ui]);

  const empty = store.records.size === 0;
  const vpClass = `lc-viewport${panning ? " is-panning" : ""}${tool === "hand" ? " is-hand" : ""}${tool === "arrow" ? " is-arrow" : ""}${gesture ? ` is-${gesture}` : ""}${gesture === "move" ? " is-dragging" : ""}`;
  return (
    <div class="lc-board" data-readonly={readOnly ? "" : undefined} data-bg={bg} data-theme={theme}>
      <div ref={viewport} class={vpClass} aria-label="Board" role="application" data-bg={bg} data-pattern={themePattern(theme, bg)}>
        <div ref={edgeWorld} class="lc-world lc-world--edges" aria-hidden="true">
          <canvas ref={edgeCanvas} class="lc-edgecanvas" width="1" height="1"></canvas>
        </div>
        <div ref={world} class="lc-world">
          <EdgeLayer store={store} ui={ui} canvas={edgeCanvas} />
          <div class="lc-nodes">
            {visible.map((r) => {
              const p = drag?.get(r.id);
              return (
                <NodeView
                  key={r.id}
                  rec={r}
                  x={p ? p.x : r.x}
                  y={p ? p.y : r.y}
                  w={p ? p.w : r.w}
                  h={p ? p.h : r.h}
                  rot={p ? p.rot : r.rot}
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
        <SelectionLayer store={store} ui={ui} readOnly={readOnly} />
        {empty && (
          <p class="lc-empty">{readOnly ? "Nothing on this board yet." : "Double-click anywhere to add a note."}</p>
        )}
      </div>
      <NodeMenu store={store} ui={ui} readOnly={readOnly} />
      <EdgeMenu store={store} ui={ui} readOnly={readOnly} />
      <ContextMenu store={store} ui={ui} readOnly={readOnly} />
      <Toolbar store={store} ui={ui} session={session} readOnly={readOnly} boardMenu={!readOnly && <BoardMenu store={store} />} />
      <div class="lc-corner">
        {role === "viewer" && <span class="lc-viewonly">view only</span>}
        <ConnStatus session={session} />
      </div>
      <ZoomControls ui={ui} store={store} />
      <BoardNoticeView session={session} />
      <HelpSheet ui={ui} readOnly={readOnly} />
      {extraOverlays.map((O, i) => (
        <O key={i} store={store} ui={ui} session={session} readOnly={readOnly} />
      ))}
    </div>
  );
}
