# loom documentation

## Running loom

- [deploy.md](deploy.md): install on a homelab server: DNS, TLS, other reverse proxies, secrets, upgrades, health checks, troubleshooting
- [configuration.md](configuration.md): every environment variable
- [email.md](email.md): SMTP setup, what loom emails (board shares, member notices, invitations), limits
- [gitea-sso.md](gitea-sso.md): sign-in with Gitea or another OIDC provider, linking from settings, groups, SSO-only mode
- [security.md](security.md): two-factor authentication (authenticator apps, passkeys, recovery codes), `LOOM_REQUIRE_MFA`, sign-in limits and account recovery
- [backups.md](backups.md): online backup, restore and scheduling
- [maintenance.md](maintenance.md): dependency updates, vulnerability scanning, which checks to require

## Using loom

- [sharing.md](sharing.md): roles, share links, presence and user management
- [library.md](library.md): your personal library: saving cards and links, placing them on boards, storage
- [admin.md](admin.md): the admin panel: users, invites by link or email, the audit log, single sign-on status
- [export-import.md](export-import.md): move a project between instances, in the browser or the CLI
- [userscript.md](userscript.md): send posts from X and Instagram to your library with one click: install, what it sends, troubleshooting
- [api.md](api.md): personal API keys and scopes, the userscript install, the errors a script gets

## Reference

- [export-format.md](export-format.md): the export archive, version 1
- [contracts.md](contracts.md): every interface between the services, the source of truth
- [ui-patterns.md](ui-patterns.md): page head, tables, row menus, dialogs and switches for the pages Go renders
- [csp-spike.md](csp-spike.md): how the canvas runs under a strict Content-Security-Policy
