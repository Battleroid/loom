// Strict-CSP probe page (served at /spike by dev/serve.mjs, under the contracts CSP).
// Each probe sets `outline-offset: 7px` on a fresh element in one way and reports whether it took effect
// and how many securitypolicyviolation events fired while it ran. Probe 0 is the positive control.
import { render, h } from "preact";

const stage = document.getElementById("stage");
const out = document.getElementById("out");
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const fresh = () => {
  const el = document.createElement("div");
  el.textContent = "probe";
  stage.appendChild(el);
  return el;
};
const applied = (el) => getComputedStyle(el).outlineOffset === "7px";

const probes = [
  ["control: <div style> via innerHTML (expect blocked)", () => {
    stage.insertAdjacentHTML("beforeend", '<div id="ih" style="outline-offset: 7px">x</div>');
    return document.getElementById("ih");
  }],
  ["el.setAttribute('style', …)", () => { const el = fresh(); el.setAttribute("style", "outline-offset: 7px"); return el; }],
  ["el.style.cssText = …", () => { const el = fresh(); el.style.cssText = "outline-offset: 7px"; return el; }],
  ["el.style.outlineOffset = … (CSSOM property)", () => { const el = fresh(); el.style.outlineOffset = "7px"; return el; }],
  ["el.style.setProperty('outline-offset', …)", () => { const el = fresh(); el.style.setProperty("outline-offset", "7px"); return el; }],
  ["el.style.setProperty('--custom', …) then var()", () => {
    const el = fresh(); el.style.setProperty("--o", "7px"); el.style.setProperty("outline-offset", "var(--o)"); return el;
  }],
  ["Preact object style={{outlineOffset}}", () => {
    const host = fresh(); host.textContent = "";
    render(h("div", { id: "po", style: { outlineOffset: "7px" } }, "x"), host);
    return document.getElementById("po");
  }],
  ["Preact object style update (re-render)", () => {
    const host = fresh(); host.textContent = "";
    render(h("div", { id: "pu", style: { outlineOffset: "1px" } }, "x"), host);
    render(h("div", { id: "pu", style: { outlineOffset: "7px" } }, "x"), host);
    return document.getElementById("pu");
  }],
  ["Preact string style=\"…\" (uses cssText)", () => {
    const host = fresh(); host.textContent = "";
    render(h("div", { id: "ps", style: "outline-offset: 7px" }, "x"), host);
    return document.getElementById("ps");
  }],
  ["<style> element appended", () => {
    const s = document.createElement("style");
    s.textContent = "#se { outline-offset: 7px }";
    document.head.appendChild(s);
    const el = fresh(); el.id = "se"; return el;
  }],
  ["CSSStyleSheet.insertRule on a new <style>", () => {
    const s = document.createElement("style");
    document.head.appendChild(s);
    const el = fresh(); el.id = "ir";
    try { s.sheet.insertRule("#ir { outline-offset: 7px }"); } catch (e) { el.dataset.err = String(e); }
    return el;
  }],
  ["constructable sheet via adoptedStyleSheets", () => {
    const el = fresh(); el.id = "ad";
    const sh = new CSSStyleSheet();
    sh.replaceSync("#ad { outline-offset: 7px }");
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sh];
    return el;
  }],
  ["element.animate() (Web Animations)", () => {
    const el = fresh();
    el.animate([{ outlineOffset: "7px" }, { outlineOffset: "7px" }], { duration: 100000, fill: "forwards" });
    return el;
  }],
];

const results = [];
for (const [name, run] of probes) {
  const before = window.__csp.count;
  let el = null, err = "";
  try { el = run(); } catch (e) { err = String(e); }
  await wait(120);
  const v = window.__csp.list.slice(before);
  const r = { probe: name, applied: !!el && applied(el), violations: v.length, directive: [...new Set(v.map((x) => x.directive))].join(" "), err };
  results.push(r);
  const tr = document.createElement("tr");
  for (const c of [r.probe, String(r.applied), String(r.violations), r.directive || "—"]) {
    const td = document.createElement("td"); td.textContent = c; tr.appendChild(td);
  }
  out.appendChild(tr);
}
window.__spike = results;
console.log("[spike] " + JSON.stringify(results));
