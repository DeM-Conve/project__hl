# Backup contract, version 1

One way for a self-hosted app to take, list, verify and restore backups, so a plain `docker compose`
user and `hl backup` / `hl restore` drive it the same way. Nothing in it is hl-specific: an app that follows it works without hl.

An app implements it with its own small `backup` image (Postgres apps: `pg_dump`/`psql`; SQLite apps:
`VACUUM INTO`), scheduled with supercronic.

## 1. Discovery

- The app's compose file has a service named **`backup`** with the label
  **`backup.contract: "1"`** (the contract version).
- The same service has the label **`backup.stop: "<service>[,<service>...]"`**: the services that write the
  data and must be stopped during a restore (e.g. `backend`). The database service is NOT in it.
- The `backup` service runs the schedule by default (supercronic + `BACKUP_SCHEDULE`) and has the
  host's `BACKUP_LOCATION` mounted at **`/backups`**.

A tool finds it with `docker compose config --format json` (service `backup`, its labels).

## 2. Commands

Every command runs as `docker compose run --rm --no-deps backup backup <command> ...`
(or `docker compose exec backup backup <command>` when the service is up). The executable inside
the image is **`backup`**.

| command | does | stdout |
|---|---|---|
| `backup create [--tag <tag>]` | takes a consistent backup while the app runs, then applies retention (§4) | last line: the archive's file name (relative to `/backups`) |
| `backup list` | lists the archives in `/backups`, newest first | one line per archive: `name<TAB>size_bytes<TAB>created_utc_iso8601<TAB>tag` (empty tag allowed) |
| `backup verify <name>` | checks the archive (format, checksums, the DB restores into a scratch copy / integrity check) | nothing on success |
| `backup restore <name\|latest>` | verifies, takes a `pre-restore` safety backup (retention applies, §4, but never deletes `<name>`), swaps the data in, keeps the old data until the new data checks out, rolls back on failure | last line: the safety backup's file name |
| `backup run` | the default entrypoint: the scheduler (create + retention on `BACKUP_SCHEDULE`; an app with no user data yet is skipped, see below) | logs |

- Progress and messages go to **stderr**; stdout carries only what the table says.
- **A scheduled run skips an app with no user data.** On each tick of `backup run`, when the database's
  user-data table(s) (the ones counted in `user_rows`, §3) hold 0 rows, the scheduler logs
  `no user data yet - skipping scheduled backup` and neither creates an archive nor prunes on that tick.
  A manual `backup create` still creates one, with `user_rows=0`. So a fresh install, or an app whose data
  was lost, never fills the folder with empty archives that would push the good ones out (§4).
- `restore` assumes the services in `backup.stop` are already stopped and the database service (if any)
  is running. Stopping and starting them is the caller's job (the user with `docker compose`, or hl), see §5.
- When there is no data yet, `restore` takes no safety backup and prints nothing on stdout; a
  caller treats empty stdout after exit `0` as "no safety backup", not as an error.
- **`latest`** is the newest archive whose tag is not `pre-restore`: undoing a restore (going
  back to a safety backup) is always an explicit choice, by name.
- `restore` refuses an archive whose `app` differs, or whose `format` is newer than it understands.
- A Postgres app's `restore` loads the dump into a scratch database, then swaps it in: it sets
  `ALLOW_CONNECTIONS false` on the live database, ends its connections, and renames the live
  database away and the scratch one into its place **in one transaction**, so no client ever sees
  a missing or half-loaded database. The old database is kept until the new data checks out.
- Exit codes: `0` ok, `1` failed, `2` usage error, `3` verify failed (archive bad, nothing changed),
  `4` restore failed and was rolled back (old data in place).
- An archive the backup uid can't read fails `verify` and `restore` with exit `1` and a message
  naming the owner and `PUID` (`<name> is not readable by uid <uid> - fix its owner or PUID`),
  not exit `3`: the archive isn't bad, its permissions are.
