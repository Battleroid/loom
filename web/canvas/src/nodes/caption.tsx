// Captions: the user's own note on a media or link node (docs/contracts.md §Doc schema, "Captions").
//
// The text is a Y.Text under the node map's "caption" key, edited in place through bindTextarea like a note. Its
// layout lives in data: captionStyle "overlay" (a translucent panel over the media), "overlay-solid" (an opaque band)
// or "below" (a block under the media, like a post's text), and captionPos "bottom" or "top" for the overlays.
//
// "below" grows the node: data.captionH is the part of h the block takes, and the media gets h - captionH. Only the
// client that changed something (typed, resized, switched the style) measures the block and writes h and captionH
// together, so clients with other fonts never fight over it; theirs clip or leave space. Resizing keeps the aspect of
// the media box only (NodeDef.aspectExtra), and the resize gesture asks for a fit before it ends (UIState.grow), so
// the fit joins the resize's undo step.
//
// withCaptions(def) adds all of this to a node type: the component is wrapped, the menu gains Add note / Edit note,
// Note style, At top and Remove note, and the aspect lock learns about the block.
import "./caption.css";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { ComponentType } from "preact";
import * as Y from "yjs";
import { CAPTION_MAX, type CaptionData, type CaptionPos, type CaptionStyle, type NodeType } from "@loom/docschema";
import { currentBoard, effectiveShow } from "../embeds/defaults.ts";
import type { BoardStore, NodeRec } from "../store/board.ts";
import { Signal } from "../store/signal.ts";
import { useSignal } from "../store/hooks.ts";
import { growListeners, NoteMarkdown } from "./note.tsx";
import type { NodeAction, NodeDef, NodeProps } from "./registry.ts";
import { bindTextarea } from "./textbinding.ts";

/** The node's caption text, or null when it has none. */
export const captionText = (rec: { map: Y.Map<unknown> }): Y.Text | null => {
  const t = rec.map.get("caption");
  return t instanceof Y.Text ? t : null;
};

const capData = (rec: NodeRec): CaptionData => (rec.data ?? {}) as CaptionData;

/** Types whose card is too small to cover: their caption is always a block below. */
const CARD_TYPES: ReadonlySet<NodeType> = new Set(["audio", "file"]);

/** Whether the node can only show "below" (audio and file cards, link cards in the post layout). */
export function belowOnly(rec: NodeRec): boolean {
  if (CARD_TYPES.has(rec.type)) return true;
  if (rec.type === "link") return effectiveShow((rec.data as { show?: unknown } | undefined)?.show, currentBoard()) === "post";
  return false;
}

export interface CaptionLayout {
  style: CaptionStyle;
  pos: CaptionPos;
}

/** How the caption renders: the stored choice, else an overlay (at the top on video, clear of its controls). */
export function captionLayout(rec: NodeRec): CaptionLayout {
  const d = capData(rec);
  const style: CaptionStyle = belowOnly(rec) ? "below" : d.captionStyle === "overlay-solid" || d.captionStyle === "below" ? d.captionStyle : "overlay";
  const pos: CaptionPos = d.captionPos === "top" || d.captionPos === "bottom" ? d.captionPos : rec.type === "video" ? "top" : "bottom";
  return { style, pos };
}

/** World px of h the "below" block takes now (0 when the node shows no block). */
export function captionExtra(rec: NodeRec): number {
  const h = capData(rec).captionH;
  if (typeof h !== "number" || !(h > 0) || captionLayout(rec).style !== "below") return 0;
  return Math.min(h, Math.max(0, rec.h - 1));
}

/**
 * The geometry change that keeps the media box when the block's height goes from `cur` to `want`: the node's h moves
 * by the difference, and captionH follows (absent at 0).
 */
export function fitBelow(h: number, cur: number, want: number, minMediaH = 1): { h: number; captionH: number } {
  const media = Math.max(minMediaH, h - cur);
  const c = Math.max(0, Math.ceil(want));
  return { h: Math.round((media + c) * 100) / 100, captionH: c };
}

/** Writes h and data.captionH so the media keeps its height and the block takes `want`. */
function writeFit(store: BoardStore, id: string, want: number) {
  const m = store.nodes.get(id);
  const r = store.records.get(id);
  if (!m || !r) return;
  const cur = typeof capData(r).captionH === "number" ? (capData(r).captionH as number) : 0;
  if (Math.abs(cur - want) < 1 && cur > 0 === want > 0) return;
  const next = fitBelow(r.h, cur, want);
  store.transact(() => {
    const d: Record<string, unknown> = { ...((m.get("data") as Record<string, unknown> | undefined) ?? {}) };
    if (next.captionH > 0) d.captionH = next.captionH;
    else delete d.captionH;
    m.set("data", d);
    if (m.get("h") !== next.h) m.set("h", next.h);
  });
}

