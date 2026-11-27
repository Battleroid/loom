import { Component } from "preact";
import { useCallback, useMemo } from "preact/hooks";
import { getNodeDef, type NodeContext, type NodeLod } from "../nodes/registry.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import type { UIState } from "../store/ui.ts";

export interface NodeViewProps {
  rec: NodeRec;
  /** Displayed world geometry (the gesture preview while one runs, else the record's). */
  x: number;
  y: number;
  w: number;
  h: number;
  rot: number;
  selected: boolean;
  editing: boolean;
  autoFocus: boolean;
  readOnly: boolean;
  lod: NodeLod;
  store: BoardStore;
  ui: UIState;
}

/** One absolutely positioned node. Position, size and stacking go through Preact's object style (CSSOM). */
function NodeViewImpl({ rec, x, y, w, h, rot, selected, editing, autoFocus, readOnly, lod, store, ui }: NodeViewProps) {
  const def = getNodeDef(rec.type);
  const id = rec.id;
  const setEditing = useCallback(
    (on: boolean) => {
      if (on) {
        if (ui.autoFocus.get() === id) ui.autoFocus.set(null);
        ui.select([id]);
        ui.editing.set(id);
      } else if (ui.editing.get() === id) ui.editing.set(null);
    },
    [ui, id],
  );
  const ctx: NodeContext = useMemo(
    () => ({ store, readOnly, selected, editing, autoFocus, setEditing, view: ui.view }),
    [store, readOnly, selected, editing, autoFocus, setEditing, ui],
  );
  const r = rot ? ` rotate(${rot}deg)` : "";
  const cls = `lc-node lc-node--${rec.type}${selected ? " is-selected" : ""}${editing ? " is-editing" : ""}${rec.locked ? " is-locked" : ""}${lod === "card" ? " is-card" : ""}`;
  // Show the gesture preview size to the component without waiting for the doc write.
  const shown = w === rec.w && h === rec.h ? rec : { ...rec, w, h };
  return (
    <div
      class={cls}
      data-node-id={id}
      data-node-type={rec.type}
      data-x={String(Math.round(x))}
      data-y={String(Math.round(y))}
      data-w={String(Math.round(w))}
      data-h={String(Math.round(h))}
      data-rot={rot ? String(Math.round(rot)) : undefined}
      data-locked={rec.locked ? "" : undefined}
      style={{ transform: `translate(${x}px, ${y}px)${r}`, width: `${w}px`, height: `${h}px`, zIndex: String(Math.round(rec.z)) }}
    >
      <def.Component rec={shown} ctx={ctx} lod={lod} />
      {rec.locked && selected && <span class="lc-node__lock pb-icon pb-icon--lock" aria-label="Locked"></span>}
    </div>
  );
}

/** Re-renders only when a prop changes (shallow), so a drag re-renders just the dragged nodes. */
export class NodeView extends Component<NodeViewProps> {
  override shouldComponentUpdate(next: NodeViewProps) {
    const cur = this.props as unknown as Record<string, unknown>;
    const nxt = next as unknown as Record<string, unknown>;
    for (const k in nxt) if (cur[k] !== nxt[k]) return true;
    return false;
  }
  override render() {
    return <NodeViewImpl {...this.props} />;
  }
}
