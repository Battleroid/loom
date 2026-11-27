// Mounts the presence UI: the overlay renderer into .lc-overlay, and the avatar strip as its own small Preact root
// under #canvas-root, kept just left of the connection pill (.lc-corner). The strip is a separate subtree so it can
// move to canvas-core's registerOverlay seam at merge without touching the rest.
import "./presence.css";
import { h, render } from "preact";
import type { LivePresence } from "./live.ts";
import { PresenceOverlay } from "./overlay.ts";
import type { PresenceMountArgs } from "./presence.ts";
import { PresenceStrip } from "./strip.tsx";

export function mountPresence(p: LivePresence, args: PresenceMountArgs): () => void {
  const { store, ui } = p.deps;
  const overlay = new PresenceOverlay({
    overlay: args.overlay,
    awareness: args.awareness,
    selfId: args.selfId,
    view: args.view,
    size: ui.size,
    store,
    showOthers: p.showOthers,
  });

  const host = (args.overlay.closest("#canvas-root") as HTMLElement | null) ?? args.overlay.parentElement!;
  const box = document.createElement("div");
  box.className = "lc-pr-host";
  host.appendChild(box);
  render(h(PresenceStrip, { presence: p }), box);

  // Sit beside the connection pill, whatever its width.
  const corner = host.querySelector(".lc-corner") as HTMLElement | null;
  const place = () => {
    const w = corner ? corner.getBoundingClientRect().width : 0;
    box.style.setProperty("--lc-pr-right", `${Math.ceil(w)}px`);
  };
  place();
  const ro = corner ? new ResizeObserver(place) : null;
  if (corner) ro!.observe(corner);

  return () => {
    ro?.disconnect();
    render(null, box);
    box.remove();
    overlay.destroy();
  };
}
