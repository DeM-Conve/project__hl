# Back up the homelab

Everything hl keeps is in the homelab folder:

```
~/homelab/
  hl.yml                  the settings
  apps/<app>/.env         the app's passwords and other variables (mode 0600)
  apps/<app>/backups/     its backup archives
  apps/<app>/data/        its live data: a folder per volume
  apps/<app>/generated/   files hl generates for it
  generated/              the same for the proxy, and a lock file
```

In git, `hl.yml`, each app's `.env` and the backup archives are enough to start again on a new
machine (see "Backups in git"). The apps' own folders (code, compose files, bind mounts like
`./uploads`) are separate; back those up the way you back up your projects.

## A full backup

Copy the data while the apps are stopped, so databases are consistent on disk:

```sh
HOMELAB=~/homelab                             # your homelab folder: hl status prints it
hl down                                       # stops every app and the proxy
cd "$HOMELAB/.."
sudo tar -cpzf "homelab-$(date +%Y%m%d).tar.gz" \
  --exclude="$(basename "$HOMELAB")/generated" "$(basename "$HOMELAB")"
hl up
```

`sudo` and `-p` because containers often own their files as other users; the archive keeps
owners and permissions. `rsync -a` to another disk works as well (also with `sudo`).

To keep downtime short, stop and copy one app at a time:

```sh
hl down my-app
sudo tar -cpzf "my-app-$(date +%Y%m%d).tar.gz" -C "$HOMELAB/data" my-app
hl up my-app
```

## Databases

A copied database folder is only safe when the database was stopped. To back up without
stopping, use the database's own dump tool inside its container, for example:

```sh
docker ps --filter label=com.docker.compose.project=hl-my-app   # find the database container
docker exec hl-my-app-db-1 pg_dump -U postgres app > my-app.sql
```

Many apps ship a backup service of their own for this; hl runs it like any other service. An
app whose backup service follows the [backup contract](../backup-contract.md) (a `backup`
service labelled `backup.contract: "1"`) can be backed up and restored with `hl backup my-app`
and `hl restore my-app latest`, without stopping it, once you have said where its backups go:

```sh
hl set 'env.BACKUP_LOCATION=${HL_BACKUPS}'   # in apps/<app>/backups
```

Until `BACKUP_LOCATION` is set, in `hl.yml` or the app's `.env`, both commands refuse (its own
scheduled backups run either way).

## How many backups are kept

hl keeps 3 backups of each app that follows the contract, counting all of them: scheduled ones,
`hl backup`, tagged ones and the safety backup a restore takes. They are the one with the most user
data and the 2 newest others, so backups taken after a data loss never push the good one out.

```sh
hl set keep_backups=5            # every app
hl set my-app keep_backups=10    # one app
hl up                            # applies it to scheduled backups
```

The least is 2: the newest, and the one with the most user data. hl deletes the rest itself, right
after `hl backup` and `hl restore`; for the backups apps make on their own schedule, `hl up` runs a
small container (`hl_backup-rotation`) that looks at the backup folders every minute. It has no
network and sees nothing but those folders. The first `hl up` builds it, which downloads the Go
image once; if that fails, `hl up` warns, the apps run anyway, and old backups pile up until the
next `hl backup` or `hl up`. What it deleted: `docker logs hl_backup-rotation-rotation-1`
(`hl-<name>_backup-rotation-rotation-1` in a homelab with a `name`).

hl deletes only files that are the app's own readable archives; anything else in the folder, and a
damaged archive, stays. The app's `BACKUP_KEEP_*` settings no longer matter: hl tells the app to
delete nothing. With hourly backups, the safety backup of a restore can be gone a few hours later:
to undo a restore, do it soon, and copy a backup you want to keep for good out of the folder.

## Off-machine backups

A backup on the same disk as the data is lost with the machine. An app that follows the
contract writes every archive (its scheduled ones, `hl backup`, and the safety backup a restore
takes) to its `BACKUP_LOCATION`, which hl sets to `apps/<app>/backups` unless you set it. Point
that one setting, for every app at once, at a folder off this machine: an external drive, a
cloud-synced folder (Syncthing, Dropbox, Google Drive) or a mounted share:

```sh
hl set 'env.BACKUP_LOCATION=/media/me/DRIVE/hl-backups/${HL_APP}'
hl up
```

The single quotes keep `${HL_APP}` from your shell; hl puts each app's name there, so every app
gets its own folder (hl refuses a shared value without it, `${HL_BACKUPS}` or `${HL_DATA}`). Create the top folder
(`hl-backups` here) on the drive once; hl creates each app's folder in it as you, and when the
drive isn't mounted it warns instead of creating them on this machine's disk. Docker won't create
it either: hl tells compose not to (`create_host_path: false`), so the app's backup container
doesn't start until the drive is back (`hl up` fails with `bind source path does not exist`; mount
the drive and run `hl up` again). A folder Docker made earlier, while the drive was missing, is
owned by root and hides the drive: `hl up` warns, `hl status` shows the app's backups as
`failing !`, and `hl doctor` fails it. Remove that folder (`sudo rmdir <folder>`, it is empty),
mount the drive and `hl up`. A synced folder
keeps a copy on this machine as well; a drive only has the one. `hl status` shows how old each
app's newest backup is and says so when they are all still on this disk. Apps without the
backup contract get no folder there.

