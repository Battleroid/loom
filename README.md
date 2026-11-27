<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.png">
  <img src="docs/assets/banner-light.png" alt="A loom board: coloured notes at slight angles joined by curved arrows, a landscape picture, a link card, and two collaborators' cursors, labelled Sam and Ines.">
</picture>

# loom

A quiet, self-hosted place to pin up what a project is going to feel like. A project holds boards, and each board is an infinite canvas where you scatter notes, pictures, clips and links, draw arrows between them, and watch your friends move things around in real time.

loom runs as a small docker compose stack on your own server. Your boards stay on your disk.

## Features

- **Projects and boards.** Group boards by project, archive or restore a project, and keep deleted boards for a while before they are purged.
- **Notes.** Paper colours, four fonts, resize and rotate, snap guides, multi-select, copy and paste, undo.
- **Media.** Drop in images, GIFs, video, audio and files.
- **Link cards.** Paste an X, YouTube or Instagram post, or any web page, and get a card. Each card shows either the whole post or only its media.
- **Arrows.** Straight or curved, with labels, that follow the notes they join.
- **Themes.** Paper, Darkroom, Blueprint and Riso, per board.
- **Live presence.** See collaborators' cursors, selections and avatars. Two toggles let you hide others' activity or stop sharing your own.
- **Permissions and share links.** Viewer, editor and owner roles per project or board. View links work without an account; edit links let people join as editors. Links can expire.
- **Sign-in.** Local accounts, and single sign-on with Gitea or any OIDC provider.
- **Export and import.** A project is one zip you can move to another loom.
- **Backups.** A one-command online backup of the database and media.

## Screenshots

<!-- The lead fills these in from the pr-media branch. -->
| | |
|---|---|
| ![A board in the Paper theme](https://github.com/Battleroid/loom/blob/pr-media/readme/board-paper.png?raw=true) | ![A board in the Darkroom theme](https://github.com/Battleroid/loom/blob/pr-media/readme/board-darkroom.png?raw=true) |
| ![Link cards: post and media only](https://github.com/Battleroid/loom/blob/pr-media/readme/link-cards.png?raw=true) | ![Sharing a board](https://github.com/Battleroid/loom/blob/pr-media/readme/share.png?raw=true) |

## Quick start

You need a server with Docker and Compose v2, and a DNS name pointing at it ([full guide](docs/deploy.md)).

```sh
git clone https://github.com/Battleroid/loom.git && cd loom/deploy   # or copy just deploy/
cp .env.example .env && chmod 600 .env
# edit .env: LOOM_DOMAIN, LOOM_PUBLIC_URL, and two secrets from: openssl rand -base64 48
docker compose up -d
```

The images come from `ghcr.io/battleroid/loom` and `ghcr.io/battleroid/loom-sync`. Caddy gets a certificate for `LOOM_DOMAIN` by itself.

Then create the first admin, either way:

- **Setup page.** While no account exists, loom logs a one-time link:

  ```sh
  docker compose logs loom | grep -i "first-run setup"
  ```

  Open the `https://…/setup?token=…` URL it prints.

- **Command line.**

  ```sh
  printf '%s\n' 'a long password' | docker compose exec -T loom \
    loom-server admin create-user --username riley --email riley@example.com --admin --keep-password --password-stdin
  ```

Sign in, make a project, make a board, and double-click the canvas.

## Documentation

Everything is indexed in [docs/README.md](docs/README.md). The ones you will want first:

- [Deploying on a homelab](docs/deploy.md): DNS, TLS, other reverse proxies, secrets, upgrades, troubleshooting
- [Configuration](docs/configuration.md): every environment variable
- [Sign-in with Gitea](docs/gitea-sso.md)
- [Sharing and permissions](docs/sharing.md)
- [Backups](docs/backups.md) and [export and import](docs/export-import.md)

## Development

The toolchains run in containers (from WSL or Linux with Docker); see [CLAUDE.md](CLAUDE.md) for the layout and rules.

```sh
make test            # go vet and go test -race, then the sync and canvas node tests
make build           # canvas bundle, then the Go binaries into bin/
make image           # runtime images loom:dev and loom-sync:dev
make demo-up         # a local stack at https://127-0-0-1.sslip.io:8443 (make demo-down, demo-logs)
make e2e-isolated    # Playwright against a private stack with no published ports
make help            # every target
```

`scripts/banner/` regenerates the banner above from a real stack (see its README).

## License

MIT. See [LICENSE](LICENSE).
