# Sign-in with Gitea

loom uses Gitea as an OpenID Connect provider. People click **Sign in with Gitea**, approve once in Gitea, and come back signed in. Any other OIDC provider works the same way; Gitea is the one this page and the tests cover.

## 1. Create the OAuth2 application in Gitea

Either kind works:

- **For the whole Gitea instance** (recommended, not tied to one person's account): sign in as a Gitea admin and open **Site Administration › Integrations › Applications**.
- **For your user**: open **Settings › Applications**, section **Manage OAuth2 Applications**.

Fill in:

| Field | Value |
|---|---|
| Application name | `loom` (shown on Gitea's consent screen) |
| Redirect URIs | `https://<loom host>/auth/oidc/callback`, e.g. `https://loom.example.com/auth/oidc/callback` |
| Confidential client | checked |

Click **Create application**. Gitea shows the **Client ID** and the **Client Secret**. Copy the secret now; Gitea does not show it again (you can regenerate it).

The redirect URI must match `LOOM_PUBLIC_URL` exactly: same scheme, host and port, path `/auth/oidc/callback`, no trailing slash.

## 2. Configure loom

```sh
LOOM_OIDC_ISSUER=https://git.example.com          # Gitea's ROOT_URL
LOOM_OIDC_CLIENT_ID=<client id>
LOOM_OIDC_CLIENT_SECRET_FILE=/run/secrets/loom_oidc_client_secret   # or LOOM_OIDC_CLIENT_SECRET=...
LOOM_OIDC_NAME=Gitea                               # button label
```

Optional:

```sh
LOOM_OIDC_AUTO_PROVISION=true         # create accounts for new Gitea users (default true)
LOOM_OIDC_ALLOWED_GROUPS=family       # only these Gitea orgs/teams may sign in
LOOM_OIDC_ADMIN_GROUPS=family:owners  # these orgs/teams are loom admins
LOOM_OIDC_LINK_BY_EMAIL=false         # read "Existing local accounts" first
LOOM_PASSWORD_LOGIN=true              # false: Gitea only
```

Restart loom. It fetches `https://git.example.com/.well-known/openid-configuration` on the first sign-in, not at startup, so loom starts even when Gitea is down; the button answers "Gitea is not reachable" until it is back. Gitea writes its issuer with a trailing slash; either spelling works in `LOOM_OIDC_ISSUER`.

loom asks for the scopes `openid profile email groups`, uses PKCE (S256) and a nonce, and keeps the sign-in state in a signed cookie that lasts 10 minutes and is used once.

## Groups

Gitea sends a `groups` claim listing:

- each organization the user belongs to, by name: `family`
- each team, as `org:team` with the team name in lower case: `family:owners`

Use those strings in `LOOM_OIDC_ALLOWED_GROUPS` and `LOOM_OIDC_ADMIN_GROUPS` (comma separated). Gitea may send groups only in its userinfo response; loom fetches userinfo when the ID token has no `groups` claim.

With `LOOM_OIDC_ADMIN_GROUPS` set, loom recomputes an SSO user's site role at every SSO sign-in: members of those groups are admins, everyone else is a user. Removing someone from the admin team demotes them the next time they sign in, and the demotion ends their other sessions. The mapping never demotes the last active admin; it keeps the role and logs a warning. Roles are read only at sign-in: an admin removed from the team keeps admin rights in sessions they already have until they sign in again or the session ends.

Removing someone from `LOOM_OIDC_ALLOWED_GROUPS` refuses their next Gitea sign-in and ends their sessions.

## Existing local accounts

A Gitea sign-in never takes over a local account with the same username: a Gitea user `ann` arriving when a local `ann` exists becomes `ann-2`.

`LOOM_OIDC_LINK_BY_EMAIL=true` signs a Gitea user into a local account with the same verified address only when that account has no password (one an admin created with an email and no password). Accounts with a password are never linked by email: whoever set the password might not own the address, and would keep a way into the account that person's Gitea sign-in then lands in.

## First admin with Gitea only

With `LOOM_PASSWORD_LOGIN=false` there is no first-run setup page. Put the people who should run loom in a team and list it in `LOOM_OIDC_ADMIN_GROUPS`; their first sign-in makes them admins.

## Troubleshooting

| Message | Cause |
|---|---|
| "Gitea is not reachable" | loom cannot fetch the discovery document. Check `LOOM_OIDC_ISSUER` and that the loom container can reach Gitea (DNS, hairpin NAT). |
| Gitea says the redirect URI is invalid | The URI in the Gitea application differs from `LOOM_PUBLIC_URL` + `/auth/oidc/callback`. |
| "Sign-in with Gitea failed" | The code exchange or the token check failed; the server log has the reason (wrong client secret, clock skew). |
| "expired or was started in another tab" | The sign-in took over 10 minutes, or cookies are blocked for the loom host. |
| "not in a group that may use loom" | The user is in none of `LOOM_OIDC_ALLOWED_GROUPS`. |
| "No account here uses this Gitea account" | `LOOM_OIDC_AUTO_PROVISION=false` and no account is linked. |
| "already uses this email address and has a password" | `LOOM_OIDC_LINK_BY_EMAIL` found a local account with a password. Sign in with the password. |
