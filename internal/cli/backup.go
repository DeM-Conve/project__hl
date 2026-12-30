package cli

// hl backup and hl restore drive an app's own `backup` service, as the backup contract
// (docs/backup-contract.md) describes: hl finds it by its compose labels and runs it with the
// same project name and override as `hl up`, so it acts on the app hl runs.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/interrupt"
)

// errNoContract is an app without the backup contract.
var errNoContract = errors.New("no backup contract")

// backupApp is an app that follows the contract, prepared to run.
type backupApp struct {
	*preparedApp
	app string // its name in hl.yml (the project is hl-<app>)
	// stop are the services a restore stops (the backup.stop label).
	stop []string
}

// contract reads the backup contract from an app's compose model: errNoContract when it has
// none, an error when it has one hl can't drive.
func contract(name string, m *compose.Model) (stop []string, err error) {
	s, ok := m.Services[defaults.BackupService]
	if !ok {
		return nil, errNoContract
	}
	v, ok := s.Labels[defaults.BackupContractLabel]
	if !ok {
		return nil, errNoContract
	}
	if v != defaults.BackupContractVersion {
		return nil, withHint(fmt.Errorf("%s: its %s service follows backup contract version %q; this hl knows version %s",
			name, defaults.BackupService, v, defaults.BackupContractVersion), "update hl (hl update), or back up with the app's own backup service (docker compose run --rm %s), as its README says", defaults.BackupService)
	}
	for _, svc := range strings.Split(s.Labels[defaults.BackupStopLabel], ",") {
		if svc = strings.TrimSpace(svc); svc == "" {
			continue
		}
		if _, ok := m.Services[svc]; !ok || svc == defaults.BackupService {
			return nil, withHint(fmt.Errorf("%s: the %s label names %q, which isn't one of its other services (%s)",
				name, defaults.BackupStopLabel, svc, strings.Join(sortedServices(m.Services), ", ")),
				"the app's compose file must list the services that write its data; see %s", defaults.BackupContractURL)
		}
		if !slices.Contains(stop, svc) {
			stop = append(stop, svc)
		}
	}
	return stop, nil
}

