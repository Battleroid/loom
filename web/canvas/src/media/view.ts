// Zoom for media nodes: whether a node is big enough on screen to deserve its full-size original, and the
// level of detail. NodeContext gets `view` from M2; until it does, main.tsx hands the view to bindMediaView.
import { useEffect, useState } from "preact/hooks";
import type { View } from "../geom/viewport.ts";
import type { NodeContext, NodeProps } from "../nodes/registry.ts";
import type { ReadSignal } from "../store/signal.ts";

let bound: ReadSignal<View> | null = null;

/** main.tsx: the board's view signal (ui.view). */
export function bindMediaView(view: ReadSignal<View>) {
  bound = view;
}

function viewOf(ctx: NodeContext): ReadSignal<View> | null {
  const v = (ctx as NodeContext & { view?: ReadSignal<View> }).view;
  return v ?? bound;
}

/** Screen px (device pixels) past which an image shows its original rather than the 512 px thumbnail. */
export const FULL_PX = 600;

const dpr = () => (typeof devicePixelRatio === "number" && devicePixelRatio > 0 ? devicePixelRatio : 1);

/**
 * True once the node has been wider than FULL_PX device pixels on screen. It latches: zooming back out keeps
 * the original that is already loaded instead of swapping back. It re-renders only when the answer flips.
 */
export function useBigOnScreen(worldW: number, ctx: NodeContext): boolean {
  const view = viewOf(ctx);
  const test = () => !!view && worldW * view.get().zoom * dpr() > FULL_PX;
  const [big, setBig] = useState(test);
  useEffect(() => {
    if (big || !view) return;
    const check = () => {
      if (test()) setBig(true);
    };
    check();
    return view.subscribe(check);
  }, [view, worldW, big]);
  return big;
}

/** M2's level of detail: "card" when zoomed far out. Undefined (no M2 yet) reads as "full". */
export function lodOf(props: NodeProps): "full" | "card" {
  return (props as NodeProps & { lod?: string }).lod === "card" ? "card" : "full";
}