// ---- edit requests -------------------------------------------------------------------------------------------------

/** A node whose caption editor should open (set by the menu's Add note / Edit note; the node picks it up). */
const editRequest = new Signal<string | null>(null);

/** Asks the mounted node to re-measure its caption block a frame from now (after the change has rendered). */
export function refitCaption(id: string) {
  requestAnimationFrame(() => growListeners.run([id]));
}

// ---- actions -------------------------------------------------------------------------------------------------------

function patchCaptionData(store: BoardStore, id: string, patch: Partial<CaptionData>, dropBlock: boolean) {
  const m = store.nodes.get(id);
  const r = store.records.get(id);
  if (!m || !r) return;
  store.transact(() => {
    const d: Record<string, unknown> = { ...((m.get("data") as Record<string, unknown> | undefined) ?? {}), ...patch };
    const cur = typeof d.captionH === "number" ? d.captionH : 0;
    if (dropBlock && cur > 0) {
      delete d.captionH;
      m.set("h", Math.max(1, Math.round(r.h - cur)));
    }
    m.set("data", d);
  });
}

export function addCaption(store: BoardStore, id: string) {
  const m = store.nodes.get(id);
  if (!m) return;
  if (!(m.get("caption") instanceof Y.Text)) store.action(() => m.set("caption", new Y.Text()));
  editRequest.set(id);
}

export function removeCaption(store: BoardStore, id: string) {
  const m = store.nodes.get(id);
  const r = store.records.get(id);
  if (!m || !r) return;
  store.action(() => {
    const d: Record<string, unknown> = { ...((m.get("data") as Record<string, unknown> | undefined) ?? {}) };
    const cur = typeof d.captionH === "number" ? d.captionH : 0;
    for (const k of ["captionH", "captionStyle", "captionPos"]) delete d[k];
    m.set("data", d);
    if (cur > 0) m.set("h", Math.max(1, Math.round(r.h - cur)));
    m.delete("caption");
  });
}

export function setCaptionStyle(store: BoardStore, id: string, style: CaptionStyle) {
  const r = store.records.get(id);
  if (!r || captionLayout(r).style === style) return;
  // Left open on purpose: the block is measured a frame later, and that write joins this undo step.
  store.stopCapturing();
  patchCaptionData(store, id, { captionStyle: style }, style !== "below");
  if (style === "below") refitCaption(id);
}

function setCaptionPos(store: BoardStore, id: string, pos: CaptionPos) {
  store.action(() => patchCaptionData(store, id, { captionPos: pos }, false));
}

const STYLE_OPTIONS: readonly { style: CaptionStyle; id: string; label: string; title: string }[] = [
  { style: "overlay", id: "caption-style-overlay", label: "Over", title: "Note over the media, translucent" },
  { style: "overlay-solid", id: "caption-style-solid", label: "Over, solid", title: "Note over the media, on a solid band" },
  { style: "below", id: "caption-style-below", label: "Below", title: "Note below the media; the card grows to fit" },
];

/** Node menu entries for the caption (editors; the menu only shows them for a single node). */
export function captionActions(rec: NodeRec, store: BoardStore): NodeAction[] {
  if (rec.type !== "link" && !(rec.data as { mediaId?: unknown } | undefined)?.mediaId) return []; // still uploading
  const text = captionText(rec);
  if (!text) return [{ id: "caption-add", label: "Add note", run: () => addCaption(store, rec.id) }];
  const lay = captionLayout(rec);
  const out: NodeAction[] = [{ id: "caption-edit", label: "Edit note", run: () => editRequest.set(rec.id) }];
  if (!belowOnly(rec)) {
    for (const o of STYLE_OPTIONS) out.push({ id: o.id, label: o.label, title: o.title, group: "Note style", checked: lay.style === o.style, run: () => setCaptionStyle(store, rec.id, o.style) });
    if (lay.style !== "below") out.push({ id: "caption-top", label: "At top", title: "Put the note at the top of the media", checked: lay.pos === "top", run: () => setCaptionPos(store, rec.id, lay.pos === "top" ? "bottom" : "top") });
  }
  out.push({ id: "caption-remove", label: "Remove note", run: () => removeCaption(store, rec.id) });
  return out;
}

// ---- rendering -----------------------------------------------------------------------------------------------------

