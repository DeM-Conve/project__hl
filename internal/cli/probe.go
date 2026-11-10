package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// Reachability: one HTTP GET per routed app through the proxy, the way a
// browser would open its URL, so hl can say whether the URL works and not
// only whether the containers run.

// Probe results that mean "not there yet": up --wait waits them out.
const (
	reachNoRoute  = "no route"
	reachStarting = "starting"
)

// reach is what one probe found.
type reach struct {
	text string // for the REACH column: "ok 200", "no route", "bad gateway", ...
	ok   bool
	hint string // what to do, when not ok
}

// response is the part of an HTTP response a probe looks at.
type response struct {
	code     int
	location string
	ctype    string
	server   string
	body     []byte
}

// prober sends the probes for one command run.
type prober struct {
	cfg     *config.Config
	base    string // http://<bind>:<port>
	client  *http.Client
	noRoute *response // Traefik's own 404, nil when it couldn't be fetched
}

// probeAddr is where the proxy answers on this machine: proxy.bind:port,
// loopback for an unspecified bind. Tests replace it.
var probeAddr = func(cfg *config.Config) string {
	host := cfg.Proxy.Bind
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
		if ip.To4() == nil {
			host = "::1"
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(cfg.Proxy.Port))
}

// newProber is nil when the proxy isn't running (nothing to probe through).
func newProber(ctx context.Context, cfg *config.Config, inv *inventory) *prober {
	if inv == nil || !inv.running(cfg.ProxyProject()) || inv.owner(cfg, cfg.ProxyProject()) != "" {
		return nil
	}
	p := &prober{
		cfg:  cfg,
		base: "http://" + probeAddr(cfg),
		client: &http.Client{
			Timeout: defaults.ProbeTimeout,
			// The proxy is on this machine: never through an HTTP proxy.
			Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
			// A redirect is an answer; where it points is checked, not followed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	// Traefik's answer for a request no router matches, to tell it from an app's own 404.
	if r, err := p.get(ctx, defaults.ProbeNoRouteHost, defaults.ProbeNoRoutePath); err == nil && r.code == http.StatusNotFound {
		p.noRoute = r
	}
	return p
}

func (p *prober) get(ctx context.Context, host, path string) (*response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Host = host
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, defaults.ProbeBodyLimit))
	return &response{code: resp.StatusCode, location: resp.Header.Get("Location"),
		ctype: resp.Header.Get("Content-Type"), server: resp.Header.Get("Server"), body: body}, nil
}

// isNoRoute reports whether r is Traefik's own 404 rather than the app's.
func (p *prober) isNoRoute(r *response) bool {
	if r.code != http.StatusNotFound {
		return false
	}
	if p.noRoute != nil {
		return r.ctype == p.noRoute.ctype && r.server == p.noRoute.server && bytes.Equal(r.body, p.noRoute.body)
	}
	return r.server == "" && strings.TrimSpace(string(r.body)) == "404 page not found"
}

