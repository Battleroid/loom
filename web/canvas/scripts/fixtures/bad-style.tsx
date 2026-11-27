// Every pattern check-styles.mjs must reject. Not compiled or bundled; scripts/check-styles.mjs scans it first and
// fails if any rule stops matching.
export const a = <div style="color: red">string style</div>;
export const b = <div style={"color: red"}>string expression</div>;
export const c = (s: string) => <div style={s}>style from an expression</div>;
export function d(el: HTMLElement) {
  el.style.cssText = "color: red";
  el.setAttribute("style", "color: red");
  document.head.appendChild(document.createElement("style"));
  el.innerHTML = '<b style="color: red">x</b>';
}
export const e = <div dangerouslySetInnerHTML={{ __html: "<b>x</b>" }} />;
export const f = '<button onclick="go()">x</button>';
