# Helper image for scripts/backup.sh and compose.backup.yml: the sqlite3 CLI (loom's own image does not
# carry it), su-exec, and the loom-backup program. Built on first use
# (docker build -t loom-backup:v2 deploy/backup). The tag changes whenever the contents do.
FROM alpine:3.25.0
RUN apk add --no-cache sqlite su-exec
COPY loom-backup.sh /usr/local/bin/loom-backup
RUN chmod 755 /usr/local/bin/loom-backup
