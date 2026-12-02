package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/agy"
	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// The setup check (`bonfire doctor`, docs/protocol.md §5.8): is herdr
// there, new enough and running; which agents are on PATH, and are herdr's
// hooks for them in; does the hub answer. The daemon runs the same check
// when it starts and every hour, and reports it to the hub.

// MinHerdr is the oldest herdr Bonfire works with.
var MinHerdr = [3]int{0, 9, 2}

// DoctorAgents are the agents the check looks for.
var DoctorAgents = []string{"claude", "codex", "pi", "agy"}

const (
	doctorEvery   = time.Hour
	doctorTimeout = 10 * time.Second
)

// Doctor holds what the check runs; tests swap them.
type Doctor struct {
	// LookPath finds a program, like exec.LookPath.
	LookPath func(name string) (string, error)
	// Output runs a program and returns its output, stdout and stderr.
	Output func(ctx context.Context, path string, args ...string) (string, error)
	// Ping asks the running herdr for its version.
	Ping                  func(ctx context.Context) (string, error)
	DisableHerdrAutostart bool
	Getenv                func(string) string
	// The hub, when paired; nil skips that check (the daemon knows from
	// its connection).
	Creds  *Credentials
	Client func(pin string) *http.Client
	// Optional headless runtime probing (via Adapter.Probe). Empty when
	// [runtime] is disabled so legacy herdr checks stay unchanged.
	RuntimeAdapters  []runtime.Adapter
	RuntimeLaunchers []runtime.LauncherConfig
	RuntimeHost      runtime.Host
}

// NewDoctor checks this computer, using the daemon's herdr configuration.
func NewDoctor(cfg *Config, creds *Credentials) *Doctor {
	return &Doctor{
		LookPath: func(name string) (string, error) {
			if name == "herdr" {
				return findHerdr(cfg.HerdrPath)
			}
			return exec.LookPath(name)
		},
		Output: programOutput,
		Ping: func(ctx context.Context) (string, error) {
			sock := cfg.HerdrSocket
			if sock == "" {
				var err error
				if sock, err = herdr.DefaultSocketPath(); err != nil {
					return "", err
				}
			}
			p, err := herdr.New(sock).Ping(ctx)
			if err != nil {
				return "", err
			}
			return p.Version, nil
		},
		DisableHerdrAutostart: cfg.HerdrAutostart != nil && !*cfg.HerdrAutostart,
		Getenv:                os.Getenv,
		Creds:                 creds,
		Client:                certpin.Client,
	}
}

func findHerdr(path string) (string, error) {
	if path != "" {
		return exec.LookPath(path)
	}
	return herdr.FindBinary()
}

func programOutput(ctx context.Context, path string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	sysproc.HideWindow(cmd)
	cmd.WaitDelay = time.Second
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// CheckItem is one line of the check.
type CheckItem struct {
	// "ok", "fail", or "info" (neither: e.g. an agent that is not
	// installed, the proxy settings).
	State  string
	Name   string
	Detail string
	Fix    string
}

// CheckReport is the whole check.
type CheckReport struct {
	Items        []CheckItem
	Setup        *pb.SetupCheck
	RuntimeSetup *pb.SetupCheck
}

// Failed says whether anything needs fixing.
func (r *CheckReport) Failed() bool {
	for _, it := range r.Items {
		if it.State == "fail" {
			return true
		}
	}
	return false
}

// Print writes one line per item, with how to fix the failed ones.
func (r *CheckReport) Print(w io.Writer) {
	for _, it := range r.Items {
		mark := map[string]string{"ok": "✓", "fail": "✗", "info": "·"}[it.State]
		fmt.Fprintf(w, "%s %s: %s\n", mark, it.Name, it.Detail)
		if it.Fix != "" {
			fmt.Fprintf(w, "    fix: %s\n", it.Fix)
		}
	}
}

var versionRe = regexp.MustCompile(`\d+\.\d+(\.\d+)?`)

// parseVersion finds the first x.y[.z] in s.
func parseVersion(s string) (v [3]int, text string, ok bool) {
	text = versionRe.FindString(s)
	if text == "" {
		return v, "", false
	}
	for i, p := range strings.SplitN(text, ".", 3) {
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, "", false
		}
		v[i] = n
	}
	return v, text, true
}

