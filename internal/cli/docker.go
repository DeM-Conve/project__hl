package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// docker runs `docker <args>` and returns its stdout. A failure carries the
// end of docker's error output, so the message says what went wrong.
func docker(ctx context.Context, args ...string) (string, error) {
	return run2(ctx, "docker", args...)
}

func run2(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := compose.Exec(ctx, cmd)
	var ce *compose.Error
	if errors.As(err, &ce) && ce.Stderr != "" {
		return out.String(), &detailError{err: err, detail: lastLines(ce.Stderr, 3)}
	}
	return out.String(), err
}

// detailError adds the command's own error output to its message.
type detailError struct {
	err    error
	detail string
}

func (e *detailError) Error() string { return e.err.Error() + ": " + e.detail }
func (e *detailError) Unwrap() error { return e.err }

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// unreachableError is Docker not answering hl's first question (daemon down,
// no permission, docker missing), so nothing else can be asked either.
type unreachableError struct{ err error }

func (e *unreachableError) Error() string { return e.err.Error() }
func (e *unreachableError) Unwrap() error { return e.err }

// container is one container of a compose project, as `docker ps` sees it.
type container struct {
	project, service, state, status, configFiles, name string
	// contract is the container's backup.contract label: set on an app's backup service.
	contract string
}

// inventory is every compose container on this Docker, by project.
type inventory struct {
	byProject map[string][]container
}

// containers lists every compose container (one `docker ps` for the whole command).
func containers(ctx context.Context) (*inventory, error) {
	format := strings.Join([]string{
		`{{.Label "` + defaults.ComposeProjectLabel + `"}}`,
		`{{.Label "` + defaults.ComposeServiceLabel + `"}}`,
		"{{.State}}", "{{.Status}}",
		`{{.Label "` + defaults.ComposeConfigFilesLabel + `"}}`,
		"{{.Names}}",
		`{{.Label "` + defaults.BackupContractLabel + `"}}`,
	}, "\t")
	out, err := docker(ctx, "ps", "--all", "--filter", "label="+defaults.ComposeProjectLabel, "--format", format)
	if err != nil {
		return nil, &unreachableError{err}
	}
	inv := &inventory{byProject: map[string][]container{}}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, "\t")
		if len(f) < 6 {
			continue
		}
		c := container{project: f[0], service: f[1], state: f[2], status: f[3], configFiles: f[4], name: f[5]}
		if len(f) > 6 {
			c.contract = f[6]
		}
		inv.byProject[c.project] = append(inv.byProject[c.project], c)
	}
	for _, cs := range inv.byProject {
		sort.Slice(cs, func(i, j int) bool { return cs[i].name < cs[j].name })
	}
	return inv, nil
}

func (inv *inventory) of(project string) []container {
	if inv == nil {
		return nil
	}
	return inv.byProject[project]
}

// hasContract reports whether a container of the project carries the backup contract label
// (its backup service, which runs the schedule while the app is up).
func (inv *inventory) hasContract(project string) bool {
	for _, c := range inv.of(project) {
		if c.contract != "" {
			return true
		}
	}
	return false
}

// running reports whether any container of the project is up.
func (inv *inventory) running(project string) bool {
	for _, c := range inv.of(project) {
		if c.state == "running" {
			return true
		}
	}
	return false
}

// owner is the homelab folder whose generated files a project was started
// from, "" when it is this homelab's (or unknown).
func (inv *inventory) owner(cfg *config.Config, project string) string {
	// A prefix, not a substring: another homelab may live inside this one's folder, or in one
	// whose path ends like this one's.
	dirs := []string{cfg.Dir}
	if real, err := filepath.EvalSymlinks(cfg.Dir); err == nil {
		dirs = append(dirs, real)
	}
	var mine []string
	for _, d := range dirs {
		// Containers an earlier hl started are this homelab's too.
		for _, state := range []string{defaults.StateDir, defaults.OldStateDir} {
			mine = append(mine, filepath.Join(d, state)+string(filepath.Separator))
		}
	}
	for _, c := range inv.of(project) {
		if c.configFiles == "" {
			continue
		}
		// The label joins the files with commas, which a path may contain too: look for a file
		// that starts with our folder rather than splitting.
		ours := inState(cfg, c.configFiles)
		for _, m := range mine {
			if strings.HasPrefix(c.configFiles, m) || strings.Contains(c.configFiles, ","+m) {
				ours = true
			}
		}
		if !ours {
			// Started through a symlink to this folder: still this homelab.
			if other := homelabOf(c.configFiles); !sameFolder(other, cfg.Dir) {
				return other
			}
		}
	}
	return ""
}

