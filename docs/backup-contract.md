# Backup contract, version 1

One way for a self-hosted app to take, list, verify and restore backups, so a plain `docker compose`
user and `hl backup` / `hl restore` drive it the same way. Nothing in it is hl-specific: an app that follows it works without hl.

An app implements it with its own small `backup` image (Postgres apps: `pg_dump`/`psql`; SQLite apps:
`VACUUM INTO`). With plain `docker compose` it runs on a schedule (supercronic); under hl only on demand (§7).

## 1. Discovery

- The app's compose file has a service named **`backup`** with the label
  **`backup.contract: "1"`** (the contract version).
- The same service has the label **`backup.stop: "<service>[,<service>...]"`**: the services that write the
  data and must be stopped during a restore (e.g. `backend`). The database service is NOT in it.
- The `backup` service has the host's `BACKUP_LOCATION` mounted at **`/backups`**. Its default command
  is the scheduler (`backup run`: supercronic + `BACKUP_SCHEDULE`), so a plain `docker compose up -d` makes
  scheduled backups. Under hl the scheduler doesn't run (§7).

A tool finds it with `docker compose config --format json` (service `backup`, its labels).

## 2. Commands

Every command runs as `docker compose run --rm --no-deps backup backup <command> ...`
(or `docker compose exec backup backup <command>` when the service is up, which it isn't under hl, §7).
The executable inside the image is **`backup`**. A tool adds `-T` (no terminal): on a terminal an app's
`restore` may ask before it replaces the data, without one it never does.

| command | does | stdout |
|---|---|---|
| `backup create [--tag <tag>]` | takes a consistent backup while the app runs, then applies retention (§4) | last line: the archive's file name (relative to `/backups`) |
| `backup list` | lists the archives in `/backups`, newest first | one line per archive: `name<TAB>size_bytes<TAB>created<TAB>tag` (`created` is ISO 8601, in UTC (`Z`) or with its offset; empty tag allowed) |
| `backup verify <name>` | checks the archive (format, checksums, the DB restores into a scratch copy / integrity check) | nothing on success |
| `backup restore <name\|latest>` | verifies, takes a `pre-restore` safety backup, swaps the data in, keeps the old data until the new data checks out, rolls back on failure; after a success applies retention (§4), which never deletes `<name>` | last line: the safety backup's file name |
| `backup run` | the service's default command: the scheduler (create + retention on `BACKUP_SCHEDULE`; an app with no user data yet is skipped, see below) | logs |

- Progress and messages go to **stderr**; stdout carries only what the table says.
- **A scheduled run skips an app with no user data.** On each tick of `backup run`, when the database's
  user-data table(s) (the ones counted in `user_rows`, §3) hold 0 rows, the scheduler logs
  `no user data yet - skipping scheduled backup` and neither creates an archive nor prunes on that tick.
  A manual `backup create` still creates one, with `user_rows=0`. So a fresh install, or an app whose data
  was lost, never fills the folder with empty archives that would push the good ones out (§4).
- `restore` assumes the services in `backup.stop` are already stopped and the database service (if any)
  is running. Stopping and starting them is the caller's job (the user with `docker compose`, or hl), see §5.
  It may check, and refuse with exit `1` while one of them still uses the data. A Postgres app's `create` and
  `verify` need the database service running too.
- `restore` takes no safety backup, and prints nothing on stdout, when there is no database (file) yet, or
  when the current one is too damaged to back up. A damaged one is kept aside (a renamed database, or a copy
  of its files in `/backups`), and stderr says where. A caller treats empty stdout after exit `0` as "no
  safety backup", not as an error.
- **`latest`** is the newest archive whose tag is not `pre-restore`: undoing a restore (going
  back to a safety backup) is always an explicit choice, by name.
- `restore` refuses an archive whose `app` differs, or whose `format` is newer than it understands.
- A Postgres app's `restore` loads the dump into a scratch database, then swaps it in: it sets
  `ALLOW_CONNECTIONS false` on the live database, ends its connections, and renames the live
  database away and the scratch one into its place **in one transaction**, so no client ever sees
  a missing or half-loaded database. The old database is kept until the new data checks out.
- Exit codes: `0` ok, `1` failed, `2` usage error or an empty `latest` refused (§5), `3` verify failed (archive bad, nothing changed),
  `4` restore failed and was rolled back (old data in place). A retention problem never changes the exit
  code: it is logged, and the backup or restore itself is done (§4).
- An archive the backup uid can't read fails `verify` and `restore` with exit `1` and a message
  naming the owner and `PUID` (`<name> is not readable by uid <uid> - fix its owner or PUID`),
  not exit `3`: the archive isn't bad, its permissions are.
- `create`, a scheduled run and `restore`, each with its retention, never run at the same time: they take an
  exclusive lock on `/backups/.backup.lock` (`flock`) and wait for it. Otherwise a scheduled run during a restore can
  dump a half-swapped database, or retention can delete the archive being restored.
- A service that proxies to a `backup.stop` service (e.g. nginx in front of the backend) must look its
  address up again after a restart (nginx: `resolver 127.0.0.11` and `proxy_pass` through a variable),
  because a restarted container can come back with a new IP.

## 3. Archive

- Name: **`<app>-[<tag>-]YYYYmmdd-HHMMSS.tar.gz`** (UTC is not required; local time in `TZ`), directly in
  `BACKUP_LOCATION` (no daily/weekly subfolders). `<app>` is the app's fixed slug (e.g. `example.app`).
  Tags: `[a-z0-9-]+`; `pre-restore` is reserved for the safety backup.
- Archives are written mode `0600` (`umask 077`) under a `.partial` name, read back with
  `gzip -t`, synced to disk (`sync -f`) and only then renamed to the final name (`mv`), so a crash
  never leaves a half-written archive that looks complete. A failed `gzip -t`, `sync -f` or `mv` fails
  `create` (exit `1`) and removes the `.partial` file.
- Contents:
  - `backup-info.txt` (the manifest), `key=value` lines:
    ```
    format=1
    app=example.app
    app_version=<version or git sha if known, else unknown>
    created=2026-11-23T03:30:00+05:30
    db=postgres            # postgres | sqlite
    schema_version=<the database's schema version: latest applied Flyway version, SQLite user_version; or unknown>
    tag=
    user_rows=42           # optional: rows in the app's user-data table(s) when the archive was made
    sha256.db.sql=<hex>    # one sha256.<path> line per payload file
    ```
    An app may add keys of its own (e.g. rows per table); readers ignore the ones they don't know.
  - `user_rows=<n>` (optional; `format` stays `1`) is the number of rows in the app's core
    user-data table(s), counted when the archive is made. Each app names its table(s) in its README
    (its accounts table, or whatever holds what its users made). An archive without the key counts as
    **unknown** and is treated as having data. Tools use it to tell an empty archive from a real one:
    retention can use it to find the fullest archive (§4), and a restore of `latest` refuses when
    `latest` is empty but another archive isn't (§5). (The scheduler counts the same tables in the live
    database to skip empty runs, §2.)
  - Payload: Postgres apps `db.sql` (plain `pg_dump --no-owner --no-privileges`); SQLite apps the
    snapshot file(s) by their own names (e.g. `user.db`, taken with `VACUUM INTO`).