func older(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func minHerdrVersion() string {
	return fmt.Sprintf("%d.%d.%d", MinHerdr[0], MinHerdr[1], MinHerdr[2])
}

// Check runs the check.
func (d *Doctor) Check(ctx context.Context) *CheckReport {
	r := &CheckReport{Setup: &pb.SetupCheck{CheckedAtMs: time.Now().UnixMilli()}}
	add := func(it CheckItem) {
		r.Items = append(r.Items, it)
		if it.State == "fail" {
			line := it.Name + ": " + it.Detail
			if it.Fix != "" {
				line += "; fix: " + it.Fix
			}
			r.Setup.Notes = append(r.Setup.Notes, line)
		}
	}
	run := func(path string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
		defer cancel()
		return d.Output(ctx, path, args...)
	}

	// herdr: installed, new enough, running.
	herdrPath, err := d.LookPath("herdr")
	herdrOK := false
	minText := minHerdrVersion()
	if err != nil {
		add(CheckItem{State: "fail", Name: "herdr", Detail: "not found", Fix: "install herdr " + minText + " or newer (https://herdr.dev), then run bonfire install again so the service sees it on PATH"})
	} else {
		pctx, cancel := context.WithTimeout(ctx, doctorTimeout)
		running, perr := d.Ping(pctx)
		cancel()
		ver := running
		if ver == "" {
			out, _ := run(herdrPath, "--version")
			ver = out
		}
		v, text, ok := parseVersion(ver)
		r.Setup.HerdrVersion = text
		switch {
		case !ok:
			add(CheckItem{State: "fail", Name: "herdr", Detail: "found at " + herdrPath + ", but its version is unknown", Fix: "herdr update"})
		case older(v, MinHerdr):
			add(CheckItem{State: "fail", Name: "herdr", Detail: text + " is older than " + minText, Fix: "herdr update"})
		case perr != nil && d.DisableHerdrAutostart:
			add(CheckItem{State: "fail", Name: "herdr", Detail: text + ", not running", Fix: "start herdr or set herdr_autostart = true in config.toml"})
		case perr != nil:
			herdrOK = true
			add(CheckItem{State: "ok", Name: "herdr", Detail: text + ", not running; the daemon starts it when a session opens"})
		default:
			herdrOK = true
			add(CheckItem{State: "ok", Name: "herdr", Detail: text + ", running"})
		}
	}
	r.Setup.HerdrOk = herdrOK

	// herdr's hooks for each agent.
	hooks, hooksErr := map[string]string{}, error(nil)
	if herdrPath != "" {
		var out string
		if out, hooksErr = run(herdrPath, "integration", "status"); hooksErr == nil {
			hooks = parseIntegrations(out)
		}
	}

	// The agents.
	found := 0
	for _, name := range DoctorAgents {
		a := &pb.AgentSetup{Name: name}
		r.Setup.Agents = append(r.Setup.Agents, a)
		path, err := d.LookPath(name)
		if err != nil {
			add(CheckItem{State: "info", Name: name, Detail: "not installed (not on PATH)"})
			continue
		}
		a.Found = true
		found++
		out, _ := run(path, "--version")
		_, a.Version, _ = parseVersion(out)
		detail := strings.TrimSpace(a.Version + " " + path)
		integration := name
		if name == "agy" {
			integration = agy.Integration
		}
		switch st := hooks[integration]; {
		case herdrPath == "":
			add(CheckItem{State: "info", Name: name, Detail: detail + "; herdr's hooks unknown without herdr"})
		case hooksErr != nil:
			add(CheckItem{State: "fail", Name: name, Detail: detail + "; herdr could not say whether its hooks are in", Fix: "herdr update, then herdr integration install " + integration})
		case strings.HasPrefix(st, "current"):
			a.HooksOk = true
			add(CheckItem{State: "ok", Name: name, Detail: detail + ", herdr hooks " + st})
		case st == "":
			add(CheckItem{State: "fail", Name: name, Detail: detail + "; herdr has no integration for it", Fix: "herdr update"})
		default:
			add(CheckItem{State: "fail", Name: name, Detail: detail + "; herdr hooks " + st, Fix: "herdr integration install " + integration})
		}
	}
	if found == 0 {
		add(CheckItem{State: "fail", Name: "agents", Detail: "none of " + strings.Join(DoctorAgents, ", ") + " is on PATH", Fix: "install one, then run bonfire install again so the service sees the new PATH"})
	}

	// Headless runtime agents via Adapter.Probe (when configured).
	// Keep results in RuntimeSetup (and CLI Items) without mixing into the
	// herdr environment's Setup.Agents so herdr does not report duplicate agents.
	if len(d.RuntimeAdapters) > 0 {
		host := d.RuntimeHost
		if host == nil {
			host = runtimeenv.NewDaemonHost(runtimeenv.HostOptions{
				LookPath: d.LookPath,
			})
		}
		pctx, cancel := context.WithTimeout(ctx, doctorTimeout)
		probes := runtimeenv.ProbeAll(pctx, host, d.RuntimeAdapters, d.RuntimeLaunchers)
		cancel()
		r.RuntimeSetup = runtimeenv.BuildSetupCheck(probes, time.Now())
		for _, p := range probes {
			name := "runtime:" + p.Launcher.Name
			if p.Err != nil {
				slog.Warn("runtime agent probe failed", "launcher", name, "agent", p.Launcher.Agent, "err", p.Err)
				r.Items = append(r.Items, CheckItem{State: "fail", Name: name, Detail: "检测失败，请查看本机日志"})
				continue
			}
			res := p.Result
			switch {
			case !res.Found:
				r.Items = append(r.Items, CheckItem{State: "info", Name: name, Detail: "not installed (not on PATH)"})
			case res.OK:
				detail := strings.TrimSpace(res.Version)
				if detail == "" {
					detail = "installed"
				}
				r.Items = append(r.Items, CheckItem{State: "ok", Name: name, Detail: detail})
			default:
				if len(res.Notes) > 0 {
					slog.Warn("runtime agent probe not ready", "launcher", name, "agent", p.Launcher.Agent, "version", res.Version, "notes", res.Notes)
				}
				detail := strings.TrimSpace(res.Version)
				if res.MinVersion != "" && detail != "" {
					detail += " (requires >= " + res.MinVersion + ")"
				} else if detail == "" {
					detail = "版本检测未通过"
				}
				fix := ""
				if res.MinVersion != "" {
					fix = "upgrade " + string(p.Launcher.Agent) + " to " + res.MinVersion + " or newer"
				}
				r.Items = append(r.Items, CheckItem{State: "fail", Name: name, Detail: detail, Fix: fix})
			}
		}
	}

	// The hub.
	proxies := proxyEnv(d.Getenv)
	if c := d.Creds; c != nil {
		if err := d.pingHub(ctx, c); err != nil {
			fix := "check the network and the hub's address"
			if len(proxies) > 0 {
				fix = "check the proxy, or put the hub's host in NO_PROXY, then run bonfire install again"
			}
			add(CheckItem{State: "fail", Name: "hub", Detail: c.HubURL + ": " + err.Error(), Fix: fix})
		} else {
			add(CheckItem{State: "ok", Name: "hub", Detail: c.HubURL + " answers"})
		}
	}
	if len(proxies) > 0 {
		add(CheckItem{State: "info", Name: "proxy", Detail: strings.Join(proxies, " ")})
	} else {
		add(CheckItem{State: "info", Name: "proxy", Detail: "none set"})
	}
	return r
}

func (d *Doctor) pingHub(ctx context.Context, c *Credentials) error {
	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(c.HubURL, "/")+"/v1/health", nil)
	if err != nil {
		return err
	}
	resp, err := d.Client(c.Pin).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var body struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&body); err != nil || !body.OK {
		return fmt.Errorf("unhealthy (HTTP %d)", resp.StatusCode)
	}
	return nil
}