// inState reports whether a path (or a list of them) is in the homelab's config.StateRoot, also
// under another user's or $XDG_STATE_HOME's state folder (sudo, cron), which may not be readable:
// the folder's name has the hash of the homelab's path.
func inState(cfg *config.Config, paths string) bool {
	sep := string(filepath.Separator)
	return strings.Contains(paths, sep+filepath.Join(defaults.UserStateDir, filepath.Base(cfg.StateRoot()))+sep)
}

// homelabOf finds the homelab folder in a config_files label, whose last file is one hl
// generated, in a config.StateRoot (apps/<app>/<file> or proxy/<file>). An earlier hl had them in
// <homelab>/apps/<app>/generated/<file>, or <homelab>/generated/<app>/<file> (the proxy, and apps
// in the old layout). The label itself when it is none of these.
func homelabOf(configFiles string) string {
	// The file starts after the last comma that an absolute path follows.
	dir := filepath.Dir(configFiles[strings.LastIndex(configFiles, ","+string(filepath.Separator))+1:])
	for _, root := range []string{filepath.Dir(dir), filepath.Dir(filepath.Dir(dir))} {
		if home := config.StateOwner(root); home != "" {
			return home
		}
	}
	if dir := filepath.Dir(configFiles); filepath.Base(dir) == defaults.StateDir {
		if apps := filepath.Dir(filepath.Dir(dir)); filepath.Base(apps) == defaults.AppsDir {
			home := filepath.Dir(apps)
			return home[strings.LastIndex(home, ","+string(filepath.Separator))+1:]
		}
	}
	// By position, not by searching for the name: an app may be called "generated".
	state := filepath.Dir(filepath.Dir(configFiles))
	if base := filepath.Base(state); base != defaults.StateDir && base != defaults.OldStateDir {
		return configFiles
	}
	home := filepath.Dir(state)
	return home[strings.LastIndex(home, ","+string(filepath.Separator))+1:]
}

// mine fails when another homelab runs the same compose project, so hl never
// stops or replaces it.
func (inv *inventory) mine(cfg *config.Config, project, what string) error {
	other := inv.owner(cfg, project)
	if other == "" || inv.movedFrom(project, other) {
		return nil
	}
	return withHint(fmt.Errorf("%s: Docker project %s belongs to another homelab (%s)", what, project, other),
		"two homelabs on one Docker need different names: give this one a name (%s), "+
			"or stop the other one (`hl --home %q down`)", nameHowTo, other)
}

// movedFrom reports whether the project's containers are leftovers of a homelab that is no
// longer in other (it was moved): no hl.yml there, and none of them runs.
func (inv *inventory) movedFrom(project, other string) bool {
	if _, err := os.Stat(filepath.Join(other, config.FileName)); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for _, c := range inv.of(project) {
		if c.state != "exited" && c.state != "created" && c.state != "dead" {
			return false
		}
	}
	return true
}

// checkPort fails when something else listens on the proxy's address.
func checkPort(ctx context.Context, cfg *config.Config) error {
	bind, port := cfg.Proxy.Bind, cfg.Proxy.Port
	if !portInUse(bind, port) {
		return nil
	}
	who := whoUses(ctx, port)
	if who == "" {
		who = "another program"
	}
	hint := "stop it, or move the proxy to a free port: `hl set proxy port=<port>`"
	if free := freePort(bind); free != 0 {
		hint = fmt.Sprintf("stop it, or move the proxy to a free port: `hl set proxy port=%d` (%d is free)", free, free)
	}
	return withHint(fmt.Errorf("port %d on %s is already in use by %s", port, bind, who), "%s", hint)
}

