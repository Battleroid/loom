// Right-click menu (editors), styled as a kit Menu. On a selection it carries the node menu's actions; on the empty
// board it offers a new note, select all and zoom to fit. ↑/↓/Home/End move, Esc and an outside press close it.
import { useEffect, useLayoutEffect, useRef } from "preact/hooks";
import { getNodeDef, type NodeAction } from "../nodes/registry.ts";
import {
  addNodeAt,
  bringSelectionToFront,
  deleteSelection,
  duplicateSelection,
  selectAll,
  sendSelectionToBack,
  toggleLock,
  zoomToFit,
  zoomToSelection,
} from "../store/actions.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { keyLabel } from "./shortcuts.ts";

type Item = { id: string; label: string; key?: string; run(): void; danger?: boolean; checked?: boolean; role?: "menuitemcheckbox" | "menuitemradio"; attr?: Record<string, string> };
type Entry = Item | "sep" | { heading: string };

function typeItems(actions: NodeAction[]): Entry[] {
  const out: Entry[] = [];
  const groups = new Map<string, NodeAction[]>();
  for (const a of actions) {
    if (a.group) {
      if (!groups.has(a.group)) groups.set(a.group, []);
      groups.get(a.group)!.push(a);
    } else
      out.push({ id: a.id, label: a.label, run: a.run, checked: a.checked, role: a.checked == null ? undefined : "menuitemcheckbox", attr: { "data-node-action": a.id } });
  }
  for (const [g, list] of groups) {
    out.push({ heading: g });
    for (const a of list) out.push({ id: a.id, label: a.label, run: a.run, checked: !!a.checked, role: "menuitemradio", attr: { "data-node-action": a.id } });
  }
  return out;
}

export function ContextMenu({ store, ui, readOnly }: { store: BoardStore; ui: UIState; readOnly: boolean }) {
  const at = useSignal(ui.contextMenu);
  const selection = useSignal(ui.selection);
  const size = useSignal(ui.size);
  useSignal(store.version);
  const ref = useRef<HTMLDivElement>(null);
  const close = () => ui.contextMenu.set(null);

  useEffect(() => {
    if (!at) return;
    const onDown = (e: PointerEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) close();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        close();
      }
    };
    document.addEventListener("pointerdown", onDown, true);
    document.addEventListener("keydown", onKey, true);
    const off = ui.view.subscribe(close);
    return () => {
      document.removeEventListener("pointerdown", onDown, true);
      document.removeEventListener("keydown", onKey, true);
      off();
    };
  }, [at]);

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !at) return;
    const x = Math.min(at.x, Math.max(8, size.w - el.offsetWidth - 8));
    const y = Math.min(at.y, Math.max(8, size.h - el.offsetHeight - 8));
    el.style.setProperty("transform", `translate(${Math.round(x)}px, ${Math.round(y)}px)`);
    (el.querySelector("[role^=menuitem]") as HTMLElement | null)?.focus({ preventScroll: true });
  }, [at]);

  if (!at || readOnly) return null;
  const c = { store, ui };
  const recs = [...selection].map((id) => store.records.get(id)).filter((r): r is NodeRec => !!r);
  const mod = keyLabel("Mod");
  const entries: Entry[] = [];
  if (recs.length) {
    const locked = recs.every((r) => r.locked);
    entries.push(
      { id: "duplicate", label: "Duplicate", key: `${mod}+D`, run: () => duplicateSelection(c) },
      { id: "front", label: "Bring to front", key: "]", run: () => bringSelectionToFront(c) },
      { id: "back", label: "Send to back", key: "[", run: () => sendSelectionToBack(c) },
      { id: "lock", label: locked ? "Unlock" : "Lock", key: `${mod}+Shift+L`, run: () => toggleLock(c) },
      { id: "zoom-selection", label: "Zoom to selection", key: "Shift+2", run: () => zoomToSelection(c) },
    );
    if (recs.length === 1) {
      const acts = getNodeDef(recs[0].type).actions?.(recs[0], store) ?? [];
      if (acts.length) entries.push("sep", ...typeItems(acts));
    }
    entries.push("sep", { id: "delete", label: "Delete", key: "Del", danger: true, run: () => deleteSelection(c) });
  } else {
    entries.push(
      { id: "note", label: "New note here", key: "N", run: () => addNodeAt(c, "note", at.world) },
      { id: "select-all", label: "Select all", key: `${mod}+A`, run: () => selectAll(c) },
      { id: "fit", label: "Zoom to fit", key: "Shift+1", run: () => zoomToFit(c) },
    );
  }

  const onKeyDown = (e: KeyboardEvent) => {
    const items = [...ref.current!.querySelectorAll<HTMLElement>("[role^=menuitem]")];
    const i = items.indexOf(document.activeElement as HTMLElement);
    let j = -1;
    if (e.key === "ArrowDown") j = (i + 1) % items.length;
    else if (e.key === "ArrowUp") j = (i - 1 + items.length) % items.length;
    else if (e.key === "Home") j = 0;
    else if (e.key === "End") j = items.length - 1;
    else if (e.key === "Tab") close();
    if (j >= 0) {
      e.preventDefault();
      e.stopPropagation();
      items[j]?.focus();
    }
  };

  return (
    <div ref={ref} class="pb-menu lc-ctxmenu" role="menu" aria-label="Actions" data-context-menu="" onKeyDown={onKeyDown}>
      {entries.map((en, i) =>
        en === "sep" ? (
          <hr key={`s${i}`} class="pb-menu__sep" />
        ) : "heading" in en ? (
          <div key={`h${i}`} class="pb-menu__label">
            {en.heading}
          </div>
        ) : (
          <button
            key={en.id}
            type="button"
            class={`pb-menu__item${en.danger ? " pb-menu__item--danger" : ""}`}
            role={en.role ?? "menuitem"}
            aria-checked={en.role ? !!en.checked : undefined}
            data-action={en.attr ? undefined : en.id}
            {...en.attr}
            onClick={() => {
              close();
              en.run();
            }}
          >
            {en.danger && <span class="pb-icon pb-icon--trash" aria-hidden="true"></span>}
            <span>{en.label}</span>
            {en.key && <span class="pb-menu__key">{en.key}</span>}
          </button>
        ),
      )}
    </div>
  );
}
