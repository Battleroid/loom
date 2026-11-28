# Signing in safely

loom's sign-in page faces the internet. This page covers what protects it: two-factor authentication (2FA) for password accounts, the sign-in limits, and how to recover an account. The second-factor code was ported from snap-share, where it was hardened by a security review.

## Who gets two-factor authentication

Second factors belong to **password sign-in**:

- An account with a password can add an **authenticator app** (TOTP), **passkeys** or security keys, or both. After the password, signing in then asks for one of them.
- **Single sign-on** (Gitea or another OIDC provider) leaves the second factor to the provider: loom does not ask for one after an SSO sign-in. Turn on 2FA in Gitea (**Settings › Security › Two-Factor Authentication**; an admin can require it there) so SSO accounts get the same protection. An SSO-only account sees a note in Settings instead of the 2FA section.
- With `LOOM_PASSWORD_LOGIN=false` there is no password sign-in, so the 2FA settings, passkey sign-in and `LOOM_REQUIRE_MFA` are all off.

## Setting it up

Everything is in **Settings › Two-factor authentication** (`/settings#settings-2fa`). Every change asks you to confirm it's you: your current password and, once 2FA is on, a code from your app, a recovery code or a passkey.

- **Authenticator app.** Scan the QR code (or type the setup key) into any TOTP app (Aegis, 1Password, Google Authenticator, …), then enter the 6-digit code it shows. The app is listed as `<loom host>:<username>`. **Replace…** sets up a new app; the old one keeps working until the new code is confirmed. **Turn off…** removes it.
- **Passkeys.** **Add a passkey** saves one in your browser, phone or password manager, or on a security key. Rename or remove them in the list below. A passkey works two ways: as the second step after your password, or on its own with **Sign in with a passkey** on the sign-in page (it checks your fingerprint, face or PIN, so it counts as both factors). Passkeys need `LOOM_PUBLIC_URL` to be a domain name; on an IP address the option is hidden.
- **Recovery codes.** Turning on your first factor makes 10 one-time recovery codes and shows them **once**: copy, download or print them and keep them somewhere safe. Each code signs you in once in place of the app or a passkey. **Make new codes…** replaces the whole set. loom stores only a hash of each code.

Turning on the first factor signs you out on every other device and closes the boards open there; the browser you used stays signed in.

## Signing in

After the password, `/login/2fa` offers every way you have: a code from the app, your passkey, or a recovery code (under **Use a recovery code**).

- A code works once: the same 6 digits (or an older code) can't be used again, even within its 30 seconds.
- A challenge lasts 5 minutes and allows 5 wrong codes or passkeys, then you start again from the password.
- Wrong codes also count against a budget per account and per address, like wrong passwords: 5, then one more every 3 minutes. Codes guessed from one place never lock you out somewhere else, and a correct password never refills that budget.

## Requiring it

`LOOM_REQUIRE_MFA` (default `off`) makes 2FA mandatory for password sign-in:

| Value | Covers |
|---|---|
| `off` | nobody |
| `admins` | site admins |
| `all` | every account with a password |

A covered user who has no second factor yet is sent to Settings, Two-factor, right after signing in, and nothing else works until they add an authenticator app or a passkey: pages redirect there and other API calls answer `403`. (A temporary password comes first: they choose their own password, then set up 2FA.) While covered, the last factor can't be removed. SSO sessions are never held.

## When someone loses their factors

An admin resets 2FA for another account:

- **In the browser:** **Users** (`/admin/users`) shows each account's 2FA. **Reset 2FA** asks for your own password (and your own code if you have 2FA), then removes the account's app, passkeys and recovery codes, signs it out everywhere and closes its open boards. The next sign-in needs only the password; under `LOOM_REQUIRE_MFA` they set a factor up again. You can't reset your own here.
- **On the server:**

  ```sh
  docker compose exec loom loom-server admin reset-mfa --username ines
  ```

  It does the same, and waits about half a minute to close any board that was opening at that moment.

If the password is lost too, `loom-server admin reset-password` sets a new one ([sharing.md](sharing.md#managing-people-admins)).

## Other protections

- **Sign-in limits.** Wrong passwords lock sign-in for that account from that address only ([sharing.md](sharing.md#managing-people-admins)).
- **Sessions.** Changing your password signs out every other session and gives this browser a fresh one. Sessions end after 30 days unused, or 90 days after sign-in.
- **Passkey checks.** loom accepts passkeys only from its own origin (`LOOM_PUBLIC_URL`, never another site or a frame), asks for user verification for passkey-only sign-in and proofs, and refuses a passkey whose signature counter goes back (a sign of a copied key; logged as `auth.passkey_clone`).
- **Secrets at rest.** Authenticator-app secrets are encrypted with a key derived from `LOOM_SECRET_KEY`. If that key changes, codes from apps stop working (Settings says so); set the app up again, or sign in with a passkey or recovery code meanwhile.
- **Audit log.** Sign-ins (with the method, e.g. `password+totp`), failures, factor changes (`mfa.*`) and resets (`user.mfa_reset`) are recorded in the `audit_log` table.
