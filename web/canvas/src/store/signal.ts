// A tiny observable value. Enough for view, selection and tool state without a framework dependency.
export interface ReadSignal<T> {
  get(): T;
  /** Calls `fn` on every change (not immediately). Returns an unsubscribe function. */
  subscribe(fn: (v: T) => void): () => void;
}

export class Signal<T> implements ReadSignal<T> {
  private subs = new Set<(v: T) => void>();
  constructor(
    private v: T,
    private eq: (a: T, b: T) => boolean = Object.is,
  ) {}
  get() {
    return this.v;
  }
  set(v: T) {
    if (this.eq(this.v, v)) return;
    this.v = v;
    for (const fn of [...this.subs]) fn(v);
  }
  update(fn: (v: T) => T) {
    this.set(fn(this.v));
  }
  subscribe(fn: (v: T) => void) {
    this.subs.add(fn);
    return () => void this.subs.delete(fn);
  }
}

export const sameSet = <T>(a: ReadonlySet<T>, b: ReadonlySet<T>) => a.size === b.size && [...a].every((x) => b.has(x));
