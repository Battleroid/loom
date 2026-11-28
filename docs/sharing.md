# Sharing and permissions

How people get into your boards, what they can do there, and how to take access away again. This page is for the people using loom; the exact rules are in [contracts](contracts.md).

## Roles

There are three roles, from least to most:

| Role | Can |
|---|---|
| **Viewer** | Open the board, look around, see who else is there. Cannot change anything. |
| **Editor** | Everything a viewer can, plus add, move, edit and delete notes, media, links and arrows, and add boards to the project. |
| **Owner** | Everything an editor can, plus rename, archive or delete, and manage members and share links. |

A role can be given on a **project** (it applies to every board in it) or on a single **board**. Someone's effective role is the highest one that applies. The person who made a project owns it, and a **site admin** is an owner of everything.

Open **Share** in the board header to add people by username or email, change their role, or remove them. Projects have a **Members** button on the home page for the same thing at project level. With mail set up ([email.md](email.md)), **Notify them by email** (checked by default) sends the person a message with a link to the board. An email address has to be typed in full. Each person can look up 30 people an hour this way, which is plenty for sharing and stops anyone from testing a list of addresses to see who has an account.

## Share links

A share link gives access to one board without adding anyone by name. Make one from **Share**, choose the kind, optionally give it a label and an expiry (up to a year), and copy the link. It is shown once; to hand it out again, make another. With mail set up, **Email this link** sends it to up to ten addresses, with an optional note, while the link is still on screen.

**View links** let anyone with the link look at the board, signed in or not.
- Visitors are **guests**. They see a "View only" badge and cannot edit.
- Guests do not see who anyone is: every signed-in collaborator appears to them as "Collaborator", and other guests as "Guest". Cursors and colours still show, so the board feels alive, but no names or avatars leak.
- Guests get no link back to the project.
- Guests receive the board's content as it is, which includes an opaque author id on each card and arrow. Nothing a guest can open turns those ids into names.
- One view link can have 32 guests on the board at once. Each person can have 8 tabs open on one board. Past either limit, the new tab keeps retrying until a place frees up. An admin can raise both (`SYNC_MAX_SOCKETS_PER_LINK`, `SYNC_MAX_SOCKETS_PER_USER` in [configuration](configuration.md)).

**Edit links** let people join as editors.
- They need a loom account, and loom has no sign-up: make one for each person first (**Admin → Users**), or send them a view link instead. Someone who opens an edit link while signed out sees what it is for, a **Sign in to join** button, who to ask for an account (the project's owner), and, if they already have a view link for the board, **Continue viewing**.
- After signing in they see "Join this board as an editor?". Nothing happens until you press Join, so a link preview or a stray click cannot add anyone.
- A guest's **Sign in** on the board comes back to the board.
- Someone who already has editor or owner access is taken straight to the board.
- Joining adds that person to the board as an editor, until the link expires or is revoked.

**Revoking and expiry.** Revoke a link from **Share** and it stops working at once: guests are disconnected, and everyone who joined through an edit link loses the access it gave (if they had a lower role before, they go back to it). An expiry does the same thing on its own at the chosen time, so a link made for a week of review quietly ends. Anyone you added by name keeps their role, and so does anyone whose role you changed by hand after they joined.

## Seeing each other

Everyone on a board sees the others' avatars in the top right (their profile picture if they set one under Settings, otherwise their initials in their colour), and, as they work, their cursors, selections, and a small badge on a note being typed in or moved. Click an avatar to jump to where that person is looking.

When someone's cursor is off your screen, a small arrow in their colour, with their initials, sits at the edge of the board and points toward them. It fades a little the further away they are, and fades out with their cursor when they go idle. Hover it for their name; click it to glide over to their cursor.

The eye button next to the avatars opens two switches:

- **Show others' activity** off hides other people's cursors, off-screen arrows, selections and badges on your screen. The avatars stay.
- **Share my activity** off stops sending yours. Others still see that you are on the board, but not where your cursor is or what you have selected.

Both are per person, per browser, and take effect immediately.

## Managing people (admins)

Site admins manage people in the admin panel ([admin.md](admin.md)), under **Users** (`/admin/users`):

- **New user** creates a local account with a **temporary password** you give them yourself. At their first sign-in they must choose their own (at least 10 characters) before anything else works. The list marks accounts that still have a temporary password.
- From the row's **⋯** menu, change someone's site role between user and admin, or **disable** the account. Disabling signs them out everywhere and disconnects their open boards.
- You cannot change your own role or status, and the last active admin can never be demoted or disabled.
- The **2FA** column shows who has an authenticator app or passkeys. **Reset 2FA** removes them for someone who lost theirs: you confirm with your own password (and code), and they are signed out everywhere. See [Signing in safely](security.md#when-someone-loses-their-factors).
- To let someone make their own account, send an **invite** (`/admin/invites`): a one-time link, or an email when SMTP is set up.
- Accounts created by single sign-on appear here too, with their provider username in the SSO column. With Gitea groups configured, their site role follows their group; see [Gitea SSO](gitea-sso.md).

Accounts can also be made from the command line, on the server:

```sh
printf '%s\n' 'a long password' | docker compose exec -T loom \
  loom-server admin create-user --username ines --email ines@example.com --password-stdin
```

Without `--keep-password` that password is temporary too.

If someone forgets their password, or it may have leaked, set a new one on the server:

```sh
printf '%s\n' 'a new long password' | docker compose exec -T loom \
  loom-server admin reset-password --username ines --password-stdin
```

They must change it at their next sign-in (unless you add `--keep-password`), and every session they had ends at once, along with any boards they have open. The command waits about half a minute before it finishes, to close any board that was opening at that moment.

Too many wrong passwords from one place lock sign-in for that account from that place only, for a few minutes; the account's owner can still sign in from anywhere else.

If someone lost their authenticator app and passkeys (and their recovery codes), reset their two-factor authentication on the server:

```sh
docker compose exec loom loom-server admin reset-mfa --username ines
```

Their password stays; every session ends and their open boards close. Everyone with a password can turn on two-factor authentication in Settings, and `LOOM_REQUIRE_MFA` can require it; see [Signing in safely](security.md).

## Archived and deleted

Archiving a project hides it and its boards from everyone, and its share links stop working until it is restored (by its owner or an admin, from the home page's archived list). A deleted board is kept for 30 days by default (`LOOM_DELETED_BOARD_RETENTION`) and then purged for good, with its media.

A project's owners can also delete the whole project, live or archived (an archived one: its owner or a site admin), from its "more" menu on the home page. The dialog asks for the project's name. Every board in it is deleted with it, its share links stop working, and anyone with one of its boards open is shut out. It is purged for good after the same retention.
