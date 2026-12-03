package cli

// The backup copy (hl.yml's backup_copy_to): after hl backup, each app's newest backup is copied
// to <folder>/<app>/, and hl restore --from-copy restores from there. hl reads the archives
// from the host folder the app's backup service has mounted at /backups; it never runs the
// app's backup for this.

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// backupHostDir is the host folder the app's backup service has mounted at /backups (its
// BACKUP_LOCATION), or "" when it has none hl can tell: a bind mount's folder, or for a named
// volume the folder hl binds it to (data/<app>/<volume>, or the volume's own device).
func backupHostDir(cfg *config.Config, name string, m *compose.Model) string {
	for _, v := range m.Services[defaults.BackupService].Volumes {
		if strings.TrimRight(v.Target, "/") != defaults.BackupMountTarget || v.Source == "" {
			continue
		}
		switch v.Type {
		case "bind":
			return v.Source
		case "volume":
			vol := m.Volumes[v.Source]
			if vol.External {
				return ""
			}
			if d := vol.DriverOpts["device"]; d != "" {
				return d
			}
			return filepath.Join(cfg.DataDir(name), v.Source)
		}
	}
	return ""
}

// archiveStamp is the YYYYmmdd-HHMMSS at the end of a contract archive's name, which orders
// archives by age whatever their tag (a copy's file times say nothing after a git clone).
func archiveStamp(name string) string {
	s := strings.TrimSuffix(name, defaults.BackupArchiveExt)
	if len(s) < 15 {
		return s
	}
	return s[len(s)-15:]
}

// archivesIn lists the contract archives in dir (not the safety backups), newest first.
func archivesIn(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range es {
		n := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(n, ".") || !strings.HasSuffix(n, defaults.BackupArchiveExt) ||
			strings.Contains(n, "-"+defaults.BackupReservedTag+"-") {
			continue
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := archiveStamp(out[i]), archiveStamp(out[j]); a != b {
			return a > b
		}
		return out[i] > out[j]
	})
	return out, nil
}

// archiveSums fingerprints an archive's data: a sha256 of every file in it but the manifest
// (whose created= line differs every time), sorted by name; "" for an empty archive. Lines
// that change on every dump of the same data are left out: pg_dump's random \restrict and
// \unrestrict key (PostgreSQL 17.6, 16.10, ... and later). Same fingerprint: same data.
func archiveSums(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	tr := tar.NewReader(gz)
	var sums []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || name == defaults.BackupInfoFile {
			continue
		}
		sum := sha256.New()
		sc := bufio.NewScanner(tr)
		sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
		sc.Split(scanLinesKeepEnd)
		for sc.Scan() {
			l := sc.Bytes()
			if isDumpNoise(l) {
				continue
			}
			sum.Write(l)
		}
		if err := sc.Err(); err != nil {
			return "", fmt.Errorf("%s: %s: %w", path, name, err)
		}
		sums = append(sums, fmt.Sprintf("%s %x", name, sum.Sum(nil)))
	}
	sort.Strings(sums)
	return strings.Join(sums, "\n"), nil
}

// isDumpNoise is a line that differs between two dumps of the same data.
func isDumpNoise(l []byte) bool {
	for _, p := range defaults.BackupDumpNoise {
		if bytes.HasPrefix(l, []byte(p)) {
			return true
		}
	}
	return false
}

// scanLinesKeepEnd splits like bufio.ScanLines but keeps each line's end, so binary payloads
// (a SQLite file) hash byte for byte.
func scanLinesKeepEnd(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i+1], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// copyFile copies src to dir/<its name> through a temporary file, so the copy never holds a
// half-written archive; the file keeps src's permissions.
func copyFile(src, dir string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(src)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op once renamed
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(st.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, filepath.Base(src)))
}

