# Strict CSP spike (canvas, M0)

**Question.** Can the canvas run under the contracts CSP with no `'unsafe-inline'`? The policy in force is `style-src <origin>/static/`, `script-src <origin>/static/`, `default-src 'none'`.

**Answer.** Yes, as long as every style goes through CSSOM. Preact's object `style` does exactly that. Nothing in the bundled dependencies injects styles.

## How it was measured

- **The probe page.** `web/canvas/dev/serve.mjs` serves `/spike` (`dev/spike/spike.html` and `spike.jsx`, bundled in memory with the canvas's own Preact) under the exact contracts header. `curl -I` confirmed the header:
  ```
  Content-Security-Policy: default-src 'none'; script-src http://127.0.0.1:8090/static/; style-src http://127.0.0.1:8090/static/; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self' ws://127.0.0.1:8090; frame-src https://www.youtube-nocookie.com https://platform.twitter.com https://www.instagram.com; form-action 'self'; base-uri 'none'; frame-ancestors 'none'
  ```
- **The probes.** Each probe sets `outline-offset: 7px` on a fresh element in one way. It then waits 120 ms, reads `getComputedStyle`, and counts the `securitypolicyviolation` events caught by `/static/dev/csp-log.js`. That listener is a classic script loaded first in `<head>`.
- **Browser.** The Claude desktop Browser pane, Chrome 156.0.8078.100 (`navigator.userAgent`), with the tab visible.
- **Positive controls.** The first two probes, and the `<style>` probes, were expected to be blocked, and they were. That proves the listener and the header are live. The browser console showed the matching native errors ("Applying inline style violates the following Content Security Policy directive 'style-src …'").

| Probe | Style applied | Violations | Directive |
|---|---|---|---|
| control: `<div style>` via `insertAdjacentHTML` | no | 1 | `style-src-attr` |
| `el.setAttribute('style', …)` | no | 1 | `style-src-attr` |
| `el.style.cssText = …` | **yes** | 0 | — |
| `el.style.outlineOffset = …` | yes | 0 | — |
| `el.style.setProperty('outline-offset', …)` | yes | 0 | — |
| `el.style.setProperty('--o', …)` then `var(--o)` | yes | 0 | — |
| Preact object `style={{ outlineOffset }}` | yes | 0 | — |
| Preact object style, re-rendered with a new value | yes | 0 | — |
| Preact string `style="…"` (Preact assigns `cssText`) | **yes** | 0 | — |
| `<style>` element appended | no | 1 | `style-src-elem` |
| `insertRule` on a new `<style>` | no | 1 | `style-src-elem` (from the element) |
| constructable `CSSStyleSheet` + `adoptedStyleSheets` | yes | 0 | — |
| `element.animate()` | yes | 0 | — |

## Answers

1. **Does Preact's object `style` work under `style-src <origin>/static/` with no `'unsafe-inline'`?** Yes. In Preact 11.2.0, `src/diff/props.js` `setStyle` assigns `style[key] = value`, or `style.setProperty` for names starting with `-`. Those are CSSOM writes, so they raised no violations on first render or on update. Preact 11 no longer appends `px` to numbers, so the canvas always passes strings with units (`` `${x}px` ``).

2. **Do the deps inject `<style>` tags or use `cssText`?** No `<style>` injection anywhere.
   - **The built bundle.** `internal/web/static/canvas/canvas.js` was grepped for `createElement("style")`, `setAttribute("style"`, `insertRule`, `adoptedStyleSheets`, `insertAdjacentHTML`, `eval(` and `new Function`. There were 0 hits for each.
   - **The two `cssText` hits** are both Preact's string-style branch (`typeof n=="string" ? e.style.cssText = n`). The canvas never takes that branch.
   - **The two `innerHTML` hits** are Preact's `dangerouslySetInnerHTML` path, which the canvas never uses.
   - **`node_modules`.** Grepping yjs 13.6.33, y-protocols 1.0.7 and lib0 0.2.120 found nothing. In preact, only `props.js` and its dist copy matched.
   - **The kit.** `patchbay.mjs` is loaded from `/static/vendor/patchbay/` and is not in this bundle. Grepping it found:
     - 0 hits for `<style>` creation, `setAttribute('style')`, `insertRule`, `adoptedStyleSheets`, `eval` and `new Function`;
     - one `cssText`, in `pbStyled`, which moves `data-style` into CSSOM (allowed, per the table above);
     - many `innerHTML` and `insertAdjacentHTML` uses. Those build markup that carries `data-style` rather than `style`.

     The canvas calls only `pbToast`. Triggering it with a 4008 close rendered a kit toast and left `window.__csp.count` at 0.

3. **Is `el.style.cssText` an inline-style violation?** Not in Chrome. The `cssText` probe, and Preact's string style (which is `cssText` underneath), applied with 0 violations. CSP gates the parser and `setAttribute('style')` (`style-src-attr`), not CSSOM. We avoid `cssText` anyway:
   - it replaces every declaration on the element, including ones Preact or other code set;
   - it invites building style strings from data;
   - CSSOM writes are outside CSP today, but we would rather not depend on that staying true.

4. **Do we need a check that bans string `style`?** Yes. The browser will not catch it, because a string `style` prop becomes `cssText` and passes silently. The rule "no `style=` in markup" therefore has to be enforced in source.
   - **The check.** `web/canvas/scripts/check-styles.mjs` runs first in `npm test` (and alone as `npm run lint:styles`). It rejects all of these in `web/canvas/src`:
     - `style="…"` and `style={"…"}`, `` style={`…`} `` and `style={expr}` (only `style={{ … }}` is allowed);
     - `.cssText` and `setAttribute("style")`;
     - `createElement("style")`;
     - `innerHTML`, `outerHTML`, `insertAdjacentHTML` and `dangerouslySetInnerHTML`;
     - string `on*="…"` handlers.
   - **Self-test.** It first scans `scripts/fixtures/bad-style.tsx` and fails if any rule stops matching.

## The canvas under the policy

The full dev harness serves the same header, with `dev.html` shaped like the board page. Two pane tabs were run through it with real input: adding, typing, dragging, recolouring, deleting and undoing notes, zooming, panning, viewer mode, and close codes 4003, 4004, 4008 and 4010. Results:
- **The tabs.** Both reported `window.__csp.count === 0`.
- **The consoles.** Read with a filter, they held only the four violations sourced from `/static/dev/spike.js`, the positive controls.
- **The server.** The dev server's `/dev/csp` beacon log likewise received only those four.

**How the canvas styles things:**
- the world layer's transform and the grid custom properties: `style.setProperty`;
- node position, size and stacking: Preact object `style`;
- everything else: classes in `canvas.css`, a `<link>`ed file under `/static/`.

## Notes for later milestones

- **M4 media and M5 embeds.** Size iframes and players with object `style` or classes. Never build markup strings.
- **Third-party SDK scripts.** The X and Instagram widget scripts inject `<style>` and inline styles, and they would violate this policy. M5 should embed them through `frame-src` iframes only, which the contract already plans.
- **Kit components inside `#canvas-root`.** Render them as Preact markup with kit classes. Never pass a string through `pbNotice` / `innerHTML`.
