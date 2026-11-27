// The floating node menu above the selection (editors only). Colour, note typography, arrange, duplicate, lock and
// delete, plus the per-type actions from the registry when exactly one node is selected. It keeps focus where it is
// (mousedown is cancelled), so a note being edited stays in edit mode and keyboard shortcuts keep working.
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { ComponentChildren } from "preact";
import type { NodeStyle } from "@loom/docschema";
import { boundsOf } from "../geom/transform.ts";
import { worldToScreen } from "../geom/viewport.ts";
import { getNodeDef, type NodeAction } from "../nodes/registry.ts";
import { NOTE_COLORS, NOTE_DEFAULT_SIZE, NOTE_FONTS, NOTE_SIZES, noteColor } from "../nodes/note.tsx";
import { bringSelectionToFront, deleteSelection, duplicateSelection, sendSelectionToBack, styleSelection, toggleLock } from "../store/actions.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { keyLabel } from "./shortcuts.ts";

const GAP = 14;
const ROT_ROOM = 30; // the rotate knob sits above the frame
const EDGE = 8;

let textOpen = false; // remembered while the page lives

/** One value shared by every selected note, or undefined when they differ. */
function common<T>(list: readonly NodeRec[], get: (r: NodeRec) => T): T | undefined {
  if (!list.length) return undefined;
  const v = get(list[0]);
  return list.every((r) => get(r) === v) ? v : undefined;
}

export function Seg<T extends string | number>(props: {
  label: string;
  name: string;
  value: T | undefined;
  options: readonly { value: T; label: ComponentChildren; title?: string; attrs?: Record<string, string> }[];
  onPick(v: T): void;
  group?: string;
}) {
  return (
    <div class="pb-seg pb-seg--sm" role="radiogroup" aria-label={props.label} data-action-group={props.group}>
      {props.options.map((o) => (
        <label key={String(o.value)} title={o.title} {...o.attrs}>
          <input type="radio" name={props.name} checked={props.value === o.value} onChange={() => props.onPick(o.value)} aria-label={o.title} />
          {o.label}
        </label>
      ))}
    </div>
  );
}

function IconButton({ icon, label, onClick, action, pressed, danger }: { icon: string; label: string; onClick(): void; action: string; pressed?: boolean; danger?: boolean }) {
  return (
    <button
      type="button"
      class={`pb-btn pb-btn--sm pb-btn--ghost pb-btn--icon${danger ? " lc-danger" : ""}`}
      data-action={action}
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      onClick={onClick}
    >
      <span class={`pb-icon pb-icon--${icon}`} aria-hidden="true"></span>
    </button>
  );
}

/** Per-type actions: groups become one segmented choice, `checked` becomes a toggle button. */
export function TypeActions({ actions }: { actions: NodeAction[] }) {
  const groups = new Map<string, NodeAction[]>();
  const loose: NodeAction[] = [];
  for (const a of actions) {
    if (a.group) {
      if (!groups.has(a.group)) groups.set(a.group, []);
      groups.get(a.group)!.push(a);
    } else loose.push(a);
  }
  return (
    <>
      {[...groups].map(([g, list]) => (
        <Seg
          key={g}
          label={g}
          name={`lc-nm-act-${g}`}
          group={g}
          value={list.find((a) => a.checked)?.id}
          options={list.map((a) => ({ value: a.id, label: a.label, attrs: { "data-node-action": a.id } }))}
          onPick={(id) => list.find((a) => a.id === id)?.run()}
        />
      ))}
      {loose.map((a) => (
        <button
          key={a.id}
          type="button"
          class="pb-btn pb-btn--sm pb-btn--ghost"
          data-node-action={a.id}
          aria-pressed={a.checked == null ? undefined : a.checked}
          onClick={() => a.run()}
        >
          {a.label}
        </button>
      ))}
    </>
  );
}

