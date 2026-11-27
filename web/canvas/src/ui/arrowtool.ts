// The toolbar "Arrow" tool ([data-tool=arrow], key A): press a node, then drag or click to another node.
import { registerTool } from "./registry.ts";

registerTool({
  id: "arrow",
  label: "Arrow",
  order: 10,
  run: ({ ui }) => ui.tool.set(ui.tool.get() === "arrow" ? "select" : "arrow"),
});