// loadBackupApp checks that the app follows the contract and isn't another homelab's, then
// prepares it the way hl up does. An app without the contract is only read, never prepared.
func loadBackupApp(ctx context.Context, cfg *config.Config, inv *inventory, name string) (*backupApp, error) {
	p, err := project(cfg, name, cfg.Apps[name])
	if err != nil {
		return nil, err
	}
	m, err := p.Model(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	stop, err := contract(name, m)
	if err != nil {
		return nil, err
	}
	if !cfg.BackupConfigured(name) {
		return nil, notConfigured(cfg, name)
	}
	if err := inv.mine(cfg, cfg.ProjectName(name), name); err != nil {
		return nil, err
	}
	pa, err := prepare(ctx, cfg, name)
	if err != nil {
		return nil, err
	}
	return &backupApp{preparedApp: pa, app: name, stop: stop}, nil
}

// notConfigured is why hl neither backs up nor restores an app whose BACKUP_LOCATION is only
// hl's default: where its backups go is a choice to make first.
func notConfigured(cfg *config.Config, name string) error {
	return withHint(fmt.Errorf("%s: backups are not configured (%s is not set)", name, defaults.BackupLocationVar),
		"%s (keeps them in the app's data folder; use <folder>/${%s} for another disk)",
		configureHint(dotEnvBackups(cfg), []string{name}), defaults.AppVar)
}

// dotEnvBackups reports whether any app gets its BACKUP_LOCATION from its own .env: a
// homelab-wide value would override it.
func dotEnvBackups(cfg *config.Config) bool {
	return slices.ContainsFunc(cfg.Names(), func(n string) bool { return cfg.DotEnvBackupLocation(n) != "" })
}

// configureHint is how to configure the backups of the unconfigured apps: the homelab-wide
// setting, or one per app when a homelab-wide one would override an app's own .env.
func configureHint(dotEnv bool, unconfigured []string) string {
	if !dotEnv {
		return configureBackups
	}
	cmds := make([]string, len(unconfigured))
	for i, a := range unconfigured {
		cmds[i] = "hl set " + a + " 'env." + defaults.BackupLocationVar + "=${" + defaults.BackupsVar + "}'"
	}
	return strings.Join(cmds, "; ")
}

// configureBackups is the command that configures every app's backups.
const configureBackups = "hl set 'env." + defaults.BackupLocationVar + "=${" + defaults.BackupsVar + "}'"

// noContract is the error for an app named on the command line that has no contract.
func noContract(name string) error {
	return withHint(fmt.Errorf("%s has no backup contract: no %q service labelled %s=%s",
		name, defaults.BackupService, defaults.BackupContractLabel, defaults.BackupContractVersion),
		"hl backs up apps that follow %s; back up the others' data folders (%s) yourself", defaults.BackupContractURL, defaults.AppsDir+"/"+name+"/"+defaults.DataDir)
}

// runBackup runs `backup <args>` in a one-off container of the app's backup service and
// returns what it printed on stdout; its messages go to hl's stderr as they come.
func runBackup(ctx context.Context, p *compose.Project, args ...string) (string, error) {
	// -T: no terminal, so stdout carries only the command's answer.
	a := append([]string{"run", "--rm", "--no-deps", "-T", defaults.BackupService, defaults.BackupCommand}, args...)
	cmd := p.Command(a...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, stderr
	err := compose.Exec(ctx, cmd)
	return out.String(), err
}

// backupExit is the exit code of a failed backup command, or 0.
func backupExit(err error) int {
	var ce *compose.Error
	if errors.As(err, &ce) && ce.Code > 0 {
		return ce.Code
	}
	return 0
}

// lastLine is the last non-empty line of s.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func backupCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "backup [app...]",
		Short: "Back up apps that follow the backup contract (all running ones by default)",
		Long: `Back up apps that follow the backup contract: their compose file has a
"backup" service labelled backup.contract=1, which hl runs as the app's own
"backup create". With no app, every app that has one; the others are listed
as skipped, and so are apps that aren't running (their data hasn't changed;
name one to back it up anyway, which needs it running). hl stops nothing: the
app's backup is consistent while it runs.

hl backup and hl restore need BACKUP_LOCATION set first, in hl.yml or the
app's .env: ` + configureBackups + `
keeps them in each app's data folder, and
hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}' puts them off this machine.

  hl backup             back up every running app that can
  hl backup my-app      one app
  hl restore my-app     list the app's backups, newest first

hl keeps 3 backups of each app (scheduled, manual, tagged and safety backups
together): the one with the most user data and the 2 newest others. It deletes
the rest after every backup, the scheduled ones too; copy one you want to keep
out of the folder. Another number: hl set keep_backups=5, or for one app
hl set my-app keep_backups=5.

In a homelab that is a git repository whose branch has an upstream, a successful
hl backup also commits the archives in apps/<app>/backups, nothing else, and runs
git push. They are not encrypted: push to a private repository only. A failed
push is a warning. To turn it off: hl set push_backups=false.

A tagged backup is the app's own command, in the app's folder:
docker compose run --rm backup backup create --tag <tag>

The contract: ` + defaults.BackupContractURL,
		ValidArgsFunction: completeApps,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			names, err := targets(cfg, args)
			if err != nil {
				return err
			}
			return backupApps(cmd.Context(), cfg, names, len(args) == 0)
		},
	}
	removedFlags(c, map[string]removedFlag{
		"list": {use: "hl restore <app>"},
		"tag":  {hint: "a tagged backup is the app's own command, in its folder: docker compose run --rm " + defaults.BackupService + " " + defaults.BackupCommand + " create --tag <tag>"},
	})
	return c
}