// copyBackup copies the app's newest backup into the backup copy, unless the copy already has
// it or an archive with the same data, then keeps the newest backup_copy_keep there.
func copyBackup(cfg *config.Config, ba *backupApp) error {
	name := ba.name()
	if ba.dir == "" {
		return withHint(fmt.Errorf("%s: can't tell where its backups are: its %s service has no folder mounted at %s",
			name, defaults.BackupService, defaults.BackupMountTarget), "the backup contract mounts BACKUP_LOCATION there; see %s", defaults.BackupContractURL)
	}
	local, err := archivesIn(ba.dir)
	if err != nil {
		return fmt.Errorf("%s: reading its backups in %s: %w", name, ba.dir, err)
	}
	if len(local) == 0 {
		return withHint(fmt.Errorf("%s: no backup in %s to copy", name, ba.dir), "make one with `hl backup %s` (the app must be running)", name)
	}
	newest := local[0]
	dst := filepath.Join(cfg.BackupCopyDir(), name)
	copies, err := archivesIn(dst)
	if err != nil {
		return fmt.Errorf("%s: reading the backup copy %s: %w", name, dst, err)
	}
	switch {
	case len(copies) > 0 && copies[0] == newest:
		say("%s%s is in the copy already%s", dim, newest, reset)
	case len(copies) > 0 && archiveStamp(copies[0]) > archiveStamp(newest):
		say("%sthe copy's %s is newer than %s; nothing copied%s", dim, copies[0], newest, reset)
	default:
		if len(copies) > 0 {
			a, aerr := archiveSums(filepath.Join(ba.dir, newest))
			b, berr := archiveSums(filepath.Join(dst, copies[0]))
			if aerr == nil && berr == nil && a != "" && a == b {
				say("%sunchanged since %s; nothing copied%s", dim, copies[0], reset)
				break
			}
		}
		if err := copyFile(filepath.Join(ba.dir, newest), dst); err != nil {
			return withHint(fmt.Errorf("%s: copying %s to %s: %w", name, newest, dst, err), "check that the folder is there and writable (backup_copy_to in hl.yml)")
		}
		say("%scopied %s to %s%s", green, newest, dst, reset)
		copies = append([]string{newest}, copies...)
	}
	if keep := cfg.BackupCopyKeep; keep > 0 && len(copies) > keep {
		for _, old := range copies[keep:] {
			if err := os.Remove(filepath.Join(dst, old)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s: removing the old copy %s: %w", name, old, err)
			}
			say("%sremoved the old copy %s (backup_copy_keep: %d)%s", dim, old, keep, reset)
		}
	}
	return nil
}

// fromCopy resolves backup (a name, or latest) in the app's backup copy and puts that archive
// into the app's own backup folder, where its backup service can restore it; it returns the
// archive's name.
func fromCopy(cfg *config.Config, ba *backupApp, backup string) (string, error) {
	name := ba.name()
	if cfg.BackupCopyDir() == "" {
		return "", withHint(fmt.Errorf("--from-copy: no backup copy is set up"), "set its folder: `hl set backup_copy_to=<folder>`")
	}
	src := filepath.Join(cfg.BackupCopyDir(), name)
	copies, err := archivesIn(src)
	if err != nil {
		return "", fmt.Errorf("%s: reading the backup copy %s: %w", name, src, err)
	}
	if backup == defaults.BackupLatest {
		if len(copies) == 0 {
			return "", withHint(fmt.Errorf("%s: the backup copy %s has no backups", name, src), "`hl backup %s` makes one and copies it", name)
		}
		backup = copies[0]
	} else if _, err := os.Stat(filepath.Join(src, backup)); err != nil {
		return "", withHint(fmt.Errorf("%s: %s is not in the backup copy %s", name, backup, src), "the copy has: %s", orNone(copies))
	}
	if ba.dir == "" {
		return "", withHint(fmt.Errorf("%s: can't tell where its backups go: its %s service has no folder mounted at %s",
			name, defaults.BackupService, defaults.BackupMountTarget), "copy %s into its BACKUP_LOCATION yourself and restore it by name", backup)
	}
	if _, err := os.Stat(filepath.Join(ba.dir, backup)); err == nil {
		return backup, nil // already there
	}
	if err := copyFile(filepath.Join(src, backup), ba.dir); err != nil {
		return "", fmt.Errorf("%s: copying %s from the backup copy into %s: %w", name, backup, ba.dir, err)
	}
	say("%scopied %s from %s%s", dim, backup, src, reset)
	return backup, nil
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "nothing"
	}
	return strings.Join(names, ", ")
}
