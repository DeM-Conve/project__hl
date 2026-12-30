# hl

**Run your own Docker Compose apps behind one local proxy, from their own folders, without
touching their compose files.**

[![release](https://img.shields.io/github/v/release/DeM-Conve/project__hl?sort=semver)](https://github.com/DeM-Conve/project__hl/releases/latest)
[![license](https://img.shields.io/github/license/DeM-Conve/project__hl)](LICENSE)

You have a few projects, each with its own `compose.yml`, each wanting port 80 or 8080 and keeping
its data in some Docker volume. hl puts them all behind one [Traefik](https://traefik.io) proxy at
`http://localhost/<app>/`, keeps every app's data in one homelab folder, and gives you one set of
commands. Each project stays an ordinary compose project that still runs on its own. hl is a small
CLI: no daemon, no database, no web UI.

```console
$ hl init ~/homelab
✓ docker is installed
...
hl init plan
  homelab    /home/you/homelab (new hl.yml, apps/)
  projects   ~/code
  proxy      127.0.0.1:80 (this machine only), path routing: apps at http://localhost/<app>/
  + add   blog     ~/code/blog     web:8080
  + add   tracker  ~/code/tracker  frontend:80
                                   env TRACKER_BASE_PATH=${HL_PREFIX}
  ! skip  cache    ~/code/cache    not a web app? (service redis, port 6379) ...
Set it up like this? [Y/n]: y
...
start them: hl up blog tracker

$ hl up
==> proxy
 ✔ Container hl-proxy-traefik-1  Started
==> blog
 ✔ Container hl-blog-web-1  Started
...

$ hl status
proxy running  127.0.0.1:80  home /home/you/homelab

APP      STATE   HEALTH   BACKUP  URL                        FOLDER
blog     up 2/2  healthy  -       http://localhost/blog/     /home/you/code/blog
tracker  up 3/3  -        3h ago  http://localhost/tracker/  /home/you/code/tracker
```

(Shortened; the `==>` sections are docker compose's own output.)

- [Quickstart](#quickstart) · [Install](#install) · [Everyday commands](#everyday-commands)
- [Changing settings](#changing-settings) · [Routing](#routing) · [Data folder](#data-folder)
- [Security](#security) · [Troubleshooting](#troubleshooting) · [Guides](#guides)
- [Uninstall](#uninstall) · [Contributing](#contributing) · [License](#license)
- Every setting and default: [docs/reference.md](docs/reference.md)

## Quickstart

Needs Linux or macOS (on Windows, run hl inside WSL 2) and Docker with the compose plugin v2.24
or newer.

```sh
go install github.com/DeM-Conve/project__hl/cmd/hl@latest   # needs Go 1.21+; other ways: Install
hl doctor                 # checks Docker and compose

hl init ~/homelab         # finds the apps in ~/code, ~/projects or ~/src, shows a plan, asks once
hl up --wait              # starts the proxy, then every app; --wait waits for healthchecks
hl status                 # the URLs: http://localhost/my-app/ ...
```

`hl init ~/homelab --projects ~/work --yes` uses other folders and doesn't ask; `hl add
~/code/my-app` adds one app at a time. Folders named like `project__blog` become app `blog`
(`--strip-prefix none` keeps whole names). Run again on an existing homelab, `hl init` makes
`hl.yml` follow the projects folders and changes nothing its plan doesn't list.
No app of your own to try? Use the two in
[examples/](examples/).

If an app's page loads but its links, styles or redirects are broken, it needs its base path: see
[Routing](#routing).

## Install

hl runs on Linux and macOS (amd64 and arm64). On Windows it only prints an error saying so; run
it inside WSL 2 with Docker available there.

- **With Go** (1.21+): `go install github.com/DeM-Conve/project__hl/cmd/hl@latest`.
  It puts `hl` in `$(go env GOPATH)/bin`, which needs to be on your PATH; set `GOBIN` to use
  another folder (`GOBIN=$HOME/.local/bin go install ...`). Run it again to update.
- **Without Go, on Linux:** build it in a `golang` container into `~/.local/bin`:

  ```sh
  mkdir -p ~/.local/bin
  docker run --rm --user "$(id -u):$(id -g)" -v "$HOME/.local/bin:/out" \
    -e GOBIN=/out -e GOPATH=/tmp/go -e GOCACHE=/tmp/cache -e CGO_ENABLED=0 \
    golang:1.23-alpine go install github.com/DeM-Conve/project__hl/cmd/hl@latest
  ```
- **By hand** (once a release is published): download the archive from
  [Releases](https://github.com/DeM-Conve/project__hl/releases), check it
  (`sha256sum -c --ignore-missing checksums.txt`), and put `hl` on your PATH. Each release also
  carries an SPDX SBOM per archive.
- **Homebrew:** planned, not available yet.

Shell completion (app names, services, setting keys): `source <(hl completion bash)` (also `zsh`,
`fish`, `powershell`); add it to your shell's rc file.

## Everyday commands

Thirteen commands. Those that take `[app...]` act on every app when none is named; `up`, `down`,
`logs` and `status` also take `proxy` for the proxy alone. Every command takes
`--home <folder>`; `hl <command> --help` lists its flags.

| Command | What it does |
| --- | --- |
| `hl init [folder]` | Set up a homelab folder (default `~/homelab`), find your apps, make it the default. Shows a plan and asks once; `--yes` doesn't ask (without a terminal `--yes` is required). Flags: `--projects`, `--strip-prefix`; it picks the proxy itself (a free port), change it later with `hl set proxy`. Run again on an existing homelab, it makes `hl.yml` follow your projects folders: adds new apps, removes ones whose folder is gone (their data stays), follows a moved or renamed folder (the app keeps its name and data), updates a pinned service or port that is gone. A homelab reached through `--home` or `$HL_HOME` doesn't replace a default already recorded. |
| `hl add <folder> [key=value...]` | Add an app: any folder with a compose file. Takes the [settings](#changing-settings) `hl set <app>` takes, plus `name=`. |
| `hl remove <app>` | Stop the app and forget it. Its data stays; `hl init` won't add its folder back. |
| `hl up [app...]` | Start apps, the proxy first; with no app, also applies the proxy's changed settings (`hl up <app>` only starts a proxy that isn't running). Builds missing images, and rebuilds an image whose build args changed (a base path from `${HL_PREFIX}`, say). `--build` rebuilds images from the apps' current code; `--pull` first runs `git pull --ff-only` in each folder (a folder with uncommitted changes, or not a git repo, is rebuilt without a pull), then rebuilds; `hl up proxy --pull` pulls the proxy's image and recreates it. `--wait` waits (up to 2 minutes per app) until they're healthy and their URL answers through the proxy, and shows the logs of any that aren't. Ends with `hl status`. |
| `hl down [app...]` | Stop and remove containers; with no app, also the proxy. Data stays. To restart an app: `hl down my-app && hl up my-app`. |
| `hl status [app\|proxy]` | With no app: the proxy, then each app's state, health, newest backup, URL and folder. BACKUP is the age of the app's newest archive (`...-YYYYmmdd-HHMMSS.tar.gz`, by the time in its manifest or name) in its `BACKUP_LOCATION`; in a folder that isn't only the app's, just `<app>-...` ones count (`just now`, `3h ago`; `!` when older than a day, `none`, `failing !` when the folder is unusable - say owned by root - with a line saying why, or `-` for an app without the backup contract); when every app's backups are inside the homelab, a line says so and how to move them off this machine. When the running proxy still listens where it was started (after `hl set proxy port=` without `hl up`), it shows that address, URLs on the port that serves them, and a note on applying hl.yml's. Says when `hl init` has something to do. With an app or `proxy`: every setting in effect and where each comes from, and the names (never the values) in its `.env`; `--compose` prints the compose config as hl runs it. The homelab's own settings are in `hl.yml`. |
| `hl logs [app] [service...]` | The last 200 lines (`-n`), `-f` to follow; with no app, every running app's, prefixed by its name. Says so when nothing is running. |
| `hl shell <app> [service]` | A shell in a running container (default: the service behind the proxy). |
| `hl set [app\|proxy] key=value...` | Change settings; `key=` with no value removes one: see [Changing settings](#changing-settings). |
| `hl backup [app...]` | Back up the apps that follow the [backup contract](docs/backup-contract.md) (a `backup` service labelled `backup.contract: "1"`) with their own `backup create`; with no app, every running app that has it (the others are listed as skipped, a stopped one with the age of its newest backup). |
| `hl restore <app> [backup\|latest]` | With no backup: list the app's backups, newest first. With one, restore an app that follows the contract (`latest`: the newest backup that isn't a `pre-restore` safety backup; when its manifest says `user_rows=0` and an older backup has data, hl refuses with exit 2 and names that one, to restore by name): verify the archive, ask (`--yes` doesn't; without a terminal `--yes` is required), stop the services its `backup.stop` label names (the database keeps running), restore (the app takes a pre-restore safety backup and rolls back on failure), start them again and wait until they're healthy. The app must be running. Exits 3 when the archive fails verification (nothing changed), 4 when the restore was rolled back. |
| `hl doctor` | Check Docker, compose, the settings, the proxy and every app; fails an app whose backup folder is unusable (not a folder, not yours - a root-owned one is what Docker leaves when the drive wasn't mounted -, or read-only) or whose backup service is restarting or unhealthy (`hl logs <app> backup` says why); warns about an old Traefik or hl, a running proxy started before hl.yml's last change, an app whose newest backup is over a day old (or missing), and backups kept only on this disk; notes a backup folder outside the homelab that is on the same disk. Starts with hl's version (`hl --version` prints only that). |
| `hl update` (`hl upgrade`) | Update hl itself, not your apps: run `hl up` afterwards to apply what changed. An hl built from a source checkout runs `git pull --ff-only` there and rebuilds with Go (the checkout must be clean, on the default branch, with an upstream); any other install is rebuilt from the latest release with `go install`. When anything fails, the hl you have stays. |

`hl completion <shell>` and `hl help <command>` work too; they aren't listed. A command hl had
before (`rebuild`, `restart`, `show`, `unset`, `sync`, `version`, `open`) says what replaced it.

## Changing settings

hl keeps its settings in `hl.yml` in the homelab folder; you don't need to open it. `hl set`
changes a setting, `hl set key=` puts its default back, and `hl status [app|proxy]` prints what is in
effect and where each value comes from. The first argument says what to change:

```sh
hl set my-app routing=host               # an app (also on hl add <folder> routing=host)
hl set my-app env.TZ=Europe/Berlin       # a variable for that app's compose file
hl set proxy port=8080                   # the proxy
hl set env.TZ=UTC                        # env every app gets (an app's own wins)
hl set projects+=~/src                   # where hl init looks for apps
hl set my-app routing=                   # back to the default
```

hl writes the change only if the result is valid, then says which command applies it (most
often `hl up`). Every key with its default, lists (`+=`, `-=`) and renaming:
[how `hl set` works](docs/reference.md#how-hl-set-works).

## Routing

| `routing` | URL | Works with |
| --- | --- | --- |
| `path` (default) | `http://localhost/<app>/` | apps that can run under a base path |
| `host` | `http://<app>.localhost` | any app |
| `none` | not behind the proxy | databases, workers, apps that keep their own ports |

Set it per app (`hl set my-app routing=host`) or for every app (`hl set proxy routing=host`).
With path routing the app serves from `/`, but the links it builds must include `/<app>`, so it
needs its base-path setting, mapped from hl in its env (single quotes keep your shell from
expanding `${...}`):

```sh
hl set my-app 'env.MY_APP_BASE_PATH=${HL_PREFIX}' 'env.MY_APP_URL=${HL_URL}'
```

`hl add` and `hl init` map the common ones (`<X>_BASE_PATH`, `<X>_URL`,
`DATA_LOCATION`, ...) on their own and say so. Details, and what host routing needs:
[routing](docs/reference.md#routing); walkthrough:
[an app that needs a base path](docs/guides/base-path-app.md).

## Data folder

```
~/homelab/
  hl.yml                  the settings
  apps/<app>/.env         the app's passwords and other variables (mode 0600)
  apps/<app>/backups/     its backup archives
  apps/<app>/data/        its live data: a folder per volume
```

Only your things are there. The files hl generates (a compose override per app, the proxy's compose
and Traefik files, a lock) are in `~/.local/state/hl/<homelab>-<id>/`, or under `$XDG_STATE_HOME`; hl
writes them again when they are gone.

The `.gitignore` `hl init` writes keeps `data/` out of git and lets the rest in, so one
git repository has your settings, secrets and backups. **Secrets and archives are not
encrypted:** push it only to a private repository
([backups in git](docs/guides/backup.md#backups-in-git)).

**Secrets.** `hl add` and `hl init` copy an app's own `.env` to `apps/<app>/.env` once; from then on hl
runs the app with that copy only, so the app's repository needs none and can be public. Without hl
the app still reads its own `.env`. Change a value with hl, which asks for it or reads it from stdin, so
that it isn't in your shell's history:

```sh
hl set my-app --secret DB_PASSWORD       # asks; hl up my-app applies it
hl set my-app --secret API_TOKEN < token.txt
hl set my-app --secret DB_PASSWORD=      # remove it
hl status my-app                         # lists the names
```

**From an earlier hl** (`generated/` folders in the homelab): the next `hl up` recreates the proxy, which
mounts its config from there, and removes the files hl generated. Anything else in them stays, and hl
names it.

**From an earlier hl** (`data/<app>`): apps keep running from there until you
`hl down` and `hl init`, which shows the moves, asks, and renames the folders. Nothing is copied or
deleted, and apps with containers are left alone. An older hl then refuses the homelab.

Every named volume an app declares becomes a plain folder, `apps/<app>/data/<volume>`. Volumes marked
`external` or with a non-local driver are left as the app defines them. Bind mounts
(`./uploads:/uploads`) stay in the app's own folder, unless the app takes their location from a
variable (`DATA_LOCATION: ${HL_DATA}`); hl creates those folders before it starts the app.

The app's folder is never edited: on every command hl writes an `override.yml` outside the homelab and passes it
to `docker compose` after the app's own files. `hl remove` keeps `apps/<app>/.env`, `backups/` and `data/`; delete them yourself
when you're sure.

**Backups:** an app that follows the [backup contract](docs/backup-contract.md) backs itself up
(its own `backup` service, on its own schedule, into `BACKUP_LOCATION`, which hl sets to
`apps/<app>/backups` unless you set it). `hl backup` and `hl restore` drive it on demand, once
you have said where backups go: until `BACKUP_LOCATION` is set in `hl.yml` or the app's `.env`
they refuse, and `hl status` says `not configured`. To keep them there:
`hl set 'env.BACKUP_LOCATION=${HL_BACKUPS}'` (the app's own schedule runs either way). hl
reads the rest from the app's compose labels, and keeps 3 backups per app, the fullest one always
among them (`hl set keep_backups=5`; [how](docs/guides/backup.md#how-many-backups-are-kept)). To keep backups when the machine is lost, point
`BACKUP_LOCATION` at an external drive or a synced folder, once for every app:
`hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'` (single quotes; on a new machine the same
line, `hl up`, then `hl restore <app> latest`). It names any app whose own
`env.BACKUP_LOCATION` wins over it, with the command that drops that one. For everything else, stop the apps (`hl down`),
copy the homelab folder with ownership kept (`sudo rsync -a`), `hl up`. Guide:
[back up the homelab](docs/guides/backup.md).

## Security

- The proxy listens on `127.0.0.1` (this machine only) unless you set `hl set proxy bind=0.0.0.0`,
  which exposes every app to your network with no authentication added by hl; see
  [reach your apps from your phone](docs/guides/lan-access.md).
- HTTP only: hl has no TLS. Put it [behind your own HTTPS proxy](docs/guides/behind-https.md) for
  an untrusted network. hl doesn't run the Traefik dashboard.
- The proxy mounts the Docker socket read-only; like any Docker tool, hl runs with your user's
  Docker rights.
- On its own hl makes one network request: `hl doctor` asks GitHub for the latest release.
  (`hl update`, when you run it, pulls or downloads hl.)

Report vulnerabilities privately: [SECURITY.md](SECURITY.md).

## Troubleshooting

Start with `hl doctor`. Every error says what failed and, on a `hint:` line, what to do.

- **`no homelab found`.** Run `hl init <folder>`, `cd` into a homelab folder, or set `HL_HOME` /
  `--home`.
- **Port 80 already in use.** hl names the program or container holding it. Stop it, or move the
  proxy: `hl set proxy port=8080`, `hl up`.
- **The page loads unstyled, or links and redirects lose the app's prefix.** The app doesn't know
  its base path: map `${HL_PREFIX}` ([Routing](#routing)) or `hl set <app> routing=host`.
- **404 from the proxy.** Check `hl status` and the URL (`/my-app/`). `hl set proxy debug=true`,
  `hl up proxy`, then `hl logs proxy -f` shows each request Traefik gets.
- **`hl.yml has 1 problem`** after editing it by hand. The error lists each problem as
  `hl.yml:line:column`; fix those lines in any editor (or `hl set key=` a key that shouldn't be
  there, setting or not), then `hl doctor` checks it again. `hl set` never breaks the file.
- **`hl add` can't tell which service to route to.** Pass `service=<name>` (and `port=<port>`).
- **`... belongs to another homelab`.** Two homelabs on one Docker: give one a
  [`name`](docs/reference.md#several-homelabs-on-one-docker-name), or stop the other.
- **Compose errors about `!reset`.** Your compose plugin is older than v2.24; update it.
- **Permission denied in `data/`.** Containers often own their files; use `sudo`, or the app's
  `PUID`/`PGID` if it has them.

Can an app still run without hl? Yes: `docker compose up` in its folder works as before, just not
at the same time as hl's copy.

## Guides

- [Add an app that needs a base path](docs/guides/base-path-app.md)
- [Move an existing compose app into hl](docs/guides/migrate-compose-app.md)
- [Reach your apps from your phone](docs/guides/lan-access.md)
- [Back up the homelab](docs/guides/backup.md)
- [Put hl behind HTTPS](docs/guides/behind-https.md)

hl is for one machine running your own projects. For a web UI over compose stacks, Dockge or
Portainer fit better; for push-to-deploy with domains and TLS, Dokku or Coolify; for several
servers, Komodo.

## Uninstall

1. `hl down` stops every app and the proxy.
2. `rm "$(command -v hl)"`.
3. Delete the default-homelab note: `~/.config/hl` (macOS: `~/Library/Application Support/hl`).
4. Optionally remove the images: `docker image rm traefik:v3.6.25` and the apps' images.

The homelab folder, with every app's data, stays until you delete it. App folders were never
changed.

## Contributing

Bug reports, fixes and small features are welcome: [CONTRIBUTING.md](CONTRIBUTING.md) (build,
checks, Conventional Commits) and the [Code of Conduct](CODE_OF_CONDUCT.md). Inside hl:
[docs/architecture.md](docs/architecture.md). Plans: [docs/product-plan.md](docs/product-plan.md).

## License

[MIT](LICENSE)
