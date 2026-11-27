// Optional minimap: a 2D canvas with every node's footprint and the viewport rectangle. Click or drag to move the
// view. Redraws at most once per frame, on doc changes and view changes. Colours come from kit tokens through the
// element's computed color (nodes) and caret-color (selection and viewport).
import { useEffect, useRef } from "preact/hooks";
import { boundsOf, rotatedAABB } from "../geom/transform.ts";
import { centerOn, visibleWorldRect } from "../geom/viewport.ts";
import type { BoardStore } from "../store/board.ts";
import type { UIState } from "../store/ui.ts";

const W = 184;
const H = 124;
const PAD = 8;

export function Minimap({ store, ui }: { store: BoardStore; ui: UIState }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const map = useRef({ s: 1, ox: 0, oy: 0 });

  useEffect(() => {
    const cv = ref.current!;
    const dpr = Math.min(2, devicePixelRatio || 1);
    cv.width = W * dpr;
    cv.height = H * dpr;
    const g = cv.getContext("2d")!;
    let raf = 0;
    const draw = () => {
      raf = 0;
      const cs = getComputedStyle(cv);
      // Resolved colours (computed values), since a canvas cannot read var() or color-mix() strings.
      const node = cs.color;
      const sel = cs.caretColor;
      const { w, h } = ui.size.get();
      const vis = visibleWorldRect(ui.view.get(), w, h);
      const all = boundsOf(store.records.values());
      const b = all ? boundsOf([all, vis])! : vis;
      const s = Math.min((W - 2 * PAD) / Math.max(1, b.w), (H - 2 * PAD) / Math.max(1, b.h));
      const ox = PAD + (W - 2 * PAD - b.w * s) / 2 - b.x * s;
      const oy = PAD + (H - 2 * PAD - b.h * s) / 2 - b.y * s;
      map.current = { s, ox, oy };
      g.setTransform(dpr, 0, 0, dpr, 0, 0);
      g.clearRect(0, 0, W, H);
      const selected = ui.selection.get();
      for (const r of store.records.values()) {
        const a = rotatedAABB(r);
        g.fillStyle = selected.has(r.id) ? sel : node;
        g.fillRect(ox + a.x * s, oy + a.y * s, Math.max(1.5, a.w * s), Math.max(1.5, a.h * s));
      }
      g.strokeStyle = sel;
      g.lineWidth = 1.5;
      g.strokeRect(ox + vis.x * s, oy + vis.y * s, vis.w * s, vis.h * s);
    };
    const queue = () => {
      if (!raf) raf = requestAnimationFrame(draw);
    };
    draw();
    const offs = [store.version.subscribe(queue), ui.view.subscribe(queue), ui.size.subscribe(queue), ui.selection.subscribe(queue)];
    return () => {
      offs.forEach((f) => f());
      if (raf) cancelAnimationFrame(raf);
    };
  }, [store, ui]);

  const jump = (e: PointerEvent) => {
    const r = ref.current!.getBoundingClientRect();
    const { s, ox, oy } = map.current;
    const world = { x: (e.clientX - r.left - ox) / s, y: (e.clientY - r.top - oy) / s };
    const { w, h } = ui.size.get();
    ui.view.set(centerOn(world, w, h, ui.view.get().zoom));
  };

  return (
    <canvas
      ref={ref}
      class="lc-minimap"
      data-minimap=""
      aria-label="Minimap: click to move the view"
      role="img"
      onPointerDown={(e) => {
        (e.currentTarget as HTMLCanvasElement).setPointerCapture(e.pointerId);
        jump(e);
      }}
      onPointerMove={(e) => {
        if (e.buttons & 1) jump(e);
      }}
    ></canvas>
  );
}

