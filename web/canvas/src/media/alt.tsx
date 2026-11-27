// The alt-text prompt: a kit Dialog (native <dialog class="pb-dialog">, showModal) rendered by Preact. The kit's
// script never runs inside the canvas, so this needs none of it: showModal gives the focus trap and Escape.
import { render } from "preact";
import { useEffect, useRef } from "preact/hooks";

interface Props {
  value: string;
  name: string;
  done(v: string | null): void;
}

function AltDialog({ value, name, done }: Props) {
  const dlg = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    const d = dlg.current!;
    d.showModal();
    input.current?.select();
    const onClose = () => done(d.returnValue === "ok" ? (input.current?.value ?? "").trim() : null);
    d.addEventListener("close", onClose);
    return () => d.removeEventListener("close", onClose);
  }, []);
  return (
    <dialog ref={dlg} class="pb-dialog lc-alt-dialog" data-alt-dialog="">
      <form method="dialog">
        <div class="pb-dialog__head">
          <div>
            <h3 class="pb-dialog__title">Describe this image</h3>
            <p class="pb-dialog__sub">{name}</p>
          </div>
          <button class="pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm" value="cancel" aria-label="Close">
            <span class="pb-icon pb-icon--close" aria-hidden="true"></span>
          </button>
        </div>
        <div class="pb-dialog__body">
          <div class="pb-field">
            <label class="pb-field__label" for="lc-alt-text">
              Alt text
            </label>
            <span class="pb-input">
              <textarea
                id="lc-alt-text"
                ref={input}
                rows={3}
                maxLength={500}
                aria-describedby="lc-alt-help"
                defaultValue={value}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.shiftKey) {
                    e.preventDefault();
                    dlg.current?.close("ok");
                  }
                }}
              ></textarea>
            </span>
            <span class="pb-field__help" id="lc-alt-help">
              What someone who can't see it should know. Leave it empty for a purely decorative image.
            </span>
          </div>
        </div>
        <div class="pb-dialog__foot">
          <button class="pb-btn pb-btn--ghost" value="cancel">
            Cancel
          </button>
          <button class="pb-btn pb-btn--primary" value="ok">
            Save
          </button>
        </div>
      </form>
    </dialog>
  );
}

/** Asks for alt text. Resolves with the new text, or null when cancelled. */
export function promptAlt(value: string, name: string): Promise<string | null> {
  return new Promise((resolve) => {
    const host = document.createElement("div");
    host.className = "lc-dialog-host";
    document.body.append(host);
    const done = (v: string | null) => {
      resolve(v);
      setTimeout(() => {
        render(null, host);
        host.remove();
      });
    };
    render(<AltDialog value={value} name={name} done={done} />, host);
  });
}
