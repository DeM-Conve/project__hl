// Package defaults is the one place for every value hl uses when hl.yml, a
// flag or the environment doesn't say otherwise. Code reads these names
// instead of repeating literals, so a default changes in exactly one place.
//
// Values a user can override say where (hl.yml key, flag or env var); the
// others are names hl owns (generated files, labels) and are listed here so
// they are not scattered either.
package defaults

import "time"

// hl.yml: proxy.*
const (
	// Bind is proxy.bind: listen on this machine only.
	Bind = "127.0.0.1"
	// Port is proxy.port: the host port the proxy listens on.
	Port = 80
	// Domain is proxy.domain: path routing serves <domain>/<app>/, host routing <app>.<domain>.
	Domain = "localhost"
	// Routing is proxy.routing, the routing of apps that don't set their own.
	Routing = "path"
)

// Names hl gives Docker objects.
const (
	// Prefix starts every compose project hl runs: hl-<app>, or hl-<name>-<app>
	// for a homelab with a `name`.
	Prefix = "hl-"
	// ProxyProjectSuffix and NetworkSuffix end the default proxy project and
	// network of a named homelab: hl-<name>-proxy.
	ProxyProjectSuffix = "proxy"
	NetworkSuffix      = "proxy"
	// OverrideProxyNetworkKey is the key the proxy network has inside each
	// generated app override, mapped to the real network name; unlikely to
	// clash with a network of the app's own.
	OverrideProxyNetworkKey = "hl-proxy"
	// TraefikLabel prefixes the Traefik labels hl writes.
	TraefikLabel = "traefik"
	// Labels docker compose sets on every container; hl reads them to find
	// its projects and which homelab owns them.
	ComposeProjectLabel     = "com.docker.compose.project"
	ComposeVolumeLabel      = "com.docker.compose.volume"
	ComposeConfigFilesLabel = "com.docker.compose.project.config_files"
	ComposeServiceLabel     = "com.docker.compose.service"
	ComposeWorkingDirLabel  = "com.docker.compose.project.working_dir"
	ComposeConfigHashLabel  = "com.docker.compose.config-hash"
)

// The proxy (folded in from the proxy-file work). Settings in hl.yml
// (proxy.*) override the ones marked "hl.yml:".
const (
	// TestedTraefikVersion is the Traefik release hl is tested with; `hl doctor`
	// warns when proxy.image is older. v3.6.1+ is needed for Docker Engine 29's API.
	TestedTraefikVersion = "3.6.25"
	// DefaultProxyImage - hl.yml: proxy.image.
	DefaultProxyImage = "traefik:v" + TestedTraefikVersion
	// DefaultProxyProject is the proxy's compose project (not a setting).
	// A homelab with a `name` uses hl-<name>-proxy instead.
	DefaultProxyProject = "hl-proxy"
	// DefaultProxyNetwork is the network the proxy shares with apps (not a setting).
	// A homelab with a `name` uses hl-<name>-proxy instead.
	DefaultProxyNetwork = "hl-proxy"
	// ProxyLogLevel is Traefik's log level (its own default); DebugProxyLogLevel is the one
	// proxy.debug turns on, together with the access log.
	ProxyLogLevel      = "ERROR"
	DebugProxyLogLevel = "INFO"

	// TraefikNetworkLabel is on every routed app; the proxy routes only containers that have
	// it with its own network.
	TraefikNetworkLabel = "traefik.docker.network"
	// ProxyStateDir is the proxy's folder under the homelab's generated folder.
	ProxyStateDir = "proxy"
	// ProxyComposeFile and TraefikStaticFile are the files hl writes there.
	ProxyComposeFile  = "compose.yml"
	TraefikStaticFile = "traefik.yml"

	// ProxyService is the proxy's compose service; ProxyNetworkKey its network's key in that file.
	ProxyService    = "traefik"
	ProxyNetworkKey = "proxy"
	// ProxyRestart is the proxy container's restart policy.
	ProxyRestart = "unless-stopped"
	// ProxyContainerPort is the port the web entrypoint listens on inside the
	// container; proxy.bind:proxy.port is published to it.
	ProxyContainerPort = 80
	// EntryPointWeb is the entrypoint every app's router uses.
	EntryPointWeb = "web"
	// EntryPointPing and PingPort serve /ping for the healthcheck, inside the
	// container only (Traefik's own default names).
	EntryPointPing = "traefik"
	PingPort       = 8080

	// Paths inside the proxy container.
	DockerSocket      = "/var/run/docker.sock"
	TraefikStaticPath = "/etc/traefik/traefik.yml" // Traefik reads it without flags

	// Healthcheck of the proxy container (traefik healthcheck --ping).
	ProxyHealthInterval    = "10s"
	ProxyHealthTimeout     = "5s"
	ProxyHealthRetries     = 3
	ProxyHealthStartPeriod = "5s"

	// AccessLogFormat is Traefik's access log format when proxy.debug is on.
	AccessLogFormat = "common"

	// ReservedAppName can't be an app's name (nor a name whose ID becomes it):
	// its compose project would be the proxy's default one.
	ReservedAppName = "proxy"

	// StaticConfigLabel holds a hash of the static config on the proxy
	// container, so a changed file recreates the container on `hl up proxy`.
	StaticConfigLabel = "hl.static-config"
)