// parseIntegrations reads `herdr integration status`: lines like
// "claude: current (v11) (/path)", "pi: not installed (/path)".
func parseIntegrations(out string) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ": ")
		if !ok || strings.ContainsAny(name, " \t") {
			continue
		}
		rest = strings.TrimSpace(rest)
		// The path comes last, in parentheses.
		if i := strings.LastIndex(rest, " ("); i >= 0 && strings.HasSuffix(rest, ")") && strings.ContainsAny(rest[i:], `/\`) {
			rest = rest[:i]
		}
		m[name] = rest
	}
	return m
}

// proxyEnv lists the proxy variables that are set, without passwords.
func proxyEnv(getenv func(string) string) []string {
	var out []string
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		v := getenv(k)
		if v == "" {
			continue
		}
		if u, err := url.Parse(v); err == nil && u.User != nil {
			u.User = url.User("***")
			v = u.String()
		}
		out = append(out, k+"="+v)
	}
	return out
}

// SetSetup keeps the latest check for EnvInfo.setup and reports it.
func (e *Env) SetSetup(ctx context.Context, sc *pb.SetupCheck) {
	e.mu.Lock()
	e.setup = sc
	link := e.uplink
	e.mu.Unlock()
	if link != nil {
		e.send(ctx, link, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: e.Info()}}})
	}
}

// runDoctor checks now and every hour, for the hub. When rtEnv is non-nil,
// runtime agents are probed separately and reported on rtEnv's own SetupCheck
// and AgentInfo.version without mixing into herdr's SetupCheck.
func runDoctor(ctx context.Context, d *Doctor, e *Env, rtEnv *runtimeenv.Env, log *slog.Logger) {
	t := time.NewTicker(doctorEvery)
	defer t.Stop()
	for {
		r := d.Check(ctx)
		if ctx.Err() != nil {
			return
		}
		for _, n := range r.Setup.Notes {
			log.Warn("setup check", "problem", n)
		}
		e.SetSetup(ctx, r.Setup)
		if rtEnv != nil {
			pctx, cancel := context.WithTimeout(ctx, doctorTimeout)
			rtSetup := rtEnv.RefreshSetup(pctx)
			cancel()
			if rtSetup != nil {
				for _, n := range rtSetup.Notes {
					log.Warn("runtime setup check", "problem", n)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
