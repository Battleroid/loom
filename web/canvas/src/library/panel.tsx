// The canvas Library panel (editors): a toolbar button ([data-tool=library]) opens a side panel of the person's
// library items as thumbnails with a search. Drag an item onto the board to place it there, or click it to place it
// in the middle of the view. The library page's "Place on a board…" lands here as #library-place={id}, which this
// module places once the board has synced. The kit never binds inside #canvas-root, so this is kit markup with its
// own behaviour.
import "./library.css";
import { useEffect, useRef, useState } from "preact/hooks";
import { screenToWorld } from "../geom/viewport.ts";
import type { Point } from "../geom/rect.ts";
import { toast } from "../kit.ts";
import { useSignal } from "../store/hooks.ts";
import { Signal } from "../store/signal.ts";
import type { UIState } from "../store/ui.ts";
import { registerOverlay, registerTool, type ChromeContext } from "../ui/registry.ts";
import { listItems, type LibraryItem } from "./api.ts";
import { placeOnBoard } from "./place.ts";

/** The drag type a panel tile carries: only this module reads it, so no other drop handler turns it into a link. */
export const LIBRARY_MIME = "application/x-loom-library-item";

export const panelOpen = new Signal(false);
/** Bumped after a place, so the list refetches its "used on" counts. */
const placedTick = new Signal(0);

function centre(ui: UIState): Point {
  const { w, h } = ui.size.get();
  return screenToWorld(ui.view.get(), { x: w / 2, y: h / 2 });
}

async function place(c: ChromeContext, id: string, at: Point) {
  try {
    await placeOnBoard(c, id, at);
    placedTick.set(placedTick.get() + 1);
  } catch (e) {
    toast({ title: "Not placed", body: e instanceof Error ? e.message : String(e), status: "down" });
  }
}

const KIND_ICON: Record<string, string> = { link: "link", image: "image", video: "play", audio: "volume", file: "file", note: "edit" };

function Tile({ item, onPlace }: { item: LibraryItem; onPlace(): void }) {
  const used = item.boards ? `Used on ${item.boards} ${item.boards === 1 ? "board" : "boards"}` : "Unused";
  return (
    <li class="lc-lib__item">
      {/* A div, not a button: Firefox starts no drag from a <button draggable>. */}
      <div
        role="button"
        tabIndex={0}
        class="lc-lib__tile"
        draggable
        data-library-tile=""
        data-item-id={item.id}
        data-item-kind={item.kind}
        aria-label={`Place ${item.title || item.kind} in the middle of the view`}
        title={item.title}
        onClick={onPlace}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onPlace();
          }
        }}
        onDragStart={(e) => {
          const dt = e.dataTransfer;
          if (!dt) return;
          dt.setData(LIBRARY_MIME, item.id);
          dt.effectAllowed = "copy";
        }}
      >
        <span class="lc-lib__thumb" data-kind={item.kind}>
          {item.thumb ? (
            <img src={item.thumb} alt="" loading="lazy" draggable={false} />
          ) : (
            <span class={`pb-icon pb-icon--${KIND_ICON[item.kind] ?? "file"}`} aria-hidden="true"></span>
          )}
        </span>
        <span class="lc-lib__name">{item.title || item.kind}</span>
        <span class="lc-lib__used" data-item-used="">
          {used}
        </span>
      </div>
    </li>
  );
}

function LibraryPanel(c: ChromeContext) {
  const { ui, readOnly, session } = c;
  const open = useSignal(panelOpen);
  const tick = useSignal(placedTick);
  const [q, setQ] = useState("");
  const [items, setItems] = useState<LibraryItem[] | null>(null);
  const [error, setError] = useState("");
  const ref = useRef<HTMLElement>(null);
  const ctx = useRef(c);
  ctx.current = c;

  // Fetch on open, on each search (debounced) and after a place.
  useEffect(() => {
    if (!open || readOnly) return;
    let live = true;
    const t = setTimeout(() => {
      listItems(q)
        .then((list) => live && (setItems(list), setError("")))
        .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)));
    }, 200);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [open, q, tick, readOnly]);

  // Drops of a tile anywhere on the board: claimed here, in the capture phase, before the board's own ingest.
  useEffect(() => {
    const root = ref.current?.closest<HTMLElement>("#canvas-root") ?? document.getElementById("canvas-root");
    if (!root) return;
    const onDrop = (e: DragEvent) => {
      const id = e.dataTransfer?.getData(LIBRARY_MIME);
      if (!e.dataTransfer?.types.includes(LIBRARY_MIME)) return;
      e.preventDefault();
      e.stopPropagation();
      const cur = ctx.current;
      if (!id || cur.readOnly || ref.current?.contains(e.target as Node)) return;
      const vp = root.querySelector(".lc-viewport");
      if (!vp) return;
      const r = vp.getBoundingClientRect();
      void place(cur, id, screenToWorld(cur.ui.view.get(), { x: e.clientX - r.left, y: e.clientY - r.top }));
    };
    root.addEventListener("drop", onDrop, true);
    return () => root.removeEventListener("drop", onDrop, true);
  }, [open]);

  // #library-place={id} from the library page: place it once, when the board is live and editable.
  const status = useSignal(session.status);
  const size = useSignal(ui.size);
  useEffect(() => {
    const m = /^#library-place=([a-z2-7]{16})$/.exec(location.hash);
    if (!m || status !== "connected" || !size.w) return;
    history.replaceState(null, "", location.pathname + location.search);
    if (readOnly) {
      toast({ title: "Not placed", body: "You can only view this board.", status: "warn" });
      return;
    }
    void place(ctx.current, m[1], centre(ui));
  }, [status, readOnly, size.w]);

  if (!open || readOnly) return null;
  return (
    <aside ref={ref} class="lc-lib" data-library-panel="" aria-label="Your library" onKeyDown={(e) => e.key === "Escape" && panelOpen.set(false)}>
      <header class="lc-lib__head">
        <h2 class="lc-lib__title">Library</h2>
        <a class="pb-btn pb-btn--ghost pb-btn--sm" href="/library" data-library-open-page="">
          Open page
        </a>
        <button type="button" class="pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm" aria-label="Close the library" data-library-close="" onClick={() => panelOpen.set(false)}>
          <span class="pb-icon pb-icon--close" aria-hidden="true"></span>
        </button>
      </header>
      <span class="pb-input pb-input--sm lc-lib__search">
        <span class="pb-icon pb-icon--search" aria-hidden="true"></span>
        <input type="search" placeholder="Search your library" aria-label="Search your library" data-library-search="" value={q} onInput={(e) => setQ(e.currentTarget.value)} />
      </span>
      <p class="lc-lib__hint">Drag onto the board, or click to place in the middle.</p>
      {error ? (
        <p class="lc-lib__msg" role="alert">
          {error}
        </p>
      ) : items == null ? (
        <p class="lc-lib__msg">Loading…</p>
      ) : !items.length ? (
        <p class="lc-lib__msg" data-library-empty="">
          {q.trim() ? `Nothing matches “${q.trim()}”.` : "Nothing saved yet. Choose Save to library in a card’s menu."}
        </p>
      ) : (
        <ul class="lc-lib__grid" aria-label="Library items">
          {items.map((it) => (
            <Tile key={it.id} item={it} onPlace={() => void place(ctx.current, it.id, centre(ui))} />
          ))}
        </ul>
      )}
    </aside>
  );
}

registerOverlay(LibraryPanel);
registerTool({
  id: "library",
  label: "Library",
  icon: "folder",
  order: 30,
  run: ({ ui }) => {
    ui.tool.set("select");
    panelOpen.set(!panelOpen.get());
  },
});