// addrInUse tries to listen on the address; when that isn't allowed (a low
// port without privileges) it tries to connect instead.
func addrInUse(bind string, port int) bool {
	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	l, err := net.Listen("tcp", addr)
	if err == nil {
		_ = l.Close()
		return false
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	host := bind
	if ip := net.ParseIP(bind); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// freePort suggests a port near the usual alternatives that is free.
func freePort(bind string) int {
	for _, p := range defaults.AltPorts {
		if !portInUse(bind, p) {
			return p
		}
	}
	return 0
}

// proxyNamesTaken says why a new homelab can't use cfg's proxy project and network: another
// homelab runs that project, or the network exists already. "" when they are free, or when
// Docker can't tell.
func proxyNamesTaken(ctx context.Context, cfg *config.Config) string {
	inv, err := containers(ctx)
	if err != nil {
		return ""
	}
	project := cfg.ProxyProject()
	if other := inv.owner(cfg, project); other != "" {
		return fmt.Sprintf("the homelab in %s runs %s", other, project)
	}
	if len(inv.of(project)) > 0 {
		return "" // started from this folder before: its own
	}
	if _, err := docker(ctx, "network", "inspect", "--format", "{{.Name}}", cfg.Proxy.Network); err == nil {
		return fmt.Sprintf("Docker network %s exists already", cfg.Proxy.Network)
	}
	return ""
}

var ssUserRE = regexp.MustCompile(`\(\("([^"]+)",pid=(\d+)`)

// whoUses names what listens on a port: a Docker container, else the process
// lsof or ss can see (only your own without root). "" when unknown.
func whoUses(ctx context.Context, port int) string {
	if out, err := docker(ctx, "ps", "--filter", "publish="+strconv.Itoa(port), "--format", "{{.Names}}"); err == nil {
		if names := strings.Fields(out); len(names) > 0 {
			return "Docker container " + strings.Join(names, ", ")
		}
	}
	if _, err := exec.LookPath("lsof"); err == nil {
		out, _ := run2(ctx, "lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fpc")
		var pid, cmd string
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "p") && pid == "" {
				pid = l[1:]
			}
			if strings.HasPrefix(l, "c") && cmd == "" {
				cmd = l[1:]
			}
		}
		if cmd != "" {
			return fmt.Sprintf("%s (pid %s)", cmd, pid)
		}
	}
	if _, err := exec.LookPath("ss"); err == nil {
		out, _ := run2(ctx, "ss", "-Hltnp", "sport = :"+strconv.Itoa(port))
		if m := ssUserRE.FindStringSubmatch(out); m != nil {
			return fmt.Sprintf("%s (pid %s)", m[1], m[2])
		}
	}
	return ""
}

// dockerNetwork is one Docker network and its subnets.
type dockerNetwork struct {
	name    string
	subnets []*net.IPNet
}

func networks(ctx context.Context) ([]dockerNetwork, error) {
	ids, err := docker(ctx, "network", "ls", "--quiet")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ids) == "" {
		return nil, nil
	}
	args := append([]string{"network", "inspect", "--format", "{{.Name}}\t{{range .IPAM.Config}}{{.Subnet}} {{end}}"}, strings.Fields(ids)...)
	out, err := docker(ctx, args...)
	if err != nil {
		return nil, err
	}
	var nets []dockerNetwork
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		name, subnets, _ := strings.Cut(l, "\t")
		n := dockerNetwork{name: strings.TrimSpace(name)}
		for _, s := range strings.Fields(subnets) {
			if _, ipn, err := net.ParseCIDR(s); err == nil {
				n.subnets = append(n.subnets, ipn)
			}
		}
		nets = append(nets, n)
	}
	return nets, nil
}

func overlaps(a, b *net.IPNet) bool { return a.Contains(b.IP) || b.Contains(a.IP) }

// checkNetwork fails when proxy.subnet can't be used: the proxy network
// exists with another subnet, or the subnet overlaps another Docker network
// or this machine's own networks.
func checkNetwork(ctx context.Context, cfg *config.Config) error {
	if cfg.Proxy.Subnet == "" {
		return nil
	}
	_, want, err := net.ParseCIDR(cfg.Proxy.Subnet)
	if err != nil {
		return err
	}
	nets, err := networks(ctx)
	if err != nil {
		return err
	}
	var used []*net.IPNet
	for _, n := range nets {
		if n.name == cfg.Proxy.Network {
			if len(n.subnets) > 0 && n.subnets[0].String() != want.String() {
				return withHint(fmt.Errorf("network %s exists with subnet %s, but proxy.subnet is %s", n.name, n.subnets[0], want),
					"%s", staleNetworkFix(ctx, cfg))
			}
			continue
		}
		for _, s := range n.subnets {
			used = append(used, s)
			if overlaps(s, want) {
				return withHint(fmt.Errorf("proxy.subnet %s overlaps Docker network %s (%s)", want, n.name, s),
					"%s", subnetFix(cfg, used, nets))
			}
		}
	}
	// A Docker network shows up on the host as its bridge (br-<id>, docker0):
	// that is Docker's own, already checked above (or the proxy network itself).
	docker := map[string]bool{}
	for _, n := range nets {
		for _, s := range n.subnets {
			docker[s.String()] = true
		}
	}
	for _, s := range hostSubnets() {
		if docker[(&net.IPNet{IP: s.IP.Mask(s.Mask), Mask: s.Mask}).String()] {
			continue
		}
		if overlaps(s, want) {
			return withHint(fmt.Errorf("proxy.subnet %s overlaps this machine's network %s", want, s),
				"%s", subnetFix(cfg, append(used, s), nets))
		}
	}
	return nil
}

