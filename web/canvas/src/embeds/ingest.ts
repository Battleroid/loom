// Pasted or dropped URLs become link nodes (ingest order 20, after files). The node appears at once with a loading
// state; when the server's preview arrives the node gets data.unfurlId (and, if nobody resized it meanwhile, a size
// that fits the preview). The loading state lives only in this client: other clients, and this one after a reload,
// see a plain URL card until unfurlId lands, never a spinner that cannot finish.
// The node's layout (data.show) is the board's default, else the pasting user's own, else "post" (./defaults.ts). If
// the user's preferences have not arrived yet, the node starts with what is known and takes the personal default when
// they do, unless someone changed its layout meanwhile.
import { registerIngest } from "../interact/ingest.ts";
import { createNodeJSON } from "../nodes/registry.ts";
import type { BoardStore } from "../store/board.ts";
import { requestUnfurl, type UnfurlJSON } from "./api.ts";
import { defaultSize, guessProvider } from "./classify.ts";
import { boardLinkShow, loadPersonalPrefs, newLinkShow, personalLoaded } from "./defaults.ts";
import { fitSize, type Show } from "./layout.ts";

const MAX_LINKS = 8;

function attach(store: BoardStore, id: string, url: string, u: UnfurlJSON, placed: { w: number; h: number }, provisional: Show | null) {
  store.transact(() => {
    const m = store.nodes.get(id);
    if (!m) return; // deleted while loading
    const data = (m.get("data") as Record<string, unknown> | undefined) ?? {};
    if (data.url !== url) return;
    const show = provisional && data.show === provisional ? newLinkShow(store) : data.show === "media" ? "media" : "post";
    m.set("data", { ...data, unfurlId: u.id, show });
    if (m.get("w") === placed.w && m.get("h") === placed.h) {
      const size = fitSize(u, placed.w, show, u.provider);
      if (Math.abs(size.h - placed.h) > 8) m.set("h", size.h);
    }
  });
}

registerIngest(20, (item, ctx) => {
  if (!item.urls.length || item.files.length) return false;
  const { store, session, ui } = ctx;
  if (!store.canEdit()) return false;
  const made: string[] = [];
  item.urls.slice(0, MAX_LINKS).forEach((url, i) => {
    const provider = guessProvider(url);
    const size = defaultSize(provider);
    const base = createNodeJSON("link", ctx.at.x + i * 28, ctx.at.y + i * 28, store.maxZ() + 1, session.user.get().id);
    const show = newLinkShow(store);
    const provisional = !boardLinkShow(store) && !personalLoaded() ? show : null;
    const n = { ...base, w: size.w, h: size.h, x: Math.round(ctx.at.x + i * 28 - size.w / 2), y: Math.round(ctx.at.y + i * 28 - size.h / 2), data: { url, show } };
    const id = store.addNode(n);
    if (!id) return;
    made.push(id);
    void Promise.all([requestUnfurl(session.boardId, url), provisional ? loadPersonalPrefs() : null]).then(([u]) => {
      if (u) attach(store, id, url, u, size, provisional);
    });
  });
  if (made.length) ui.select(made);
  return made.length > 0;
});