- Not in a backup: `.env` and other secrets (hl keeps `.env` next to the backups, in `apps/<app>/`). An app whose data is encrypted with a key from `.env`
   says so in its README next to "Backup & restore".

## 4. Settings (env, with defaults; old names keep working as fallbacks)

`BACKUP_LOCATION` (./backups), `BACKUP_SCHEDULE` (@hourly), `BACKUP_KEEP_LAST` (3), `BACKUP_KEEP_HOURS` (0),
`BACKUP_KEEP_DAYS` (0), `BACKUP_KEEP_WEEKS` (0), `BACKUP_KEEP_MONTHS` (0), `TZ`, `PUID`/`PGID` (the backup files are owned by the host user).

This section is the app's own retention, as it works with plain `docker compose`. Under hl, `BACKUP_SCHEDULE`
has no effect and hl does the deleting, by its own rule (§7).

Retention runs after each new archive (scheduled, or `backup create` with or without a `--tag`), and after
a restore that succeeded and took a safety backup (one that fails deletes nothing), under the same lock. It
counts **every archive the same way, tagged or not**, keeps `BACKUP_KEEP_LAST` of them (3 by default)
and deletes the others:

- the newest `BACKUP_KEEP_LAST - 1` archives (2 by default);
- the **fullest archive**: the one holding the most user data, as the app measures it (its rows, or
  the size of its dump), the newest of equals. When it is already among those, the next newest
  archive is kept instead (the third newest by default). So backups taken after a data loss, empty
  or with a few new rows, can't push the full one out.

