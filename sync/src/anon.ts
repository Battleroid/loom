// Guests (tickets with `l`) see collaborators anonymised (docs/contracts.md §Awareness handling): cursors and
// colours stay, names become "Collaborator" (or "Guest" for other guests), avatars go, and user ids are replaced
// by an HMAC per board so a guest cannot learn who is who across boards or match ids to accounts.
import { createHmac } from "node:crypto";
import * as encoding from "lib0/encoding";
import type * as awarenessProtocol from "y-protocols/awareness";
import type { PresenceUser } from "@loom/docschema";

/** The key that hashes user ids for guests, derived from the ticket key. */
export function presenceKey(ticketKey: Buffer): Buffer {
  return createHmac("sha256", ticketKey).update("loom presence v1").digest();
}

const isGuestId = (id: string) => id === "" || id.startsWith("anon:");

/** What a guest sees of `u` on board `boardId`. Stable per board and user (per client for guests). */
export function anonUser(u: Partial<PresenceUser>, key: Buffer, boardId: string): PresenceUser {
  const id = typeof u.id === "string" ? u.id : "";
  const guest = isGuestId(id);
  const h = createHmac("sha256", key).update(boardId).update("\0").update(id).digest("base64url").slice(0, 16);
  return {
    id: guest ? `anon:${h}` : `p:${h}`,
    name: guest ? "Guest" : "Collaborator",
    color: typeof u.color === "string" ? u.color : "",
    avatar: "",
    role: u.role === "owner" || u.role === "editor" ? u.role : "viewer",
  };
}

/**
 * encodeAwarenessUpdate for a guest socket: the same clients, clocks and states as the board's awareness, with
 * every `state.user` anonymised.
 */
export function encodeGuestAwareness(aw: awarenessProtocol.Awareness, ids: readonly number[], key: Buffer, boardId: string): Uint8Array {
  const states = aw.getStates();
  const enc = encoding.createEncoder();
  encoding.writeVarUint(enc, ids.length);
  for (const id of ids) {
    let state: unknown = states.get(id) ?? null;
    const clock = aw.meta.get(id)?.clock ?? 0;
    if (state && typeof state === "object" && !Array.isArray(state)) {
      const s = state as Record<string, unknown>;
      if (s.user && typeof s.user === "object") state = { ...s, user: anonUser(s.user as Partial<PresenceUser>, key, boardId) };
    }
    encoding.writeVarUint(enc, id);
    encoding.writeVarUint(enc, clock);
    encoding.writeVarString(enc, JSON.stringify(state));
  }
  return encoding.toUint8Array(enc);
}