/** Re-renders when the text goes from empty to not (the markdown view updates itself). */
function useHasText(text: Y.Text | null): boolean {
  const [has, setHas] = useState(() => !!text && text.length > 0);
  useLayoutEffect(() => {
    if (!text) return setHas(false);
    const check = () => setHas(text.length > 0);
    check();
    text.observe(check);
    return () => text.unobserve(check);
  }, [text]);
  return has;
}

/** Sets a textarea's height to its content (it grows with the text instead of scrolling). */
function autoHeight(ta: HTMLTextAreaElement) {
  ta.style.setProperty("height", "0px");
  ta.style.setProperty("height", `${ta.scrollHeight}px`);
}

const typeLabel: Partial<Record<NodeType, string>> = { image: "image", video: "video", audio: "audio", file: "file", link: "link" };

function CaptionEditor({ text, rec, store, onLeave, onInput }: { text: Y.Text; rec: NodeRec; store: BoardStore; onLeave(): void; onInput(): void }) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const ta = ref.current!;
    const off = bindTextarea(ta, text, store);
    autoHeight(ta);
    if (document.activeElement !== ta) {
      ta.focus({ preventScroll: true });
      ta.setSelectionRange(ta.value.length, ta.value.length);
    }
    const input = () => {
      autoHeight(ta);
      onInputRef.current();
    };
    const remote = () => requestAnimationFrame(() => autoHeight(ta));
    ta.addEventListener("input", input);
    text.observe(remote);
    return () => {
      off();
      ta.removeEventListener("input", input);
      text.unobserve(remote);
    };
  }, [text, store]);
  const onInputRef = useRef(onInput);
  onInputRef.current = onInput;
  return (
    <textarea
      ref={ref}
      class="lc-cap__editor"
      data-caption-editor=""
      aria-label={`Note on this ${typeLabel[rec.type] ?? "card"}`}
      placeholder="Write a note"
      maxLength={CAPTION_MAX}
      rows={1}
      spellcheck
      onBlur={onLeave}
    />
  );
}

/** The small "has a note" mark shown at card level of detail. */
function Badge({ rec }: { rec: NodeRec }) {
  const s = Math.round(Math.min(80, Math.max(28, Math.min(rec.w, rec.h) * 0.16)));
  return (
    <span class="lc-cap-badge" data-caption-badge="" aria-label="Has a note" title="Has a note" style={{ width: `${s}px`, height: `${s}px` }}>
      <span class="pb-icon pb-icon--edit" aria-hidden="true"></span>
    </span>
  );
}

