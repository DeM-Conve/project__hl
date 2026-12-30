# Settings reference

Every setting hl has, with its default. The [README](../README.md) is the user guide; this page is
the detail behind it.

hl keeps the settings in `hl.yml` in the homelab folder, but you don't need to open it: `hl set`
changes a setting, `hl set key=` puts its default back, and `hl status <app>` (or `hl status proxy`) prints the values in effect and
where each comes from (`hl.yml`, default, detected, flag or environment).

- [How `hl set` works](#how-hl-set-works) · [Routing](#routing)
- [App settings](#app-settings) · [Proxy settings](#proxy-settings) · [Homelab settings](#homelab-settings)
- [Variables hl provides](#variables-hl-provides) · [Env hl fills in](#env-hl-fills-in)
- [Several homelabs on one Docker (`name`)](#several-homelabs-on-one-docker-name)
- [The hl.yml file](#the-hlyml-file) · [Built-in values](#built-in-values)
- [Errors and exit codes](#errors-and-exit-codes)

## How `hl set` works

The first argument says what to change: an app's name, `proxy`, or nothing for the homelab itself.

```sh
hl set my-app routing=host host=my-app.example.test   # an app
hl set proxy port=8080 bind=0.0.0.0                    # the proxy
hl set env.TZ=Europe/Berlin                            # the homelab: env every app gets
hl set projects+=~/src ignore+='scratch-*'             # where hl init looks

hl set my-app routing= env.TZ=                        # key= removes: back to the defaults
hl set proxy port=
hl set env.TZ=
```

- `key=value` sets a value. `env.NAME=value` sets one variable; `env.NAME=` (no value) removes
  it, `env=` removes them all; any `key=` with no value removes that setting.
- Lists are comma-separated and `=` replaces the whole list (`projects=~/code,~/src`); `+=` adds
  entries and `-=` removes them (`ignore+=old`, `compose-=compose.dev.yml`).
- Switches take `true` or `false` (`hl set proxy debug=true`).
- Single quotes keep your shell from expanding `${...}`: `hl set my-app 'env.APP_URL=${HL_URL}'`.
- hl writes `hl.yml` only when the result has no problems, keeps its comments, blank lines and order, prints
  what it changed, and says which command applies it (`hl up <app>`, `hl up`, `hl up proxy`, `hl init`,
  or `hl down` then `hl up` for a new proxy subnet):

  ```console
  $ hl set my-app routing=host
  set apps.my-app.routing = host
  apply it: hl up my-app
  ```

- `hl set my-app name=blog` renames an app, on its own and while it is stopped
  ([`name`](#app-settings)).
- `hl add <folder> key=value...` takes the same app settings, plus `name`. One difference: on `hl add`,
  `env.NAME=` leaves a variable hl would fill in out; on `hl set` it removes the setting.
- `hl set --help` and shell completion list the keys of each target.
- `hl status my-app` and `hl status proxy` print the values in effect (the homelab's own settings are in `hl.yml`): for an
  app its folder, service and port, URL and data folder, each marked `hl.yml`, default or
  detected, then its env: the [variables hl provides](#variables-hl-provides) and the env you set
  (shared and the app's own), each with where its value comes from. Of the app's `.env`
  only the names are listed; compose reads that file itself.
- `hl set my-app --secret NAME` sets a variable in `apps/my-app/.env` (made with mode 0600), asking for the
  value without showing it, or reading it from stdin; `--secret NAME=` removes it. A value on the
  command line is refused, and none is ever printed or written to `hl.yml`. The first use copies the
  app's own `.env`, when it has one.

## Routing

| `routing` | URL | Works with |
| --- | --- | --- |
| `path` (default) | `http://localhost/<app>/` | apps that can run under a base path |
| `host` | `http://<app>.localhost` | any app |
| `none` | not behind the proxy | databases, workers, apps that keep their own ports |

Set it per app (`hl set my-app routing=host`) or for every app (`hl set proxy routing=host`). A
proxy port other than 80 is added to the URLs (`http://localhost:8080/<app>/`). Path routing on
plain `localhost` matters for OAuth: Google sign-in, for example, accepts plain-`http` redirect
URIs only on exactly `localhost`. With the default `domain` and `proxy.bind` set to one address
that `localhost` doesn't reach (not `127.0.0.1`, `::1` or a wildcard), path URLs name that address.

**Path routing** sends `/<app>/...` to the app with the prefix stripped (and as
`X-Forwarded-Prefix`); `/<app>` redirects to `/<app>/`. The app serves from `/`, but the links it
builds must include the prefix, so it needs its base-path setting. Map it from hl in the app's
env:

```sh
hl set my-app 'env.MY_APP_BASE_PATH=${HL_PREFIX}' 'env.MY_APP_URL=${HL_URL}'
```

`MY_APP_BASE_PATH` is a variable the app's compose file uses (e.g.
`environment: BASE_PATH: ${MY_APP_BASE_PATH:-}`): an app's env reaches a container only through
its compose file. `hl add` and `hl init` map the common variables on their own
([Env hl fills in](#env-hl-fills-in)), say what they mapped, and end with a one-line hint for
apps where they found no base-path variable. Walkthrough:
[an app that needs a base path](guides/base-path-app.md).

**Host routing** needs `<app>.localhost` to resolve to your machine. Browsers do this on their own;
for other tools, or for a `proxy domain` of your own, add the names to `/etc/hosts` or your DNS.

## App settings

`hl set <app> key=value`, `hl set <app> key=`, or on `hl add <folder> key=value`.

App names use lowercase letters, digits, `.`, `_` and `-`, starting with a letter or digit. By
default `hl add` uses the folder's name, less a [`strip_prefix`](#where-hl-init-looks-for-apps).
`proxy` is the one reserved name: `hl up proxy` and the like mean the proxy, and its compose
project `hl-proxy` (or `hl-<name>-proxy`) would be the proxy's. `hl init` skips a
folder with that name.

| Key | Default | What it does |
| --- | --- | --- |
| `name` | the folder's name, less a `strip_prefix` | The app's name. On `hl add` it names the new app; `hl set <app> name=<new>` (on its own) renames one: it keeps its settings, and its folder `apps/<app>/` moves along. Refused while the app has containers (`hl down <app>` first), when `apps/<new>/` exists, and for a name `hl add` would refuse. The new name changes the app's URL path (`/<name>`), its default `host`, and the Docker project. |
| `path` | required | The app's folder. `hl set <app> path=<folder>` takes it relative to the current folder (like `hl add`) and writes it relative to the homelab folder when inside it, else as `~/...` or absolute. |
| `service` | the service that publishes a port | Service the proxy forwards to. When several publish ports, `hl add` asks which one (the first of `frontend`, `web`, `app`, `nginx`, `proxy`, `ui` is the default); without a terminal it takes that one and says so, and asks for `service=<name>` only when none has one of those names. `hl add` writes it. |
| `port` | that service's published container port | Port inside the container. When the service publishes several, `hl add` asks (without a terminal: pass `port=<port>`). `hl add` writes it. |
| `routing` | `proxy.routing` | `path`, `host` or `none` (not behind the proxy). |
| `host` | `<name>.<domain>` | Host routing: the host name. Use it to give one app its own host name (say `photos.example.com`) instead of `<name>.<domain>`. |
| `keep_backups` | the homelab's `keep_backups` | How many [backups](guides/backup.md#how-many-backups-are-kept) hl keeps of this app. |
| `compose` | what `docker compose` picks (`compose.yaml`, `compose.yml`, `docker-compose.yaml`, `docker-compose.yml`) | Compose files in the app's folder, in order (a list). `compose+=compose.dev.yml` on an app that names none starts from the file compose picks, so it adds an override instead of replacing it. |
| `env.NAME` | none | Variables for the app's compose file (`env.MY_APP_BASE_PATH='${HL_PREFIX}'`). Values can use the [variables hl provides](#variables-hl-provides) and your shell's variables. They are compose interpolation variables: they reach a container only through the app's compose file (`environment: BASE_PATH: ${MY_APP_BASE_PATH:-}`). |

Applied by `hl up <app>`. An app that bakes a setting into its image as a build arg
(`build: args: BASE_PATH: ${MY_APP_BASE_PATH}`) gets that image rebuilt: after each `hl up` hl
records the app's resolved build settings in `builds.json`, among its generated files, and the next `hl up`
rebuilds the services whose build settings changed since. The first `hl up` only builds what is
missing, as compose does; an image built before hl kept track needs one `hl up --build <app>`.

## Proxy settings

`hl set proxy key=value`, `hl set proxy key=`. Applied by `hl up` (with no app: the proxy,
then every app) or `hl up proxy` (the proxy alone); hl names `hl up` for `domain`, `routing`
and `port`, which are in the apps' routes or URLs too, and `hl down` then `hl up` for `subnet`
(every app joins the proxy's network again). `hl up <app>` starts a proxy that isn't running but
leaves a running one as it is. `hl status proxy` and `hl doctor` say when the running proxy is
behind its settings.

| Key | Default | What it does |
| --- | --- | --- |
| `bind` | `127.0.0.1` | Address the proxy listens on. `127.0.0.1` is this machine only; `0.0.0.0` (or a LAN IP) exposes every app to your network. |
| `port` | `80` | Host port of the proxy. Added to app URLs when not 80. |
| `routing` | `path` | Default routing for apps that don't set one: `path` or `host`. |
| `domain` | `localhost` | Host name in app URLs: `<domain>/<app>/` for path routing, `<app>.<domain>` for host routing. |
| `subnet` | none (Docker picks) | Fixed subnet for the proxy network, e.g. `172.31.0.0/16`. See below. |
| `image` | `traefik:v3.6.25` | Traefik image. The default is the version hl is tested with; `hl doctor` warns when yours is older. v3.6.1+ is needed with Docker Engine 29. Use it as the escape hatch when a Docker update needs a newer Traefik than this hl pins yet. |
| `debug` | `false` | Traefik's INFO log and its access log (one line per request), in `hl logs proxy`. Off, Traefik logs errors only. Turn it on to see why a URL gives 404 or which app a request reached. |

hl runs Traefik with one static config file, `traefik.yml`, generated from these
settings (entrypoints, the Docker provider, logs, `ping` for the proxy's healthcheck); `hl status
proxy` names it. hl doesn't run the Traefik dashboard.

The proxy and each app's routed service share one Docker network, and the proxy runs as its own
compose project; both are `hl-proxy`, or `hl-<name>-proxy` with a
[`name`](#several-homelabs-on-one-docker-name). They are not settings: a second homelab gets its
own by `hl set name=<x>`. `hl status proxy` prints them.

**`subnet`: an app that trusts the proxy by address.** Behind the proxy, every request reaches an
app from the proxy container's address, and the visitor's address is in the `X-Forwarded-For`
header. Apps that rate-limit, log or ban by client IP read that header only from proxies they
trust, usually given as an address range (a "trusted proxies" setting). Docker picks the network's
range itself and may pick another one when the network is recreated, so pin it and give the app
the same range:

```sh
hl set proxy subnet=172.31.0.0/16
hl set my-app 'env.MY_APP_TRUSTED_PROXIES=172.31.0.0/16'   # the variable your app's compose file reads
hl down && hl up                                           # the network is recreated with it
```

Before creating the network hl checks that the subnet doesn't overlap another Docker network or
one of this machine's, and suggests a free one if it does.

## Homelab settings

`hl set key=value` and `hl set key=`, with no app or `proxy` in front.

### Shared env

`hl set env.NAME=value` passes a variable to every app; an app's own `env.NAME` wins over it.
Without a `TZ` here, apps get this machine's time zone (see
[Variables hl provides](#variables-hl-provides)). A shared value also overrides the same variable in an app's `.env`
(the order is below, under [Variables hl provides](#variables-hl-provides)).
Applied by `hl up`.

### Where hl init looks for apps

`projects`, `ignore` and `strip_prefix` tell `hl init` where your
apps are and how to name them. `hl init` writes `projects` from your answer (or `--projects`) and
`strip_prefix` from `--strip-prefix`. Applied by `hl init`.

```sh
hl set projects=~/code,~/src        # folders with your projects (each must exist)
hl set projects+=~/work             # add one; projects-=~/work removes it
hl set ignore+='scratch-*,old'      # folder names hl init never picks up
hl set strip_prefix=project__       # folder project__blog becomes app blog
hl set ignore=                     # back to the default (none)
```

| Key | Default | What it does |
| --- | --- | --- |
| `projects` | none | Folders holding your projects: absolute, `~/...`, or relative to the homelab folder (hl writes them that way). Each subfolder with a compose file (`compose.yaml`, `compose.yml`, `docker-compose.yaml`, `docker-compose.yml`) is an app, named after the folder (lowercased). Only direct subfolders count: for apps in `~/code/<group>/<app>`, add `~/code/<group>` itself. |
| `ignore` | none | Folder-name patterns (`*`, `?`, `[...]`) to skip. Always skipped as well: hidden folders (`.*`), `node_modules`, `vendor`, `__pycache__`, `venv`. `hl remove` adds an app's folder name here when the folder is in a projects folder. |
| `strip_prefix` | none | Folder-name prefixes left out of app names, by `hl init` and `hl add` (without `name=`). A new homelab gets the prefix its folders share, if any. A folder loses the first one it starts with, unless nothing would be left. Apps already in the homelab keep their names. |

A folder with a `.hlignore` file in it is skipped too. Ignoring only stops hl init from adding a
folder; an app already added stays. Apps outside the projects folders (added with `hl add`) are
never changed by hl init, and an app whose projects folder is missing altogether (say, an unmounted
drive) is not removed.

`hl init` only adds **web apps** on their own: a folder whose service has none of the
preferred names (`frontend`, `web`, `app`, `nginx`, `proxy`, `ui`) and publishes a port that isn't
a common HTTP one (see [Built-in values](#built-in-values)) may be a database or a cache, which the
HTTP proxy can't serve. Such a folder is listed with the commands to use instead:
`hl add <folder> routing=none` to run it without the proxy, `hl add <folder>` to route it anyway,
or `hl set ignore+=<folder name>` to stop seeing it. `hl add` routes such a service anyway and
warns, naming `hl set <app> routing=none`.

### `name`

Sets this homelab apart from others on the same Docker; see
[Several homelabs on one Docker](#several-homelabs-on-one-docker-name).

## How many backups hl keeps

| Key | Default | What it does |
| --- | --- | --- |
| `keep_backups` | `3` | How many backup archives hl keeps of each app that follows the [backup contract](backup-contract.md), all kinds counted: the one with the most user data and the newest others. At least 2. An app's own `keep_backups` wins. `hl set keep_backups=5`; the next `hl backup` applies it ([details](guides/backup.md#how-many-backups-are-kept)). |

## Backups pushed to git

| Key | Default | What it does |
| --- | --- | --- |
| `push_backups` | `false` | After a successful `hl backup`, commit the new archives in `apps/<app>/backups` and the deletion of old ones, and push them to the upstream of the homelab's git branch. The archives are not encrypted: only for a private repository. `hl set push_backups=true` turns it on ([details](guides/backup.md#backups-in-git)). |

## Variables hl provides

An app's `env` values (and its compose file, through them) can use these:

| Variable | Value |
| --- | --- |
| `HL_APP` | the app's name |
| `HL_URL` | the app's URL without a trailing slash, e.g. `http://localhost/my-app` (empty for `routing: none`) |
| `HL_PREFIX` | the path prefix, e.g. `/my-app`; empty unless routing is `path` |
| `HL_HOST` | the host name: `<app>.<domain>` for host routing, else `domain` (or `proxy.bind`, as below) |
| `HL_DATA` | the app's data folder, `<homelab>/apps/<app>/data` |
| `HL_BACKUPS` | the app's backup folder, `<homelab>/apps/<app>/backups`. A `BACKUP_LOCATION` of `${HL_DATA}/backups`, from before this variable, means the same |
| `TZ` | this machine's time zone (from `$TZ`, else what `/etc/localtime` points to, else `/etc/timezone`), so apps log in your local time - only when neither the shared env, the app's env nor the app's `.env` set `TZ`, and only when hl can tell the zone. `hl status <app>` shows it and where it came from; `hl set env.TZ=UTC` picks another for every app. |
| `BACKUP_LOCATION` | `${HL_BACKUPS}`: the folder an app that follows the [backup contract](backup-contract.md) writes its archives to - only when neither the shared env, the app's env nor the app's `.env` set it. Nothing is written to `hl.yml`; `hl status <app>` shows it as `hl default`. The default only gives the app's `backup` service a folder to mount: `hl backup` and `hl restore` refuse the app, and `hl status` and `hl doctor` say `not configured`, until it is set (non-empty) in the shared env, the app's env or the app's `.env`; `hl set 'env.BACKUP_LOCATION=${HL_BACKUPS}'` keeps the place and counts. Point every app off this machine with `hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'` (single quotes; a shared value must contain `${HL_APP}`, `${HL_BACKUPS}` or `${HL_DATA}`, or every app would share one folder). hl creates the folder as you: inside the homelab the whole path, elsewhere only the last folder, inside one that exists (an unmounted drive gets a warning instead, and `hl backup` fails: hl's override mounts the folder with `create_host_path: false`, so Docker never makes it as root; an existing folder that isn't yours or isn't writable is reported by `hl up`, `hl status` and `hl doctor`) - for apps with the backup contract, or whose own env sets it; a homelab-wide value makes no folder for the others. An app's own value wins over the homelab's: `hl set 'env.BACKUP_LOCATION=...'` lists those apps with the `hl set <app> env.BACKUP_LOCATION=` that drops each. |
| `BACKUP_KEEP_LAST` | `1000000`, always: the app deletes no backups, hl does (`keep_backups`). `hl set env.BACKUP_KEEP_LAST=` is refused. |

**Order:** a variable's value comes from, later winning: the app's `.env` (`apps/<app>/.env` in the homelab, or, without
one, the one in the app's folder; never both),
your shell, the shared env, the app's env. `hl status <app>` lists the variables hl
provides and the env you set, each with where its value comes from (not the app's `.env`).

## Env hl fills in

`hl add` and `hl init` ask `docker compose config --variables` which variables an
app's compose file uses, and set the ones that follow the common self-hosting conventions
(Immich, Paperless, linuxserver) as the app's `env`, saying what they mapped:

| Variable in the compose file | Gets | When |
| --- | --- | --- |
| `<X>_BASE_PATH` | `${HL_PREFIX}` | path routing |
| `<X>_URL`, with the same `<X>` as a `<X>_BASE_PATH` | `${HL_URL}` | path or host routing |
| `DATA_LOCATION` | `${HL_DATA}` | always |

`BACKUP_LOCATION` is not written: hl gives it a default instead (see the variables hl provides
above), so one homelab-wide value can replace it for every app.

Anything else is left alone: a `<X>_URL` without a matching `<X>_BASE_PATH` (say, the URL of an
upstream service) and `DB_DATA_LOCATION` and the like (named volumes are under `apps/<app>/data/`
already). `hl add <folder> env.NAME=value` sets a value of your own (it wins over a mapped one),
`env.NAME=` with no value leaves that variable out, and `hl set <app> env.NAME=` drops one
later; `hl set <app> env=` drops them all.

## Several homelabs on one Docker (`name`)

| Key | Default | What it does |
| --- | --- | --- |
| `name` | none | Sets this homelab apart from others on the same Docker daemon (a second homelab of yours, or another user's on the same machine). Lowercase letters, digits and `-`, starting with a letter or digit. |

Compose project and network names are global to a Docker daemon. Without `name`, apps run as
`hl-<app>` and the proxy as `hl-proxy` on the network `hl-proxy`. With `name=lab2`, apps run as
`hl-lab2-<app>`, and the proxy's project and network are `hl-lab2-proxy`. Give the second
homelab its own proxy `port` too (two proxies can't both listen on port 80). `hl init` does both
for a new homelab when it finds another homelab's proxy on this Docker.

`name` renames every project, so `hl set` refuses it while any of this homelab's apps or its proxy
runs:

```sh
hl down
hl set name=lab2
hl set proxy port=8080
hl up
```

hl never starts, stops or replaces a compose project whose containers were started from another
homelab's folder (it reads compose's `config_files` label): it refuses and says how to fix it
(give this homelab a `name`, or stop the other one), `hl status` shows such an app as
`other homelab`, and `hl down` leaves it alone with a warning.

## The hl.yml file

You don't need to open it, but this is what `hl set` writes. Everything except an app's `path` is
optional:

```yaml
version: 2
# name: lab2               # only for a second homelab on the same Docker

projects: [~/code, ~/src]  # where hl init looks for apps
strip_prefix: [project__]

proxy:
  bind: 127.0.0.1          # 0.0.0.0 to reach the apps from your network
  port: 80
  routing: path            # default for apps: path or host
  domain: localhost
  # debug: true

env:                       # passed to every app; an app's own env wins
  TZ: UTC

apps:
  my-app:
    path: ~/code/my-app    # absolute, ~, or relative to the homelab folder
    service: web           # what the proxy forwards to (hl add picks it)
    port: 8080             # that service's port in its container (hl add picks it)
    env:
      MY_APP_BASE_PATH: ${HL_PREFIX}     # /my-app
      MY_APP_URL: ${HL_URL}              # http://localhost/my-app
```

- **Checked on every command.** Unknown keys (with a "did you mean"), wrong types, bad values and
  clashes between apps (same Docker project or host name) are all reported at once,
  each with its line and a fix, and the command stops. `hl doctor` lists them too.
- **`version: 2`** is the format. A file with version 1, or none, keeps working; hl sets the line,
  and says so, the first time it changes the file or puts an app's data in `apps/<app>` (all that 2
  means: an older hl, which would start the app on empty folders in `data/`, refuses it). A file with a newer version than your hl understands is
  refused with a message to update hl.
- **Broken by hand.** `hl set` write only a valid result, so a broken `hl.yml` comes
  from editing it by hand. Every command then refuses with each problem's `hl.yml:line:column`
  and what is wrong; fix those lines in any editor, or `hl set key=` a key that shouldn't be
  there (`hl set proxy prot=`, `hl set my-app servce=`, `hl set old_key=`: hl set removes=
  any key the file has at that place, setting or not, and says when it wasn't one; on a broken
  file it writes the result when it adds no problem), and `hl doctor` checks the file again.
- **Written whole.** `hl.yml`, the default-homelab note and every generated file are written to a
  temporary file and renamed into place, so a crash or Ctrl-C never leaves half a file. An
  existing file keeps its permissions, and a symlinked `hl.yml` stays a symlink.
- **Finding the homelab:** `--home`, then `$HL_HOME`, then the nearest folder at or above the
  current one that has an `hl.yml`, then the default `hl init` recorded.

## Built-in values

Every default above is defined once in hl's code (`internal/defaults`). A few more values are fixed
and not settings (some have a command-line flag):

| Value | Used for |
| --- | --- |
| `hl-` | compose project name prefix: `hl-<app>`, `hl-proxy`; with `name`, `hl-<name>-<app>`, `hl-<name>-proxy` |
| `<homelab>/apps/proxy/` | the proxy's `compose.yml` and `traefik.yml`, written by hl from `hl.yml`: commit them, but change `hl.yml`, since hl overwrites edits |
| `$XDG_STATE_HOME/hl/<homelab>-<id>/` (`~/.local/state/hl/...`) | the files hl generates for one homelab: `apps/<app>/override.yml` (and `builds.json`, the build settings its images were built with), a lock, and `homelab-path`, the homelab it is for. Use the same `XDG_STATE_HOME` everywhere you run hl (cron too). Earlier builds had them in the homelab (`generated/`, `apps/<app>/generated/`, `.hl/`): `hl up` removes those |
| `apps/` | a folder per app in the homelab: `apps/<app>/.env`, `backups/`, `data/<volume>`. Before that: `data/<app>/<volume>`, `data/<app>/backups`, still used for an app that `hl init` hasn't moved, or whose own folder is in the homelab's `apps/` |
| `0600` | the permissions of `apps/<app>/.env`; `hl up` closes one that others can read |
| `env-files.yml` beside `override.yml` | generated when a service has `env_file: .env`: it gets the homelab's `.env` instead (needs a compose with `config --no-env-resolution`) |
| `web` | the Traefik entrypoint name (container port 80) |
| `traefik` on `:8080` | Traefik's entrypoint for `/ping` (the proxy's healthcheck); not published |
| `/etc/traefik/traefik.yml` | where the static config is mounted in the proxy |
| `ERROR`, `INFO` | Traefik's log level, and the one with `proxy.debug` |
| healthcheck every 10s, timeout 5s, 3 retries, start period 5s | the proxy container's healthcheck (`traefik healthcheck --ping`) |
| `unless-stopped` | the proxy container's restart policy |
| `200` | lines shown by `hl logs` and `hl logs proxy` (change with `--tail`) |
| `2m` | how long `--wait` waits for each app (fixed) |
| `20` | log lines `--wait` shows for each service that didn't become healthy |
| every `250ms`, `2s` each | how often `--wait` asks the proxy for a healthy app's URL until the app answers (anything but Traefik's own `404 page not found`), and how long one request may take |
| `8080`, `8000`, `8081`, `8888`, `8090` | the proxy ports `hl init` tries, in order, when the default one is in use or another homelab's proxy is set to it (or may be: another homelab uses the default Docker names and hl can't read its port) (and error hints suggest) |
| `code`, `projects`, `src` | projects folders `hl init` suggests, under your home folder, when they exist |
| `homelab` | the folder `hl init` uses under your home folder when you name none |
| `.hlignore` | a folder holding a file with this name is never picked up as an app |
| `frontend`, `web`, `app`, `nginx`, `proxy`, `ui` | service names `hl add` prefers when several publish ports |
| `80`, `443`, `3000`, `3001`, `4000`, `4200`, `5000`, `5173`, `8000`, `8008`, `8080`, `8081`, `8088`, `8443`, `8888` | container ports `hl init` takes for a web app; a service with another port and none of the names above is not added by them |
| `<X>_BASE_PATH`, `<X>_URL`, `DATA_LOCATION` | the variables `hl add` and `init` fill in ([Env hl fills in](#env-hl-fills-in)) |
| `BACKUP_LOCATION` `${HL_BACKUPS}` | where an app's backups go when nothing sets it |
| `scale: 0` on an app's contract `backup` service | keeps its own backup schedule from running (`BACKUP_SCHEDULE` has no effect): backups are made by `hl backup` |
| 2 seconds | how long deleting old backups waits for another backup of the app that is running before leaving it to the next one |
| `<config dir>/hl/home` | where `hl init` records the default homelab (`~/.config` on Linux, `~/Library/Application Support` on macOS) |
| `bash`, else `sh` | the shell `hl shell` runs |
| `backup` service, labels `backup.contract` (`1`) and `backup.stop` | how `hl backup` and `hl restore` find an app's [backup contract](backup-contract.md) and the services a restore stops |
| `latest`, `pre-restore` | `hl restore <app> latest` takes the newest backup whose tag isn't `pre-restore` (a safety backup is restored only by name); it refuses (exit 2) when that one's `backup-info.txt` says `user_rows=0` and another has data (`user_rows` above 0, no `user_rows`, or a dump from before the contract, e.g. `.sql.gz`) |
| every `1s`, up to `2m` | how often `hl restore` checks that the services it started again are running and healthy, and how long it waits |
| GitHub releases API, `3s` | what `hl doctor` asks for the latest release, and how long it waits |

**Environment variables hl reads:** `HL_HOME` (the homelab folder), `NO_COLOR` (no colours;
colours are also off when output isn't a terminal).

## Errors and exit codes

An error is one `error:` line saying what failed, usually followed by a `hint:` line saying what
to do. When a docker command fails, hl reads its output to explain the common causes: the daemon
isn't running, your user may not use Docker, the port is taken, compose is too old, the subnet
overlaps another network, an image can't be pulled, the disk is full. Warnings (`warning: ...`)
don't stop the command. All of these go to stderr.

| Exit code | Meaning |
| --- | --- |
| `0` | Success. |
| `1` | A command failed: one of hl's own checks (including problems in `hl.yml`), or a docker or git command. |
| `2` | Usage: an unknown command, a wrong argument or flag, an app name that isn't in `hl.yml` (for every command that takes one; the error says "did you mean" or lists the apps), or a setting or value `hl set` can't take (the error names the key, e.g. `apps.my-app.routing`, and the hint the fix; `hl.yml` is left as it was). |
| `3` | `hl restore`: the archive failed verification; nothing changed (the [backup contract](backup-contract.md)'s code). |
| `4` | `hl restore`: the restore failed and was rolled back, the old data is in place; the services were started again (the contract's code). |
| `128 + signal` | Interrupted; `130` for Ctrl-C. |
| the shell's | `hl shell` exits with the status of the shell it ran. |

Commands that act on several apps carry on past one that fails and end with
`n of m apps failed: ...`.

**Ctrl-C** while docker runs: hl lets the docker command stop by itself (a Ctrl-C on the terminal
reaches it too; other signals are passed on), starts nothing more, and exits. A second Ctrl-C
stops it at once.
