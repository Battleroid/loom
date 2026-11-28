# Exporting and importing projects

A project, with all its boards, pictures, video and link previews, can be packed into one zip file and unpacked into any other loom. Use it to move to a new server, hand a project to someone on another instance, or keep a copy you can read without loom. For whole-server backups see [backups](backups.md). The file layout is in [export-format](export-format.md).

## In the browser

**Export.** On the home page, press **Export** on a project you own (site admins can export any). Tick **Include members and links** if you want the list of who had access to travel with it, then **Download**. You get `loom-export-v1-<project>.zip`. Share link addresses are never exported, only a note that links existed, and the file contains your own email address (a site admin's export also has those of the project's owner and members), so treat it as personal data.

**Import.** Press **Import project** on the home page of the destination, and drop the zip in (or choose it). loom checks the whole archive first and tells you in a sentence if something is wrong; nothing is created in that case. Otherwise you get a **new project that you own**, named like the original (with "(imported)" added if you already have one of that name). Nothing that already exists changes.

What carries over:

- every board, with its notes, arrows, theme and layout;
- uploaded media (identical files are shared, not duplicated);
- link previews, refreshed from the original sites the next time someone opens the card;
- authorship, where the author has an account on the destination with the same email and is you or already shares a project with you (otherwise the note is simply anonymous). An export made by someone other than a site admin carries only the exporter's email, so only their own notes keep an author.

What does not: share links (make new ones), sessions, and board history. If the export included members (with emails, from a site admin), the import lists the ones whose email matches someone you already share a project with, and you can add them in the dialog. Everyone else is listed as "invite manually".

Limits: the file may be as large as `LOOM_MAX_IMPORT` (default 2 GiB), and each board's media must fit `LOOM_MAX_BOARD_BYTES`.

## From the command line

The CLI works on the database directly, which is handy for scripting or when the browser would time out on a big project. Run it inside the loom container:

```sh
# Export. --project takes the project's id or its slug (see the project page's address).
docker compose exec loom loom-server export --project cabin --out /tmp/cabin.zip
docker compose cp loom:/tmp/cabin.zip .
```

`/tmp` in the container is a small in-memory disk. For big projects, write to the data directory instead (`--out /data/cabin.zip`) and copy it from there, then delete it.

```sh
# Import, owned by an existing user.
docker compose cp cabin.zip loom:/data/cabin.zip
docker compose exec loom loom-server import --owner riley /data/cabin.zip
```

Options:

| Option | Command | Meaning |
|---|---|---|
| `--include-permissions` | export | add members and share link metadata |
| `--stale-ok` | export | when the sync service can't flush the newest edits, export the last saved snapshot instead of failing |
| `--add-members` | import | add exported members whose email matches an account that already shares a project with the owner, with their exported role |

Import needs the sync service running, since it rebuilds each board's live document, and it prints the new project and which members were matched. The CLI does not share the server's media lock, so import while the server is idle, or use the browser.

## Moving to a new server

1. Install loom on the new host ([deploy](deploy.md)) and create your admin.
2. Export each project from the old one, import into the new one, and check the boards.
3. Create the accounts people need, make new share links, and add members.

Moving the whole server instead, with every project, account and link intact, is a restore of a [backup](backups.md) into the new `data` folder.
