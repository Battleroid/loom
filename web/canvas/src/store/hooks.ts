import { useEffect, useState } from "preact/hooks";
import type { ReadSignal } from "./signal.ts";

/** Re-renders the component when the signal changes. */
export function useSignal<T>(s: ReadSignal<T>): T {
  const [, force] = useState(0);
  useEffect(() => s.subscribe(() => force((n) => n + 1)), [s]);
  return s.get();
}
