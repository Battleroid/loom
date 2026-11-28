import { useEffect, useLayoutEffect, useRef } from "preact/hooks";
import * as Y from "yjs";
import type { NodeStyle } from "@loom/docschema";
import { registerNode, type NodeProps } from "./registry.ts";
import { bindTextarea } from "./textbinding.ts";
import { buildMarkdown } from "./markdown.ts";

/** Paper colours a note can take. Each maps to a `.lc-paper--<name>` class built from kit tokens in canvas.css. */
export const NOTE_COLORS = ["paper", "yellow", "mint", "red", "blue", "slate"] as const;
export type NoteColor = (typeof NOTE_COLORS)[number];
export const noteColor = (c: unknown): NoteColor => (NOTE_COLORS.includes(c as NoteColor) ? (c as NoteColor) : "paper");

export const NOTE_FONTS = [
  { id: "sans", label: "Sans" },
  { id: "serif", label: "Serif" },
  { id: "mono", label: "Mono" },
  { id: "hand", label: "Hand" },
] as const satisfies readonly { id: NonNullable<NodeStyle["font"]>; label: string }[];

/** Font sizes (px at zoom 1) offered in the node menu. 17 is the default. */
export const NOTE_SIZES = [
  { size: 14, label: "S" },
  { size: 17, label: "M" },
  { size: 23, label: "L" },
  { size: 32, label: "XL" },
] as const;
export const NOTE_DEFAULT_SIZE = 17;
/** Height a note starts at and never auto-shrinks below. */
export const NOTE_BASE_H = 180;

const MOVE_SLOP = 4;

/** Rendered markdown-lite, refreshed whenever the text changes. Links open in a new tab, but not after a drag. */
export function NoteMarkdown({ text, cls = "lc-note__md" }: { text: Y.Text; cls?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current!;
    const render = () => el.replaceChildren(...(buildMarkdown(document, text.toString()) as unknown as Node[]));
    render();
    text.observe(render);
    return () => text.unobserve(render);
  }, [text]);
  useEffect(() => {
    const el = ref.current!;
    let down: { x: number; y: number } | null = null;
    const onDown = (e: PointerEvent) => (down = { x: e.clientX, y: e.clientY });
    const onClick = (e: MouseEvent) => {
      const a = (e.target as HTMLElement).closest("a");
      if (!a) return;
      if (down && Math.hypot(e.clientX - down.x, e.clientY - down.y) > MOVE_SLOP) e.preventDefault();
      down = null;
    };
    el.addEventListener("pointerdown", onDown);
    el.addEventListener("click", onClick);
    return () => {
      el.removeEventListener("pointerdown", onDown);
      el.removeEventListener("click", onClick);
    };
  }, []);
  return <div ref={ref} class={cls}></div>;
}

/** Height the textarea's content needs, measured by collapsing it for a moment. */
function contentHeight(ta: HTMLTextAreaElement): number {
  const st = ta.style;
  st.setProperty("flex", "none");
  st.setProperty("height", "0px");
  const h = ta.scrollHeight;
  st.removeProperty("height");
  st.removeProperty("flex");
  return h;
}