- `create`, retention and `restore` never run at the same time: each takes an exclusive lock on
  `/backups/.backup.lock` (`flock`) and waits for it. Otherwise a scheduled run during a restore can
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
    schema_version=<latest applied Flyway version, or unknown>
    tag=
    user_rows=42           # optional: rows in the app's user-data table(s) when the archive was made
    sha256.db.sql=<hex>    # one sha256.<path> line per payload file
    ```
  - `user_rows=<n>` (optional; `format` stays `1`) is the number of rows in the app's core
    user-data table(s), counted when the archive is made. Each app names its table(s) in its README
    (its accounts table, or whatever holds what its users made). An archive without the key counts as
    **unknown** and is treated as having data. Tools use it to tell an empty archive from a real one:
    the scheduler skips empty runs (§2), retention can use it to find the fullest archive (§4), and a
    restore of `latest` refuses when `latest` is empty but an older archive isn't (§5).
  - Payload: Postgres apps `db.sql` (plain `pg_dump --no-owner --no-privileges`); SQLite apps the
    snapshot file(s) by their own names (e.g. `user.db`, taken with `VACUUM INTO`).
- Not in a backup: `.env` and other secrets (hl keeps `.env` next to the backups, in `apps/<app>/`). An app whose data is encrypted with a key from `.env`
   says so in its README next to "Backup & restore".

## 4. Settings (env, with defaults; old names keep working as fallbacks)

`BACKUP_LOCATION` (./backups), `BACKUP_SCHEDULE` (@hourly), `BACKUP_KEEP_LAST` (3), `BACKUP_KEEP_HOURS` (0),
`BACKUP_KEEP_DAYS` (0), `BACKUP_KEEP_WEEKS` (0), `BACKUP_KEEP_MONTHS` (0), `TZ`, `PUID`/`PGID` (the backup files are owned by the host user).

Retention runs each time a new archive has been made (scheduled, `backup create` with or without a
`--tag`, or the `pre-restore` safety backup of a restore), under the same lock. It counts **every
archive the same way, tagged or not**, keeps at most `BACKUP_KEEP_LAST` of them (3 by default) and
deletes the others:

- the newest `BACKUP_KEEP_LAST - 1` archives (2 by default);
- the **fullest archive**: the one holding the most user data, as the app measures it (its rows, or
  the size of its dump), the newest of equals. When it is already among those, the next newest
  archive is kept instead (the third newest by default). So backups taken after a data loss, empty
  or with a few new rows, can't push the full one out.

Two archives are never deleted, whatever the rules say: **the one just made** and, during a restore,
**the one being restored**. When the rules wouldn't keep the one being restored, it stays on top of
the limit until the next new archive.

A tag is only a label: it doesn't protect an archive, and neither does being a safety backup. To
keep one for good, copy it out of `BACKUP_LOCATION`.

`BACKUP_KEEP_HOURS`, `_DAYS`, `_WEEKS` and `_MONTHS` are off at `0`. Setting one is opting in to more
than `BACKUP_KEEP_LAST` archives: it also keeps every archive younger than that many hours, or the
newest of each day, ISO week or month, for that many of them. A value that is not a whole number
makes retention fail (exit `2`) without removing anything.

- `BACKUP_SCHEDULE` defaults to `@hourly`: retention keeps at most 3 archives, so hourly runs don't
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
   (hl reads `backup-info.txt` from the archive on the host; by hand, `tar -xzOf <archive> backup-info.txt`.)
1. `backup verify <name>`; stop on failure.
2. Confirm with the user (skip with `--yes`).
3. `docker compose stop <backup.stop services>`.
4. `docker compose run --rm --no-deps backup backup restore <name>` (database service stays up).
5. `docker compose start <backup.stop services>`, wait for their healthchecks.
6. On a failure in 4 the old data is already back (exit 4); still do 5 and report.

## 6. Older backups

Each app's `backup restore` also accepts its own pre-contract files (e.g. the old `*.sql.gz` from
`postgres-backup-local` or an earlier backup script of its own, including those under `daily/ weekly/ monthly/ last/`),
treating them as `format=0`. `backup list` shows them too, after the contract archives.

## 7. hl

- `hl backup [app...]` — `backup create` for the named apps, or every running app that has the
  contract; apps without it, and stopped ones, are listed as skipped. (A tagged backup is the
  app's own `backup create --tag <tag>`; hl has no flag for it.)
- `hl restore <app>` — `backup list`, formatted.
- `hl restore <app> <name|latest> [--yes]` — §5, including the `user_rows` check of step 0.

Everything about the app comes from its compose labels; hl.yml has where backups go
(`BACKUP_LOCATION`, below) and how many to keep (`keep_backups`).

**Under hl, backups are made only by `hl backup` and `hl restore`.** hl's override gives the `backup`
service `scale: 0`: its scheduler doesn't run and `BACKUP_SCHEDULE` has no effect, while its image is
still built and the one-off commands of §2 work (`run`, not `exec`).

**Under hl, retention is hl's job, not the app's.** hl gives every app a `BACKUP_KEEP_LAST` of
1000000, whatever the app's `.env` says, so the app never deletes an archive (§4), and deletes them
itself, right after `hl backup` and `hl restore`. An app needs `BACKUP_KEEP_LAST` passed to its `backup`
service for this. hl keeps `keep_backups` archives (3 by default, at least 2), all kinds counted:

- the fullest first: the most `user_rows`, of equals the biggest file, then the newest. An archive
  without `user_rows` wins when no other has rows, or when its file is bigger;
- then the newest others, by the time in the name;
- on top of those, when they aren't among them: the file written last, and during a restore the
  archive being restored and its safety backup.

It takes `.backup.lock` (§2) to do so, and only ever deletes a file that is named like an archive
(§3), can be read to its end, and has a manifest whose `app` its name starts with. A damaged or
unreadable archive is reported, not counted and not deleted. `BACKUP_KEEP_HOURS`, `_DAYS`, `_WEEKS`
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
