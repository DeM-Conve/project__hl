package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// HostTimeZone is this machine's time zone (an IANA name like Europe/Berlin) and where hl
// read it, or "" when it can't tell. Tests replace it.
var HostTimeZone = hostTimeZone

// hostTimeZone reads $TZ, else the target of /etc/localtime (Linux and macOS link it into a
// zoneinfo folder), else /etc/timezone (Debian and Ubuntu).
func hostTimeZone() (zone, source string) {
	// A TZ starting with ':' names a file, not a zone; a POSIX rule (CET-1CEST) has no '/'
	// but is still something the C library in a container understands.
	if tz := os.Getenv(defaults.TZEnv); tz != "" && !strings.HasPrefix(tz, ":") {
		return tz, "host ($" + defaults.TZEnv + ")"
	}
	if target, err := filepath.EvalSymlinks(defaults.LocalTimeFile); err == nil {
		if _, zone, ok := strings.Cut(filepath.ToSlash(target), defaults.ZoneInfoDir+"/"); ok && zone != "" {
			return zone, "host (" + defaults.LocalTimeFile + ")"
		}
	}
	if b, err := os.ReadFile(defaults.TimeZoneFile); err == nil {
		if zone := strings.TrimSpace(string(b)); zone != "" && !strings.ContainsAny(zone, " \t\n") {
			return zone, "host (" + defaults.TimeZoneFile + ")"
		}
	}
	return "", ""
}

// hostTZ is the TZ hl adds for an app, and its source: the host's time zone, unless the
// shared env, the app's env or the app's own .env already sets TZ.
func (c *Config) hostTZ(name string, a *App) (zone, source string) {
	if _, ok := c.Env[defaults.TZEnv]; ok {
		return "", ""
	}
	if _, ok := a.Env[defaults.TZEnv]; ok {
		return "", ""
	}
	if setsVar(filepath.Join(c.AppDir(a), defaults.AppEnvFile), defaults.TZEnv) {
		return "", ""
	}
	return HostTimeZone()
}

// setsVar reports whether the env file at path has a line setting key (KEY=..., or
// export KEY=...). A file that can't be read sets nothing.
func setsVar(path, key string) bool {
	_, ok := EnvFileValue(path, key)
	return ok
}

// EnvFileValue is the value the env file at path gives key (the last KEY=... or
// export KEY=... line, read as compose does: without surrounding quotes or an inline
// comment), and whether it sets it at all.
func EnvFileValue(path, key string) (value string, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		if k, v, found := strings.Cut(line, "="); found && strings.TrimSpace(k) == key {
			value, ok = envValueText(v), true
		}
	}
	return value, ok
}

// envValueText is the value written after KEY=: what is between the quotes, or, unquoted,
// everything up to a # that follows a blank.
func envValueText(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		for i := 1; i < len(v); i++ {
			switch {
			case v[i] == '\\' && v[0] == '"':
				i++
			case v[i] == v[0]:
				return v[1:i]
			}
		}
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			return strings.TrimSpace(raw[:i])
		}
	}
	return v
}
