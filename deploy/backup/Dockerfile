# Helper image for scripts/backup.sh: the sqlite3 CLI (loom's own image does not carry it) and su-exec.
# Built on first use (docker build -t loom-backup:local deploy/backup).
FROM alpine:3.24.4
RUN apk add --no-cache sqlite su-exec
