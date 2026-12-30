package config

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
)

// envName is a variable name compose can use.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// plainValue needs no quotes in an env file.
var plainValue = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]+$`)

// ValidEnvName is an error when key can't be a variable's name. It doesn't repeat key, which
// may be a value typed in the wrong place.
func ValidEnvName(key string) error {
	if !envName.MatchString(key) {
		return errors.New("not a variable name: letters, digits and _ only, not starting with a digit")
	}
	return nil
}

// envEntry is one variable of an env file: its lines are [from, to).
type envEntry struct {
	name     string
	from, to int
}

// envEntries finds the variables in an env file's lines. A quoted value may span lines (a key in
// PEM format), so the lines after its first are never taken for variables.
func envEntries(lines []string) []envEntry {
	var out []envEntry
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		l = strings.TrimSpace(strings.TrimPrefix(l, "export "))
		cut := strings.IndexAny(l, "=:")
		if strings.HasPrefix(l, "#") || cut < 0 {
			continue
		}
		e := envEntry{name: strings.TrimSpace(l[:cut]), from: i, to: i + 1}
		if v := strings.TrimSpace(l[cut+1:]); v != "" && (v[0] == '"' || v[0] == '\'') {
			for rest := v[1:]; !closes(rest, v[0]) && e.to < len(lines); e.to++ {
				rest = lines[e.to]
			}
		}
		i = e.to - 1
		if envName.MatchString(e.name) {
			out = append(out, e)
		}
	}
	return out
}

// closes reports whether s has the closing quote q.
func closes(s string, q byte) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case q:
			return true
		}
	}
	return false
}

// EnvNames are the names of the variables the env file at path sets, sorted; never their values.
func EnvNames(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range envEntries(strings.Split(string(b), "\n")) {
		out = append(out, e.name)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// SetEnvFile sets key to *value in the env file at path, or removes it with a nil value, leaving
// the other lines as they are. The file ends up readable by its owner only. It reports whether
// key was there.
func SetEnvFile(path, key string, value *string) (had bool, err error) {
	if err := ValidEnvName(key); err != nil {
		return false, err
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	lines := splitLines(b)
	var out []string
	next, at := 0, -1
	for _, e := range envEntries(lines) {
		if e.name != key {
			continue
		}
		had = true
		out = append(out, lines[next:e.from]...)
		if at < 0 {
			at = len(out)
		}
		next = e.to
	}
	out = append(out, lines[next:]...)
	if value == nil && !had {
		return false, nil
	}
	if value != nil {
		q, err := quoteEnv(*value)
		if err != nil {
			return had, err
		}
		if at < 0 {
			at = len(out)
		}
		out = slices.Insert(out, at, key+"="+q)
	}
	text := strings.Join(out, "\n")
	if text != "" {
		text += "\n"
	}
	return had, writeSecret(path, []byte(text))
}

// quoteEnv writes a value so that compose reads it back unchanged. In double quotes: compose
// doesn't end a single-quoted value whose last character is a backslash.
func quoteEnv(v string) (string, error) {
	if v == "" || plainValue.MatchString(v) {
		return v, nil
	}
	if strings.ContainsAny(v, "\x00\r") {
		return "", errors.New("the value has a character an env file can't hold")
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\n", `\n`).Replace(v) + `"`, nil
}
