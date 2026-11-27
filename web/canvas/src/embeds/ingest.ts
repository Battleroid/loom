// Pasted or dropped URLs become link nodes (ingest order 20, after files). The node appears at once with a loading
// state; when the server's preview arrives the node gets data.unfurlId (and, if nobody resized it meanwhile, a size
// that fits the preview). The loading state lives only in this client: other clients, and this one after a reload,
// see a plain URL card until unfurlId lands, never a spinner that cannot finish.
import { registerIngest } from "../interact/ingest.ts";
import { createNodeJSON } from "../nodes/registry.ts";
import type { BoardStore } from "../store/board.ts";
import { requestUnfurl, type UnfurlJSON } from "./api.ts";
import { defaultSize, guessProvider } from "./classify.ts";
import { fitSize } from "./layout.ts";

const MAX_LINKS = 8;

function attach(store: BoardStore, id: string, url: string, u: UnfurlJSON, placed: { w: number; h: number }) {
  store.transact(() => {
    const m = store.nodes.get(id);
    if (!m) return; // deleted while loading
    const data = (m.get("data") as Record<string, unknown> | undefined) ?? {};
    if (data.url !== url) return;
    m.set("data", { ...data, unfurlId: u.id });
    if (m.get("w") === placed.w && m.get("h") === placed.h) {
      const size = fitSize(u, placed.w, data.show === "media" ? "media" : "post", u.provider);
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
    const n = { ...base, w: size.w, h: size.h, x: Math.round(ctx.at.x + i * 28 - size.w / 2), y: Math.round(ctx.at.y + i * 28 - size.h / 2), data: { url, show: "post" as const } };
    const id = store.addNode(n);
    if (!id) return;
    made.push(id);
    void requestUnfurl(session.boardId, url).then((u) => {
      if (u) attach(store, id, url, u, size);
    });
  });
  if (made.length) ui.select(made);
  return made.length > 0;
});
