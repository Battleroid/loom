import { useSignal } from "../store/hooks.ts";
import type { Session } from "../store/session.ts";

/** [data-conn-status]: its text is exactly connecting, connected, offline or forbidden (docs/contracts.md). */
export function ConnStatus({ session }: { session: Session }) {
  const status = useSignal(session.status);
  return (
    <span class="lc-conn" data-state={status} role="status" aria-live="polite">
      <span class="lc-conn__dot" aria-hidden="true"></span>
      <span data-conn-status="">{status}</span>
    </span>
  );
}

/** Blocking problems (access removed, board gone), as a kit Notice. */
export function BoardNoticeView({ session }: { session: Session }) {
  const n = useSignal(session.notice);
  if (!n) return null;
  const icon = n.status === "down" ? "status-down" : n.status === "warn" ? "status-warn" : "status-info";
  return (
    <div class="lc-notice">
      <div class="pb-notice" data-status={n.status === "info" ? undefined : n.status} role={n.status === "down" ? "alert" : "status"}>
        <span class={`pb-icon pb-icon--${icon}`} aria-hidden="true"></span>
        <p class="pb-notice__title">{n.title}</p>
        {n.body && <p class="pb-notice__body">{n.body}</p>}
      </div>
    </div>
  );
}
