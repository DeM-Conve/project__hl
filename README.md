# hl

**Every Docker Compose project on your machine at a stable URL, behind one proxy, with its
data in one folder and its compose file left exactly as it is.**

[![release](https://img.shields.io/github/v/release/DeM-Conve/project__hl?sort=semver)](https://github.com/DeM-Conve/project__hl/releases/latest)
[![go](https://img.shields.io/github/go-mod/go-version/DeM-Conve/project__hl)](go.mod)
[![platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS-blue)](#install)
[![license](https://img.shields.io/github/license/DeM-Conve/project__hl)](LICENSE)

You have a few projects, each with its own `compose.yml`, and each wants port 80 or 8080. hl
gives you:

- **A stable URL per project**: `http://localhost/<app>/` (or `http://<app>.localhost`), behind
  one [Traefik](https://traefik.io) proxy. No port juggling, no two apps fighting over `:8080`.
- **Proof that the URL works**: `hl status` asks each app through the proxy and tells you when a
  page answers, when it has no route, and when its links break under its path, with the fix.
- **One data folder**: every named volume becomes a plain folder, `data/<app>/<volume>`. Backing
  up is copying one folder; removing an app never deletes its data.
- **Compose files untouched**: hl layers a generated override on top at run time. Each project
  still runs with plain `docker compose up`, for you and for everyone else.
- **One small CLI**: one config file (`hl.yml`), no daemon, no database, no web UI.

```console
$ hl init ~/homelab --projects ~/code --yes
added blog
added tracker
$ hl up --wait
$ hl status
proxy running  127.0.0.1:80  home ~/homelab

APP      STATE   HEALTH   REACH   URL                        FOLDER
blog     up 2/2  healthy  ok 200  http://localhost/blog/     ~/code/blog
tracker  up 2/2  -        ok 200  http://localhost/tracker/  ~/code/tracker
```

(Shortened: `init` and `up` print more, including docker compose's own output.)

## Quickstart

Needs Linux or macOS (on Windows, use WSL 2) and Docker with the compose plugin v2.24 or newer.
The two apps in [examples/](examples/) are enough to try it.

```sh
curl -fsSL https://raw.githubusercontent.com/DeM-Conve/project__hl/main/install.sh | sh
hl doctor                                    # checks Docker and compose
hl init ~/homelab --projects ~/code          # asks a few questions, finds your apps
hl up --wait                                 # the proxy, then every app; waits until each URL routes
hl status                                    # STATE, HEALTH, REACH and the URL of each app
hl open my-app
```

`hl init` without `--projects` asks where your projects are; `hl add ~/code/my-app` adds one
folder at a time. Later, when a project folder appears or is deleted, `hl sync` brings `hl.yml`
up to date (it shows the plan and asks first).

### When a page loads but looks broken

By default each app lives under a path, `http://localhost/<app>/`. An app that builds its links
as `/style.css` or redirects to `/login` breaks there, and `hl status` says so. With
`examples/base-path-app`:

```console
$ hl status
APP            STATE   HEALTH  REACH                       URL                              FOLDER
base-path-app  up 1/1  -       links leave /base-path-app  http://localhost/base-path-app/  ~/code/base-path-app
static-site    up 1/1  -       ok 200                      http://localhost/static-site/    ~/code/static-site
base-path-app: it links to /style.css, outside /base-path-app, so the page breaks: set the app's base path to /base-path-app (...), or `hl set base-path-app routing=host`
```

Two ways to fix it, neither touching the app's files:

```sh
# 1. give the app its base path (most apps have a setting: BASE_PATH, ROOT_URL, ...)
hl set base-path-app 'environment.BASE_PATH=${HL_PREFIX}'
# 2. or serve it on its own host name instead: http://base-path-app.localhost/
hl set base-path-app routing=host

hl up base-path-app            # apply; hl status now shows ok 200
```

`environment` sets the variable in the app's container through hl's override; `${HL_PREFIX}`
(`/base-path-app`) and `${HL_URL}` (`http://localhost/base-path-app`) are filled in for each app.
In `hl.yml` the first fix reads:

```yaml
apps:
  base-path-app:
    path: ~/code/base-path-app
    environment:
      BASE_PATH: ${HL_PREFIX}
```

Why path routing is the default: Google sign-in, for example, accepts plain-`http` redirect URIs
only on exactly `localhost`, not `<app>.localhost`, and a path URL also works from another device
by IP without DNS. Pick host routing for the whole homelab with `hl init --routing host`
(or `proxy.routing: host`). More in [the reference](docs/reference.md#routing) and the
[base-path guide](docs/guides/base-path-app.md).

## Everyday commands

| Command | What it does |
| --- | --- |
| `hl status` | Every app's state, health, REACH and URL |
| `hl up [app...]` / `hl down [app...]` | Start (the proxy first) or stop; data stays |
| `hl logs [app]` | Logs of one app, or of every app, each line prefixed |
| `hl compose <app> exec web sh` | Any `docker compose` command, with hl's project name, files and env |
| `hl add <folder>` / `hl remove <app>` | Add or remove an app (`remove` keeps its data) |
| `hl sync` | Follow your projects folders: add new projects, remove deleted ones |
| `hl set <app> key=value` | Change an app's settings in `hl.yml` (comments kept, checked first) |
| `hl rebuild` / `hl update` | Rebuild from the current code / `git pull --ff-only`, then rebuild |
| `hl doctor` | Check Docker, `hl.yml`, the proxy, and that every app answers |

All commands, flags and `hl.yml` settings: **[docs/reference.md](docs/reference.md)**.

## How it compares

Each of these is good at what it is for. hl's corner: projects you already have, each with its
own compose file that you don't want to edit, on one Linux or macOS machine.

| Instead of hl | What you get | What it costs, compared with hl |
| --- | --- | --- |
| Plain `docker compose`, a different port per project | Nothing to install | You remember which port is which, clashes when two pick `8080`, data spread over Docker volumes |
| Traefik or [caddy-docker-proxy](https://github.com/lucaslorentz/caddy-docker-proxy) labels by hand | Full control; Caddy adds HTTPS | Labels in every compose file (edited, or a hand-kept override per project); volumes stay Docker volumes |
| [OrbStack](https://docs.orbstack.dev/docker/domains) (macOS) | Automatic `<service>.<project>.orb.local` names and HTTPS, zero config | macOS only; names per container and service, volumes stay Docker volumes. On a Mac with OrbStack you may not need hl's routing |
| [portless](https://github.com/vercel-labs/portless) and similar dev-server tools | `https://<name>.localhost` for a dev server, by wrapping its command | Built around wrapping a dev-server command (Node.js tool); hl's unit is a compose project and its data |
| [Dockge](https://github.com/louislam/dockge), [Portainer](https://www.portainer.io) | A web UI for stacks and containers | No routing to stable URLs; Dockge wants stacks in its own folder |
| [Dokku](https://dokku.com), [Coolify](https://coolify.io) | Push-to-deploy PaaS with domains and TLS | A server platform, more than one machine's projects need |

What hl doesn't do: HTTPS of its own (put it [behind your own HTTPS proxy](docs/guides/behind-https.md)),
authentication, a web UI, several machines, or automatic names without an `hl add`/`hl sync` step.

## Install

hl runs on **Linux and macOS** (amd64 and arm64) and needs Docker with the **compose plugin
v2.24+**. On Windows hl only prints an error saying so; run it inside WSL 2 with Docker there.

**Install script** (downloads the release for your OS and CPU, verifies it against the release's
`checksums.txt`, installs to `~/.local/bin`, or `/usr/local/bin` as root):

```sh
curl -fsSL https://raw.githubusercontent.com/DeM-Conve/project__hl/main/install.sh | sh
```

Pick a version or folder with `--version` and `--dir` (or `HL_VERSION`, `HL_INSTALL_DIR`); sudo
is used only if the folder isn't writable:

```sh
curl -fsSL https://raw.githubusercontent.com/DeM-Conve/project__hl/main/install.sh | sh -s -- --version v0.1.0 --dir /usr/local/bin
```

**With Go** (1.21+): `go install github.com/DeM-Conve/project__hl/cmd/hl@latest`

**By hand:** download the archive for your platform from
[Releases](https://github.com/DeM-Conve/project__hl/releases), check it, and put `hl` on your PATH:

```sh
sha256sum -c --ignore-missing checksums.txt     # macOS: shasum -a 256 -c --ignore-missing checksums.txt
tar -xzf hl_*_linux_amd64.tar.gz hl && install -m 0755 hl ~/.local/bin/hl
```

Each release also carries an SPDX SBOM per archive (`*.sbom.json`). **Homebrew:** planned.

Shell completion (app and service names): `source <(hl completion bash)` (also `zsh`, `fish`).

## How it works

- **The homelab folder** holds `hl.yml` (the proxy and the apps), `data/` (every app's data) and
  `.hl/` (generated files, safe to delete). Keep `hl.yml` in git if you like; `hl init` writes a
  `.gitignore` for the rest.
- **An app** is any folder with a compose file. `hl add` pins the service that publishes a port,
  and its port, in `hl.yml`. The proxy forwards to it; that port is no longer published on the
  host, the service's other ports stay published.
- **Nothing in the app is edited.** On every command hl writes `.hl/<app>/override.yml` and
  passes it to `docker compose` after the app's own files (`hl config <app>` shows the result).
  hl never parses compose files: it reads compose's own resolved model.
- **Several homelabs on one Docker**: give each a `name:` and its own `proxy.port`; each proxy
  routes only its own apps, even when two homelabs use the same app names.
- **No daemon**: the containers run under Docker as usual after hl exits.

## Security

- The proxy listens on `127.0.0.1` unless you set `proxy.bind`. Binding to `0.0.0.0` exposes
  every app to your network, with no authentication added by hl; see
  [reach your apps from your phone](docs/guides/lan-access.md).
- Other ports a routed service publishes stay published, on `proxy.bind` unless its compose file
  names an address.
- The Traefik dashboard is off by default, and refused on a non-loopback bind unless you also set
  `proxy.dashboard_public: true`.
- The proxy mounts the Docker socket read-only to discover apps; hl runs with your user's Docker
  rights.
- `environment` values are written to `.hl/<app>/override.yml` (mode 0600); keep secrets in the
  app's own `.env`.
- HTTP only: hl has no TLS. Put it [behind your own HTTPS proxy](docs/guides/behind-https.md) if
  you reach it over an untrusted network.

Report vulnerabilities privately: [SECURITY.md](SECURITY.md).

## Troubleshooting

Start with `hl doctor`: it checks Docker, compose, `hl.yml`, the proxy and every app's URL.

- **`no homelab found`**: run `hl init <folder>`, `cd` into a homelab folder, or set `HL_HOME` /
  `--home`.
- **`port 80 on 127.0.0.1 is already in use by ...`**: something else listens there (hl names it
  when it can). Stop it, or set `proxy.port: 8080`.
- **REACH says `links leave /<app>`**: see [When a page loads but looks broken](#when-a-page-loads-but-looks-broken).
- **REACH says `no route` or `bad gateway`**: `hl up <app>` applies `hl.yml`; check
  `apps.<app>.port` and `service`; `hl logs <app>` if the container keeps restarting.
- **`hl set <app> env.X` has no effect**: `env` only fills in variables the app's compose file
  uses (hl warns when none does). Use `environment.X` to set it in the container.
- **`Docker project hl-... belongs to another homelab`**: another homelab folder runs an app or
  proxy under the same name. Give one of them a `name:`, or stop the other one.
- **compose errors about `!reset`**: your compose plugin is older than v2.24.
- **Permission denied in `data/`**: containers often own their data folders; use `sudo` to read or
  copy them, or the image's `PUID`/`PGID` settings if it has them.
- **Can I still run an app without hl?** Yes, `docker compose up` in its folder works as before;
  just don't run both at once (same ports, and hl's copy keeps its data in `data/`).

More in [the reference](docs/reference.md) (errors, exit codes, data and backups).

## Guides

- [Add an app that needs a base path](docs/guides/base-path-app.md)
- [Move an existing compose app into hl](docs/guides/migrate-compose-app.md)
- [Reach your apps from your phone](docs/guides/lan-access.md)
- [Back up the homelab](docs/guides/backup.md)
- [Put hl behind HTTPS](docs/guides/behind-https.md)

## Uninstall

`hl down` stops every app and the proxy. Then delete the binary (`rm "$(command -v hl)"`) and
hl's note of the default homelab (`~/.config/hl`; macOS: `~/Library/Application Support/hl`).
Your homelab folder, with `hl.yml` and every app's data, stays until you delete it; app folders
were never changed.

## Contributing

Bug reports, fixes and small features are welcome: [CONTRIBUTING.md](CONTRIBUTING.md) (build,
tests, the real-Docker `scripts/e2e.sh`, Conventional Commits) and the
[Code of Conduct](CODE_OF_CONDUCT.md). What's planned: [docs/product-plan.md](docs/product-plan.md).

## License

[MIT](LICENSE)
