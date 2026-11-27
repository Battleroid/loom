// Dev only: puts the board into a known state for headless screenshots, from the page URL.
//   ?shot=select&pick=<text>   select the first note whose text starts with <text>
const q = new URLSearchParams(location.search);
if (q.get("shot") === "select") {
  const pick = q.get("pick") || "";
  const t0 = Date.now();
  const tick = () => {
    const c = window.__loomCanvas;
    const el = c && [...document.querySelectorAll("[data-node-id]")].find((n) => n.querySelector("[data-note-editor]")?.value.startsWith(pick));
    if (el) return c.ui.select([el.dataset.nodeId]);
    if (Date.now() - t0 < 4000) setTimeout(tick, 50);
  };
  tick();
}
