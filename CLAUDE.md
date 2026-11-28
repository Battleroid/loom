# CLAUDE.md

loom is a self-hosted, artistic vision board: projects hold boards, and each board is an infinite canvas of notes, media and link embeds, with realtime multi-user editing. The stack has three services:

- **loom:** a Go server (`cmd/loom-server`, SQLite through `modernc.org/sqlite`). It handles pages, auth, permissions, media, unfurls, export and import, and stores Yjs bytes.
- **sync:** a Node sidecar (`sync/`). It owns the live Yjs docs and relays y-websocket traffic.
- **caddy:** sits in front of both.

`docs/contracts.md` is the source of truth for every interface between them. Change all sides in the same PR.

## Layout

- **`cmd/loom-server`:** the server, plus admin CLI subcommands (`admin create-user`, `unfurl-check`, …).
- **`internal/<pkg>`:** feature packages. Each one exposes `New(Deps)` and `Register(*web.Router)` and is wired in `internal/app`.
- **`internal/web/templates`, `internal/web/static`:** templates and static files. The Patchbay kit is vendored in `static/vendor/patchbay`, pinned with hashes in `static/vendor/VENDOR.md`; its component guide and READMEs are vendored in `docs/dev/patchbay`.
- **`web/canvas`:** the board canvas, a Preact + TS island. esbuild bundles it into `internal/web/static/canvas/` (gitignored, embedded by `go:embed`).
- **`packages/docschema`:** the Yjs doc schema shared by the canvas and sync.
- **`sync/`:** the Node sidecar, bundled with esbuild into `sync/dist/server.mjs`.
- **`deploy/`:** the compose stack and Caddy config. `deploy/e2e` is the isolated test stack.
- **`test/e2e`:** Playwright specs.

## Commands

The Makefile runs everything in pinned containers (from WSL Ubuntu with Docker Desktop). Host Go 1.27 and Node 24 also work for quick iteration.

```sh
make test            # go vet + go test -race, then sync and canvas node tests
make build           # canvas bundle, then the Go binary into bin/
make image           # runtime images loom:dev and loom-sync:dev
make e2e-isolated    # Playwright against a private compose stack, no published ports
make vendor-patchbay KIT=../patchbay-ui-kit REF=<commit>
```

## Rules

- **No inline styles, scripts or handlers in markup.** That means no `style=` and no `on*=`. Canvas code positions elements through CSSOM only.
- **User text is never HTML.** Notes and other rich text use markdown that builds DOM nodes; everything else sets text. No `innerHTML`, `DOMParser`, `template.HTML` or `text/template` for markup. `scripts/check-no-html.mjs` (run by `make test`) and the canvas check-styles enforce it.
- **Every route declares its access level.** Errors under `/api/` are JSON.
- **SQLite:** tables are STRICT, and timestamps are INTEGER unix milliseconds. Writes go through `db.Tx`. Never hold a transaction across client I/O.
- **Migrations** are numbered by milestone range (see contracts).
- **Use kit components for UI.** The Patchbay component guide (`docs/dev/patchbay/COMPONENT-GUIDE.md`, and each `docs/dev/patchbay/components/<Name>/README.md`) is the reference for UI work: use the most fitting kit component rather than building custom UI.
- **Keep the kit current.** At the start of a plan or session that touches UI, compare the pin in `static/vendor/VENDOR.md` with `git -C ../patchbay-ui-kit fetch && git -C ../patchbay-ui-kit log -1 origin/main`, and if it is behind, re-vendor with `make vendor-patchbay` (files, docs and hashes together) and check the kit's `CHANGELOG.md` for breaking renames.
- **Kit:** `pbInit` only ever runs on DOM that templates own, never inside `#canvas-root`. Use the current kit names: `pb:` events, `data-pb-open`, `div.pb-field > label.pb-field__label`, `data-vars`.
- **No network or published Docker ports in tests.** The real-network embed checks run only behind `LOOM_E2E_NET=1`.
- **Mute** audio in automated browser tabs.
- **PRs that change something visible** include images, hosted on the orphan `pr-media` branch under `pr-<n>/`.
- **Releases are automatic.** Commit messages and PR titles use Conventional Commits, e.g. `feat(canvas): marquee select`, `fix(sync): …`, `docs: …`. PRs are squash-merged, so the title is what release-please reads. It keeps a "chore: release X.Y.Z" PR open with the semver bump and `CHANGELOG.md`. Merging that PR tags the release and pushes `ghcr.io/battleroid/loom` and `loom-sync` images (`.github/workflows/release.yml`). Never tag, edit `CHANGELOG.md` or bump versions by hand.
