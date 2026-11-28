// Board canvas entry. Mounts into <div id="canvas-root" data-board data-role data-name data-user> (docs/contracts.md).
import "./styles/canvas.css";
import "./nodes/builtin.ts";
import "./media/tool.tsx"; // toolbar "Media" button and its picker input
import "./media/paste.ts"; // cross-board paste copies media to the target board
import "./library/index.ts"; // the Library panel and "Save to library" (docs/library.md)
import { render } from "preact";
import * as Y from "yjs";
import { Awareness } from "y-protocols/awareness";
import { createPresence } from "./presence/live.ts";
import { Board } from "./render/Board.tsx";
import { BoardStore } from "./store/board.ts";
import { LoomProvider } from "./store/provider.ts";
import { Session } from "./store/session.ts";
import { UIState } from "./store/ui.ts";
import { toast } from "./kit.ts";
import { mountIngest } from "./interact/ingest.ts";
import { mountPreview } from "./preview/capture.ts";

function boot() {
  const root = document.getElementById("canvas-root");
  if (!root || !root.dataset.board) return;
  const session = Session.fromRoot(root);
  const doc = new Y.Doc();
  const awareness = new Awareness(doc);
  const store = new BoardStore(doc, session);
  const ui = new UIState();
  const presence = createPresence(awareness, session, { store, ui });
  ui.selection.subscribe((s) => presence.setSelection([...s]));
  ui.editing.subscribe((id) => presence.setTyping(id));
  const provider = new LoomProvider({
    boardId: session.boardId,
    doc,
    awareness,
    session,
    onTooLarge: () => toast({ title: "That change was too large to sync.", body: "Undo it, or split it into smaller pieces.", status: "warn" }),
  });
  render(<Board store={store} ui={ui} session={session} presence={presence} awareness={awareness} />, root);
  mountIngest(root, store, ui, session);
  // The board's card preview on the projects page (editors only; docs/contracts.md, "Board previews").
  const preview = mountPreview({ root, doc, store, session });
  // Debug and e2e handle; read-only use only.
  (window as unknown as { __loomCanvas: unknown }).__loomCanvas = { doc, store, ui, session, provider, awareness, preview };
}

boot();
