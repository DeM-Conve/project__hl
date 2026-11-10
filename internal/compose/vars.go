package compose

import (
	"context"
	"encoding/json"
	"fmt"
)

// Variables are the variables the project's compose files refer to, read from
// `docker compose config --no-interpolate`: ${X}, ${X:-default} and the other
// ${X...} forms, $X, and names passed through from the environment without a
// value (environment: [X], build args). $$X is a literal and doesn't count.
func (p *Project) Variables(ctx context.Context) (map[string]bool, error) {
	out, err := p.Output(ctx, "config", "--format", "json", "--no-interpolate")
	if err != nil {
		return nil, err
	}
	return Variables(out)
}

// Variables are the variables a not interpolated compose model (JSON) refers to.
func Variables(model []byte) (map[string]bool, error) {
	var v any
	if err := json.Unmarshal(model, &v); err != nil {
		return nil, fmt.Errorf("reading docker compose config: %w", err)
	}
	vars := map[string]bool{}
	walkVars(v, "", vars)
	return vars, nil
}

// walkVars adds the references in v, the value of key, to vars.
func walkVars(v any, key string, vars map[string]bool) {
	passed := key == "environment" || key == "args" // values taken from the environment by name
	switch v := v.(type) {
	case string:
		Refs(v, vars)
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok && passed && isName(s) {
				vars[s] = true
			}
			walkVars(e, "", vars)
		}
	case map[string]any:
		for k, e := range v {
			if e == nil && passed && isName(k) {
				vars[k] = true
			}
			Refs(k, vars)
			walkVars(e, k, vars)
		}
	}
}

// Refs adds the names s refers to as $X or ${X...} to vars.
func Refs(s string, vars map[string]bool) {
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' { // $$ is a literal $
			i++
			continue
		}
		rest := s[i+1:]
		if len(rest) > 0 && rest[0] == '{' {
			rest = rest[1:]
		}
		n := 0
		for n < len(rest) && (rest[n] == '_' || isAlnum(rest[n])) {
			n++
		}
		if n > 0 && !isDigit(rest[0]) {
			vars[rest[:n]] = true
		}
	}
}

func isName(s string) bool {
	if s == "" || isDigit(s[0]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '_' && !isAlnum(s[i]) {
			return false
		}
	}
	return true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