A folder outside the homelab can still be on the same disk (a folder in your home that nothing
syncs, say): `hl doctor` notes it per app, `<app> backups are on the same disk as your data -
fine only if <folder> is synced off this machine`.

An app whose own `hl.yml` entry sets `env.BACKUP_LOCATION` keeps that value; remove it to use
the homelab-wide one: `hl set my-app env.BACKUP_LOCATION=`. `hl set 'env.BACKUP_LOCATION=...'`
lists those apps with that command, and so do `hl status` and `hl doctor` while their backups
stay on this disk.

**On a new machine:** install hl, set up the homelab (`hl init`), run the same `hl set` line,
then `hl up` and `hl restore <app> latest` for each app, right away: until then the fresh, empty
app has no user data, so its scheduled backups skip themselves, but a manual `hl backup` would
make an empty archive the newest one. hl guards that case too: when `latest` has `user_rows=0`
(the archive's manifest) and an older archive has data, `hl restore <app> latest` refuses
(exit 2) and names the newest one with data, to restore by name. The archives are plain `tar.gz` files
(`backup-info.txt` and the database dump, `db.sql`, or the SQLite file, such as `user.db`), so
you can still open them by hand if you ever need to, without hl.

## Backups in git

The `.gitignore` `hl init` writes ignores the apps' live data but not the archives in
`apps/<app>/backups` (`*.tar.gz`; cold database copies named `pgdata-cold-*` stay ignored) nor
each app's `.env`, so you can commit them along with `hl.yml`:

```sh
cd ~/homelab
git add .gitignore hl.yml apps/*/.env apps/*/backups
git commit -m "chore: back up"
```

**The `.env` files hold passwords, and the archives account data (users, password hashes, what
people stored). Neither is encrypted.** Push them only to a private repository you control, and
remember that git history keeps them after hl deletes or changes the files, so the repository
grows. Git hosts also limit file size.

**hl can do it for the archives.** It is off by default, because the archives are not encrypted and hl
can't tell whether your repository is private. Give the branch an upstream (`git push -u origin main`
once), then `hl set push_backups=true`. From then on a successful `hl backup` commits the archives in
`apps/<app>/backups` that are new or that hl deleted, scheduled ones included, and pushes them to that
upstream, printing its URL:

- Nothing else goes into the commit: your other changes, staged or not, stay as they are.
- hl pushes only its own commits. While you have commits that aren't pushed yet, it commits the
  archives, warns, and leaves the push to you.
- git uses the repository's own settings: your name, credentials, remote and hooks. Without a
  terminal (cron, say) git and ssh fail instead of asking for a password: use a credential helper or
  an ssh agent there.
- When the push fails (no network, or the remote has commits you haven't pulled), the backup still
  counts. hl shows git's error; the commit waits, and goes with the next push, yours or the next
  `hl backup`'s.
- hl commits nothing, and warns, when the homelab folder isn't itself the git repository, isn't on a
  branch with an upstream, or is in the middle of a merge, rebase, cherry-pick or revert.
- When an app's backup failed, hl commits nothing; the next successful `hl backup` does.
- Backups an app makes on its own schedule, and the safety backup of a restore, go with the next
  `hl backup`. Archives outside the homelab (`BACKUP_LOCATION` on a drive) are not committed.

On a new machine, clone the homelab and the apps, `hl init <the clone>`, `hl up`, then
`hl restore <app> latest` for each app. The apps start with the `.env` files from the clone; hl
makes those readable by you only again.

To keep the `.env` files out of git, add `/apps/*/.env` to the `.gitignore`; hl leaves your rule in
force. Without one, hl warns when it writes a secret.

A homelab set up by an earlier hl gets the rules for `apps/` from `hl init`, `hl add`, `hl up` or
`hl set <app> --secret`, at the end of its `.gitignore`; the lines there stay. With app folders of
your own in `apps/`, only the apps whose folder there is hl's get rules, by name. A homelab without a
`.gitignore` is left as it is.

## Restore

For an app that follows the backup contract, `hl restore <app> <backup|latest>` restores one of
its backups (`hl restore <app>` lists them): it verifies the archive, asks, stops only the
services that write the data, restores, and starts them again.

For a copy of the whole homelab folder (see "A full backup"): put it back at the same path as
before, `hl init <that folder>` (it keeps the existing `hl.yml` and makes it the default), put
the app folders where `hl.yml` expects them, then `hl up`.

If you restore to a different path, compose may report that a volume "already exists" with
other options: the Docker volumes still point at the old folder. Remove them with
`docker volume rm hl-<app>_<volume>` (`hl-<name>-<app>_<volume>` in a homelab with a `name`);
they are only pointers, the data is in `apps/<app>/data/`.