// backupApps runs `backup create` for each app; with all, apps without the contract are
// skipped and listed instead of failing.
func backupApps(ctx context.Context, cfg *config.Config, names []string, all bool) error {
	inv, err := containers(ctx)
	if err != nil {
		return err
	}
	var apps []*backupApp
	var skipped, stopped, failed []string
	var lastErr error
	for _, n := range names {
		ba, err := loadBackupApp(ctx, cfg, inv, n)
		if err == nil && all && !inv.running(ba.Name) {
			// Its data can't have changed since it stopped; a named app still gets backed up.
			dir := backupDir(cfg, n, cfg.Apps[n])
			age, _ := backupAge(dir, archiveSlug(cfg, n, cfg.Apps[n], dir), time.Now())
			say("%s%s: not running, last backup %s%s", dim, n, age, reset)
			stopped = append(stopped, n)
			continue
		}
		switch {
		case errors.Is(err, errNoContract) && all:
			skipped = append(skipped, n)
		case errors.Is(err, errNoContract):
			if len(names) > 1 {
				printErr(noContract(n))
			}
			failed, lastErr = append(failed, n), noContract(n)
		case errors.Is(err, interrupt.ErrInterrupted):
			return err
		case err != nil:
			if len(names) > 1 {
				printErr(err)
			}
			failed, lastErr = append(failed, n), err
		default:
			apps = append(apps, ba)
		}
	}
	if all && len(apps) == 0 && len(failed) == 0 && len(stopped) == 0 {
		return withHint(errors.New("no app follows the backup contract"),
			"hl backs up apps whose compose file has a %q service labelled %s=%s (%s)",
			defaults.BackupService, defaults.BackupContractLabel, defaults.BackupContractVersion, defaults.BackupContractURL)
	}
	var made []string
	for _, ba := range apps {
		step(ba.name())
		out, err := runBackup(ctx, ba.Project, "create")
		if errors.Is(err, interrupt.ErrInterrupted) {
			return err
		}
		if err != nil || strings.TrimSpace(out) == "" {
			if err == nil {
				err = errors.New("the backup command named no archive")
			}
			err = withHint(fmt.Errorf("%s: backup failed: %w", ba.name(), err), "its messages are above; the backup service's logs: `hl logs %s %s`", ba.name(), defaults.BackupService)
			if len(names) > 1 {
				printErr(err)
			}
			failed, lastErr = append(failed, ba.name()), err
			continue
		}
		say("%s%s%s", green, lastLine(out), reset)
		rotateBackups(ctx, cfg, ba.name(), lastLine(out))
		made = append(made, ba.name())
	}
	if len(names) > 1 {
		fmt.Fprintln(stdout)
		if len(made) > 0 {
			say("backed up: %s", strings.Join(made, ", "))
		}
		if len(skipped) > 0 {
			say("%sskipped, no backup contract:%s %s", dim, reset, strings.Join(skipped, ", "))
		}
		if len(stopped) > 0 {
			say("%sskipped, not running:%s %s", dim, reset, strings.Join(stopped, ", "))
		}
	}
	if len(made) == 0 && len(failed) == 0 && len(stopped) > 0 {
		say("%snothing was backed up: no app that can be is running - start them with `hl up`%s", yellow, reset)
	}
	switch {
	case len(failed) == 0 && len(made) > 0:
		return pushBackups(ctx, cfg)
	case len(failed) == 0:
		return nil
	case len(names) == 1:
		return lastErr
	}
	return fmt.Errorf("%d of %d apps failed: %s", len(failed), len(names)-len(skipped)-len(stopped), strings.Join(failed, ", "))
}

// name is the app's name in hl.yml.
func (ba *backupApp) name() string { return ba.app }

// archive is one line of `backup list`.
type archive struct {
	name, size, created, tag string
}

// archives parses `backup list`: name, size in bytes, creation time and tag, tab-separated.
func archives(out string) []archive {
	var as []archive
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		for len(f) < 4 {
			f = append(f, "")
		}
		as = append(as, archive{name: f[0], size: f[1], created: f[2], tag: f[3]})
	}
	return as
}

func listBackups(ctx context.Context, cfg *config.Config, name string) error {
	inv, err := containers(ctx)
	if err != nil {
		return err
	}
	ba, err := loadBackupApp(ctx, cfg, inv, name)
	if errors.Is(err, errNoContract) {
		return noContract(name)
	}
	if err != nil {
		return err
	}
	out, err := runBackup(ctx, ba.Project, "list")
	if err != nil {
		return fmt.Errorf("%s: listing the backups failed: %w", name, err)
	}
	as := archives(out)
	if len(as) == 0 {
		say("%s has no backups yet - make one with: hl backup %s", name, name)
		return nil
	}
	w := table()
	fmt.Fprintln(w, "NAME\tSIZE\tCREATED\tTAG")
	for _, a := range as {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.name, humanSize(a.size), a.created, a.tag)
	}
	return w.Flush()
}

// humanSize writes a size in bytes as 1.2 MB; anything else as it is.
func humanSize(s string) string {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return s
	}
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, units := float64(n)/unit, "kMGTPE"
	i := 0
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %cB", v, units[i])
}