Three archives are never deleted, whatever the rules say: **the one just made**, **the fullest** and, after
a restore, **the one just restored**. They take places within the limit (after a restore, by default: the
safety backup, the restored one and the fullest), and go over it only when `BACKUP_KEEP_LAST` is lower
than their number: with `1`, the newest and the fullest both stay.

Only files named like an archive (§3) count. One that can't be read (damaged, or not readable by the backup
uid) is logged, not counted and not deleted.

A tag is only a label: it doesn't protect an archive, and neither does being a safety backup. To
keep one for good, copy it out of `BACKUP_LOCATION`.

`BACKUP_KEEP_HOURS`, `_DAYS`, `_WEEKS` and `_MONTHS` are off at `0`. Setting one is opting in to more
than `BACKUP_KEEP_LAST` archives: it also keeps every archive younger than that many hours, or the
newest of each day, ISO week or month, for that many of them.

When any `BACKUP_KEEP_*` value is not a whole number, retention logs that and removes nothing. The new
archive is kept, its name is printed and `create` still exits `0`: a wrong setting must not look like a
failed backup. (An empty value means the default.)

- `BACKUP_SCHEDULE` (plain `docker compose` only) defaults to `@hourly`: retention keeps at most 3 archives, so hourly runs don't
  pile up (and, by default, reach back only the last 2 or 3 runs, plus the fullest archive). A run missed while the machine was off or asleep is not made up; the next one
  runs within the hour.
- `BACKUP_LOCATION` may be any folder, including an external drive or a synced folder
  (Syncthing, Dropbox, a mounted share): every archive (scheduled, `create`, the pre-restore
  safety backup) goes there, so pointing it off the machine keeps the backups when the machine
  is lost.

## 5. Restore, end to end (what hl does, or a user with `docker compose`)

0. `latest` resolves to a name first: the first line of `backup list` whose tag is not
   `pre-restore` (§2), so the archive verified, confirmed and restored is the same one.
   Then its `user_rows` (§3) is read: when it is `0` and another archive has `user_rows` above 0 or
   unknown, the caller says so and stops (exit `2`), naming the newest such archive, a `pre-restore`
   one (also one newer than `latest`) only when no other has data (retention may have kept only that
   one, §4):
   `latest (<name>) has no user data; the newest backup with data is <name2> - restore it by name`.
   Restoring an empty archive over a real one is then always an explicit choice, by name.
   An older backup (§6, e.g. a `.sql.gz` dump) has no manifest, so its rows are unknown: it counts as having data.
   (hl reads `backup-info.txt` from the archive on the host; by hand, `tar -xzOf <archive> backup-info.txt`.
   hl names an older backup only when no archive (§3) has data, and passes over an archive (§3) it can't read.)
   An app's own `backup restore latest` makes the same check and exits `2` too; it may name the newest backup
   with data of any tag.
1. `backup verify <name>` (database service up); stop on failure.
2. Confirm with the user (skip with `--yes`).
3. `docker compose stop <backup.stop services>`.
4. `docker compose run --rm --no-deps backup backup restore <name>` (database service stays up).
5. `docker compose start <backup.stop services>`, wait for their healthchecks.
6. On a failure in 4, still do 5 and report. Exit `4`: the old data is already back. Exit `3`: nothing was
   changed. Exit `1`: read the messages; usually nothing was changed, but if the rollback itself failed they
   say where the old data is.

## 6. Older backups

Each app's `backup restore` also accepts its own pre-contract files (e.g. the old `*.sql.gz` from
`postgres-backup-local` or an earlier backup script of its own, including those under `daily/ weekly/ monthly/ last/`),
treating them as `format=0`. `backup list` shows them too, after the contract archives. Retention, the app's
(§4) and hl's (§7), goes by the file name: it neither counts nor deletes older files, except those already
named like an archive (§3).

