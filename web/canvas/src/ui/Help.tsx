// The ? sheet: a kit dialog.pb-keys rendered by the canvas (pbInit never runs inside #canvas-root, so this is the kit's
// markup and styles with our own open/close). Rows come from shortcuts.ts, the same table the controller follows.
import { useEffect, useRef } from "preact/hooks";
import { useSignal } from "../store/hooks.ts";
import type { UIState } from "../store/ui.ts";
import { keyLabel, SHORTCUTS } from "./shortcuts.ts";

export function HelpSheet({ ui, readOnly }: { ui: UIState; readOnly: boolean }) {
  const open = useSignal(ui.helpOpen);
  const ref = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    if (!open && d.open) d.close();
  }, [open]);

  return (
    <dialog
      ref={ref}
      class="pb-dialog pb-keys lc-help"
      aria-labelledby="lc-help-title"
      data-shortcuts=""
      onClose={() => ui.helpOpen.set(false)}
      onClick={(e) => {
        if (e.target === ref.current) ui.helpOpen.set(false);
      }}
    >
      <header class="pb-dialog__head">
        <h2 class="pb-dialog__title" id="lc-help-title">
          Keyboard shortcuts
        </h2>
        <button type="button" class="pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm" aria-label="Close" onClick={() => ui.helpOpen.set(false)}>
          <span class="pb-icon pb-icon--close" aria-hidden="true"></span>
        </button>
      </header>
      <div class="pb-dialog__body">
        <div class="pb-keys__groups">
          {SHORTCUTS.map((g) => {
            const rows = g.rows.filter((r) => !readOnly || !r.editorsOnly);
            if (!rows.length) return null;
            return (
              <section key={g.title} class="pb-keys__group">
                <h3>{g.title}</h3>
                <dl>
                  {rows.map((r) => (
                    <div key={r.desc}>
                      <dt>{r.desc}</dt>
                      <dd>
                        {r.keys.map((combo, i) => (
                          <span key={i} class="lc-keys__alt">
                            {i > 0 && <span class="lc-keys__or">or</span>}
                            {combo.map((k) => (
                              <span key={k} class="pb-kbd">
                                {keyLabel(k)}
                              </span>
                            ))}
                          </span>
                        ))}
                      </dd>
                    </div>
                  ))}
                </dl>
              </section>
            );
          })}
        </div>
      </div>
    </dialog>
  );
}