func restoreCmd() *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "restore <app> [backup|latest]",
		Short: "Restore an app from one of its backups (backup contract); with no backup, list them",
		Long: `Restore an app that follows the backup contract from one of its backups
(` + "`hl restore <app>`" + ` lists them, newest first; latest is the newest that isn't a
pre-restore safety backup):

  1. verify the archive; nothing changes if it is bad
  2. ask (--yes skips the question; without a terminal, --yes is required)
  3. stop the services its backup.stop label names (its database keeps running)
  4. restore: the app's backup takes a pre-restore safety backup first and puts
     the old data back if the restore fails (newer backups replace the safety
     backup in time, see hl backup --help)
  5. start those services again and wait until they are healthy

The app must be running (its database is needed), and its BACKUP_LOCATION set
(see hl backup --help). The contract: ` + defaults.BackupContractURL,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.RangeArgs(1, 2)(cmd, args); err != nil {
				return err
			}
			if len(args) == 2 && (args[1] == "" || strings.HasPrefix(args[1], "-")) {
				return fmt.Errorf("invalid backup name %q", args[1])
			}
			return nil
		},
		ValidArgsFunction: completeApp,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if _, err := targets(cfg, args[:1]); err != nil {
				return err
			}
			if len(args) == 1 {
				return listBackups(cmd.Context(), cfg, args[0])
			}
			if !yes && !stdinTerminal(stdin) {
				return withHint(fmt.Errorf("not a terminal, so hl can't ask before replacing %s's data; nothing changed", args[0]),
					"pass --yes to restore without asking")
			}
			return restore(cmd.Context(), cfg, args[0], args[1], yes)
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "don't ask before replacing the app's data")
	return c
}

