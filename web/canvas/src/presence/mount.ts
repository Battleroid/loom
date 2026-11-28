// Mounts the presence UI: the overlay renderer into .lc-overlay, and the avatar strip through canvas-core's
// registerOverlay seam. The strip component is registered once at import; it renders nothing until a presence is
// mounted, and it sits just left of the connection pill (.lc-corner), whatever the pill's width.
import "./presence.css";
import { h } from "preact";
import { useEffect, useRef } from "preact/hooks";
import { useSignal } from "../store/hooks.ts";
import { Signal } from "../store/signal.ts";
import { registerOverlay } from "../ui/registry.ts";
import type { LivePresence } from "./live.ts";
import { glideView } from "./offscreen.ts";
import { PresenceOverlay } from "./overlay.ts";
import type { PresenceMountArgs } from "./presence.ts";
import { PresenceStrip } from "./strip.tsx";

/** The mounted presence, if any. One board per page, so one at a time. */
const active = new Signal<LivePresence | null>(null);

function PresenceChrome() {
  const p = useSignal(active);
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const el = box.current;
    const corner = el?.closest(".lc-board")?.querySelector(".lc-corner") as HTMLElement | null | undefined;
    if (!el || !corner) return;
    const place = () => el.style.setProperty("--lc-pr-right", `${Math.ceil(corner.getBoundingClientRect().width)}px`);
    place();
    const ro = new ResizeObserver(place);
    ro.observe(corner);
    return () => ro.disconnect();
  }, [p]);

  if (!p) return null;
  return h("div", { ref: box, class: "lc-pr-host" }, h(PresenceStrip, { presence: p }));
}

registerOverlay(PresenceChrome);

export function mountPresence(p: LivePresence, args: PresenceMountArgs): () => void {
  const { store, ui } = p.deps;
  let cancelGlide = () => {};
  const reduced = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  const overlay = new PresenceOverlay({
    goto(w, zoom) {
      cancelGlide();
      cancelGlide = glideView(ui.view, () => ui.size.get(), w, zoom, reduced());
    },
    overlay: args.overlay,
    awareness: args.awareness,
    selfId: args.selfId,
    view: args.view,
    size: ui.size,
    store,
    showOthers: p.showOthers,
  });
  active.set(p);

  return () => {
    if (active.get() === p) active.set(null);
    cancelGlide();
    overlay.destroy();
  };
}