// Files and folders.
const (
	// ConfigFile is the config file at the root of a homelab folder.
	ConfigFile = "hl.yml"
	// AppsDir holds a folder per app: <homelab>/apps/<app>/ with its .env (AppEnvFile), BackupsDir,
	// DataDir (a folder per volume) and StateDir.
	AppsDir    = "apps"
	BackupsDir = "backups"
	// DataDir is also the top folder of the layout before that: <homelab>/data/<app>/<volume>.
	DataDir = "data"
	// StateDir holds the files hl generates: an app's in its folder in AppsDir, the proxy's and
	// the lock in <homelab>/generated/.
	StateDir = "generated"
	// OldStateDir is what StateDir was called. hl moves it to StateDir and leaves a symlink
	// under the old name until the proxy no longer mounts from it; containers started before
	// still carry it in their labels.
	OldStateDir = ".hl"
	// GitignoreHeader is the first line of the .gitignore hl writes into a new homelab.
	GitignoreHeader = "# App data (databases, uploads) and files hl generates."
	// GitignoreApps are its rules for AppsDir: git gets each app's .env and backup archives, not
	// the live data and the generated files. None names .env, so a rule of the user's that
	// ignores it stays in force.
	GitignoreApps = "/" + AppsDir + "/*/" + DataDir + "/\n" +
		"/" + AppsDir + "/*/" + StateDir + "/\n" +
		"/" + AppsDir + "/*/" + BackupsDir + "/*\n" +
		"!/" + AppsDir + "/*/" + BackupsDir + "/*.tar.gz\n" +
		"/" + AppsDir + "/*/" + BackupsDir + "/pgdata-cold-*\n"
	// Gitignore is that file, with the rules for the layout before AppsDir.
	Gitignore = GitignoreHeader + "\n" +
		DataDir + "/*/*\n" +
		"!" + DataDir + "/*/backups/\n" +
		DataDir + "/*/backups/*\n" +
		"!" + DataDir + "/*/backups/*.tar.gz\n" +
		DataDir + "/*/backups/pgdata-cold-*\n" +
		"/" + StateDir + "/\n" +
		"/" + OldStateDir + "\n"
	// LockFile in <homelab>/generated/ serialises hl.yml edits and starting the proxy between hl
	// processes; LockRetry is how often a waiting one tries again. No app name starts with a
	// dot, so it can't clash with an app's folder there.
	LockFile  = ".lock"
	LockRetry = 50 * time.Millisecond
	// OverrideFile is the generated override in <homelab>/generated/<app>/.
	OverrideFile = "override.yml"
	// BuildStateFile in <homelab>/generated/<app>/ records, per service, a hash of the build
	// settings its image was last built with (compose's resolved build: context, dockerfile,
	// args, ...), so `hl up` rebuilds an image whose build args changed.
	BuildStateFile = "builds.json"
	// UserConfigDir is hl's folder in the OS user config dir; HomeFile there
	// records the default homelab (`hl init`).
	UserConfigDir = "hl"
	HomeFile      = "home"
	// EnvFilesOverride in the app's StateDir points services with `env_file: .env` at the
	// homelab's .env.
	EnvFilesOverride = "env-files.yml"
	// AppEnvFile is the app's env file, read first: the homelab's in AppsDir, else the app's own.
	AppEnvFile = ".env"
	// DataDirMode and FileMode are the permissions of folders and files hl creates.
	DataDirMode = 0o755
	FileMode    = 0o644
	// SecretMode is an app's .env in the homelab.
	SecretMode = 0o600
	// MaxSecret is the longest value `hl set <app> --secret` takes, in bytes.
	MaxSecret = 1 << 20
)

