// Command check runs the checks to make before every commit and release (there is no CI, on
// purpose). Run it from anywhere in the repository:
//
//	go run ./scripts/check          everything
//	go run ./scripts/check --quick  skip the race detector, golangci-lint and cross builds
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Linters run with `go run`, pinned here; Go downloads the toolchain they need.
const (
	staticcheck = "honnef.co/go/tools/cmd/staticcheck@v0.8.2"
	golangci    = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0"
)

// platforms are the cross builds. Windows builds only to print hl's "not supported" message.
var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"}

func main() {
	quick := flag.Bool("quick", false, "skip the race detector, golangci-lint and cross builds")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "check: unexpected argument:", flag.Arg(0))
		os.Exit(2)
	}
	if err := check(*quick); err != nil {
		fmt.Fprintln(os.Stderr, "check:", err)
		os.Exit(1)
	}
}

// check runs every step in order and stops at the first that fails.
func check(quick bool) error {
	if err := chdirRoot(); err != nil {
		return err
	}

	step("gofmt")
	cmd := exec.Command("gofmt", "-l", ".")
	cmd.Stderr = os.Stderr
	unformatted, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("gofmt: %w", err)
	}
	if len(unformatted) > 0 {
		return fmt.Errorf("not gofmt'ed:\n%s", unformatted)
	}

	step("go vet")
	if err := run(nil, "go", "vet", "./..."); err != nil {
		return err
	}

	step("staticcheck")
	if err := run(nil, "go", "run", staticcheck, "./..."); err != nil {
		return err
	}

	if !quick {
		step("golangci-lint")
		if err := run(nil, "go", "run", golangci, "run", "./..."); err != nil {
			return err
		}
	}

	step("tests")
	test := []string{"test", "-count=1", "./..."}
	if !quick {
		test = append([]string{"test", "-race"}, test[1:]...)
	}
	if err := run(nil, "go", test...); err != nil {
		return err
	}

	if !quick {
		step("builds: " + strings.Join(platforms, " "))
		for _, p := range platforms {
			goos, goarch, _ := strings.Cut(p, "/")
			env := []string{"GOOS=" + goos, "GOARCH=" + goarch}
			if err := run(env, "go", "build", "-o", os.DevNull, "./cmd/hl"); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
		}
	}

	step("all checks passed")
	return nil
}

// chdirRoot moves to the folder that holds go.mod.
func chdirRoot() error {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return fmt.Errorf("go env GOMOD: %w", err)
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return errors.New("run this inside the repository (no go.mod found)")
	}
	return os.Chdir(filepath.Dir(mod))
}

func step(name string) { fmt.Printf("\n==> %s\n", name) }

// run runs a command with env added to this one's, its output going to the terminal.
func run(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}
