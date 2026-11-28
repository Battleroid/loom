# The admin panel

Site admins have an **Admin** link in the top bar, which opens `/admin`. Every page and API under it needs a site admin's session. Anyone else gets `403`. Every change made here is written to the audit log.

The panel has five sections:

| Section | Path | What it is for |
|---|---|---|
| Overview | `/admin` | Counts, storage, version, email and sign-on status, recent activity |
| Users | `/admin/users` | Every account: create, promote, disable, reset 2FA |
| Invites | `/admin/invites` | One-time links, or emails, that let someone make their own account |
| Audit log | `/admin/audit` | Who did what, when and from where |
| Single sign-on | `/admin/sso` | The OIDC settings as loom read them, and a discovery test |

## Overview

The overview shows:

- **Counts:** active users (with admins and disabled accounts), live and archived projects, boards in live projects, and pending invites.
- **Storage:** uploaded media and link previews (each stored file counted once, however many boards use it) and the SQLite database.
- **System:** the version and commit, whether SMTP is configured, and whether single sign-on is on.
- **Recent activity:** the last ten audit entries as a compact list. Each row has the actor (avatar and `@name`, or `system`), the action as a scope token (`invite | create`, red for removals and failures), the target cut to one line, and the time (relative, with the exact UTC time on hover). It leaves out the IP and the details. The actor links to the audit log filtered to them, and the time to the log filtered to that entry's action, actor and day. **Open the audit log** shows everything.

With SMTP configured, **Send test email** sends one message to your own account's address. If your account has no email address, the button is disabled. The test is limited to 3 a minute and is audited as `mail.test`, with whether it worked.

## Users

The table has one row per account:

| Column | Shows |
|---|---|
| User | Picture (or initials), display name and @username |
| Email | The account's address, or "—" |
| Role | `user` or `admin` |
| 2FA | `on` or `off` (the tooltip lists the factors), or `via SSO` for SSO-only accounts |
| SSO | The linked provider username, or "—" |
| Last sign-in | UTC time, or never |
| Status | `active`, `disabled`, or `temporary password` while the user still has the password an admin set |

Each row's **⋯** menu holds Make admin (or Make regular user), Reset 2FA… (when the user has a factor) and Disable (or Enable). Every action asks first. Your own row has no menu: change your account in Settings. The rules are the ones in [sharing.md](sharing.md): the last active admin can't be demoted or disabled, and disabling someone signs them out everywhere.

**New user** creates an account with a temporary password that you hand over. The user picks their own at first sign-in. Tick **Site admin** to make them an admin. When there's no one to hand a password to, send an invite instead.

## Invites

An invite lets one person make their own account. It works once.

1. Click **New invite**.
2. Choose how to deliver it:
   - **Copy a link** (always available). The dialog shows the link once, with a Copy button. Hand it over however you like.
   - **Send by email**. Shown only when SMTP is configured (`LOOM_SMTP_*`, see [email.md](email.md)). loom mails the link to the address you give. If the mail server refuses the message, no invite is kept and you see why.
3. Optionally, fill in the rest:
   - **Email:**
     - For a link invite, this only pre-fills the form, and the person can change it.
     - For an email invite, the account gets exactly that address, marked as verified because the person proved they can read it.
   - **Role:** `user` (the default) or `admin`.
   - **Expiry:** 1 day, 7 days (the default) or 30 days, or never. Email invites always expire; they default to 7 days.

An address that already belongs to an account can't be invited.

The person opening `/invite/<token>` picks a username, an optional display name and a password, and is signed in. Afterwards they land on the home page, or on the invite's `next` path when it has one. When single sign-on is configured, the page also offers **Continue with <provider>**. That signs them in with the provider and creates an account linked to that identity, even when `LOOM_OIDC_AUTO_PROVISION` is off: the invite is your say-so. A few rules apply to SSO:

- `LOOM_OIDC_ALLOWED_GROUPS` still applies to invited people.
- When `LOOM_OIDC_ADMIN_GROUPS` is set, the group mapping decides the role at every sign-in, including the first. The invite's role is then only a starting point.
- If the provider account is already linked to an account here, that account signs in and the invite stays unused.
- With `LOOM_PASSWORD_LOGIN=false`, the page offers only the SSO button.

The table lists every invite with its state: `pending`, `used` (and by whom), `revoked` or `expired`. A pending invite's **⋯** menu has **Revoke**, which stops the link at once.

