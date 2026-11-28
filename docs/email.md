# Email

loom can send email: board share links and a note when someone is added to a board. The same sender is what the [admin panel](admin.md) uses for site invitations and a test message. It is off until you give it an SMTP server, and while it is off every email option in the interface is hidden. Nothing else in loom depends on mail: share links, sign-in and invitations by link all work without it.

## Setting it up

Set the `LOOM_SMTP_*` variables on the loom service (the full list is in [configuration](configuration.md#email)). Only the host and the sender address are required.

An SMTP provider on port 587 (the default for `starttls`):

```
LOOM_SMTP_HOST=smtp.example.com
LOOM_SMTP_USERNAME=loom@example.com
LOOM_SMTP_PASSWORD_FILE=/run/secrets/loom_smtp_password   # an app password
LOOM_SMTP_FROM=loom <loom@example.com>
```

Implicit TLS on port 465:

```
LOOM_SMTP_HOST=smtp.example.com
LOOM_SMTP_TLS=tls
LOOM_SMTP_USERNAME=loom@example.com
LOOM_SMTP_PASSWORD_FILE=/run/secrets/loom_smtp_password
LOOM_SMTP_FROM=loom <loom@example.com>
```

A relay on your own network that takes plain connections, such as a homelab Postfix or Mailpit:

```
LOOM_SMTP_HOST=mailpit
LOOM_SMTP_TLS=none
LOOM_SMTP_FROM=loom <loom@example.com>
```

`starttls` and `tls` check the server's certificate. With `starttls`, loom refuses to send if the server will not upgrade the connection, rather than sending in the clear. Use `none` only on a network you trust. The server's log says `mail is on` at startup, with the host and port but never the password.

Mail is sent from the address in `LOOM_SMTP_FROM`. Set up SPF and DKIM for its domain at your provider, or the messages may land in spam.

## What loom sends

| Message | When |
|---|---|
| **A shared board** with a link | A board owner uses **Email this link** in the Share dialog. |
| **A shared board** with a link to the board | A board owner adds a person and leaves **Notify them by email** checked. |
| **An invitation** to loom | A site admin invites someone by email (Admin › Invites, New invite, Send by email). |
| **A test message** | An admin checks the settings (Admin › Overview, Send test email; it goes to their own address). |

Each message is plain text with a simple HTML version, in loom's quiet style. Everything a person typed (names, board names, notes) is escaped in the HTML.

## Emailing a board

In **Share**, make a link, then press **Email this link**. Type up to ten addresses, separated by commas, and an optional note of up to 500 characters. Each person gets a message of their own, so nobody sees the others' addresses. The link in it is the one you just made: a view link works for anyone who opens it, an edit link asks them to sign in first.

loom keeps only a fingerprint of each share link, so it cannot send a link it no longer has. **Email this link** works for links made while the page is open (they get an **Email** button in the list too). To email a link you made earlier, make a new one and revoke the old one.

Adding someone by name or email shows **Notify them by email**, checked by default. If they have an address on file they get a message with a link to the board and the role they were given. If they have none, they are added without a message, and the answer looks the same either way, so the box cannot be used to find out who has an address. Both options are hidden while mail is off.

## Limits

- Each user can send **20 share emails an hour**, link emails and member notices together, one per recipient. A request that would pass the limit is refused whole, and messages that could not be queued do not count.
- At most 10 recipients per request, and notes of at most 500 characters.
- Messages go out through a small in-memory queue, so a slow mail server never holds up the page. A temporary failure is retried twice, 20 and 40 seconds apart; a permanent one (a refused login, a rejected address) is logged and dropped. The queue holds 128 messages, and a restart loses whatever has not been sent. loom tries once more for anything still queued when it shuts down.
- Failures are logged with the server's answer and the number of recipients. Message bodies, which carry the share link, and the SMTP password are never logged.

## The audit log

Each email is recorded for the board: `link.email` (which link, and the addresses) and `member.notify` (which user and role). They are written when the message is queued, not when the server accepts it.

## Trying it locally

`make demo-up` starts a [Mailpit](https://mailpit.axllent.org) beside loom, wired up as above. Open `http://127.0.0.1:8025` to read what loom sent; nothing leaves your machine. The end-to-end stack (`make e2e-isolated`) does the same on an internal network with no published ports, and `test/e2e/specs/mail.spec.mjs` reads the captured mail through Mailpit's API.
