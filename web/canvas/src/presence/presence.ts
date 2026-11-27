// Presence: what this client tells others (cursor, selection, drag, typing, view) and how remote presence is drawn.
//
// M0 ships `createStubPresence`: it publishes the local PresenceState through awareness and renders nothing.
// M3 replaces `mount` with a renderer that draws remote cursors, selections and name tags into the overlay layer
// (screen space, pointer-events: none) and repositions them when the view changes.
import type { Awareness } from "y-protocols/awareness";
import type { PresenceState } from "@loom/docschema";
import type { Point } from "../geom/rect.ts";
import type { View } from "../geom/viewport.ts";
import type { ReadSignal } from "../store/signal.ts";
import type { Session } from "../store/session.ts";

export interface PresencePublisher {
  /** World-space cursor, or null when the pointer leaves the board. Throttled internally. */
  setCursor(p: Point | null): void;
  setSelection(ids: readonly string[]): void;
  setDrag(ids: readonly string[] | null): void;
  setTyping(id: string | null): void;
  setView(v: View | null): void;
}

export interface PresenceMountArgs {
  /** Screen-space layer above the world. Children are positioned with CSSOM only. */
  overlay: HTMLElement;
  view: ReadSignal<View>;
  awareness: Awareness;
  /** Our own awareness client id, to skip when drawing. */
  selfId: number;
}

export interface Presence extends PresencePublisher {
  /** Starts drawing remote presence into the overlay. Returns the teardown. */
  mount(args: PresenceMountArgs): () => void;
  destroy(): void;
}

const CURSOR_MS = 50;

export function createStubPresence(awareness: Awareness, session: Session): Presence {
  let cursorTimer: ReturnType<typeof setTimeout> | null = null;
  let pendingCursor: Point | null | undefined;

  const publish = (patch: Partial<PresenceState>) => {
    const cur = (awareness.getLocalState() as PresenceState | null) ?? { user: session.presenceUser() };
    awareness.setLocalState({ ...cur, ...patch, user: session.presenceUser() });
  };
  publish({ cursor: null, sel: [], drag: null, typing: null });

  const offUser = session.user.subscribe(() => publish({}));
  const offRole = session.role.subscribe(() => publish({}));
  const onShow = (e: PageTransitionEvent) => {
    if (e.persisted) publish({}); // back from bfcache: pagehide removed our state
  };
  addEventListener("pageshow", onShow);

  return {
    setCursor(p) {
      pendingCursor = p ? { x: Math.round(p.x), y: Math.round(p.y) } : null;
      if (cursorTimer) return;
      cursorTimer = setTimeout(() => {
        cursorTimer = null;
        publish({ cursor: pendingCursor ?? null });
      }, CURSOR_MS);
    },
    setSelection: (ids) => publish({ sel: [...ids] }),
    setDrag: (ids) => publish({ drag: ids ? { ids: [...ids] } : null }),
    setTyping: (id) => publish({ typing: id }),
    setView: (v) => publish({ view: v }),
    mount: () => () => {},
    destroy() {
      if (cursorTimer) clearTimeout(cursorTimer);
      offUser();
      offRole();
      removeEventListener("pageshow", onShow);
    },
  };
}
