// Board background picker in the toolbar (editors). The choice is meta.bg, synced to everyone on the board.
import { useEffect, useRef, useState } from "preact/hooks";
import type { BoardStore } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";

export const BACKGROUNDS = [
  { id: "dots", label: "Dotted" },
  { id: "grid", label: "Grid" },
  { id: "lines", label: "Ruled" },
  { id: "paper", label: "Plain paper" },
  { id: "slate", label: "Dark slate" },
] as const;
export type Background = (typeof BACKGROUNDS)[number]["id"];

export const boardBg = (v: unknown): Background => (BACKGROUNDS.some((b) => b.id === v) ? (v as Background) : "dots");

export function useBoardBg(store: BoardStore): Background {
  useSignal(store.metaVersion);
  return boardBg(store.getMeta("bg"));
}

export function BoardMenu({ store }: { store: BoardStore }) {
  const bg = useBoardBg(store);
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      (wrap.current?.querySelector("[data-board-menu-button]") as HTMLElement | null)?.focus();
    };
    document.addEventListener("pointerdown", onDown, true);
    document.addEventListener("keydown", onKey, true);
    (wrap.current?.querySelector("[aria-checked=true]") as HTMLElement | null)?.focus();
    return () => {
      document.removeEventListener("pointerdown", onDown, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }, [open]);

  const onKeyDown = (e: KeyboardEvent) => {
    const items = [...(wrap.current?.querySelectorAll<HTMLElement>("[role=menuitemradio]") ?? [])];
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      e.stopPropagation();
      items[(i + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
    }
  };

  return (
    <div class="lc-boardmenu" ref={wrap}>
      <button
        type="button"
        class="pb-btn pb-btn--sm pb-btn--ghost"
        data-board-menu-button=""
        aria-haspopup="menu"
        aria-expanded={open}
        title="Board background"
        onClick={() => setOpen(!open)}
      >
        <span class="lc-bgswatch" data-bg={bg} aria-hidden="true"></span>
        Board
      </button>
      {open && (
        <div class="pb-menu lc-boardmenu__menu" role="menu" aria-label="Board background" data-board-menu="" onKeyDown={onKeyDown}>
          <div class="pb-menu__label">Background</div>
          {BACKGROUNDS.map((b) => (
            <button
              key={b.id}
              type="button"
              class="pb-menu__item"
              role="menuitemradio"
              aria-checked={bg === b.id}
              data-bg-option={b.id}
              onClick={() => {
                store.setMeta("bg", b.id);
                setOpen(false);
              }}
            >
              <span class="lc-bgswatch" data-bg={b.id} aria-hidden="true"></span>
              {b.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
