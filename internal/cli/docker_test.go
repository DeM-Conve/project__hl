package cli

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/config"
)

func TestDockerHint(t *testing.T) {
	for msg, want := range map[string]string{
		"Got permission denied while trying to connect to the Docker daemon socket":                "docker group",
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock":                       "start Docker",
		"failed to connect to the docker API at tcp://10.0.0.9:2375; check if the path is correct": "start Docker",
		"Bind for 0.0.0.0:80 failed: port is already allocated":                                    "hl set proxy port=",
		"yaml: unknown tag !reset":                                               "v2.24",
		"Pool overlaps with other one on this address space":                     "proxy.subnet",
		"could not find an available, non-overlapping IPv4 address pool":         "docker network prune",
		"network hl-proxy declared as external, but could not be found":          "hl up proxy",
		`Conflict. The container name "/x" is already in use by container "abc"`: "docker rm -f",
		"pull access denied for nope, repository does not exist":                 "docker login",
		"write /var/lib/docker/x: no space left on device":                       "disk is full",
		"something else entirely":                                                "",
	} {
		if got := dockerHint(msg); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: hint %q, want it to mention %q", msg, got, want)
		}
	}
}

func TestPortChecks(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = l.Close() }()
	port := l.Addr().(*net.TCPAddr).Port
	if !addrInUse("127.0.0.1", port) {
		t.Error("a listening port is in use")
	}
	l2, _ := net.Listen("tcp", "127.0.0.1:0")
	free := l2.Addr().(*net.TCPAddr).Port
	_ = l2.Close()
	if addrInUse("127.0.0.1", free) {
		t.Error("a closed port is free")
	}

	// The program is named by lsof when docker doesn't know it.
	f := newFake(t)
	if err := os.Symlink(filepath.Join(f.bin, "docker"), filepath.Join(f.bin, "lsof")); err != nil {
		t.Fatal(err)
	}
	f.on(rule{Name: "lsof", Match: []string{"-iTCP:8080"}, Stdout: "p4242\ncnginx\n"})
	if got := whoUses(context.Background(), 8080); got != "nginx (pid 4242)" {
		t.Errorf("whoUses = %q", got)
	}
	if got := whoUses(context.Background(), 9999); got != "" {
		t.Errorf("unknown = %q", got)
	}
}

func TestSubnets(t *testing.T) {
	cidr := func(s string) *net.IPNet { _, n, _ := net.ParseCIDR(s); return n }
	if !overlaps(cidr("172.30.0.0/16"), cidr("172.30.5.0/24")) || overlaps(cidr("172.30.0.0/16"), cidr("172.31.0.0/16")) {
		t.Error("overlaps")
	}
	used := []*net.IPNet{cidr("172.31.0.0/16"), cidr("172.30.1.0/24")}
	if got := freeSubnet(used); got != "172.29.0.0/16" {
		t.Errorf("freeSubnet = %q", got)
	}
	var all []*net.IPNet
	for i := 16; i <= 31; i++ {
		all = append(all, cidr("172."+strconv.Itoa(i)+".0.0/16"))
	}
	if freeSubnet(all) != "" {
		t.Error("nothing is free")
	}

	f := newFake(t)
	cfg := &config.Config{Dir: f.home, Proxy: config.Proxy{Project: "hl-proxy", Network: "hl-proxy", Subnet: "172.30.0.0/16"}}
	f.on(rule{Match: []string{"network ls"}, Stdout: "id1\n"})
	f.on(rule{Match: []string{"network inspect", "id1"}, Stdout: "hl-proxy\t172.29.0.0/16 \n"})
	f.on(rule{Match: []string{"ps --all", "network=hl-proxy"}, Stdout: "hl-proxy-traefik-1\thl-proxy\n"})
	err := checkNetwork(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "exists with subnet 172.29.0.0/16") || !strings.Contains(hintFor(err), "hl down") {
		t.Errorf("existing network with another subnet: %v / %s", err, hintFor(err))
	}
	cfg.Proxy.Network, cfg.Proxy.Subnet = "another", "192.168.0.0/16"
	hostSubnets = func() []*net.IPNet { return []*net.IPNet{cidr("192.168.1.0/24")} }
	err = checkNetwork(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "this machine's network 192.168.1.0/24") {
		t.Errorf("host network clash: %v", err)
	}
	cfg.Proxy.Subnet = "10.99.0.0/16"
	if err := checkNetwork(context.Background(), cfg); err != nil {
		t.Errorf("free subnet: %v", err)
	}
	// The proxy network's own bridge (br-<id>) is a host interface too: not a clash.
	f = newFake(t)
	cfg.Proxy.Network, cfg.Proxy.Subnet = "hl-proxy", "172.31.0.0/16"
	hostSubnets = func() []*net.IPNet {
		ip, n, _ := net.ParseCIDR("172.31.0.1/16")
		return []*net.IPNet{{IP: ip, Mask: n.Mask}}
	}
	f.on(rule{Match: []string{"network ls"}, Stdout: "id1\n"})
	f.on(rule{Match: []string{"network inspect", "id1"}, Stdout: "hl-proxy\t172.31.0.0/16 \n"})
	if err := checkNetwork(context.Background(), cfg); err != nil {
		t.Errorf("proxy network's own bridge: %v", err)
	}
	cfg.Proxy.Subnet = ""
	if err := checkNetwork(context.Background(), cfg); err != nil {
		t.Errorf("no subnet: %v", err)
	}
}

