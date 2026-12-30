# Status

Where hl stands and what is left. Read this before starting new work. Update it when something
here changes (a release, a pending item done, a question answered). Last reviewed 2026-12-30. The v1 task list is
[product-plan.md](product-plan.md).

## Current state

- Every command in the README is implemented. hl runs the maintainer's homelab (path
  routing, fixed proxy subnet, shared `TZ`), which is how it is tested end to end.
- **CLI first** (2026-10-27): the goal is that a user never has to open `hl.yml`. `hl set`
  cover every app key, every `proxy.*` key (`hl set proxy port=8080`) and the shared env
  (`hl set env.TZ=UTC`), the homelab's own settings (`hl set projects+=~/src`,
  `name` - refused while anything runs); `hl status [app|proxy]` reads it back; `hl edit` was cut
  (round 3 of the review): a file broken by hand gets its problem lines and a hint to fix them
  in any editor. Error hints name
  the `hl set` command instead of the `hl.yml` key. Left on purpose: the "edit
  hl.yml, not this file" header of generated files (changing it would change the static
  config's hash and recreate every running proxy once). `hl add`'s base-path note, `hl init`
  with no `projects` and init's notes name `hl set` too.
- **Minimal surface** (2026-10-27): every command, flag and `hl.yml` key has to earn its
  place. Done so far: the proxy is a pseudo-app (`hl up|down|logs|status proxy`)
  instead of the `hl proxy` group; `hl config`, `hl ps`, `hl path` and `--wait-all` are gone
  (`hl status <app> --compose`, `hl.yml` itself, `hl status`); `hl update` is `hl up --pull`;
  `hl projects`/`hl ignore`/`hl strip-prefix` are `hl set key+=`/`-=`, and `hl set` also takes
  `name` (`scan_depth` was cut in review round 4: projects folders are scanned one level deep); `hl add` takes `key=value` settings like `hl set` instead of flags;
  `hl remove` ignores an app's folder so `hl init` doesn't re-add it; the proxy keys are down to
  `bind port routing domain subnet image debug` (`network` and `project` follow `name`), the app keys to `path service port routing host compose env` (`prefix` cut in review round 4: the URL path is `/<app>`); `hl logs` of a stopped app says so; no command aliases
  (`start`, `stop`, `ls`) or `--version`/`version --short`; `hl init` takes only `--projects`,
  `--strip-prefix` and `--yes` (the proxy is `hl set proxy ...` afterwards); no `--no-env` on
  init (`hl set <app> env=`); no `hl init --dry-run` (answering n, or no terminal, only shows the plan).
- **Correctness fixes from the 2026-10-27 review**: `hl up` rebuilds images whose build args
  changed (`generated/<app>/builds.json`); `hl up proxy` refuses a busy new port instead of taking
  the running proxy down; `compose+=` keeps the compose file hl found; `hl set <app> name=<new>`
  renames an app with its data; `hl set proxy port=` says to `hl up` the apps too; `hl add`
  warns about a non-web service, and init/sync's base-path note is one line like add's;
  `hl set` mistakes exit 2 and name the right scope, bad paths and services are
  refused; `hl up --pull` rebuilds a folder it can't pull;
  `hl logs` hints and service checks; `~/` paths and unpadded rows in `status`/`show`; init's
  plan says when the default homelab changes.
- **Config, sync and init fixes from review round 3** (2026-10-27): hl.yml keeps its blank
  lines on every edit; `hl set <app> path=` is relative to the current folder; `hl init` on an
  existing homelab writes only what its plan lists (no auto-detected `projects`, no `.gitignore`)
  and says `existing homelab <dir>`; a new homelab skips other homelabs' proxy ports even when
  stopped; `hl init` follows a moved/renamed app folder (`~ moved`, rule in
  [requirements.md](requirements.md)) and has no `--dry-run`; `hl set` value errors name the key
  with the fix as hint and exit 2; `env.FOO` without a value and `hl add` of a
  file or a folder without compose file give specific hints.
- **Fixes from review round 4** (2026-10-27): a bare `hl up` applies the proxy's changed
  settings (then starts every app), so apply hints say `hl up` wherever that is enough; `hl doctor`
  warns when the running proxy is behind hl.yml; an unknown app name exits 2 for every command;
  `hl up --pull` prints one `==> <app>` header per app; `--wait-timeout` is gone (`--wait`
  waits a fixed 2 minutes per app). The README keeps a short "Changing settings" and "Routing";
  the detail is in docs/reference.md ("How `hl set` works", "Routing").