func restore(ctx context.Context, cfg *config.Config, name, backup string, yes bool) error {
	inv, err := containers(ctx)
	if err != nil {
		return err
	}
	ba, err := loadBackupApp(ctx, cfg, inv, name)
	if errors.Is(err, errNoContract) {
		return noContract(name)
	}
	if err != nil {
		return err
	}
	if len(ba.stop) == 0 {
		return withHint(fmt.Errorf("%s: its %s service has no %s label, so hl doesn't know which services to stop during a restore",
			name, defaults.BackupService, defaults.BackupStopLabel), "the app's compose file must name them; see %s", defaults.BackupContractURL)
	}
	if !inv.running(ba.Name) {
		return withHint(fmt.Errorf("%s isn't running; a restore needs it up (its database stays up while the data is replaced)", name),
			"start it with `hl up %s`, then restore", name)
	}
	p := ba.Project
	step(name)
	// From picking the archive until the restore is done, no rotation deletes it.
	release, err := holdRotation(ctx, cfg, name)
	if err != nil {
		return err
	}
	defer release()
	if backup == defaults.BackupLatest {
		out, err := runBackup(ctx, p, "list")
		if err != nil {
			return fmt.Errorf("%s: listing the backups failed: %w", name, err)
		}
		// The newest that isn't a safety backup: undoing a restore is a choice made by name.
		backup = ""
		as := archives(out)
		at := -1
		for i, a := range as {
			if a.tag != defaults.BackupReservedTag {
				backup, at = a.name, i
				break
			}
		}
		if backup == "" {
			return withHint(fmt.Errorf("%s has no backups (other than %s safety backups)", name, defaults.BackupReservedTag),
				"make one with `hl backup %s`, or name a safety backup to go back to it (`hl restore %s`)", name, name)
		}
		// An empty latest (a fresh install backed up before its data came back) would replace
		// the data with nothing: restoring it is a choice made by name.
		if older, err := emptyLatest(backupDir(cfg, name, cfg.Apps[name]), as, at); err != nil {
			return &codedError{code: exitUsage, err: withHint(
				fmt.Errorf("latest (%s) has no user data; the newest backup with data is %s - restore it by name", backup, older),
				"hl restore %s %s", name, older)}
		}
	}

	// 1. Verify: a bad archive stops here, with nothing changed.
	say("%sverifying %s%s", dim, backup, reset)
	if _, err := runBackup(ctx, p, "verify", backup); err != nil {
		if errors.Is(err, interrupt.ErrInterrupted) {
			return err
		}
		if backupExit(err) == defaults.BackupExitVerifyFailed {
			return &codedError{code: defaults.BackupExitVerifyFailed,
				err: withHint(fmt.Errorf("%s: %s failed verification; nothing changed", name, backup), "pick another: `hl restore %s`", name)}
		}
		return withHint(fmt.Errorf("%s: verifying %s failed: %w; nothing changed", name, backup, err), "`hl restore %s` names the backups", name)
	}

	// 2. Confirm.
	if !yes && !newPrompter(stdin, stdout).confirm(fmt.Sprintf("Replace %s's data with %s? This stops %s while it restores",
		name, backup, strings.Join(ba.stop, ", ")), false) {
		say("nothing changed")
		return nil
	}

	// 3. Stop the services that write the data; the database keeps running.
	if err := p.Run(ctx, append([]string{"stop"}, ba.stop...)...); err != nil {
		if errors.Is(err, interrupt.ErrInterrupted) {
			return err
		}
		return withHint(fmt.Errorf("%s: stopping %s failed: %w; nothing restored", name, strings.Join(ba.stop, ", "), err),
			"`hl up %s` starts whatever stopped", name)
	}

	// 4. Restore. The backup takes a pre-restore safety backup and rolls back on failure.
	out, rerr := runBackup(ctx, p, "restore", backup)
	if errors.Is(rerr, interrupt.ErrInterrupted) {
		return withHint(rerr, "%s stay stopped: once the restore has ended, check `hl restore %s` and start them with `hl up %s`",
			strings.Join(ba.stop, ", "), name, name)
	}

	// 5. Start them again, whatever happened, and wait until they are healthy.
	say("%sstarting %s%s", dim, strings.Join(ba.stop, ", "), reset)
	serr := p.Run(ctx, append([]string{"start"}, ba.stop...)...)
	if serr == nil {
		serr = waitHealthy(ctx, ba, ba.stop)
	} else if !errors.Is(serr, interrupt.ErrInterrupted) {
		serr = withHint(fmt.Errorf("%s: starting %s failed: %w", name, strings.Join(ba.stop, ", "), serr), "start it with `hl up %s`", name)
	}

	switch code := backupExit(rerr); {
	case rerr == nil:
		say("%srestored %s from %s%s", green, name, backup, reset)
		// Nothing on stdout: there was no data yet, so the restore took no safety backup.
		if safety := lastLine(out); safety != "" {
			say("the data from before is in %s, until newer backups replace it", safety)
		} else {
			say("no safety backup: there was no data before")
		}
		release()
		rotateBackups(ctx, cfg, name, backup, lastLine(out))
		return serr
	case code == defaults.BackupExitRolledBack:
		rerr = &codedError{code: code, err: withHint(fmt.Errorf("%s: the restore failed and was rolled back; the old data is in place", name), "its messages are above")}
	case code == defaults.BackupExitVerifyFailed:
		rerr = &codedError{code: code, err: withHint(fmt.Errorf("%s: %s failed verification; nothing changed", name, backup), "pick another: `hl restore %s`", name)}
	default:
		rerr = withHint(fmt.Errorf("%s: the restore failed: %w", name, rerr),
			"its messages are above; the safety backup it took first (tag %s) is in `hl restore %s`", defaults.BackupReservedTag, name)
	}
	if serr != nil {
		printErr(serr)
	}
	return rerr
}

// waitHealthy waits until services run and are healthy (or have no healthcheck), up to
// waitTimeout; one that doesn't gets its last log lines shown.
func waitHealthy(ctx context.Context, ba *backupApp, services []string) error {
	deadline := time.Now().Add(waitTimeout)
	say("%swaiting for %s%s", dim, strings.Join(services, ", "), reset)
	for {
		inv, err := containers(ctx)
		if err != nil {
			return err
		}
		ready, bad := true, false
		for _, s := range services {
			n := 0
			for _, c := range inv.of(ba.Name) {
				if c.service != s {
					continue
				}
				n++
				switch h := health(c); {
				case c.state != "running" || h == "starting":
					ready = false
				case h == "unhealthy":
					ready, bad = false, true
				}
			}
			if n == 0 {
				ready = false
			}
		}
		if ready {
			return nil
		}
		if bad || time.Now().After(deadline) {
			return unhealthy(ctx, ba.Project, ba.name(), errors.New("not healthy after the restore"), services)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(defaults.HealthPollInterval):
		}
	}
}