// ComposeFiles are the names `docker compose` looks for, in its order.
var ComposeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// ExposedServices are the service names hl prefers, in order, when several publish a port.
var ExposedServices = []string{"frontend", "web", "app", "nginx", "proxy", "ui"}

// The time zone hl gives apps (TZ) when neither the shared env, the app's env nor its env
// files set one: the host's, from $TZ, else the zoneinfo file /etc/localtime links to, else
// /etc/timezone. When none of these tells, hl sets no TZ.
const (
	TZEnv         = "TZ"
	LocalTimeFile = "/etc/localtime"
	ZoneInfoDir   = "zoneinfo"
	TimeZoneFile  = "/etc/timezone"
)

// Releases: `hl doctor` asks GitHub for the latest one (its only network call; skipped for
// builds that aren't releases, and silently when it fails or takes longer than the timeout).
const (
	LatestReleaseURL   = "https://api.github.com/repos/DeM-Conve/project__hl/releases/latest"
	ReleasesPage       = "https://github.com/DeM-Conve/project__hl/releases"
	UpdateCheckTimeout = 3 * time.Second
	// InstallCommand installs (or updates to) the latest release.
	InstallCommand = "go install github.com/DeM-Conve/project__hl/cmd/hl@latest"
)

// `hl update`: hl's Go module (how it recognises its source checkout, and what it installs
// outside one) and main package, and the branches taken as the default one when the remote
// doesn't say which it is.
const (
	ModulePath  = "github.com/DeM-Conve/project__hl"
	MainPackage = "./cmd/hl"
)

// DefaultBranches is the fallback for the remote's default branch.
var DefaultBranches = []string{"main", "master"}

// Env auto-mapping: `hl add` and `hl init` read the variables an app's compose
// file uses (`docker compose config --variables`) and fill in apps.<app>.env for the ones that
// follow the common self-hosting conventions (Immich, Paperless, linuxserver). An env.NAME= setting on hl add leaves one out; hl set <app> env.NAME= drops one later.
const (
	// EnvBasePathSuffix: <X>_BASE_PATH gets EnvBasePathValue, with path routing only.
	EnvBasePathSuffix = "_BASE_PATH"
	EnvBasePathValue  = "${HL_PREFIX}"
	// EnvURLSuffix: <X>_URL gets EnvURLValue, only when the same <X>_BASE_PATH exists (so
	// URLs of other services, like an upstream API, are left alone).
	EnvURLSuffix = "_URL"
	EnvURLValue  = "${HL_URL}"
)

// DataVar is the variable hl sets to an app's data folder (data/<app>); hl init takes the
// folders an app's env (and EnvDefaults) puts under it (${HL_DATA}/backups) for the app's own
// when it looks for a moved app's data.
const DataVar = "HL_DATA"

// BackupsVar is the variable hl sets to the app's backup folder in the homelab. A
// BACKUP_LOCATION of OldBackupLocation, what hl's docs said before the variable, means the same.
const (
	BackupsVar        = "HL_BACKUPS"
	OldBackupLocation = "${" + DataVar + "}/" + BackupsDir
)

// EnvByName maps variables by their exact name (any routing). Data the app keeps in bind
// mounts goes under the app's data folder; named volumes are already there.
var EnvByName = map[string]string{
	"DATA_LOCATION": "${HL_DATA}",
}

// BackupLocationVar is the folder an app that follows the backup contract writes its archives
// to. It is the one setting for where backups go: point it (homelab-wide, with ${HL_APP} in it)
// at an external drive or a synced folder to keep them off this machine.
const BackupLocationVar = "BACKUP_LOCATION"

// EnvDefaults are values hl gives every app when neither the shared env, the app's env nor the
// app's own .env sets them (shown as "hl default"; nothing is written to hl.yml).
var EnvDefaults = map[string]string{
	BackupLocationVar: "${" + BackupsVar + "}",
}

// AppVar is the variable hl sets to the app's name; a shared BACKUP_LOCATION must use it, so
// apps don't share one folder.
const AppVar = "HL_APP"

