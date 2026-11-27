# loom

A self-hosted vision board for projects. Boards are infinite canvases for notes, images, video, audio, files, and link cards for X, YouTube, Instagram and any other URL. Several people can edit a board at once and see each other's cursors.

- Runs as a Go server, a small Node sync sidecar (Yjs) and Caddy, from one `docker compose` stack.
- Sign in with a local admin account, or with SSO through OIDC; Gitea is supported out of the box.
- Each board has its own viewers, editors and owners. Revocable view-only links work without an account.
- A project can be exported as one zip and imported into another loom instance.
- The UI is built on the [Patchbay UI kit](https://github.com/Battleroid/patchbay-ui-kit).

Setup lives in `docs/` (in progress).

## License

MIT
