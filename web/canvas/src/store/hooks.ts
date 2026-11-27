import { useEffect, useRef, useState } from "preact/hooks";
import type { ReadSignal } from "./signal.ts";

/** Re-renders the component when the signal changes. */
export function useSignal<T>(s: ReadSignal<T>): T {
  const v = s.get();
  const seen = useRef(v);
  seen.current = v;
  const [, force] = useState(0);
  useEffect(() => {
    const off = s.subscribe(() => force((n) => n + 1));
    // Effects run after paint: catch a change that landed between render and subscribe.
    if (!Object.is(s.get(), seen.current)) force((n) => n + 1);
    return off;
  }, [s]);
  return v;
}
