# hl reference

Every command, every `hl.yml` setting, and how hl behaves. The [README](../README.md) is the short
version; [architecture.md](architecture.md) is how it works inside.

- [How it works](#how-it-works) · [Routing](#routing) · [hl.yml](#hlyml) · [Commands](#commands)
- [Errors and exit codes](#errors-and-exit-codes) · [Data](#data) · [Built-in values](#built-in-values)

## How it works

- **The homelab folder** holds `hl.yml` (the proxy and the apps), `data/` (every app's data) and
  `.hl/` (files hl generates; safe to delete). `hl init` also writes a `.gitignore` for `data/`
  and `.hl/`, so you can keep `hl.yml` in git.
- **Finding the homelab:** `--home`, then `$HL_HOME`, then the nearest folder at or above the
  current one that has an `hl.yml`, then the default `hl init` recorded.
- **An app** is any folder with a compose file. `hl add` finds the service that publishes a port
  and pins it, with its container port, in `hl.yml`. The proxy forwards to that service, which no
  longer publishes that port on the host; its other published ports stay (bound to `proxy.bind`
  unless the app's compose file names an address). Each app runs as its own compose project,
  `hl-<app>` (or `hl-<name>-<app>` in a homelab with a [`name`](#name-several-homelabs-on-one-docker)).
- **Nothing in the app is edited.** On every command hl writes `.hl/<app>/override.yml` (and
  `.hl/<app>/ports.yml` when the routed service has other ports to keep) and passes them to
  `docker compose` after the app's own files. `hl config <app>` shows the merged result, and
  `hl compose <app> ...` runs any compose command with exactly those files.
- **hl doesn't parse compose files.** It asks `docker compose config` for the resolved model, so
  includes, extends, profiles and interpolation work as compose defines them.
- **No daemon.** hl reads `hl.yml` on every command and runs `docker compose`; the containers keep
  running (and restart with Docker) after hl exits.
- **`hl.yml` is checked strictly on every command.** Unknown keys (with a "did you mean"), wrong
  types, bad values and clashes between apps (same Docker project, URL prefix or host name) are
  all reported at once, each with its line, and the command stops. Run `hl config check` after
  upgrading hl.
- **Files are written whole.** `hl.yml`, the default-homelab note and every generated file are
  written to a temporary file and then renamed into place, so a crash or Ctrl-C never leaves half
  a file. An existing file keeps its permissions, and a symlinked `hl.yml` stays a symlink.
- **One change at a time.** Commands that change `hl.yml` (`add`, `remove`, `set`, `unset`,
  `edit`, `sync`, `init`) and starting the proxy take a lock, `.hl/lock`, so two hl commands run
  at once never lose an edit or start the proxy twice. `status`, `logs`, `ps`, `config` and
  `doctor` don't take it.

## Routing

| `routing` | URL | Works with |
| --- | --- | --- |
| `path` (default) | `http://localhost/<app>/` | apps that can run under a base path |
| `host` | `http://<app>.localhost` | any app |
| `none` | not behind the proxy | databases, workers, apps that keep their own ports |

Set the default for the homelab with `proxy.routing`, and override it per app with `routing:`
(`hl set <app> routing=host`, or `hl add --routing host`). A `proxy.port` other than 80 is added
to the URLs (`http://localhost:8080/<app>/`).

**Path routing.** The proxy matches `/<app>` and everything under `/<app>/`, redirects `/<app>`
to `/<app>/`, strips the prefix, and sends it along as `X-Forwarded-Prefix`. So the app serves
from `/` as usual, but the links it builds (assets, redirects, absolute URLs) must include the
prefix. `hl status` checks this: an app whose page or redirect points outside its prefix shows
`links leave /<app>` in the REACH column, with what to do. Most apps have a setting for their
base path or public URL. Give it to the app in one of two ways:

```yaml
apps:
  my-app:
    path: ~/code/my-app
    # 1. environment: set in the app's container directly (compose interpolates the values)
    environment:
      ROOT_URL: ${HL_URL}              # http://localhost/my-app
    # 2. env: fills in variables the app's compose file already uses, like ${MY_APP_BASE_PATH}
    env:
      MY_APP_BASE_PATH: ${HL_PREFIX}   # /my-app
```

`environment` works for any app. `env` only has an effect when the app's compose file refers to
the variable (e.g. `environment: BASE_PATH: ${MY_APP_BASE_PATH:-}`); hl warns when no compose file
of the app uses a per-app `env` name. Walkthrough:
[an app that needs a base path](guides/base-path-app.md). If an app has no such setting, use
`hl set <app> routing=host`.

Path routes have no host-name match: an app answers on any name or address that reaches the proxy
(`localhost`, the machine's LAN IP, a name you give it). When `proxy.bind` is one address that
`localhost` doesn't reach (say `127.0.0.2` or a LAN IP) and `proxy.domain` is the default, the
URLs (and `HL_URL`, `HL_HOST`) use that address instead: `http://192.168.1.10/<app>/`.

**Host routing** needs `<app>.localhost` to resolve to your machine. Browsers do this on their
own; for other tools, or for a `proxy.domain` of your own, add the names to `/etc/hosts` or your
DNS.

## hl.yml

`hl init` writes a commented `hl.yml`. Everything except `apps.<name>.path` is optional;
`hl config defaults` prints every setting with the value in effect and where it comes from.

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/DeM-Conve/project__hl/main/schema/hl.schema.json
version: 1
# name: lab2               # only for a second homelab on the same Docker

proxy:
  bind: 127.0.0.1          # 0.0.0.0 to reach the apps from your network
  port: 80
  routing: path            # default for apps: path or host
  domain: localhost        # path: http://<domain>/<app>/  host: http://<app>.<domain>
  # network: hl-proxy      # Docker network the proxy shares with the apps (hl-<name>-proxy with name)
  # subnet: 172.31.0.0/16  # fixed subnet, so apps can trust the proxy by address
  # image: traefik:v3.6.25  # default: the Traefik version hl is tested with
  # project: hl-proxy      # the proxy's compose project (hl-<name>-proxy with name)
  # access_log: false      # Traefik's access log, shown by hl proxy logs
  # log_level: ERROR       # Traefik's log level
  # config: traefik.yml    # your own Traefik static config instead of the generated one
  # dynamic: proxy/dynamic.yml  # Traefik dynamic config (file provider) for routes that aren't hl apps
  # dashboard: false       # Traefik dashboard at http://traefik.<domain>, no password
  # dashboard_public: false  # required with dashboard when bind isn't loopback

env:                       # passed to every app's compose files; an app's own env wins
  TZ: UTC

apps:
  my-app:
    path: ~/code/my-app    # absolute, ~, or relative to the homelab folder
    service: web           # what the proxy forwards to (hl add picks it)
    port: 8080             # that service's port in its container (hl add picks it)
    # routing: host        # path, host or none
    # prefix: /tools/my-app          # path routing
    # host: my-app.example.test      # host routing
    # compose: [compose.yml, compose.prod.yml]
    # env_files: [my-app.env]
    # env: {KEY: value}              # variables for the app's compose files
    # environment: {KEY: value}      # variables set in the routed service's container
```

### `name`: several homelabs on one Docker

| Key | Default | What it does |
| --- | --- | --- |
| `name` | none | Sets this homelab apart from others on the same Docker daemon (a second homelab of yours, or another user's on the same machine). Lowercase letters, digits and `-`, starting with a letter or digit. |

Compose project and network names are global to a Docker daemon. Without `name`, apps run as
`hl-<app>` and the proxy as `hl-proxy` on the network `hl-proxy`. With `name: lab2`, apps run as
`hl-lab2-<app>`, and the proxy's project and network default to `hl-lab2-proxy`. Give the second
homelab its own `proxy.port` too (two proxies can't both listen on port 80):

```yaml
name: lab2
proxy:
  port: 8080
```

Each proxy routes only the containers on its own network: the generated Traefik config limits
Traefik's Docker provider to containers labelled `traefik.docker.network: <proxy.network>` (a
label hl gives every routed service), so two homelabs can both have an app called `blog`.
A container you start yourself is routed by a homelab's proxy only if it is on that network and
carries that label.

hl never starts, stops or replaces a compose project whose containers were started from another
homelab's folder (it reads compose's `config_files` label): it refuses and says how to fix it
(give this homelab a `name`, or stop the other one), `hl status` shows such an app as
`other homelab`, and `hl down` leaves it alone with a warning. Adding `name` to a homelab that
already runs changes its project names: run `hl down` before adding it, then `hl up`.

### `proxy`

| Key | Default | What it does |
| --- | --- | --- |
| `bind` | `127.0.0.1` | Address the proxy listens on. `127.0.0.1` is this machine only; `0.0.0.0` (or a LAN IP) exposes every app to your network. |
| `port` | `80` | Host port of the proxy. Added to app URLs when not 80. |
| `routing` | `path` | Default routing for apps that don't set one: `path` or `host`. |
| `domain` | `localhost` | Host name in app URLs: `<domain>/<app>/` for path routing, `<app>.<domain>` for host routing. |
| `network` | `hl-proxy` (`hl-<name>-proxy` with `name`) | Docker network the proxy and each app's routed service share. The proxy routes only containers labelled for this network. |
| `subnet` | none (Docker picks) | Fixed subnet for that network, e.g. `172.31.0.0/16`, so an app can trust `X-Forwarded-For` from the proxy's address range. Before creating the network hl checks it doesn't overlap another Docker network or one of this machine's, and suggests a free one if it does. |
| `image` | `traefik:v3.6.25` | Traefik image. The default is the version hl is tested with; `hl doctor` warns when yours is older. v3.6.1+ is needed with Docker Engine 29. |
| `project` | `hl-proxy` (`hl-<name>-proxy` with `name`) | The proxy's compose project. hl refuses to touch a proxy or network another homelab runs and says so. |
| `access_log` | `false` | Traefik's access log, in `hl proxy logs`. Not allowed with `config` (set `accessLog` in your file). |
| `log_level` | `ERROR` | Traefik's log level: `TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR`, `FATAL` or `PANIC`. Not allowed with `config`. |
| `config` | none (generated) | Your own Traefik static config file, relative to the homelab folder, used instead of the generated `.hl/proxy/traefik.yml`. hl checks it has the `web` entrypoint on `:80` and `providers.docker` with `network:` set to `proxy.network`, and says what is missing; it warns when `providers.docker.constraints` doesn't limit Traefik to `proxy.network` (other homelabs' apps would be routed too). |
| `dynamic` | none | A Traefik dynamic config file (file provider) for routes that aren't hl apps: another machine, a NAS, redirects. It must be in a subfolder of the homelab (not the homelab folder itself, `data/` or `.hl/`), e.g. `proxy/dynamic.yml`: hl mounts that folder read-only into the proxy, and Traefik picks up edits without a restart. |
| `dashboard` | `false` | Serve the Traefik dashboard at `http://traefik.<domain>`. It has no password and shows every route, so it is off unless you turn it on. |
| `dashboard_public` | `false` | Required, in addition to `dashboard`, when `bind` isn't a loopback address. Without it, `dashboard: true` on such a bind is a problem in `hl.yml`; with it, `hl doctor` warns that the dashboard is reachable from your network. |

**The proxy's Traefik config.** hl runs Traefik with one static config file,
`.hl/proxy/traefik.yml`, generated from these settings (entrypoints, the Docker provider and its
constraint, the dashboard, logs, `ping` for the proxy's healthcheck); `hl proxy config` prints it.
With `config` set, your file is used instead. After changing proxy settings, `hl up` (or
`hl proxy up`) applies them: a running proxy whose config changed is recreated
(`proxy: config changed, recreating`); the apps keep running. `hl proxy status` says when the
running proxy is behind.

### `env`

A map of variables passed to every app's compose files, e.g. `TZ: UTC`. An app's own `env` wins
over it. It isn't checked against the apps' compose files (it is meant broadly).

### `projects`, `ignore`, `scan_depth`

Where `hl init` and `hl sync` look for apps. `hl init` writes `projects` from your answer.

```yaml
projects: [~/code]          # folders with your projects
ignore: [scratch-*, old]    # folder names sync never picks up
# scan_depth: 1             # 2 also looks in ~/code/<group>/<app>
```

| Key | Default | What it does |
| --- | --- | --- |
| `projects` | none | Folders holding your projects: absolute, `~/...`, or relative to the homelab folder. Each subfolder with a compose file (`compose.yaml`, `compose.yml`, `docker-compose.yaml`, `docker-compose.yml`) is an app, named after the folder (lowercased). A folder with a compose file is not looked into further. |
| `ignore` | none | Folder-name patterns (`*`, `?`, `[...]`), matched at any depth in every projects folder. Always skipped as well: hidden folders (`.*`), `node_modules`, `vendor`, `__pycache__`, `venv`. `hl remove` adds the removed app's folder name here when the folder is still inside a projects folder. |
| `scan_depth` | `1` | How many levels below a projects folder to look. |

A folder with a `.hlignore` file in it is skipped too. Ignoring only stops sync from adding a
folder; an app already in `hl.yml` stays. Apps outside the projects folders (added with `hl add`)
are never changed by sync, and an app whose projects folder is missing altogether (say, an
unmounted drive) is not removed.

### `version` and editor support

`version: 1` is the `hl.yml` format. A file without it keeps working; the first time hl changes
the file it adds `version: 1` at the top and says so. A file with a newer version than your hl
understands is refused with a message to update hl.

`hl init` starts `hl.yml` with a `# yaml-language-server: $schema=...` line pointing at
[schema/hl.schema.json](../schema/hl.schema.json), so editors with the YAML language server
autocomplete keys, show what each one does, and flag mistakes as you type.

### `apps.<name>`

App names use lowercase letters, digits, `.`, `_` and `-`, starting with a letter or digit. By
default `hl add` uses the folder's name. Reserved names (`hl sync` and `hl init` skip folders
with them): `proxy` (its compose project would be the proxy's; likewise no app's `hl-<app>` may
equal `proxy.project`) and the `hl config` subcommands `check` and `defaults`, so
`hl config <app>` always reaches the app.

| Key | Default | What it does |
| --- | --- | --- |
| `path` | required | The app's folder: absolute, `~/...`, or relative to the homelab folder. |
| `service` | the service that publishes a port | Service the proxy forwards to. When several publish ports, `hl add` asks which one (the first of `frontend`, `web`, `app`, `nginx`, `proxy`, `ui` is the default); without a terminal it stops and asks for `--service`. A service with a `network_mode` can't be routed (use `routing: none`). |
| `port` | that service's published container port | Port inside the container. When the service publishes several, `hl add` asks (without a terminal: pass `--port`). The service's other published ports stay published. |
| `routing` | `proxy.routing` | `path`, `host` or `none`. |
| `prefix` | `/<name>` | Path routing: the URL prefix, like `/tools/my-app` (no trailing slash). |
| `host` | `<name>.<domain>` | Host routing: the host name. |
| `compose` | what `docker compose` picks | Compose files in the app's folder, in order. |
| `env_files` | none | Extra env files, relative to the homelab folder, read after the app's own `.env`. Handy for secrets you keep outside the app's folder. |
| `env` | none | Variables for the app's compose files (interpolation). Values can use `${HL_URL}`, `${HL_PREFIX}`, `${HL_HOST}`, `${HL_DATA}`, `${HL_APP}` and your shell's variables; hl expands them. hl warns (`hl set`, `hl config check`, `hl doctor`) when no compose file of the app uses a name. |
| `environment` | none | Variables set in the routed service's container through hl's override, whether or not the app's compose file passes them; they win over the app's own value for the same name. Compose interpolates the values like the app's own files: `${HL_URL}` and the other `HL_*` values, `env`, the app's `.env` and your shell's variables work, and `$$` is a literal `$`. With `routing: none` the app must set `service`. The values are written to `.hl/<app>/override.yml` (mode 0600): keep secrets in the app's `.env` instead. |

### Variables hl provides

| Variable | Value |
| --- | --- |
| `HL_APP` | the app's name |
| `HL_URL` | the app's URL without a trailing slash, e.g. `http://localhost/my-app` (empty for `routing: none`) |
| `HL_PREFIX` | the path prefix, e.g. `/my-app`; empty unless routing is `path` |
| `HL_HOST` | the host name: `<app>.<domain>` for host routing, else the host in the app's URL |
| `HL_DATA` | the app's data folder, `<homelab>/data/<app>` |

**Order:** a variable's value comes from, later winning: the app's `.env`, the app's
`env_files`, your shell, the shared `env`, the app's `env`.

**Environment variables hl reads:** `HL_HOME` (the homelab folder) and `NO_COLOR` (no colours;
colours are also off when output isn't a terminal).

## Commands

Every command takes `--home <folder>` to pick the homelab. Commands that take `[app...]` act on
every app when none is named; they carry on past an app that fails and end with
`n of m apps failed: ...`. `hl up` and `hl down` are safe to repeat. `hl --help` and
`hl <command> --help` list every flag.

| Command | What it does |
| --- | --- |
| `hl init [folder]` | Set up a homelab folder (default: the current one) with `hl.yml`, `data/` and `.gitignore`, and make it the default. First checks Docker, compose and that the proxy port is free. On a terminal it asks for the projects folders, `path` or `host` routing, this machine only or your network, and which of the apps found to add; each has a flag: `--projects`, `--routing`, `--bind`, `--port`, `--apps a,b` (or `none`). With `--yes` or without a terminal it asks nothing and adds every app found. Never overwrites an existing `hl.yml`; on one it offers the new apps instead. |
| `hl sync` | Make `hl.yml` follow the `projects` folders. Shows a plan first: new folders with a compose file are added (service and port detected like `hl add`), apps whose folder is gone are removed (stopped if running; their data stays), apps whose pinned service or port left their compose file are re-detected, and folders it can't add are listed with a command that pastes as it is (e.g. `hl add '<folder>' --routing none`). Asks before applying; `--yes` applies without asking, `--dry-run` only shows. |
| `hl add <folder>` | Add an app. Flags: `--name`, `--routing path\|host\|none`, `--prefix`, `--host`, `--service`, `--port`, `--compose a.yml,b.yml`. When several services or ports could be the one to route, it asks on a terminal; without one it names the flag to pass. Prints the URL and any other ports of the service that stay published. Refuses to route a service with a `network_mode` (hint: `--routing none`). |
| `hl set <app> key=value...` | Change an app's settings in `hl.yml`: `routing`, `prefix`, `host`, `port`, `service`, `path`, `compose` and `env_files` (comma-separated), `env.NAME`, `environment.NAME`. Keeps comments; writes only a valid result. `hl up <app>` applies it. |
| `hl unset <app> key...` | Remove an app's settings so their defaults apply again; `env.NAME` removes one variable, `env` all (`environment` likewise). |
| `hl edit` | Open `hl.yml` in `$VISUAL`/`$EDITOR` (default `vi`). You edit a copy in `.hl/edit/`; hl checks it when the editor closes and saves it only if it has no problems, else lists them and offers to reopen the editor. Works on a broken `hl.yml`. |
| `hl remove <app>` | Stop the app and remove it from `hl.yml`. Its data in `data/<app>` stays. If its folder is still inside a projects folder, its name is added to `ignore:` so `hl sync` doesn't add it again (take it out to let sync add it). |
| `hl status` (`ls`) | The proxy's state (and the dashboard's URL when it is on), then every app's STATE (`up 2/2`, `partial 1/2`, `down`, or `other homelab`), HEALTH (`healthy`, `starting: <services>`, `unhealthy: <services>`, or `-` without healthchecks), REACH (below), URL and folder (`~` for your home). Says when `hl sync` has something to add or remove. Exits 1 when Docker can't be reached (after printing what `hl.yml` says). |
| `hl up [app...]` (`start`) | Start apps, the proxy first; builds images that don't exist yet. Before starting the proxy it checks the port is free (naming the program or container that holds it) and that `proxy.subnet` doesn't overlap another network; a running proxy whose config changed is recreated. If the homelab folder moved, an app's volumes are re-pointed at the new `data/` folder (its containers are removed first; data stays). `--wait` waits until every container is running and healthy and the proxy routes each app, and for an app that isn't healthy names its services and shows their last 20 log lines; `--wait-timeout` (default `2m`) is how long it waits for each app. Ends with the `hl status` table. |
| `hl down [app...]` (`stop`) | Stop and remove the apps' containers; with no app, also the proxy. Data stays. Apps another homelab runs are left alone. |
| `hl restart [app...]` | Restart containers without rebuilding, the proxy first (started, or recreated if its config changed), like `up`. |
| `hl rebuild [app...]` | Rebuild images from the apps' current code, then restart them. Takes `--wait` and `--wait-timeout` like `up`. |
| `hl update [app...]` | `git pull --ff-only` in each app's folder, then rebuild. Skips folders that aren't git repos or have uncommitted changes, and says which it skipped and why. Takes `--wait` and `--wait-timeout` like `up`. |
| `hl logs [app] [service...]` | The last 200 log lines of an app (or some of its services); with no app, every app's logs at once, each line prefixed by its app's name. `-n`/`--tail <lines>` changes how many; `-f`/`--follow` keeps following. |
| `hl ps [app]` | Containers of one app, or of the whole homelab. |
| `hl open <app>` | Print the app's URL and open it in the browser (only prints when there's no display, e.g. over ssh). |
| `hl shell <app> [service]` | A shell (`bash`, else `sh`) in a running container; default: the service behind the proxy. hl exits with the shell's own exit status. |
| `hl compose <app> [--] <args...>` | Run any `docker compose` command on the app exactly as hl runs it: project name, folder, compose files plus hl's override, env files and `HL_*`/`env` values. Everything after the app name goes to compose unchanged (hl's own `--home` must come before the app name); input and output are the terminal's and hl exits with compose's status. E.g. `hl compose my-app exec db psql -U postgres`, `hl compose my-app run --rm web ./manage.py migrate`. |
| `hl config <app>` | The app's full compose config as hl runs it: its own files plus hl's override. |
| `hl config check` | Check `hl.yml`: every problem as `file:line:column: key: message - fix`, unknown keys with "did you mean". Exits 1 when there are problems. Also warns about per-app `env` names no compose file of the app uses. |
| `hl config defaults` | Every setting with a default, the value in effect, and where it comes from. |
| `hl path [app]` | The app's folder, or the homelab folder: `cd "$(hl path my-app)"`. |
| `hl proxy up\|down\|logs` | The proxy on its own; `up` applies proxy config changes; `logs` shows its last 200 lines. |
| `hl proxy status` | The proxy's state and health, image, listen address, config files, dashboard and access log; warns when the running proxy is behind `hl.yml`, its image is older than the tested Traefik, or a `proxy.config` file lacks the network constraint. |
| `hl proxy config` | The Traefik static config the proxy runs with. |
| `hl doctor` | Check Docker, compose v2.24+, `hl.yml`, the proxy's Traefik config and that its project and network are this homelab's, that every app's compose config resolves, and that every running routed app answers at its URL (a `!` warning for links that leave the prefix, a problem for no route, bad gateway or timeout). Warns when `proxy.image` is older than the tested Traefik and about unused per-app `env` names. |
| `hl version` (`--version`) | Version, commit, build date, Go version and platform, and whether the build had local changes. `--short` prints only the version. |
| `hl completion bash\|zsh\|fish\|powershell` | Shell completion script; it offers app names and, where a command takes one, the app's services. |

Planned, not built yet: `hl backup` and `hl restore` (until then, [back up by hand](guides/backup.md)).

### REACH: does the URL work?

`hl status` sends one request to each running routed app through the proxy (all at once, 1.5 s
each, redirects not followed) and shows what a browser would get:

| REACH | Meaning |
| --- | --- |
| `ok <code>` | The app answered (any status but the ones below, e.g. `ok 200`, `ok 302`, `ok 401`). |
| `links leave /<prefix>` | Path routing: the app answered, but redirects or links to a path outside its prefix (`/login`, `/style.css`), so the page breaks. Give the app its base path, or use host routing. |
| `starting` | Its healthcheck hasn't passed yet; Traefik routes a container only once it is healthy. |
| `no route` | The proxy has no route for it (Traefik's own 404). |
| `bad gateway` | The proxy reached no app on the routed port (502/503/504): check `port` and `service`. |
| `timeout`, `error` | No answer within 1.5 s, or the request failed. |
| `-` | Not routed, not running, or the proxy isn't running. |

Each problem gets one line under the table with what to do.

## Errors and exit codes

An error is one `error:` line saying what failed, usually followed by a `hint:` line saying what
to do. When a docker command fails, hl reads its output to explain the common causes: the
daemon isn't running, your user may not use Docker, the port is taken, compose is too old, the
subnet overlaps another network, an image can't be pulled, the disk is full. Warnings
(`warning: ...`) don't stop the command. All of these go to stderr.

| Exit code | Meaning |
| --- | --- |
| `0` | Success. |
| `1` | A command failed: one of hl's own checks (including problems in `hl.yml`), or a docker or git command. |
| `2` | Usage: an unknown command, a wrong argument or flag. |
| `128 + signal` | Interrupted; `130` for Ctrl-C. |
| the command's | `hl shell` and `hl compose` exit with the status of the command they ran. |

**Ctrl-C** while docker runs: hl lets the docker command stop by itself (a Ctrl-C on the terminal
reaches it too; other signals are passed on), starts nothing more, and exits. A second Ctrl-C
stops it at once. docker compose never waits for input from hl's commands (its stdin is
`/dev/null`), except in `hl shell` and `hl compose`.

## Data

Every named volume an app declares is stored as a plain folder, `data/<app>/<volume>`, created
by hl. Volumes the app marks `external`, or gives a non-local `driver` or `driver_opts`, are left
as the app defines them. Bind mounts in the app's compose file (`./uploads:/uploads`) stay where
the app puts them, inside its own folder.

- **Back up:** stop the apps (`hl down`), copy the homelab folder, start them again (`hl up`).
  Copy with ownership kept (`sudo rsync -a` or `sudo tar -cpzf`), since containers often own
  their files. For databases, a dump made with the database's own tool is the safer backup.
- **Restore or move:** put the folder in place, then `hl up`. If the path changed, hl re-points
  the apps' Docker volumes at the new folder and says so. Stop the apps (`hl down`) before moving
  the folder.
- **Remove an app:** `hl remove <app>` keeps `data/<app>`; delete it yourself when you're sure.

Guide: [back up the homelab](guides/backup.md).

## Built-in values

Fixed today and not `hl.yml` settings (some have a command-line flag); `hl config defaults`
lists them too.

| Value | Used for |
| --- | --- |
| `hl-` | compose project name prefix: `hl-<app>`, `hl-proxy`; with `name`, `hl-<name>-<app>`, `hl-<name>-proxy` |
| `.hl/` | generated files: `.hl/<app>/override.yml`, `.hl/<app>/ports.yml`, `.hl/proxy/compose.yml`, `.hl/proxy/traefik.yml`, and the lock `.hl/lock` |
| `data/` | app data in the homelab: `data/<app>/<volume>` |
| `web` | the Traefik entrypoint name (container port 80) |
| `traefik` on `:8080` | Traefik's entrypoint for `/ping` (the proxy's healthcheck); not published |
| `traefik.<domain>` | the dashboard's host name, when `proxy.dashboard` is on |
| healthcheck every 10s, timeout 5s, 3 retries, start period 5s | the proxy container's healthcheck |
| `unless-stopped` | the proxy container's restart policy |
| `200` | lines shown by `hl logs` (change with `--tail`) and `hl proxy logs` |
| `2m` | how long `--wait` waits for each app (change with `--wait-timeout`) |
| `20` | log lines `--wait` shows for each service that didn't become healthy |
| `1.5s` | how long the REACH check waits for each app |
| `8080` | the proxy port `hl init` offers when the default one is in use |
| `code`, `projects`, `src` | projects folders `hl init` suggests, under your home folder, when they exist |
| `.hlignore` | a folder holding a file with this name is never picked up as an app |
| `frontend`, `web`, `app`, `nginx`, `proxy`, `ui` | service names `hl add` prefers when several publish ports |
| `<config dir>/hl/home` | where `hl init` records the default homelab (`~/.config` on Linux, `~/Library/Application Support` on macOS) |