// A proxy network left over with another subnet is replaced when nothing uses it, and
// `down` removes it even with no proxy container left.
func TestStaleProxyNetwork(t *testing.T) {
	for _, tc := range []struct {
		name, label, users, hint string
		removed                  bool
	}{
		{"unused", "hl-proxy", "", "`hl up` replaces it", true},
		{"not hl's", "", "", "`docker network rm hl-proxy`", false},
		{"own containers", "hl-proxy", "hl-a-web-1\thl-a\n", "`hl down`", false},
		{"foreign container", "hl-proxy", "other\t\n", "`docker network disconnect -f hl-proxy other`", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			cfg := &config.Config{Dir: f.home, Apps: map[string]*config.App{"a": {}},
				Proxy: config.Proxy{Project: "hl-proxy", Network: "hl-proxy", Subnet: "172.30.0.0/16"}}
			f.on(rule{Match: []string{"network ls"}, Stdout: "id1\n"})
			f.on(rule{Match: []string{"network inspect", "id1"}, Stdout: "hl-proxy\t172.31.0.0/16 \n"})
			f.on(rule{Match: []string{"network inspect", "Labels"}, Stdout: tc.label + "\n"})
			f.on(rule{Match: []string{"ps --all", "network=hl-proxy"}, Stdout: tc.users})
			if h := staleNetworkFix(context.Background(), cfg); !strings.Contains(h, tc.hint) {
				t.Errorf("hint = %q, want %q", h, tc.hint)
			}
			if err := replaceStaleNetwork(context.Background(), cfg); err != nil {
				t.Fatal(err)
			}
			if got := len(f.find("network rm hl-proxy")) == 1; got != tc.removed {
				t.Errorf("removed = %v, want %v", got, tc.removed)
			}
		})
	}
}

// A homelab nested inside another's folder, or whose path only ends like this one's, is not
// this one; this one's generated file anywhere in the list is.
func TestOwnerIsAPathPrefix(t *testing.T) {
	cfg := &config.Config{Dir: "/srv/lab"}
	for files, want := range map[string]string{
		"/srv/lab/generated/proxy/compose.yml":                                          "",
		"/code/blog/compose.yml,/srv/lab/apps/blog/generated/override.yml":              "",
		"/code/blog/compose.yml,/srv/lab/nest/srv/lab/apps/blog/generated/override.yml": "/srv/lab/nest/srv/lab",
		"/mnt/srv/lab/generated/proxy/compose.yml":                                      "/mnt/srv/lab",
	} {
		inv := &inventory{byProject: map[string][]container{"p": {{configFiles: files}}}}
		got := inv.owner(cfg, "p")
		// homelabOf reads the last .hl/ path out of the whole label.
		if (want == "") != (got == "") || !strings.HasSuffix(got, want) {
			t.Errorf("owner(%q) = %q, want %q", files, got, want)
		}
	}
}
