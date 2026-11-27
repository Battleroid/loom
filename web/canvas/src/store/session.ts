// Who we are on this board and how the connection is doing. Seeded from #canvas-root, then updated by
// every ticket response (the role can change mid-session: close code 4012).
import type { PresenceUser, Role } from "@loom/docschema";
import { Signal } from "./signal.ts";

/** Text of [data-conn-status] (docs/contracts.md §Test hooks). */
export type ConnStatus = "connecting" | "connected" | "offline" | "forbidden";

export interface BoardNotice {
  status: "info" | "warn" | "down";
  title: string;
  body?: string;
}

export interface TicketUser {
  id: string;
  name: string;
  color: string;
  avatar?: string;
}

export class Session {
  readonly role: Signal<Role>;
  readonly user: Signal<TicketUser>;
  readonly status = new Signal<ConnStatus>("connecting");
  readonly notice = new Signal<BoardNotice | null>(null);

  constructor(
    readonly boardId: string,
    readonly boardName: string,
    role: Role,
    user: TicketUser,
  ) {
    this.role = new Signal(role);
    this.user = new Signal(user, (a, b) => JSON.stringify(a) === JSON.stringify(b));
  }

  /** Editors and owners can edit while the board is reachable; after 4003/4004 the canvas is read-only. */
  canEdit() {
    return this.role.get() !== "viewer" && this.status.get() !== "forbidden";
  }

  presenceUser(): PresenceUser {
    const u = this.user.get();
    return { id: u.id, name: u.name, color: u.color, avatar: u.avatar ?? "", role: this.role.get() };
  }

  static fromRoot(el: HTMLElement): Session {
    const d = el.dataset;
    const role: Role = d.role === "owner" || d.role === "editor" ? d.role : "viewer";
    let user: TicketUser = { id: "", name: "Guest", color: "#5b564c" };
    try {
      const u = JSON.parse(d.user || "{}");
      if (u && typeof u === "object") user = { ...user, ...u };
    } catch {
      /* keep the guest identity */
    }
    const s = new Session(d.board || "", d.name || "", role, user);
    // The template chrome reads #canvas-root[data-role]; keep it current after a 4012 role change.
    s.role.subscribe((r) => {
      el.dataset.role = r;
    });
    return s;
  }
}