## 7. hl

- `hl backup [app...]` — `backup create` for the named apps, or every running app that has the
  contract; with no app named, apps without it, and stopped ones, are listed as skipped. It makes no tagged
  backups. (A plain `docker compose run` in the app's folder is no substitute under hl: it acts on another
  compose project than hl's `hl-<app>`, so possibly on another database.)
- `hl restore <app>` — `backup list`, formatted.
- `hl restore <app> <name|latest> [--yes]` — §5, including the `user_rows` check of step 0. The app
  must be running; without a terminal, `--yes` is required.

All three refuse until `BACKUP_LOCATION` is set in hl.yml or the app's `.env`: hl's default (below) doesn't
count as a choice.

Everything about the app comes from its compose labels; hl.yml has where backups go
(`BACKUP_LOCATION`, below), how many to keep (`keep_backups`) and whether `hl backup` also commits and pushes
the archives in `apps/<app>/backups` to the homelab's git repository (`push_backups`, off by default).

**Under hl, backups are made only by `hl backup` and `hl restore`.** hl's override gives the `backup`
service `scale: 0`: its scheduler doesn't run and `BACKUP_SCHEDULE` has no effect, while its image is
still built and the one-off commands of §2 work (`run`, not `exec`). For regular backups, run `hl backup`
from cron or a systemd timer. With plain `docker compose`, without hl, the schedule runs as §2 and §4 say.
(The one exception: a `backup` service that is also the service hl routes to keeps running, scheduler included.)

**Under hl, retention is hl's job, not the app's.** hl gives every app a `BACKUP_KEEP_LAST` of
1000000, whatever the app's `.env` says, so the app never deletes an archive (§4), and deletes them
itself, right after a successful `hl backup` or `hl restore`; a problem with that is only a warning. An
app needs `BACKUP_KEEP_LAST` passed to its `backup` service for this. hl keeps `keep_backups` archives (3 by default, at least 2), all kinds counted:

- the fullest first: the most `user_rows`, of equals the biggest file, then the newest. An archive
  without `user_rows` wins when no other has rows, or when its file is bigger;
- then the newest others, by the time in the name;
- on top of those, when they aren't among them: the file written last, the archive just made, and after a
  restore the archive restored and its safety backup.

It takes `.backup.lock` (§2) to do so (when a backup or restore holds it for more than 2 seconds, hl warns
and leaves the deleting to the next time), and only ever deletes a file that is named like an archive
(§3), can be read to its end, and has a manifest whose `app` its name starts with (in a folder that isn't only the app's, see below, that `app` must also be the
app's name in hl.yml). A damaged or unreadable archive is reported, not counted and not deleted. `BACKUP_KEEP_HOURS`, `_DAYS`, `_WEEKS`
and `_MONTHS` don't make hl keep more.

`hl status` and `hl doctor` take the newest backup's age from the folder, without starting a
container. In a folder that is only the app's (no other app in hl.yml uses it, and it is in the
app's folder, or it or its parent is named after the app) any contract archive that isn't
`pre-restore` counts, so `<app>` in the file name needn't be the name in hl.yml. In any other
folder only archives starting with that name count.

hl gives every app `BACKUP_LOCATION=${HL_BACKUPS}` (`apps/<app>/backups`) unless the
homelab's env, the app's env or the app's `.env` sets it. To keep backups off the machine, a
user sets it once for every app, `hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'` (an external
drive, a synced folder, a share); hl creates the app's folder there as the user, or warns when
the drive isn't mounted. On a new machine the same setting, `hl up` and `hl restore <app> latest`
find the archives. Nothing else in the contract changes for this.

## Out of scope (v1)

Encryption of archives (an off-machine copy is `BACKUP_LOCATION` pointed off the machine, §4), backing up `.env`, a shared base image across apps, restore across apps, an HTTP backup API in the apps.
