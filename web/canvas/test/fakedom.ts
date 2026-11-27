// Just enough DOM for Preact to render a node component under node:test (no jsdom in the toolchain).
export class FakeNode {
  parentNode: FakeEl | null = null;
  childNodes: FakeNode[] = [];
  constructor(
    readonly nodeType: number,
    public data = "",
  ) {}
  get firstChild() {
    return this.childNodes[0] ?? null;
  }
  get nextSibling(): FakeNode | null {
    const p = this.parentNode;
    if (!p) return null;
    return p.childNodes[p.childNodes.indexOf(this) + 1] ?? null;
  }
  get textContent(): string {
    return this.nodeType === 3 ? this.data : this.childNodes.map((c) => c.textContent).join("");
  }
  remove() {
    this.parentNode?.removeChild(this);
  }
}

export class FakeEl extends FakeNode {
  attributes = new Map<string, string>();
  listeners = new Map<string, ((e: unknown) => void)[]>();
  style = { setProperty() {}, removeProperty() {}, cssText: "" } as Record<string, unknown>;
  [prop: string]: unknown;
  constructor(readonly localName: string) {
    super(1);
  }
  get nodeName() {
    return this.localName.toUpperCase();
  }
  get tagName() {
    return this.nodeName;
  }
  get ownerDocument() {
    return fakeDocument;
  }
  setAttribute(k: string, v: string) {
    this.attributes.set(k, String(v));
  }
  getAttribute(k: string) {
    return this.attributes.get(k) ?? null;
  }
  hasAttribute(k: string) {
    return this.attributes.has(k);
  }
  removeAttribute(k: string) {
    this.attributes.delete(k);
  }
  addEventListener(t: string, fn: (e: unknown) => void) {
    this.listeners.set(t, [...(this.listeners.get(t) ?? []), fn]);
  }
  removeEventListener(t: string, fn: (e: unknown) => void) {
    this.listeners.set(t, (this.listeners.get(t) ?? []).filter((f) => f !== fn));
  }
  dispatch(type: string) {
    const e = { type, target: this, currentTarget: this, preventDefault() {}, stopPropagation() {} };
    for (const fn of this.listeners.get(type) ?? []) fn.call(this, e);
  }
  insertBefore(c: FakeNode, ref: FakeNode | null) {
    c.parentNode?.removeChild(c);
    const i = ref ? this.childNodes.indexOf(ref) : -1;
    if (i < 0) this.childNodes.push(c);
    else this.childNodes.splice(i, 0, c);
    c.parentNode = this;
    return c;
  }
  appendChild(c: FakeNode) {
    return this.insertBefore(c, null);
  }
  removeChild(c: FakeNode) {
    const i = this.childNodes.indexOf(c);
    if (i >= 0) this.childNodes.splice(i, 1);
    c.parentNode = null;
    return c;
  }
  /** Descendants (depth first) matching `pred`. */
  findAll(pred: (e: FakeEl) => boolean): FakeEl[] {
    const out: FakeEl[] = [];
    const walk = (n: FakeNode) => {
      for (const c of n.childNodes) {
        if (c instanceof FakeEl) {
          if (pred(c)) out.push(c);
          walk(c);
        }
      }
    };
    walk(this);
    return out;
  }
  /** Tag name or [attr] lookups only. */
  query(sel: string): FakeEl[] {
    const m = /^\[([\w-]+)\]$/.exec(sel);
    return m ? this.findAll((e) => e.hasAttribute(m[1]!)) : this.findAll((e) => e.localName === sel);
  }
}

export const fakeDocument = {
  createElement: (t: string) => new FakeEl(t),
  createElementNS: (_ns: string, t: string) => new FakeEl(t),
  createTextNode: (s: string) => new FakeNode(3, s),
  documentElement: new FakeEl("html"),
};

/** Installs the fake `document` (once) and returns a fresh container. */
export function fakeRoot(): FakeEl {
  const g = globalThis as Record<string, unknown>;
  if (!g.document) g.document = fakeDocument;
  return new FakeEl("div");
}
