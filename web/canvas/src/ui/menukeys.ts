// Keyboard for the canvas's own kit menus (pbInit never runs inside #canvas-root, so the kit's popover hook is out).
// The kit Menu pattern: ↑/↓ cycle, Home/End jump to the ends, a typed letter jumps to the next item starting with it,
// Escape closes and returns focus to the trigger. Keys never reach the canvas shortcuts (window keydown) while the
// menu has focus.

const ITEMS = "[role^=menuitem]:not([disabled]),.pb-menu__item:not([disabled])";

export function menuItems(menu: HTMLElement): HTMLElement[] {
  return [...new Set(menu.querySelectorAll<HTMLElement>(ITEMS))].filter((el) => !el.hidden);
}

/** Moves focus for one key in `menu`. Returns true when the key was a menu key (the caller stops it). */
export function menuKey(menu: HTMLElement, e: KeyboardEvent): boolean {
  const items = menuItems(menu);
  if (!items.length) return false;
  const i = items.indexOf(document.activeElement as HTMLElement);
  let next: HTMLElement | undefined;
  if (e.key === "ArrowDown") next = items[(i + 1) % items.length];
  else if (e.key === "ArrowUp") next = items[(i - 1 + items.length) % items.length];
  else if (e.key === "Home") next = items[0];
  else if (e.key === "End") next = items[items.length - 1];
  else if (e.key.length === 1 && /\S/.test(e.key) && !e.ctrlKey && !e.metaKey && !e.altKey) {
    const k = e.key.toLowerCase();
    for (let n = 1; n <= items.length; n++) {
      const it = items[(i + n + items.length) % items.length];
      if ((it.textContent ?? "").trim().toLowerCase().startsWith(k)) {
        next = it;
        break;
      }
    }
    if (!next) return true; // a letter with no match is still swallowed: it must not trigger a canvas shortcut
  } else return false;
  next?.focus();
  return true;
}

/** Focuses the checked item, else the first one. */
export function focusMenu(menu: HTMLElement) {
  const items = menuItems(menu);
  (items.find((el) => el.getAttribute("aria-checked") === "true") ?? items[0])?.focus({ preventScroll: true });
}