- **Config, sync and init fixes from review round 4** (2026-10-27): hl.yml edits never add
  blank lines (set then unset gives the file back byte for byte); `hl init` recognises a moved
  app whose `${HL_DATA}` env (`BACKUP_LOCATION`, `DATA_LOCATION`) puts folders in its data
  folder; `hl set key=` removes any key the file has at that scope, setting or not; `hl init` with
  nothing to change exits 0 without a terminal, and avoids port 80 when another homelab's
  proxy port can't be read; the app key `prefix` and `scan_depth` are cut (removed keys).
- **Backups** (2026-11-23): `hl backup [app...]`, `hl restore <app>` (lists them) and
  `hl restore <app> <backup|latest> [--yes]` drive apps that follow the
  [backup contract](backup-contract.md) v1, read from their compose labels. Tested against the
  fake `docker` and once by hand with a throwaway app; open question 19 is about the contract.
  Cycle 2 (2026-12-04): the contract has an optional `user_rows` manifest key, scheduled runs
  skip an app with no user data, `BACKUP_KEEP_HOURS`; `hl restore <app> latest` refuses an empty latest when an older archive
  has data (exit 2), reading the manifest from the archive on the host.
- **A folder per app** (2026-12-30): `apps/<app>/{.env,backups,data,generated}`, `hl set <app> --secret`,
  `HL_BACKUPS`, hl.yml version 2, and the move from `data/<app>` in `hl init`. Tried with real Docker on
  Linux, a folder of another uid included. A file an app mounts or uses as a build secret
  (`./.env:/app/.env`) is still the app's own: only `env_file` and interpolation use the homelab's.
- **Backup rotation** (2026-12-30): hl deletes old archives itself (`keep_backups`, 3 by default,
  per app too): after `hl backup` and `hl restore`, and from the `hl_backup-rotation` container for
  scheduled backups (`internal/rotation`). Apps get `BACKUP_KEEP_LAST=1000000`, so they delete
  nothing. Tested with a real Docker on Linux by hand; on macOS, whether file locks are shared between
  the host and containers is untested (at worst an archive picked for a restore is deleted before
  the restore starts, which then fails with nothing changed). An hl whose rotation source changed
  builds a new image (about 5 MB) and leaves the old one for `docker image prune -a`.
  `hl restore <app> latest` names a safety backup when that is the only one with data.
- **Backups pushed to git** (2026-12-30): `hl backup` commits the archives and pushes them when the
  homelab is a git repository with an upstream (`push_backups`, on by default). Tested with real git
  against a local bare repository.
- **Off-machine backups** (2026-12-04): `BACKUP_LOCATION` is the one setting for where backups
  go. hl no longer writes it into an app's env; it gives `${HL_DATA}/backups` as a default
  (`hl default` in `hl status <app>`) unless the shared env, the app's env or its `.env` sets it, so
  `hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'` moves every app's backups to a drive or a
  synced folder. hl creates that folder (only the last one outside `data/`, and warns for an
  unmounted drive); `hl backup` with no app skips stopped apps. No copy step, no new command.
  Homelabs set up before this keep a per-app `BACKUP_LOCATION: ${HL_DATA}/backups`, which wins
  over a homelab-wide value until removed (`hl set <app> env.BACKUP_LOCATION=`); `hl set` of the
  homelab-wide value, `hl status` and `hl doctor` name those apps (cycle 2). A homelab-wide value
  makes folders only for apps with the contract or their own value (cycle 2: it used to make one,
  or warn, for every app). `hl doctor` notes a folder outside `data/` on the same device.
  Cycle 2 also: the override mounts `/backups` with `create_host_path: false` (an unmounted drive
  stops the backup container instead of a root-owned folder appearing), a backup folder that
  isn't a writable folder of the user's is reported (`hl up` warns, `hl status` `failing !`,
  `hl doctor` fails), and `hl doctor` fails a restarting or unhealthy backup service.