// WebPorts are container ports `hl init` takes as a sign of a web app: a new folder
// whose service has none of the ExposedServices names and whose port isn't one of these is
// listed with the `hl add` command to use instead of being added (it may be a database or a
// cache, which the HTTP proxy can't serve).
var WebPorts = []int{80, 443, 3000, 3001, 4000, 4200, 5000, 5173, 8000, 8008, 8080, 8081, 8088, 8443, 8888}

// Environment variables.
const (
	// HomeEnv is the homelab folder, after --home.
	HomeEnv = "HL_HOME"
	// NoColorEnv turns colours off (https://no-color.org).
	NoColorEnv = "NO_COLOR"
)

// Commands and their defaults.
const (
	// LogTail is how many lines `hl logs` shows (--tail).
	LogTail = 200
	// FailLogTail is how many log lines `hl up --wait` shows for an app that didn't become healthy.
	FailLogTail = 20
	// WaitTimeout is how long `--wait` waits for an app (fixed; there is no flag for it).
	WaitTimeout = 2 * time.Minute
	// RouteWaitInterval is how often `--wait`, once an app's containers are healthy, asks the
	// proxy for the app's URL until the route answers (within WaitTimeout).
	RouteWaitInterval = 250 * time.Millisecond
	// RouteProbeTimeout is how long one of those requests may take.
	RouteProbeTimeout = 2 * time.Second
	// ProxyNotFound is the body Traefik answers with when no route matches a request: until the
	// app's route is loaded its URL gets this 404; any other answer comes from the app.
	ProxyNotFound = "404 page not found"
	// ComposeMinMajor and ComposeMinMinor: the override uses `!reset`, new in compose v2.24.
	ComposeMinMajor = 2
	ComposeMinMinor = 24
	// Shell is what `hl shell` runs in the container: bash when it has it, else sh.
	Shell = "command -v bash >/dev/null && exec bash || exec sh"
	// StderrTail is how much of a failed command's error output hl keeps to explain the failure.
	StderrTail = 8 << 10
)

// `hl init` (folded in from internal/scan). The compose file
// names searched are ComposeFiles, shared with `hl add`.
const (
	// IgnoreFile: a folder containing a file with this name is never picked up as an app.
	IgnoreFile = ".hlignore"
	// AltPort is the proxy port `hl init` suggests when the default one is in use.
	AltPort = 8080
	// HomelabDir is the folder, under the user's home, `hl init` sets up when it is given none
	// and finds no homelab (--home, $HL_HOME, an hl.yml at or above the current folder, the default).
	HomelabDir = "homelab"
)

// AltPorts are the proxy ports hl tries, in order, when the configured one is in use: `hl init`
// takes the first free one, and errors about a busy port suggest it.
var AltPorts = []int{AltPort, 8000, 8081, 8888, 8090}

// PrefixEnds are the characters a folder-name prefix `hl init` offers to strip ends with
// (project__blog, my-blog, my_blog): a prefix up to one of them that at least two folders, and
// at least half of the folders found, share.
const PrefixEnds = "-_"

// MaxNameTries is how many names `hl init` tries (<folder>, <folder>-2, ...) when another
// homelab on this Docker already uses the default proxy project or network.
const MaxNameTries = 9

// DefaultIgnore are folder-name patterns (filepath.Match) sync always skips;
// hl.yml's `ignore:` adds to them.
var DefaultIgnore = []string{".*", "node_modules", "vendor", "__pycache__", "venv"}

// CandidateProjects are the projects folders `hl init` suggests, relative to
// the user's home, when they exist. Only a suggestion: the user is asked.
var CandidateProjects = []string{"code", "projects", "src"}

// ConfigVersion is the hl.yml format this hl writes and the newest it reads. Files without a
// `version:` line are the format before versions. 2 is the same format with the apps' data in
// AppsDir: an hl that only knows 1 would make empty data folders in the old place and start the
// apps on them, so it must refuse the file.
const ConfigVersion = 2

// With push_backups, hl backup commits from an app's backup folder BackupArchives, but not
// BackupColdCopies, as GitignoreApps does. BackupCommitPrefix starts the message, and is how hl
// knows its own commits.
const (
	BackupArchives     = "*.tar.gz"
	BackupColdCopies   = "pgdata-cold-*"
	BackupCommitPrefix = "chore: back up "
)

