// Spatial index for viewport culling and hit-test candidates.
import { intersects, type Rect } from "./rect.ts";

export interface SpatialIndex {
  /** Insert or move an entry. */
  upsert(id: string, r: Rect): void;
  remove(id: string): void;
  /** Ids whose rect overlaps `r`. */
  query(r: Rect): Set<string>;
  clear(): void;
  readonly size: number;
}

/**
 * Uniform grid of square cells. Each entry is filed under every cell its rect touches, so a query only
 * visits the cells it covers. When a query would cover more cells than there are entries (far zoomed out)
 * it scans the entries instead.
 */
export class GridIndex implements SpatialIndex {
  private cells = new Map<string, Set<string>>();
  private entries = new Map<string, { r: Rect; keys: string[] }>();

  constructor(readonly cell = 512) {}

  get size() {
    return this.entries.size;
  }

  private span(r: Rect) {
    const c = this.cell;
    return { x0: Math.floor(r.x / c), y0: Math.floor(r.y / c), x1: Math.floor((r.x + r.w) / c), y1: Math.floor((r.y + r.h) / c) };
  }

  upsert(id: string, r: Rect) {
    const prev = this.entries.get(id);
    const s = this.span(r);
    const keys: string[] = [];
    for (let gx = s.x0; gx <= s.x1; gx++) for (let gy = s.y0; gy <= s.y1; gy++) keys.push(gx + ":" + gy);
    if (prev && prev.keys.length === keys.length && prev.keys.every((k, i) => k === keys[i])) {
      prev.r = { ...r };
      return;
    }
    if (prev) this.unfile(id, prev.keys);
    for (const k of keys) {
      let set = this.cells.get(k);
      if (!set) this.cells.set(k, (set = new Set()));
      set.add(id);
    }
    this.entries.set(id, { r: { ...r }, keys });
  }

  remove(id: string) {
    const prev = this.entries.get(id);
    if (!prev) return;
    this.unfile(id, prev.keys);
    this.entries.delete(id);
  }

  private unfile(id: string, keys: string[]) {
    for (const k of keys) {
      const set = this.cells.get(k);
      if (!set) continue;
      set.delete(id);
      if (!set.size) this.cells.delete(k);
    }
  }

  query(r: Rect): Set<string> {
    const out = new Set<string>();
    const s = this.span(r);
    const n = (s.x1 - s.x0 + 1) * (s.y1 - s.y0 + 1);
    if (n > this.entries.size) {
      for (const [id, e] of this.entries) if (intersects(r, e.r)) out.add(id);
      return out;
    }
    for (let gx = s.x0; gx <= s.x1; gx++)
      for (let gy = s.y0; gy <= s.y1; gy++) {
        const set = this.cells.get(gx + ":" + gy);
        if (set) for (const id of set) if (!out.has(id) && intersects(r, this.entries.get(id)!.r)) out.add(id);
      }
    return out;
  }

  clear() {
    this.cells.clear();
    this.entries.clear();
  }
}
