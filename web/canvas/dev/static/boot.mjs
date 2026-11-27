// Dev only: what the Go template does for the chrome it owns (pbInit never runs inside #canvas-root).
import pbInit, { pbTheme } from "/static/vendor/patchbay/patchbay.mjs";
pbInit(document.getElementById("board-chrome"));
document.querySelector("[data-dev-theme]")?.addEventListener("click", () => {
  const dark = document.documentElement.getAttribute("data-theme") === "dark";
  if (typeof pbTheme === "function") pbTheme(dark ? "light" : "dark");
  else document.documentElement.setAttribute("data-theme", dark ? "light" : "dark");
});
