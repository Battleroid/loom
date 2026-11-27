// The two presence switches, remembered per user in localStorage. Storage can be missing or throw (private
// windows, blocked site data), so every access is guarded and the defaults (both on) always work.
export interface PresencePrefs {
  /** Draw other people's cursors, selections and badges. */
  showOthers: boolean;
  /** Publish our own cursor, selection, drag, typing and view. */
  shareMine: boolean;
}

export const DEFAULT_PREFS: PresencePrefs = { showOthers: true, shareMine: true };

export interface PrefStore {
  getItem(k: string): string | null;
  setItem(k: string, v: string): void;
}

const key = (userId: string) => `loom.presence.${userId || "guest"}`;

function storage(): PrefStore | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

export function loadPrefs(userId: string, s: PrefStore | null = storage()): PresencePrefs {
  try {
    const raw = s?.getItem(key(userId));
    if (!raw) return { ...DEFAULT_PREFS };
    const v = JSON.parse(raw);
    return {
      showOthers: typeof v?.showOthers === "boolean" ? v.showOthers : DEFAULT_PREFS.showOthers,
      shareMine: typeof v?.shareMine === "boolean" ? v.shareMine : DEFAULT_PREFS.shareMine,
    };
  } catch {
    return { ...DEFAULT_PREFS };
  }
}

export function savePrefs(userId: string, p: PresencePrefs, s: PrefStore | null = storage()) {
  try {
    s?.setItem(key(userId), JSON.stringify(p));
  } catch {
    /* not remembered; the switch still applies to this page */
  }
}
