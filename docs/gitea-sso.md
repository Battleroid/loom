# Sign-in with Gitea

loom signs people in through OpenID Connect, and Gitea is the provider this page and the tests cover. People click **Sign in with Gitea**, approve once in Gitea, and come back signed in. Any other OIDC provider (Authentik, Keycloak, Zitadel, Google and so on) works the same way: create a confidential client with the redirect URL below, set `LOOM_OIDC_ISSUER`, `LOOM_OIDC_CLIENT_ID` and `LOOM_OIDC_CLIENT_SECRET`, and set `LOOM_OIDC_NAME` to what the button should say. The group rules below assume the provider sends a `groups` claim.

## 1. Create the OAuth2 application in Gitea

Either kind works:

- **For the whole Gitea instance** (recommended, not tied to one person's account): sign in as a Gitea admin, open **Site Administration › Integrations › Applications**, and use **Create a new OAuth2 application**.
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
LOOM_OIDC_AUTO_PROVISION=true         # create accounts for new Gitea users (default true; see below)
LOOM_OIDC_ALLOWED_GROUPS=family       # only these Gitea orgs/teams may sign in
LOOM_OIDC_ADMIN_GROUPS=family:owners  # these orgs/teams are loom admins
LOOM_OIDC_LINK_BY_EMAIL=false         # read "Existing local accounts" first
LOOM_PASSWORD_LOGIN=true              # false: Gitea only
```

With `LOOM_OIDC_AUTO_PROVISION` on (the default) and no `LOOM_OIDC_ALLOWED_GROUPS`, **anyone with an account on the Gitea instance** gets a loom account by signing in, and loom logs a warning at startup saying so. On a Gitea with open registration that is anyone at all, so set `LOOM_OIDC_ALLOWED_GROUPS`, or turn provisioning off and create accounts yourself.

Restart loom. It fetches `https://git.example.com/.well-known/openid-configuration` on the first sign-in, not at startup, so loom starts even when Gitea is down; the button answers "Gitea is not reachable" until it is back. Gitea writes its issuer with a trailing slash; either spelling works in `LOOM_OIDC_ISSUER`.

loom asks for the scopes `openid profile email groups`, uses PKCE (S256) and a nonce, and keeps the sign-in state in a signed cookie that lasts 10 minutes and is used once.

## Groups

Gitea sends a `groups` claim listing:

- each organization the user belongs to, by name: `family`
- each team, as `org:team` with the team name in lower case: `family:owners`

Use those strings in `LOOM_OIDC_ALLOWED_GROUPS` and `LOOM_OIDC_ADMIN_GROUPS` (comma separated). Gitea may send groups only in its userinfo response; loom fetches userinfo when the ID token has no `groups` claim.

With `LOOM_OIDC_ADMIN_GROUPS` set, loom recomputes an SSO user's site role at every SSO sign-in: members of those groups are admins, everyone else is a user. Removing someone from the admin team demotes them the next time they sign in, and the demotion ends their other sessions. The mapping never demotes the last active admin; it keeps the role and logs a warning. A demotion also makes their open boards reconnect with the new role.

Removing someone from `LOOM_OIDC_ALLOWED_GROUPS` refuses their next Gitea sign-in, ends their sessions and closes their open boards.

**Group changes take effect at the next sign-in.** loom learns about groups only when someone signs in with Gitea; it keeps no Gitea tokens, so it can't ask Gitea in between. Someone removed from a team or an organisation keeps what they had in sessions they already have until they sign in with Gitea again or the session ends (30 days unused, 90 at most). For immediate effect, also **disable** the user in **Users** (`/admin/users`): that ends every session and closes their open boards at once.

## Linking from settings

A signed-in user links their Gitea account to the account they already have in **Settings → Sign-in → Link your Gitea account**. loom first asks them to confirm it's them: the current password, plus a code or a passkey once two-factor is on. An account without a password needs a sign-in from the last 10 minutes instead. Then Gitea asks them to sign in there, and they come back to settings with the account linked. From then on either way signs them in.

- A Gitea account that is already linked to someone else here is refused, never moved.
- The link must finish in the browser session that started it.
- **Unlink** removes it again, as long as the account still signs in another way: a password while password sign-in is on, or another linked account. An account that only signs in with Gitea can't unlink it.
- Both are in the audit log (`sso.link`, `sso.unlink`).

When `LOOM_OIDC_*` isn't set, the Sign-in section says that single sign-on isn't set up on this server; admins get a link to the SSO status page (`/admin/sso`).

## Existing local accounts

A Gitea sign-in never takes over a local account with the same username: a Gitea user `ann` arriving when a local `ann` exists becomes `ann-2`.

`LOOM_OIDC_LINK_BY_EMAIL=true` signs a Gitea user with a verified address into the local account with the same address, but only when that account has **no password** and its own address is **verified** in loom. Both are needed:

- **No password**, because whoever set the password might not own the address, and would keep a way into the account that the address's owner then signs in to.
- **A verified address**, because otherwise anyone who could type the address into an account (an admin making a typo, say) would hand it to whoever owns that address at Gitea.

In practice few accounts qualify. Accounts made at `/setup` or with `loom-server admin create-user` always have a password. Accounts an admin makes in **Users** without a password (possible only while password sign-in is off) have an address that counts as unverified. So linking by email mostly fires for an account an earlier SSO sign-in created (its address came from the provider), for example when `LOOM_OIDC_ISSUER` changes and the old identity no longer matches.

Gitea's `email_verified` claim may not mean that anyone confirmed the address: depending on how the Gitea instance is set up, it can report an address as verified that no one ever proved they own. Turn linking on only if you trust the addresses your Gitea reports.

## SSO only

To turn password sign-in off, set `LOOM_PASSWORD_LOGIN=false` (it needs `LOOM_OIDC_ISSUER`). The sign-in page then shows only the Gitea button, the password form and `/setup` are gone, and password sign-in is refused. Accounts keep working through Gitea, and any local account that only had a password can no longer sign in, so first sign in with Gitea, put yourself in an admin group, and check that you are an admin before you switch it off. Turn it back on the same way if Gitea is ever down for long.

## First admin with Gitea only

With `LOOM_PASSWORD_LOGIN=false` there is no first-run setup page. Put the people who should run loom in a team and list it in `LOOM_OIDC_ADMIN_GROUPS`; their first sign-in makes them admins.

With password sign-in on, the first account is always the operator's: until it exists (through `/setup` or `loom-server admin create-user`), a Gitea sign-in is refused with "loom isn't set up yet", so nobody can take the first-admin slot by signing in early.

## Troubleshooting

| Message | Cause |
|---|---|
| "Gitea is not reachable" | loom cannot fetch the discovery document. Check `LOOM_OIDC_ISSUER` and that the loom container can reach Gitea (DNS, hairpin NAT). |
| Gitea says the redirect URI is invalid | The URI in the Gitea application differs from `LOOM_PUBLIC_URL` + `/auth/oidc/callback`. |
| "Sign-in with Gitea failed" | The code exchange or the token check failed; the server log has the reason (wrong client secret, clock skew). |
| "expired or was started in another tab" | The sign-in took over 10 minutes, or cookies are blocked for the loom host. |
| "not in a group that may use loom" | The user is in none of `LOOM_OIDC_ALLOWED_GROUPS`. |
| "No account here uses this Gitea account" | `LOOM_OIDC_AUTO_PROVISION=false` and no account is linked. |
| "loom isn't set up yet" | Password sign-in is on and no account exists. Finish `/setup` (the link is in the server log) or run `loom-server admin create-user` first. |
| "already uses this email address and has a password" | `LOOM_OIDC_LINK_BY_EMAIL` found a local account with a password. Sign in with the password. |
| "already linked to another account here" | Linking from settings: that Gitea account belongs to someone else in loom. Unlink it there first. |
| "was started by another sign-in" | Linking from settings finished in a different session (signed out and in again meanwhile). Start again from settings. |
