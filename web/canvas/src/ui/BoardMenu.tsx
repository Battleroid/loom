// Board look picker in the toolbar (editors): the theme (meta.theme) and the background pattern (meta.bg), both
// synced to everyone on the board. Keys follow the kit menu (./menukeys.ts).
import { useEffect, useRef, useState } from "preact/hooks";
import { boardTheme, THEMES, type ThemeId } from "../render/themes.ts";
import { focusMenu, menuKey } from "./menukeys.ts";
import type { BoardStore } from "../store/board.ts";
import { useSignal } from "../store/hooks.ts";
import { boardSettings, type BoardSettingDef } from "./registry.ts";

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

export function useBoardTheme(store: BoardStore): ThemeId {
  useSignal(store.metaVersion);
  return boardTheme(store.getMeta("theme"));
}

export function BoardMenu({ store }: { store: BoardStore }) {
  const bg = useBoardBg(store);
  const theme = useBoardTheme(store);
  const settings = useSignal(boardSettings);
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
    const menu = wrap.current?.querySelector<HTMLElement>("[data-board-menu]");
    if (menu) focusMenu(menu);
    return () => {
      document.removeEventListener("pointerdown", onDown, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }, [open]);

  const onKeyDown = (e: KeyboardEvent) => {
    const menu = e.currentTarget as HTMLElement;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      (wrap.current?.querySelector("[data-board-menu-button]") as HTMLElement | null)?.focus();
      return;
    }
    if (menuKey(menu, e)) e.preventDefault();
    if (e.key !== "Escape" && e.key !== "Tab") e.stopPropagation();
  };

  return (
    <div class="lc-boardmenu" ref={wrap}>
      <button
        type="button"
        class="pb-btn pb-btn--sm pb-btn--ghost"
        data-board-menu-button=""
        aria-haspopup="menu"
        aria-expanded={open}
        title="Board theme and background"
        onClick={() => setOpen(!open)}
      >
        <span class="lc-bgswatch" data-bg={bg} aria-hidden="true"></span>
        Board
      </button>
      {open && (
        <div class="pb-menu lc-boardmenu__menu" role="menu" aria-label="Board theme and background" data-board-menu="" onKeyDown={onKeyDown}>
          <div class="pb-menu__label">Theme</div>
          {THEMES.map((t) => (
            <button
              key={t.id}
              type="button"
              class="pb-menu__item lc-themeitem"
              role="menuitemradio"
              aria-checked={theme === t.id}
              data-theme-option={t.id}
              title={t.hint}
              onClick={() => {
                store.setMeta("theme", t.id);
                setOpen(false);
              }}
            >
              <span class="lc-themeswatch" data-theme-swatch={t.id} aria-hidden="true">
                <i></i>
                <i></i>
                <i></i>
              </span>
              {t.label}
            </button>
          ))}
          <hr class="pb-menu__sep" />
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
          {settings.map((s) => (
            <BoardSettingGroup key={s.id} def={s} store={store} done={() => setOpen(false)} />
          ))}
        </div>
      )}
    </div>
  );
}

/** One registered board setting (./registry.ts registerBoardSetting): a labelled radio group. */
function BoardSettingGroup({ def, store, done }: { def: BoardSettingDef; store: BoardStore; done: () => void }) {
  const cur = def.get(store);
  return (
    <>
      <hr class="pb-menu__sep" />
      <div class="pb-menu__label">{def.label}</div>
      {def.options.map((o) => (
        <button
          key={o.id}
          type="button"
          class="pb-menu__item"
          role="menuitemradio"
          aria-checked={cur === o.id}
          data-board-setting={def.id}
          data-board-setting-option={o.id}
          title={o.hint}
          onClick={() => {
            def.set(store, o.id);
            done();
          }}
        >
          {o.label}
        </button>
      ))}
    </>
  );
}
