// Uploads this tab is running, by placeholder node id: their progress (0..1) and how to cancel them.
import { Signal, type ReadSignal } from "../store/signal.ts";

const progress = new Map<string, Signal<number>>();
const aborts = new Map<string, () => void>();

export const uploadProgress = (nodeId: string): ReadSignal<number> | undefined => progress.get(nodeId);

/** Stops an upload this tab started (the placeholder's cancel button). */
export function cancelUpload(nodeId: string) {
  aborts.get(nodeId)?.();
}

/** Registers a running upload; the returned function ends it. */
export function track(nodeId: string, abort: () => void): { set(f: number): void; end(): void } {
  const sig = new Signal(0);
  progress.set(nodeId, sig);
  aborts.set(nodeId, abort);
  return {
    set: (f) => sig.set(f),
    end: () => {
      progress.delete(nodeId);
      aborts.delete(nodeId);
      sig.set(1);
    },
  };
}