export function NodeMenu({ store, ui, readOnly }: { store: BoardStore; ui: UIState; readOnly: boolean }) {
  const view = useSignal(ui.view);
  const selection = useSignal(ui.selection);
  const gesture = useSignal(ui.gesture);
  const ctxMenu = useSignal(ui.contextMenu);
  const size = useSignal(ui.size);
  useSignal(store.version);
  const [open, setOpen] = useState(textOpen);
  const ref = useRef<HTMLDivElement>(null);

  const recs = [...selection].map((id) => store.records.get(id)).filter((r): r is NodeRec => !!r);
  const hidden = readOnly || !recs.length || gesture != null || ctxMenu != null;
  const b = recs.length ? boundsOf(recs) : null;

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !b) return;
    const tl = worldToScreen(view, { x: b.x, y: b.y });
    const br = worldToScreen(view, { x: b.x + b.w, y: b.y + b.h });
    const mw = el.offsetWidth;
    const mh = el.offsetHeight;
    const room = ROT_ROOM;
    let top = tl.y - GAP - room - mh;
    if (top < EDGE) top = Math.min(br.y + GAP, size.h - mh - 88); // no room above: under the selection
    top = Math.max(EDGE, top);
    const left = Math.min(Math.max(EDGE, (tl.x + br.x) / 2 - mw / 2), Math.max(EDGE, size.w - mw - EDGE));
    el.style.setProperty("transform", `translate(${Math.round(left)}px, ${Math.round(top)}px)`);
  });

  if (hidden || !b) return null;

  const c = { store, ui };
  const notes = recs.filter((r) => r.type === "note");
  const locked = recs.every((r) => r.locked);
  const color = notes.length ? common(notes, (r) => noteColor(r.style.color)) : undefined;
  const font = common(notes, (r) => r.style.font ?? "serif");
  const fsize = common(notes, (r) => (typeof r.style.size === "number" ? r.style.size : NOTE_DEFAULT_SIZE));
  const align = common(notes, (r) => r.style.align ?? "left");
  const single = recs.length === 1 ? recs[0] : null;
  const typeActions = single ? (getNodeDef(single.type).actions?.(single, store) ?? []) : [];
  const toggleText = () => {
    textOpen = !open;
    setOpen(textOpen);
  };
  const set = (patch: Partial<NodeStyle>) => styleSelection(c, patch);
  const mod = keyLabel("Mod");

  return (
    <div ref={ref} class="lc-nodemenu" data-node-menu="" role="toolbar" aria-label="Selection" onMouseDown={(e) => e.preventDefault()}>
      <div class="lc-nodemenu__row">
        {notes.length > 0 && (
          <>
            <div class="lc-palette" role="group" aria-label="Note colour">
              {NOTE_COLORS.map((col) => (
                <button
                  key={col}
                  type="button"
                  class={`lc-swatch lc-paper--${col}`}
                  data-color={col}
                  aria-label={col}
                  title={col}
                  aria-pressed={color === col}
                  onClick={() => set({ color: col })}
                ></button>
              ))}
            </div>
            <span class="lc-nodemenu__sep" aria-hidden="true"></span>
            <button type="button" class="pb-btn pb-btn--sm pb-btn--ghost lc-aa" data-action="text" aria-pressed={open} aria-expanded={open} title="Text style" onClick={toggleText}>
              Aa
            </button>
            <span class="lc-nodemenu__sep" aria-hidden="true"></span>
          </>
        )}
        {typeActions.length > 0 && (
          <>
            <TypeActions actions={typeActions} />
            <span class="lc-nodemenu__sep" aria-hidden="true"></span>
          </>
        )}
        <IconButton icon="arrow-up" label="Bring to front (])" action="front" onClick={() => bringSelectionToFront(c)} />
        <IconButton icon="arrow-down" label="Send to back ([)" action="back" onClick={() => sendSelectionToBack(c)} />
        <IconButton icon="copy" label={`Duplicate (${mod}+D)`} action="duplicate" onClick={() => duplicateSelection(c)} />
        <IconButton icon={locked ? "unlock" : "lock"} label={locked ? "Unlock" : "Lock"} action="lock" pressed={locked} onClick={() => toggleLock(c)} />
        <IconButton icon="trash" label="Delete" action="delete" danger onClick={() => deleteSelection(c)} />
        <IconButton
          icon="more"
          label="More"
          action="more"
          onClick={() => {
            const el = ref.current!;
            const board = el.parentElement!.getBoundingClientRect();
            const r = el.getBoundingClientRect();
            ui.contextMenu.set({ x: r.right - board.left - 220, y: r.bottom - board.top + 6, world: { x: b.x + b.w / 2, y: b.y + b.h / 2 } });
          }}
        />
      </div>
      {open && notes.length > 0 && (
        <div class="lc-nodemenu__row lc-nodemenu__row--text">
          <Seg
            label="Font"
            name="lc-nm-font"
            value={font}
            options={NOTE_FONTS.map((f) => ({ value: f.id, label: <span class="lc-fontlabel" data-font={f.id}>{f.label}</span>, attrs: { "data-font-option": f.id } }))}
            onPick={(v) => set({ font: v })}
          />
          <Seg
            label="Size"
            name="lc-nm-size"
            value={fsize}
            options={NOTE_SIZES.map((s) => ({ value: s.size, label: s.label, title: `${s.size} px` }))}
            onPick={(v) => set({ size: v })}
          />
          <Seg
            label="Align"
            name="lc-nm-align"
            value={align}
            options={(["left", "center", "right"] as const).map((a) => ({ value: a, label: <span class="lc-align" data-align={a} aria-hidden="true"></span>, title: `Align ${a}` }))}
            onPick={(v) => set({ align: v })}
          />
        </div>
      )}
    </div>
  );
}