// GitInProgress are the files in .git of a merge, rebase, cherry-pick, revert or am that isn't finished.
var GitInProgress = []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "SQUASH_MSG", "rebase-merge", "rebase-apply", "sequencer"}

// The backup contract (docs/backup-contract.md): `hl backup` and `hl restore` drive an app's own
// `backup` service, found by its compose labels. Nothing about it is in hl.yml.
const (
	// BackupService is the compose service that implements the contract.
	BackupService = "backup"
	// BackupContractLabel on that service holds the contract version; BackupContractVersion is
	// the one hl drives.
	BackupContractLabel   = "backup.contract"
	BackupContractVersion = "1"
	// BackupStopLabel lists the services (comma-separated) a restore stops and starts again.
	BackupStopLabel = "backup.stop"
	// BackupMount is where the backup service has BACKUP_LOCATION mounted. hl's override
	// declares that bind mount again with create_host_path: false, so a missing folder (a drive
	// that isn't mounted) stops the container instead of Docker making it, owned by root.
	BackupMount = "/backups"
	// BackupCommand is the executable inside the backup image.
	BackupCommand = "backup"
	// BackupLatest stands for the newest archive in `hl restore <app> latest`.
	BackupLatest = "latest"
	// BackupManifest is the manifest inside an archive, and BackupUserRowsKey its count of the
	// app's user-data rows (contract §3): `hl restore <app> latest` refuses an empty latest when
	// an older archive has data.
	BackupManifest    = "backup-info.txt"
	BackupUserRowsKey = "user_rows"
	// BackupAppKey is the manifest's app slug; hl deletes only archives whose name starts with it.
	BackupAppKey = "app"
	// BackupCreatedKey is when the archive was made, with its UTC offset.
	BackupCreatedKey = "created"
	// BackupLockFile in the backup folder is what the app's backup command locks while it
	// creates, prunes or restores (contract §2).
	BackupLockFile = ".backup.lock"
	// BackupReservedTag is the safety backup's own tag.
	BackupReservedTag = "pre-restore"
	// Exit codes of the backup command: the archive failed verification (nothing changed), and
	// a restore failed and was rolled back (the old data is in place).
	BackupExitVerifyFailed = 3
	BackupExitRolledBack   = 4
	// BackupContractURL is where an app's author reads the contract.
	BackupContractURL = "https://github.com/DeM-Conve/project__hl/blob/main/docs/backup-contract.md"
	// BackupStaleAfter: a newest backup older than this is flagged in `hl status` and
	// `hl doctor` (fixed; there is no setting for it).
	BackupStaleAfter = 24 * time.Hour
	// HealthPollInterval is how often `hl restore` asks Docker whether the services it started
	// again are running and healthy (within WaitTimeout).
	HealthPollInterval = time.Second
)

// Backup rotation: hl deletes an app's older archives, and a small container it manages does so
// for the backups apps make on their own schedule.
const (
	// KeepBackups is keep_backups, the archives kept per app. MinKeepBackups is the least: the
	// newest, and the one with the most user data.
	KeepBackups    = 3
	MinKeepBackups = 2
	// AppKeepVar is the app's own limit (contract §4). hl sets it so high that the app never
	// deletes an archive: only hl does, by one rule.
	AppKeepVar   = "BACKUP_KEEP_LAST"
	AppKeepValue = "1000000"
	// RotationSuffix ends the container's compose project (hl_backup-rotation, or
	// hl-<name>_backup-rotation), and RotationStateDir is its folder in the generated folder. No
	// app has either: "_" isn't in an app's project name, nor first in an app's name.
	RotationSuffix   = "_backup-rotation"
	RotationStateDir = "_backup-rotation"
	RotationService  = "rotation"
	// RotationImage is built on this Docker from RotationBuildImage and hl's own source.
	RotationImage      = "hl-backup-rotation"
	RotationBuildImage = "golang:1.27-alpine"
	// RotationEnv gives the container its folders (JSON); RotationLocks is where it has hl's lock
	// files.
	RotationEnv   = "HL_BACKUP_ROTATION"
	RotationLocks = "/locks"
	// RotationInterval is how often the container looks at the folders; RotationLockWait how long
	// a rotation waits for a backup or restore before leaving it to the next one.
	RotationInterval = time.Minute
	RotationLockWait = 2 * time.Second
)
