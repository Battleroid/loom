# Backups

loom keeps everything it owns in one directory, `/data` in the container (`deploy/data` by default, set by `DATA_PATH`):

| Path | What |
|---|---|
| `loom.db` (and `loom.db-wal`, `loom.db-shm`) | the SQLite database: accounts, projects, boards, the live board documents, share links |
| `files/media/` | uploaded pictures, video, audio and files |
| `files/unfurl/` | link-preview images and videos that loom re-hosted |

Besides that, `deploy/caddy-data/` holds Caddy's certificates and ACME account. They can be reissued, but keeping them avoids rate limits on a rebuild. `.env` (or your `secrets/`) is not in the data directory: **keep a copy of `LOOM_SECRET_KEY` and `LOOM_SYNC_SECRET` somewhere safe.** Without `LOOM_SECRET_KEY` a restored database still opens, but sealed values such as the SSO client secret cannot be read.

## Why not just copy the directory

The database runs in WAL mode while loom is up, so copying `loom.db` alone can miss recent writes, or catch it half written. Stopping loom first makes a plain copy safe, but means downtime. SQLite's own `.backup` command makes a consistent snapshot while loom keeps running.

loom's image is Alpine without the `sqlite3` program, and loom has no backup subcommand of its own. So the backup runs in a small helper container (`deploy/backup/Dockerfile`: Alpine plus `sqlite`, built once, on first use).

## Backing up

```sh
scripts/backup.sh -d deploy/data -o /srv/loom-backups -k 14
```

| Option | Meaning |
|---|---|
| `-d` | the data directory (a path) or a docker volume name. Default `./deploy/data` |
| `-o` | where backups go. Default `./backups` |
| `-k` | keep only the newest N backups. Default: keep all |

Each run makes one folder, `loom-<UTC timestamp>/`, holding:

- `loom.db`: a consistent snapshot, checked with `PRAGMA integrity_check`;
- `files.tar`: `files/` as a tar.

The database is copied first and `files/` second. Media is only ever added to between purges, so the tar holds everything the snapshot mentions. The helper container has no network, reads your data, runs SQLite as uid 10001 (loom's own user, so nothing in `data/` ever becomes root-owned) and hands the result to whoever ran the script. A folder only gets its final name once complete, so a crash leaves `*.partial`, never a backup that looks good but is not.

If your data lives in a named volume (`-d loom-data`), the same works. Without the script, the equivalent for one database by hand is:

```sh
docker run --rm -v loom-data:/data -v "$PWD:/backup" alpine sh -c \
  'apk add --no-cache sqlite && sqlite3 /data/loom.db ".backup /backup/loom.db"'
```

(That runs as root and so could leave root-owned `-shm`/`-wal` files beside a stopped database; prefer the script, or stop loom and copy the files.)

There is also `deploy/backup/compose.backup.yml`, for running the same job as a compose service (`docker compose -f compose.yml -f backup/compose.backup.yml run --rm backup`).

### On a schedule

For example, nightly at 03:30 with a cron entry (`crontab -e`):

```
30 3 * * * /opt/loom/scripts/backup.sh -d /opt/loom/deploy/data -o /srv/loom-backups -k 14 >> /var/log/loom-backup.log 2>&1
```

Then copy `/srv/loom-backups` off the machine (rsync, restic, rclone, your NAS). A backup on the same disk is not a backup.

### A second layer: project exports

For projects you especially care about, also keep a zip export per project ([export-import](export-import.md)). It is a different kind of safety: readable without a running loom, restorable into a different version or a different server, and per project.

```sh
docker compose exec loom loom-server export --project cabin --out /data/cabin.zip
```

## Restoring

Restore into a stopped stack.

```sh
cd loom/deploy
docker compose down

# Put the old data aside, then lay the backup down.
mv data data.old
mkdir data
cp /srv/loom-backups/loom-20260101T033000Z/loom.db data/loom.db
tar -C data -xf /srv/loom-backups/loom-20260101T033000Z/files.tar
sudo chown -R 10001:10001 data

docker compose up -d
```

Do not carry old `loom.db-wal` or `loom.db-shm` files over; the backup's `loom.db` is complete on its own. Make sure `.env` has the same `LOOM_SECRET_KEY` and `LOOM_SYNC_SECRET` as before.

Check it: `docker compose ps` shows healthy, you can sign in, a board with pictures opens. Once you are happy, delete `data.old`.

A restore returns loom to the moment of the backup. Edits made after it are gone, and people with a board open will reconnect to the restored state. A restore into a newer loom version is fine (migrations run at start); into an older version is not.

### Testing a backup

Restore it into a throwaway directory and boot it, so you know it works before you need it:

```sh
mkdir /tmp/loom-check && cp loom-…/loom.db /tmp/loom-check/ && tar -C /tmp/loom-check -xf loom-…/files.tar
sudo chown -R 10001:10001 /tmp/loom-check
docker run --rm -v /tmp/loom-check:/data -e LOOM_PUBLIC_URL=https://x.example \
  -e LOOM_SECRET_KEY="$(openssl rand -base64 48)" -e LOOM_SYNC_SECRET="$(openssl rand -base64 48)" \
  ghcr.io/battleroid/loom:latest admin create-user --username probe --password-stdin <<< 'any long password'
```

The account is created in the copy, which proves the snapshot opened and migrated. Delete `/tmp/loom-check` afterwards.