function Captioned({ Inner, props }: { Inner: ComponentType<NodeProps>; props: NodeProps }) {
  const { rec, ctx, lod } = props;
  const text = captionText(rec);
  const has = useHasText(text);
  const lay = captionLayout(rec);
  const below = lay.style === "below";
  const extra = captionExtra(rec);
  const editing = ctx.editing && !!text && !ctx.readOnly && ctx.store.canEdit();
  const body = useRef<HTMLDivElement>(null);
  const md = useRef<HTMLDivElement>(null);
  const [clamped, setClamped] = useState(false);
  const id = rec.id;

  // A request from the menu opens the editor once the caption exists here.
  const req = useSignal(editRequest);
  useEffect(() => {
    if (req === id && text && !ctx.readOnly) {
      editRequest.set(null);
      ctx.setEditing(true);
    }
  }, [req, text, id]);

  // Viewers never edit: drop an editing state the controller may have set.
  useEffect(() => {
    if (ctx.editing && (ctx.readOnly || !text)) ctx.setEditing(false);
  }, [ctx.editing, ctx.readOnly, text]);

  // Measures the block's natural height at width w (world px), or 0 when no block should show.
  const fit = useRef(() => {});
  fit.current = () => {
    const store = ctx.store;
    if (!store.canEdit()) return;
    const r = store.records.get(id);
    if (!r) return;
    const t = captionText(r);
    const show = captionLayout(r).style === "below" && !!t && (t.length > 0 || editing);
    let want = 0;
    if (show) {
      const el = body.current;
      if (!el) return;
      el.style.setProperty("width", `${r.w}px`);
      const ta = el.querySelector("textarea");
      if (ta) autoHeight(ta);
      want = el.offsetHeight;
      el.style.removeProperty("width");
    }
    writeFit(store, id, want);
  };
  useEffect(() => growListeners.add(id, () => fit.current()), [id]);

  // Entering or leaving the editor changes what the block holds: fit it once it is laid out (this client only).
  const was = useRef(editing);
  useLayoutEffect(() => {
    if (was.current !== editing) fit.current();
    was.current = editing;
  }, [editing]);

  // Repair: a selected "below" node with text but no recorded block (an older doc, or the API) is fitted by the
  // editor who selects it.
  useLayoutEffect(() => {
    if (ctx.selected && below && has && !extra && lod !== "card") fit.current();
  }, [ctx.selected, below, has, extra, lod]);

  // Overlays clamp to a few lines; the fade shows only when something is cut.
  useLayoutEffect(() => {
    const el = md.current;
    if (!el || below) return;
    const check = () => setClamped(el.scrollHeight > el.clientHeight + 2);
    check();
    text?.observe(check);
    const ro = typeof ResizeObserver === "function" ? new ResizeObserver(check) : null;
    ro?.observe(el);
    return () => {
      text?.unobserve(check);
      ro?.disconnect();
    };
  }, [text, below, has, editing]);

  // An editor stays mounted while it is in use, even below the card zoom, so it can always be left (blur, Escape).
  const card = lod === "card" && !editing;
  const shown = !!text && (has || editing);

  // A "below" block nobody has measured into the doc yet (no captionH) still gets its room on this client: its
  // natural height comes out of the media's, until an editor's fit records it.
  const [guess, setGuess] = useState(0);
  useLayoutEffect(() => {
    const el = body.current;
    setGuess(below && shown && !extra && !card && el ? el.offsetHeight : 0);
  });
  const room = extra || Math.min(guess, Math.round(rec.h * 0.6));
  const mediaH = Math.max(1, rec.h - room);
  const mediaRec = room ? { ...rec, h: mediaH } : rec;

  const leave = () => {
    ctx.setEditing(false);
    // An empty note is no note: leaving it empty removes it (and its block). Not when the window lost focus.
    const store = ctx.store;
    const r = store.records.get(id);
    const t = r && captionText(r);
    if (r && t && t.length === 0 && store.canEdit() && document.hasFocus()) removeCaption(store, id);
  };
  const startEdit = (e: MouseEvent) => {
    if (ctx.readOnly || !ctx.store.canEdit() || !text) return;
    e.stopPropagation();
    ctx.setEditing(true);
  };

  let block = null;
  if (card) {
    if (room > 0) block = <div class="lc-cap lc-cap--below lc-cap--blank" style={{ top: `${mediaH}px` }} aria-hidden="true"></div>;
  } else if (shown) {
    const cls = below ? "lc-cap--below" : lay.style === "overlay-solid" ? "lc-cap--solid" : "lc-cap--overlay";
    block = (
      <div
        class={`lc-cap ${cls}${rec.type === "link" ? " lc-cap--link" : ""}`}
        data-caption={lay.style}
        data-caption-pos={below ? undefined : lay.pos}
        style={{ top: below ? `${mediaH}px` : undefined, height: below && room ? `${room}px` : undefined }}
        onDblClick={startEdit}
      >
        <div ref={body} class="lc-cap__body">
          {rec.type === "link" && (
            <span class="lc-cap__marker" aria-hidden="true">
              <span class="pb-icon pb-icon--edit"></span>Note
            </span>
          )}
          {editing ? (
            <CaptionEditor text={text!} rec={rec} store={ctx.store} onLeave={leave} onInput={() => fit.current()} />
          ) : (
            <div ref={md} class={`lc-cap__view${clamped ? " is-clamped" : ""}`}>
              <NoteMarkdown text={text!} cls="lc-note__md lc-cap__md" />
            </div>
          )}
        </div>
      </div>
    );
  }
  // One structure in every state, so adding or removing a note never remounts the media (a playing video).
  return (
    <div class={`lc-cap-host${below && (shown || room > 0) ? " lc-cap-host--below" : ""}`} data-caption-host="">
      <div class="lc-cap__media" style={{ height: `${mediaH}px` }}>
        <Inner {...props} rec={mediaRec} />
      </div>
      {block}
      {card && has && <Badge rec={rec} />}
    </div>
  );
}

/** Adds captions to a node type: the wrapped component, the menu entries and the aspect lock's extra height. */
export function withCaptions(def: NodeDef): NodeDef {
  const Inner = def.Component;
  const Component = (props: NodeProps) => <Captioned Inner={Inner} props={props} />;
  return {
    ...def,
    Component,
    actions: (rec, store) => [...(def.actions?.(rec, store) ?? []), ...captionActions(rec, store)],
    aspectExtra: (rec) => captionExtra(rec),
    // The clipboard's text/plain fallback: what the type gave before (a link's URL), then the note.
    plainText: (rec) => {
      const base = def.plainText ? def.plainText(rec) : ((rec.data as { url?: unknown } | undefined)?.url as string | undefined) ?? "";
      return [base, captionText(rec)?.toString() ?? ""].filter(Boolean).join("\n");
    },
  };
}