// networkUsers are the containers on the proxy network, stopped ones too (`network
// inspect` lists only running ones), and those of them this homelab doesn't run.
func networkUsers(ctx context.Context, cfg *config.Config) (names, foreign []string, err error) {
	out, err := docker(ctx, "ps", "--all", "--filter", "network="+cfg.Proxy.Network,
		"--format", "{{.Names}}\t{{.Label \""+defaults.ComposeProjectLabel+"\"}}")
	if err != nil {
		return nil, nil, err
	}
	mine := map[string]bool{cfg.ProxyProject(): true}
	for n := range cfg.Apps {
		mine[cfg.ProjectName(n)] = true
	}
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		name, project, _ := strings.Cut(l, "\t")
		if name == "" {
			continue
		}
		names = append(names, name)
		if !mine[project] {
			foreign = append(foreign, name)
		}
	}
	return names, foreign, nil
}

// ownNetwork reports whether compose made the proxy network for this proxy project.
func ownNetwork(ctx context.Context, cfg *config.Config) bool {
	out, err := docker(ctx, "network", "inspect", "--format",
		"{{index .Labels \""+defaults.ComposeProjectLabel+"\"}}", cfg.Proxy.Network)
	return err == nil && strings.TrimSpace(out) == cfg.ProxyProject()
}

// removeUnusedNetwork removes the proxy network when hl's proxy made it and no
// container uses it. Compose leaves such a network behind, and keeps its old subnet.
func removeUnusedNetwork(ctx context.Context, cfg *config.Config) error {
	if !ownNetwork(ctx, cfg) {
		return nil
	}
	users, _, err := networkUsers(ctx, cfg)
	if err != nil || len(users) > 0 {
		return err
	}
	if _, err := docker(ctx, "network", "rm", cfg.Proxy.Network); err != nil {
		return fmt.Errorf("removing the unused network %s: %w", cfg.Proxy.Network, err)
	}
	return nil
}

// replaceStaleNetwork removes an unused proxy network whose subnet isn't
// proxy.subnet any more, so that compose creates it again.
func replaceStaleNetwork(ctx context.Context, cfg *config.Config) error {
	_, want, err := net.ParseCIDR(cfg.Proxy.Subnet)
	if err != nil {
		return nil // no subnet set, or a bad one: checkNetwork says so
	}
	nets, err := networks(ctx)
	if err != nil {
		return err
	}
	for _, n := range nets {
		if n.name == cfg.Proxy.Network && len(n.subnets) > 0 && n.subnets[0].String() != want.String() {
			return removeUnusedNetwork(ctx, cfg)
		}
	}
	return nil
}

// staleNetworkFix is the one step that gets rid of a proxy network with the wrong subnet.
func staleNetworkFix(ctx context.Context, cfg *config.Config) string {
	rm := "`docker network rm " + cfg.Proxy.Network + "`, then `hl up`"
	users, foreign, err := networkUsers(ctx, cfg)
	switch {
	case err != nil:
		return "stop everything with `hl down`, then `hl up`"
	case len(users) == 0 && ownNetwork(ctx, cfg):
		return "nothing uses it: `hl up` replaces it"
	case len(users) == 0:
		return "hl didn't create it and nothing uses it: " + rm
	case len(foreign) == 0:
		return "stop everything with `hl down`, then `hl up`"
	}
	cmds := make([]string, len(foreign))
	for i, c := range foreign {
		cmds[i] = "docker network disconnect -f " + cfg.Proxy.Network + " " + c
	}
	return "containers hl doesn't run are on it; disconnect them: `" + strings.Join(cmds, " && ") + "`, then `hl down && hl up`"
}

func subnetFix(cfg *config.Config, used []*net.IPNet, nets []dockerNetwork) string {
	for _, n := range nets {
		used = append(used, n.subnets...)
	}
	used = append(used, hostSubnets()...)
	if free := freeSubnet(used); free != "" {
		return fmt.Sprintf("use a free one: `hl set proxy subnet=%s`, or let Docker pick: `hl set proxy subnet=`", free)
	}
	return "use another: `hl set proxy subnet=<subnet>`, or let Docker pick: `hl set proxy subnet=`"
}

// hostSubnets are the networks of this machine's interfaces; tests replace it.
var hostSubnets = func() []*net.IPNet {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() {
			out = append(out, ipn)
		}
	}
	return out
}

// freeSubnet is a private /16 that overlaps none of used, "" if none is.
func freeSubnet(used []*net.IPNet) string {
	for i := 31; i >= 16; i-- {
		_, c, _ := net.ParseCIDR(fmt.Sprintf("172.%d.0.0/16", i))
		ok := true
		for _, u := range used {
			if overlaps(c, u) {
				ok = false
				break
			}
		}
		if ok {
			return c.String()
		}
	}
	return ""
}
