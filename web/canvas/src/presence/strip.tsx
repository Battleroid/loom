// The avatar strip (top right, beside the connection pill) and its activity popover with two kit switches.
// mount.ts registers it through canvas-core's registerOverlay seam.
import { useEffect, useRef, useState } from "preact/hooks";
import { useSignal } from "../store/hooks.ts";
import type { LivePresence } from "./live.ts";
import { initials, type Person } from "./model.ts";

const MAX_SHOWN = 6;

function label(p: Person): string {
  const who = p.self ? `${p.name} (another tab)` : p.name;
  const role = p.viewer ? ", viewer" : "";
  const state = p.hidden ? ", not sharing activity" : "";
  return `${who}${role}${state}`;
}

/** The picture, or the initials when there is none or it fails to load (the avatar was removed, say). */
function Face({ p }: { p: Person }) {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [p.avatar]);
  if (p.avatar && !failed) {
    return <img class="lc-pr-avatar__img" src={p.avatar} alt="" draggable={false} decoding="async" onError={() => setFailed(true)} />;
  }
  return <span class="lc-pr-avatar__letters">{initials(p.name)}</span>;
}

function AvatarButton({ p, following, onPick }: { p: Person; following: boolean; onPick: (p: Person) => void }) {
  const canJump = !p.hidden && !!p.view;
  const title = canJump ? `${label(p)}. ${following ? "Following; pan to stop" : "Click to follow"}` : label(p);
  return (
    <button
      type="button"
      class="lc-pr-person"
      data-presence-avatar=""
      data-user-id={p.key}
      data-has-avatar={p.avatar ? "" : undefined}
      data-muted={p.hidden ? "" : undefined}
      data-following={following ? "" : undefined}
      aria-label={title}
      aria-pressed={canJump ? following : undefined}
      title={title}
      disabled={!canJump}
      style={{ "--lc-pr-color": p.color }}
      onClick={() => onPick(p)}
    >
      <span class="pb-avatar lc-pr-avatar" aria-hidden="true">
        <Face p={p} />
        <span class="pb-dot lc-pr-avatar__dot" data-status={p.hidden ? undefined : "ok"}></span>
      </span>
      {p.viewer && <span class="lc-pr-person__role">viewer</span>}
    </button>
  );
}

export function PresenceStrip({ presence }: { presence: LivePresence }) {
  const people = useSignal(presence.people);
  const following = useSignal(presence.following);
  const showOthers = useSignal(presence.showOthers);
  const shareMine = useSignal(presence.shareMine);
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);

  // Outside pointerdown and Escape close the popover; Escape returns focus to the trigger.
  useEffect(() => {
    if (!open) return;
    const down = (e: PointerEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setOpen(false);
      trigger.current?.focus();
    };
    document.addEventListener("pointerdown", down, true);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("pointerdown", down, true);
      document.removeEventListener("keydown", key);
    };
  }, [open]);

  const shown = people.slice(0, MAX_SHOWN);
  const rest = people.slice(MAX_SHOWN);
  const followed = following ? people.find((p) => p.key === following) : undefined;
  const pick = (p: Person) => presence.follow(following === p.key ? null : p.key);
  const quiet = !showOthers || !shareMine;

  return (
    <div ref={root} class="lc-pr-strip" data-presence-strip="">
      {followed && (
        <span class="lc-pr-following" role="status">
          following {followed.name}
          <button type="button" class="lc-pr-following__stop" aria-label={`Stop following ${followed.name}`} onClick={() => presence.follow(null)}>
            <span class="pb-icon pb-icon--close" aria-hidden="true"></span>
          </button>
        </span>
      )}
      {people.length > 0 && (
        <div class="pb-avatars lc-pr-people" aria-label="People on this board" role="group">
          {shown.map((p) => (
            <AvatarButton key={p.key} p={p} following={following === p.key} onPick={pick} />
          ))}
          {rest.length > 0 && (
            <span class="pb-avatar pb-avatar--sm pb-avatar--more" role="img" aria-label={rest.map((p) => p.name).join(", ")} title={rest.map((p) => p.name).join(", ")}>
              +{rest.length}
            </span>
          )}
        </div>
      )}
      <button
        ref={trigger}
        type="button"
        class="pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm lc-pr-settings"
        aria-label="Activity settings"
        title="Activity settings"
        aria-expanded={open}
        aria-controls="lc-pr-pop"
        data-presence-settings=""
        data-quiet={quiet ? "" : undefined}
        onClick={() => setOpen(!open)}
      >
        <span class={`pb-icon pb-icon--${quiet ? "eye-off" : "eye"}`} aria-hidden="true"></span>
      </button>
      {open && (
        <div id="lc-pr-pop" class="pb-popover lc-pr-pop" role="dialog" aria-label="Activity">
          <p class="pb-popover__title">Activity</p>
          <label class="pb-choice lc-pr-choice">
            <span>Show others' activity</span>
            <input
              type="checkbox"
              role="switch"
              class="pb-switch"
              data-presence-toggle="show-others"
              checked={showOthers}
              onChange={(e) => presence.showOthers.set((e.currentTarget as HTMLInputElement).checked)}
            />
          </label>
          <label class="pb-choice lc-pr-choice">
            <span>Share my activity</span>
            <input
              type="checkbox"
              role="switch"
              class="pb-switch"
              data-presence-toggle="share-mine"
              checked={shareMine}
              onChange={(e) => presence.shareMine.set((e.currentTarget as HTMLInputElement).checked)}
            />
          </label>
          <p class="lc-pr-pop__note">Changes to the board always sync. These only cover cursors, selections and typing.</p>
        </div>
      )}
    </div>
  );
}