// all probes the apps in parallel. Apps not behind the proxy or not running
// are left out; so is everything when p is nil.
func (p *prober) all(ctx context.Context, inv *inventory, names []string) map[string]reach {
	out := map[string]reach{}
	if p == nil {
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, n := range names {
		a := p.cfg.Apps[n]
		pn := p.cfg.ProjectName(n)
		if a == nil || p.cfg.Routing(a) == config.RoutingNone || !inv.running(pn) || inv.owner(p.cfg, pn) != "" {
			continue
		}
		starting := false
		for _, c := range inv.of(pn) {
			starting = starting || health(c) == "starting" || c.state == "restarting"
		}
		wg.Add(1)
		go func(n string, a *config.App, starting bool) {
			defer wg.Done()
			r := p.one(ctx, n, a, starting)
			mu.Lock()
			out[n] = r
			mu.Unlock()
		}(n, a, starting)
	}
	wg.Wait()
	return out
}

// one probes an app's URL and says what a browser would get.
func (p *prober) one(ctx context.Context, name string, a *config.App, starting bool) reach {
	prefix := p.cfg.Prefix(name, a)
	r, err := p.get(ctx, p.cfg.Host(name, a), prefix+"/")
	var nerr net.Error
	switch {
	case errors.As(err, &nerr) && nerr.Timeout():
		return reach{text: "timeout", hint: fmt.Sprintf("no answer within %s - see `hl logs %s`", defaults.ProbeTimeout, name)}
	case err != nil:
		return reach{text: "error", hint: firstLine(err.Error())}
	case p.isNoRoute(r) && starting:
		return reach{text: reachStarting, hint: "its healthcheck hasn't passed yet; the proxy routes it once it does"}
	case p.isNoRoute(r):
		return reach{text: reachNoRoute, hint: fmt.Sprintf("the proxy has no route for it - `hl up %s` applies hl.yml; `hl logs %s` if its container keeps restarting", name, name)}
	case r.code == http.StatusBadGateway || r.code == http.StatusServiceUnavailable || r.code == http.StatusGatewayTimeout:
		port := "the port hl forwards to"
		if a.Port != 0 {
			port = "port " + strconv.Itoa(a.Port)
		}
		return reach{text: "bad gateway", hint: fmt.Sprintf("the app doesn't answer on %s - check apps.%s.port and service, or `hl logs %s`", port, name, name)}
	}
	if prefix != "" {
		if out := leaves(r, p.cfg.Host(name, a), prefix); out != "" {
			return reach{text: "links leave " + prefix,
				hint: fmt.Sprintf("it %s, outside %s, so the page breaks: set the app's base path to %s (its own setting, e.g. `hl set %s 'environment.BASE_PATH=${HL_PREFIX}'` with the app's variable name), or `hl set %s routing=host`",
					out, prefix, prefix, name, name)}
		}
	}
	return reach{text: "ok " + strconv.Itoa(r.code), ok: true}
}

// linkRE finds root-relative URLs in HTML attributes (href="/x", src='/x', action=/x).
var linkRE = regexp.MustCompile(`(?i)\b(?:href|src|action)\s*=\s*["']?(/[^"'\s>]*)`)

// leaves describes how a response of an app under prefix, requested with
// Host host, points outside it ("redirects to /login", "links to
// /static/app.js"), "" when it doesn't. A URL on another host is left alone.
func leaves(r *response, host, prefix string) string {
	under := func(path string) bool {
		return path == prefix || strings.HasPrefix(path, prefix+"/")
	}
	if r.code >= 300 && r.code < 400 && r.location != "" {
		u, err := url.Parse(r.location)
		same := u != nil && (u.Host == "" || strings.EqualFold(u.Hostname(), host))
		if err == nil && same && strings.HasPrefix(u.Path, "/") && !under(u.Path) {
			return "redirects to " + u.Path
		}
		return ""
	}
	if r.code < 200 || r.code >= 300 || !strings.Contains(strings.ToLower(r.ctype), "html") {
		return ""
	}
	for _, m := range linkRE.FindAllSubmatch(r.body, -1) {
		path := string(m[1])
		if strings.HasPrefix(path, "//") { // another host
			continue
		}
		if !under(path) {
			return "links to " + path
		}
	}
	return ""
}

// waitReach polls the routed apps until none is "no route" or "starting"
// (Traefik adds a route once the container is up and healthy), for at most
// timeout. It returns what it saw last.
func waitReach(ctx context.Context, cfg *config.Config, names []string, timeout time.Duration) map[string]reach {
	deadline := time.Now().Add(timeout)
	told := false
	for {
		inv, err := containers(ctx)
		if err != nil {
			return nil
		}
		got := newProber(ctx, cfg, inv).all(ctx, inv, names)
		pending := false
		for _, r := range got {
			pending = pending || r.text == reachNoRoute || r.text == reachStarting
		}
		if !pending || time.Now().After(deadline) || ctx.Err() != nil {
			return got
		}
		if !told {
			say("waiting for the proxy to route the apps...")
			told = true
		}
		select {
		case <-ctx.Done():
			return got
		case <-time.After(defaults.ProbeInterval):
		}
	}
}
