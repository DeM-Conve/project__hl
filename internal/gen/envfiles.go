package gen

import (
	"sort"
	"strconv"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// EnvFiles is a compose file that replaces from by to in the services' env_file lists, "" when no
// service has it.
func EnvFiles(services map[string][]compose.EnvFile, from, to string) string {
	names := make([]string, 0, len(services))
	for n, files := range services {
		for _, f := range files {
			if f.Path == from {
				names = append(names, n)
				break
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# " + defaults.GeneratedMark + ": these services load the homelab's .env, not the app's own.\nservices:\n")
	for _, n := range names {
		b.WriteString("  " + quote(n) + ":\n    env_file: !override\n")
		for _, f := range services[n] {
			if f.Path == from {
				f.Path = to
			}
			// Compose files expand $NAME: $$ is a dollar sign.
			b.WriteString("      - path: " + quote(strings.ReplaceAll(f.Path, "$", "$$")) + "\n")
			if f.Required != nil {
				b.WriteString("        required: " + strconv.FormatBool(*f.Required) + "\n")
			}
			if f.Format != "" {
				b.WriteString("        format: " + quote(f.Format) + "\n")
			}
		}
	}
	return b.String()
}