Security notes:

- **Tokens:** each is 256 random bits. loom stores only its SHA-256, so the database never holds a working link.
- **Uniform answers:** every invite that is unknown, used, revoked or expired answers the same `410`: "This invite is no longer valid."
- **Rate limit:** opening or redeeming invites is limited to 20 requests a minute per client address.
- **Atomic redemption:** the invite is marked used in the same transaction that creates the account. A refused form, such as a taken username or a short password, leaves the invite unused, and two people can't redeem one invite.
- **Audit entries:** `invite.create`, `invite.send`, `invite.redeem` and `invite.revoke`. The new account's own entries are `user.register` (`via: invite`) and `auth.login` (method `invite` or `sso`).

## Audit log

The log shows entries newest first, 50 to a page, with **Newer** and **Older** buttons and the range ("1–50 of 312"). You can filter by:

- **Who:** a username, or `-` for entries with no actor (the CLI, SSO role mapping, failed sign-ins for unknown names).
- **Action:** a kind (`auth`, `user`, `mfa`, `invite`, `sso`, `link`, `member`, `project`, `board`, `mail`), or one exact action from the list of those seen so far.
- **From / To:** dates, inclusive.

Each entry is one line: when (relative; hover for the exact UTC time), who (or **system**), the action, the target (named where loom knows it: `@user`, a board or project name, an invite's address) and the client IP. Open a row with its chevron, or Enter or Space on it, for its details: the exact time, the full target and each stored field in words (**Method:** password, **Expires in:** 7 days, **Via:** command line, and so on). The stored JSON is behind **Raw** at the bottom. The table is the kit's TableTools grid: one tab stop, arrow keys move between cells.

What gets logged, by the package that does it:

| Area | Actions |
|---|---|
| Sign-in | `auth.login` (with `method`: `password`, `password+totp`, `password+recovery`, `password+passkey`, `passkey`, `sso`, `setup`, `invite`), `auth.login_failed`, `auth.passkey_clone` |
| Accounts | `user.create`, `user.register`, `user.role_change`, `user.disable`, `user.enable`, `user.profile`, `user.password_change`, `user.password_reset`, `user.mfa_reset`, `sso.link` |
| Two-factor | `mfa.totp_enabled`, `mfa.totp_removed`, `mfa.passkey_added`, `mfa.passkey_renamed`, `mfa.passkey_removed`, `mfa.recovery_regenerated` |
| Invites | `invite.create`, `invite.send`, `invite.redeem`, `invite.revoke` |
| Sharing | `link.create`, `link.revoke`, `link.expire`, `link.redeem`, `member.set`, `member.remove` |
| Projects and boards | `project.create`, `project.rename`, `project.archive`, `project.restore`, `project.import`, `project.export`, `board.create`, `board.rename`, `board.delete`, `board.purge` (retention) |
| Admin panel | `mail.test`, `sso.discovery_test` |
| API keys | `key.create`, `key.revoke`, `key.revoke_all` (a password change or a disabled account), `key.use` (at most once an hour per key; see [api.md](api.md)) |

The same data is available as JSON from `GET /api/admin/audit` (see [contracts.md](contracts.md)).

## Single sign-on

`/admin/sso` is read-only. It shows what loom read from the `LOOM_OIDC_*` variables:

- whether SSO is configured, and the button label;
- the issuer and the client id. The client secret is never shown, only whether it is set;
- the allowed and admin groups;
- the auto-provision and link-by-email settings;
- whether password sign-in is on.

It also shows the **callback URL** to paste into the provider's redirect URIs, `<LOOM_PUBLIC_URL>/auth/oidc/callback`, with a Copy button. To change any of these, edit the environment and restart. Setup steps are in [gitea-sso.md](gitea-sso.md).

**Test discovery** fetches `<issuer>/.well-known/openid-configuration` from the server, fresh each time. It reports whether the document names the same issuer and the authorization, token and JWKS endpoints. Only the configured issuer is ever fetched; the button takes no URL. How the server fetches it depends on the issuer:

- **Public, on port 80 or 443:** the request goes through loom's guarded client, which connects to public addresses only.
- **Private or on another port**, which is usual for Gitea on the LAN: the request goes directly, the same way sign-in does. It's allowed because you configured that issuer yourself.

Each test is audited as `sso.discovery_test`.