function Note({ rec, ctx, lod }: NodeProps) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const text = rec.map.get("text");
  const style = rec.style;
  const sized = style.sized === true;
  const card = lod === "card";

  useLayoutEffect(() => {
    if (card || !ref.current || !(text instanceof Y.Text)) return;
    return bindTextarea(ref.current, text, ctx.store);
  }, [text, ctx.store, card]);

  useLayoutEffect(() => {
    const ta = ref.current;
    if (ta && (ctx.autoFocus || ctx.editing) && document.activeElement !== ta) {
      ta.focus({ preventScroll: true });
      if (ctx.autoFocus) ta.setSelectionRange(ta.value.length, ta.value.length);
    }
  }, [ctx.autoFocus, ctx.editing, card]);

  // Auto-grow: only the client whose user is typing (or changed the font) measures and writes the height, so
  // clients with different fonts never fight over it.
  const recH = useRef(rec.h);
  recH.current = rec.h;
  const view = useRef<HTMLDivElement>(null);
  const fit = useRef(() => {});
  fit.current = () => {
    const ta = ref.current;
    if (!ta || sized || !ctx.store.canEdit()) return;
    // The rendered view (headings, list spacing) can need more room than the raw text in the textarea.
    let shown = 0;
    const v = view.current;
    const md = v?.firstElementChild as HTMLElement | null;
    if (v && md) {
      const cs = getComputedStyle(v);
      shown = md.offsetHeight + parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom);
    }
    const want = Math.max(NOTE_BASE_H, Math.ceil(contentHeight(ta)), Math.ceil(shown));
    if (Math.abs(want - recH.current) > 1) ctx.store.transact(() => rec.map.set("h", want));
  };
  useEffect(() => {
    const ta = ref.current;
    if (!ta || card) return;
    const onInput = () => fit.current();
    ta.addEventListener("input", onInput);
    return () => ta.removeEventListener("input", onInput);
  }, [card]);
  // Leaving the editor shows the rendered view: fit it once it is laid out.
  const wasEditing = useRef(ctx.editing);
  useEffect(() => {
    if (wasEditing.current && !ctx.editing) requestAnimationFrame(() => fit.current());
    wasEditing.current = ctx.editing;
  }, [ctx.editing]);
  const id = rec.id;
  // Re-fit when the node menu changed this note's font or size on this client.
  useEffect(() => growListeners.add(id, () => requestAnimationFrame(() => fit.current())), [id]);

  const color = noteColor(style.color);
  const size = typeof style.size === "number" && style.size >= 8 && style.size <= 96 ? style.size : NOTE_DEFAULT_SIZE;
  const textStyle = { fontSize: `${size}px`, textAlign: style.align ?? "left" };
  const cls = `lc-note lc-paper--${color}`;
  const font = style.font ?? "serif";

  if (card) {
    // Card: the opening text with the markdown marks dropped (no parsing at this size).
    const first =
      text instanceof Y.Text
        ? text
            .toString()
            .slice(0, 200)
            .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
            .replace(/^\s*(#{1,3}|[-*+]|\d{1,3}[.)])\s+/gm, "")
            .replace(/[*_`]/g, "")
            .slice(0, 140)
        : "";
    return (
      <div class={`${cls} lc-note--card`} data-font={font}>
        <div class="lc-note__card" style={{ fontSize: textStyle.fontSize, textAlign: textStyle.textAlign }}>
          {first}
        </div>
      </div>
    );
  }
  return (
    <div class={cls} data-font={font} data-note-id={id}>
      <textarea
        ref={ref}
        class="lc-note__text"
        data-note-editor=""
        aria-label="Note"
        spellcheck
        style={{ fontSize: textStyle.fontSize, textAlign: textStyle.textAlign }}
        readOnly={ctx.readOnly || !(text instanceof Y.Text)}
        placeholder={ctx.readOnly ? "" : "Write something"}
        tabIndex={ctx.selected || ctx.editing ? 0 : -1}
        onFocus={() => ctx.setEditing(true)}
        onBlur={() => ctx.setEditing(false)}
      />
      {!ctx.editing && text instanceof Y.Text && (
        <div ref={view} class="lc-note__view" style={{ fontSize: textStyle.fontSize, textAlign: textStyle.textAlign }} aria-hidden="true">
          <NoteMarkdown text={text} />
        </div>
      )}
    </div>
  );
}

/** Mounted notes and their re-fit callbacks; Board runs them when UIState.grow fires. */
export const growListeners = {
  map: new Map<string, () => void>(),
  add(id: string, fn: () => void) {
    this.map.set(id, fn);
    return () => {
      if (this.map.get(id) === fn) this.map.delete(id);
    };
  },
  run(ids: Iterable<string>) {
    for (const id of ids) this.map.get(id)?.();
  },
};

registerNode("note", {
  Component: Note,
  defaults: () => ({ w: 220, h: NOTE_BASE_H, style: { color: "yellow" }, text: "" }),
  minSize: { w: 80, h: 60 },
  editable: true,
});
