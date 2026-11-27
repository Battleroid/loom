import { useEffect, useLayoutEffect, useRef } from "preact/hooks";
import * as Y from "yjs";
import { registerNode, type NodeProps } from "./registry.ts";
import { bindTextarea } from "./textbinding.ts";

/** Paper colours a note can take. Each maps to a `.lc-paper--<name>` class built from kit tokens in canvas.css. */
export const NOTE_COLORS = ["paper", "yellow", "mint", "red", "blue"] as const;
export type NoteColor = (typeof NOTE_COLORS)[number];

export const noteColor = (c: unknown): NoteColor => (NOTE_COLORS.includes(c as NoteColor) ? (c as NoteColor) : "paper");

function Note({ rec, ctx }: NodeProps) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const text = rec.map.get("text");

  useLayoutEffect(() => {
    if (!ref.current || !(text instanceof Y.Text)) return;
    return bindTextarea(ref.current, text, ctx.store);
  }, [text, ctx.store]);

  useEffect(() => {
    const ta = ref.current;
    if (ta && (ctx.autoFocus || ctx.editing) && document.activeElement !== ta) {
      ta.focus({ preventScroll: true });
      if (ctx.autoFocus) ta.setSelectionRange(ta.value.length, ta.value.length);
    }
  }, [ctx.autoFocus, ctx.editing]);

  const color = noteColor(rec.style.color);
  return (
    <div class={`lc-note lc-paper--${color}`} data-font={rec.style.font ?? "serif"}>
      <textarea
        ref={ref}
        class="lc-note__text"
        data-note-editor=""
        aria-label="Note"
        spellcheck
        readOnly={ctx.readOnly || !(text instanceof Y.Text)}
        placeholder={ctx.readOnly ? "" : "Write something"}
        tabIndex={ctx.selected || ctx.editing ? 0 : -1}
        onFocus={() => ctx.setEditing(true)}
        onBlur={() => ctx.setEditing(false)}
      />
    </div>
  );
}

registerNode("note", {
  Component: Note,
  defaults: () => ({ w: 220, h: 180, style: { color: "yellow" }, text: "" }),
  minSize: { w: 80, h: 60 },
  editable: true,
});
