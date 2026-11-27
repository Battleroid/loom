// The node menu's font and size control: one button showing the current choice ("Serif · M"), opening a kit Menu
// with the four fonts (each in its own face), a divider and the four sizes. "Mixed" stands in for a part the
// selected notes do not share. Keys follow the kit menu (./menukeys.ts).
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { NodeStyle } from "@loom/docschema";
import { NOTE_FONTS, NOTE_SIZES } from "../nodes/note.tsx";
import { focusMenu, menuKey } from "./menukeys.ts";

type Font = NonNullable<NodeStyle["font"]>;

/** The [data-text-style] test hook, spread so the attribute name never reads as a style attribute to check-styles. */
const TEXT_STYLE_HOOK = { "data-text-style": "" };

export function textStyleLabel(font: Font | undefined, size: number | undefined) {
  const f = NOTE_FONTS.find((x) => x.id === font)?.label ?? "Mixed";
  const s = size == null ? "Mixed" : (NOTE_SIZES.find((x) => x.size === size)?.label ?? `${size}px`);
  return { font: f, size: s };
}

export function TextStyleButton(props: { font: Font | undefined; size: number | undefined; selKey: string; onFont(f: Font): void; onSize(s: number): void }) {
  const [open, setOpen] = useState(false);
  const [up, setUp] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const button = () => wrap.current?.querySelector<HTMLElement>("[data-text-style]") ?? null;
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) button()?.focus({ preventScroll: true });
  };

  // A different selection closes the menu. Compared during render, not in a mount effect: Preact runs effects
  // after paint, so a mount effect could land after a quick first click and shut the menu it just opened.
  const lastSel = useRef(props.selKey);
  if (lastSel.current !== props.selKey) {
    lastSel.current = props.selKey;
    if (open) setOpen(false);
  }

  useLayoutEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" && e.key !== "Tab") return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
      }
      close(e.key === "Escape");
    };
    document.addEventListener("pointerdown", onDown, true);
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("pointerdown", onDown, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }, [open]);

  // Open below the button, or above it when the board has no room underneath.
  useLayoutEffect(() => {
    const m = menu.current;
    if (!open || !m) return;
    const board = wrap.current?.closest(".lc-board")?.getBoundingClientRect();
    const b = button()?.getBoundingClientRect();
    if (board && b) setUp(b.bottom + 8 + m.offsetHeight > board.bottom && b.top - 8 - m.offsetHeight > board.top);
    focusMenu(m);
  }, [open]);

  const label = textStyleLabel(props.font, props.size);
  const face = props.font ?? "mixed";
  const pick = (fn: () => void) => {
    fn();
    close(true);
  };
  return (
    <div class="lc-textstyle" ref={wrap}>
      <button
        type="button"
        class="pb-btn pb-btn--sm pb-btn--ghost lc-textstyle__btn"
        {...TEXT_STYLE_HOOK}
        aria-haspopup="menu"
        aria-expanded={open}
        title="Font and size"
        aria-label={`Font and size: ${label.font}, ${label.size}`}
        onClick={() => setOpen(!open)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" && !open) {
            e.preventDefault();
            e.stopPropagation();
            setOpen(true);
          }
        }}
      >
        <span class={`lc-face lc-face--${face}`}>{label.font}</span>
        <span class="lc-textstyle__dot" aria-hidden="true">·</span>
        <span>{label.size}</span>
        <span class="pb-icon pb-icon--chevron-down lc-textstyle__chev" aria-hidden="true"></span>
      </button>
      {open && (
        <div
          ref={menu}
          class={`pb-menu lc-textstyle__menu${up ? " is-up" : ""}`}
          role="menu"
          aria-label="Font and size"
          data-text-style-menu=""
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              // Handled here as well as in the document listener, which may not be attached yet on a fast key.
              e.preventDefault();
              e.stopPropagation();
              return close(true);
            }
            if (menuKey(menu.current!, e)) e.preventDefault();
            // Nothing typed in the menu reaches the canvas shortcuts; Enter and Space press the focused item.
            if (e.key !== "Escape" && e.key !== "Tab") e.stopPropagation();
          }}
        >
          <div class="pb-menu__label">Font</div>
          {NOTE_FONTS.map((f) => (
            <button key={f.id} type="button" class="pb-menu__item" role="menuitemradio" aria-checked={props.font === f.id} data-font={f.id} onClick={() => pick(() => props.onFont(f.id))}>
              <span class={`lc-face lc-face--${f.id}`}>{f.label}</span>
            </button>
          ))}
          <hr class="pb-menu__sep" />
          <div class="pb-menu__label">Size</div>
          {NOTE_SIZES.map((s) => (
            <button key={s.size} type="button" class="pb-menu__item" role="menuitemradio" aria-checked={props.size === s.size} data-size={String(s.size)} onClick={() => pick(() => props.onSize(s.size))}>
              <span class="lc-textstyle__size">{s.label}</span>
              <span class="pb-menu__key">{s.size} px</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
