// Cross-board pastes copy each media file to the target board first (see rewrite.ts). Imported from main.tsx.
import { registerPasteRewrite } from "../interact/clipboard.ts";
import { rewriteMediaForBoard } from "./rewrite.ts";

registerPasteRewrite((nodes, ctx) => rewriteMediaForBoard(nodes, ctx.toBoard));