- **Backup age** (2026-12-04): `hl status` has a BACKUP column and a line when every app's
  backups are only on this disk; `hl doctor` warns about stale or missing backups and the same
  line. Fixed 24h threshold, no notifications. The age is the newest archive's by the time in its
  name, taken from its manifest's `created` when it has one (2026-12-30; it was the file's time,
  which a git clone or a copy resets).
- **Twelve commands** (2026-12-04, the user's direction: "too many commands"; `update` is the
  thirteenth since 2026-12-30): `init`, `add`,
  `remove`, `up`, `down`, `status`, `logs`, `shell`, `set`, `backup`, `restore`, `doctor`.
  `rebuild` is `hl up --build`/`--pull`, `restart` is `hl down <app> && hl up <app>`, `show` is
  `hl status <app|proxy>` (`hl status --settings` was cut too, 2026-12-04 cycle 2: the homelab's own settings are in `hl.yml`), `unset` is `hl set key=`, `sync`
  is `hl init` on an existing homelab, `version` is `hl --version`, `open` is gone (status prints
  the URLs), `hl backup --list` is `hl restore <app>`, `hl backup --tag` is gone. A removed
  command prints what replaced it and exits 2. `hl init` no longer replaces a recorded default
  homelab when reached through `--home`/`$HL_HOME`.
- **No release yet.** There are no tags and no GitHub releases; everything in CHANGELOG.md is under
  `Unreleased`, ready to become 0.1.0. Until the first tag is pushed and published, the README's
  release badge and the "download from Releases" route don't work; install with `go install
  github.com/DeM-Conve/project__hl/cmd/hl@latest` (it reports a pseudo-version such as
  `v0.0.0-20261016...`).
- **Release tooling is ready**: `goreleaser check` and a snapshot build pass (linux/darwin x
  amd64/arm64, `checksums.txt`, an SPDX SBOM per archive via syft). Steps: [RELEASING.md](../RELEASING.md).
- Docs: README is the user guide (CLI-first) and docs/reference.md the settings reference; guides in `docs/guides/`; example apps in
  `examples/`; CODE_OF_CONDUCT, SECURITY, issue and PR templates in place. Since 2026-10-27 the
  guides, examples, CONTRIBUTING and SECURITY give `hl set` commands, never hl.yml
  snippets to paste (the only YAML left is an app's own compose file and the reference's "The
  hl.yml file" overview).
- No CI, on purpose (see [requirements.md](requirements.md)); `go run ./scripts/check` runs gofmt,
  go vet, staticcheck, golangci-lint, `go test -race` and the cross builds, all locally.
- Tests cover every package. `internal/cli` runs every command against a fake `docker` and `git`
  (the test binary itself, linked under those names on an otherwise empty PATH) in a fresh home
  folder with spaces in its path, including two homelabs side by side, error paths and Ctrl-C
  (about 82% of its statements; 83% overall). A real Docker is still only exercised by hand.

## Pending

Before tagging v0.1.0:

- Feature branches for 0.1.0 are merged; README, CONTRIBUTING and the CHANGELOG's `Unreleased`
  match the code (no `<!-- slot ... -->` markers left). Re-check them if anything else merges.
- Cut the release: [RELEASING.md](../RELEASING.md) (maintainer only; needs goreleaser v2 and
  syft installed).

After v0.1.0:

- Homebrew tap: create `DeM-Conve/homebrew-tap` and a token, then turn on the commented
  `homebrew_casks` block in `.goreleaser.yaml` (RELEASING.md, "Homebrew tap").
- Two homelabs on one Docker: handled (2026-10-23) - a clash is refused with the fix, and a
  top-level `name:` gives a homelab its own project and network names. Two users on one machine
  share one Docker daemon, so the same applies to them.

## Open questions

Nothing below has been decided; ask the maintainer rather than picking an answer.

1. **Version of the first release**: `v0.1.0` (as the README, CHANGELOG, and RELEASING.md
   examples use) or something else?
2. ~~Commit message style~~ - decided: Conventional Commits (CONTRIBUTING.md), matching the
   maintainer's other repos.
3. ~~HTTPS~~ - decided: out of scope for v0.1; documented as putting hl behind your own TLS proxy
   ([guide](guides/behind-https.md)). Built-in HTTPS is P2 in the product plan.
4. ~~Dashboard exposure~~ - decided 2026-10-23, then superseded 2026-10-27: the dashboard is
   gone altogether, with `proxy.config`, `proxy.dynamic` and the log keys (`proxy.debug`
   replaces those) ([requirements.md](requirements.md)).
5. ~~restart and the proxy~~ - decided 2026-10-23 (same): `restart` started the proxy first,
   like `up`; `restart` and `rebuild` were removed on 2026-12-04 (`hl up --build`).
6. ~~Windows~~ - decided 2026-10-23 (same): not supported; hl says so and suggests WSL 2.
7. ~~CLI tests~~ - done 2026-10-23: `internal/cli` is tested with a fake `docker` on PATH.
8. **Opting out of the host's `TZ`** (2026-10-27): apps now get the host's time zone unless
   something sets `TZ`. To keep an image's own default instead, a user can only set an explicit
   zone (`hl set env.TZ=UTC`). Is a way to say "no `TZ` at all" wanted (e.g. an empty
   `env.TZ`, which `hl set` refuses today), or is an explicit zone enough?
9. ~~`hl init` without a terminal and without `--yes`~~ - decided 2026-10-27: init requires
   `--yes` without a terminal, like `hl init` (`echo n | hl init ...` used to write hl.yml).
10. **Auto-mapped env vs. the app's own `.env`**: a mapped value (say `DATA_LOCATION:
   ${HL_DATA}`) is in `apps.<app>.env`, which wins over the app's `.env`. Should the mapping
   leave out variables the app's `.env` already sets?
11. **Env for apps already in `hl.yml`**: add, init and sync map env only for apps they add;
    `hl init` doesn't offer the mapping for apps added earlier. Should it (as an `~ update`)?
12. ~~`scan_depth` from the command line~~ - done 2026-10-27, then `scan_depth` was cut (review
    round 4): projects folders are scanned one level deep; the lists are `hl set projects+=...`
    and the like.
13. **Picking apps in `hl init`**: `hl init` used to offer the apps found as a checklist, then
    took `--apps a,b`; since 2026-10-27 it adds every web app it finds and `hl remove <app>`
    (which also ignores the folder for `hl init`) drops one afterwards. Is that enough, or is a
    way to pick before writing wanted back?
14. ~~`hl up --pull` and a folder with uncommitted changes~~ - decided 2026-10-27 (review
    fixes): such an app, and one whose folder isn't a git repo, is rebuilt from its local code with
    only the pull skipped ([requirements.md](requirements.md)).
15. **Shared prefix and clash names on an existing homelab** (2026-10-27): `hl init` strips a
    shared folder-name prefix and picks a `name`/free port only for a new homelab. Re-running it
    on an existing `hl.yml` without `strip_prefix` (or one clashing with another homelab) changes
    nothing and leaves that to `hl set`/`hl doctor`. Should it offer them there too (renaming
    apps or projects that may already run)?
16. ~~Keep `schema/hl.schema.json`?~~ - decided 2026-10-27 (review round 3): deleted with its
    tests, together with `hl edit`; it only served editing hl.yml by hand
    ([requirements.md](requirements.md)).
17. **`--wait` and an app whose root is a plain 404** (2026-10-27): `--wait` tells "route not
    loaded yet" from Traefik's own body `404 page not found`. An app that answers its root URL
    with exactly that body (Go's default `http.NotFound`) waits until the timeout (2 minutes)
    and fails. Rare for a web app's root; if it bites, the alternative is a response header the
    override adds to each app's route (which recreates every app's containers once).
18. ~~`latest` in the backup contract~~ - decided 2026-11-23: the newest archive whose tag isn't
    `pre-restore` (undoing a restore is an explicit choice, by name); in the contract (§2, §5).
19. **Label names** (2026-11-23): `backup.contract` and `backup.stop` are not namespaced
    (labels conventionally use reverse-DNS, e.g. `org.example.backup.contract`). A clash with
    another tool's labels is unlikely but possible. Kept as they are for v1 (2026-11-23); still
    open for a later version.
20. ~~Restoring a stopped app~~ - decided 2026-11-23: no change, `hl restore` needs the app
    running (the database must be up during a restore).
21. ~~Exit codes~~ - decided 2026-11-23: `hl restore` passes the contract's codes through: 3
    verify failed (nothing changed), 4 rolled back ([reference.md](reference.md)).
22. ~~Pre-contract files and retention~~ - decided 2026-12-30: hl's rotation neither counts nor
    deletes anything but contract archives.
