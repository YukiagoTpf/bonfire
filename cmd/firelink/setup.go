package main

import (
	"context"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	deploy "github.com/YukiagoTpf/bonfire/deploy/firelink"
	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/certs"
	"github.com/YukiagoTpf/bonfire/internal/cloudflare"
)

// `firelink setup` turns a fresh Linux server into a hub: the firelink
// user, directories and unit, a config.toml from a few questions, the
// bonfire builds published, the hub started, and a pairing code for the
// first phone (docs/deploy.md §1.2). install.sh runs it after downloading a
// release; running it again keeps the settings or sets the hub up anew.

const setupUsage = `usage: firelink setup [-dist <dir>] [-y] [flags]

Sets this server up as a Bonfire hub, as root: the firelink user, its
directories and systemd unit, config.toml from a few questions, the
bonfire builds in <dir> published, the hub started, and a pairing code
for the first phone. Run again, it keeps the settings (publishes and
restarts) or sets the hub up anew.

Every question has a flag; -y takes the defaults for the rest and asks
nothing. The Cloudflare API token comes from -cloudflare-token-file or
CLOUDFLARE_API_TOKEN, never from the command line.

`

type setupOptions struct {
	dist        string
	yes         bool
	reconfigure bool
	name        string
	access      string
	tokenFile   string
	zone        string
	subdomain   string
	port        int
	ip          string
	device      string
	replaceDNS  bool
	acmeCA      string
	email       string
	ipURL       string
}

func (o *setupOptions) register(fs *flag.FlagSet) {
	fs.StringVar(&o.dist, "dist", "", "a release's dist directory: its unit and config example are used, its bonfire builds published")
	fs.BoolVar(&o.yes, "y", false, "ask nothing: take the flags and the defaults")
	fs.BoolVar(&o.reconfigure, "reconfigure", false, "set a hub that has a config.toml up anew (default: keep it, publish, restart)")
	fs.StringVar(&o.name, "name", "", "hub name shown in apps (default: this machine's name)")
	fs.StringVar(&o.access, "access", "", "how apps reach the hub: direct (a domain on Cloudflare), tunnel (Cloudflare Tunnel), ip (the public IP address) or lan (a local network address)")
	fs.StringVar(&o.tokenFile, "cloudflare-token-file", "", "file with the Cloudflare API token (or set CLOUDFLARE_API_TOKEN)")
	fs.StringVar(&o.zone, "zone", "", "the domain (Cloudflare zone) to use")
	fs.StringVar(&o.subdomain, "subdomain", "", "the hub's name in the zone (default bonfire; @ for the domain itself)")
	fs.IntVar(&o.port, "port", 0, "port to serve on (default 8443)")
	fs.StringVar(&o.ip, "ip", "", "address to use in place of the one found: public IPv4 (direct, ip) or local (lan)")
	fs.StringVar(&o.device, "device", "phone", "name of the first device to pair")
	fs.BoolVar(&o.replaceDNS, "replace-dns", false, "replace DNS records in the way of the hub's (an A record or CNAME left from before)")
	fs.StringVar(&o.acmeCA, "acme-ca", "", "ACME directory, e.g. Let's Encrypt staging for trying things out")
	fs.StringVar(&o.email, "email", "", "contact address for Let's Encrypt")
	fs.StringVar(&o.ipURL, "ip-url", defaultSetupURLs.IP, "where to look up this server's public IPv4 address")
}

// setupCmd is `firelink setup`.
func setupCmd(args []string) error {
	fs := flag.NewFlagSet("firelink setup", flag.ContinueOnError)
	o := &setupOptions{}
	o.register(fs)
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, setupUsage)
		fs.PrintDefaults()
	}
	pos, cfgPath := flags(fs, args)
	if len(pos) != 0 {
		fs.Usage()
		os.Exit(2)
	}
	h := realHost()
	h.urls.IP = o.ipURL
	w := &wizard{
		h: h, o: o, out: os.Stdout, cfgPath: *cfgPath,
		ask:      terminalAsker(os.Stdout, o.yes),
		envToken: os.Getenv("CLOUDFLARE_API_TOKEN"),
	}
	// Ctrl-C stops setup even at a question, which does not watch for it,
	// and gives the terminal its echo back. Running it again is fine.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		if w.ask.restore != nil {
			w.ask.restore()
		}
		fmt.Fprintln(os.Stderr, "\nfirelink setup: stopped; run it again to finish")
		os.Exit(130)
	}()
	return w.run(context.Background())
}

// wizard is one run of `firelink setup`.
type wizard struct {
	h        *host
	o        *setupOptions
	ask      *asker
	out      io.Writer
	cfgPath  string
	envToken string

	dataDir string
	// old is the config there before, if any.
	old   *Config
	notes []string
}

// plan is what setup decided.
type plan struct {
	access   string // direct, tunnel, ip, lan
	settings hubSettings
	port     int
	host     string // the hub's domain name or address
	ip       string
	// bindLow: the hub needs CAP_NET_BIND_SERVICE (a port below 1024, or
	// an IP certificate renewed over port 80 or 443).
	bindLow bool

	cf      *cloudflare.Client
	cfToken string
	zone    cloudflare.Zone
	tunnel  *cloudflare.Tunnel
}

func (w *wizard) say(format string, a ...any) { fmt.Fprintf(w.out, format+"\n", a...) }

// note is said again at the end.
func (w *wizard) note(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	w.notes = append(w.notes, s)
	w.say("%s", s)
}

func (w *wizard) run(ctx context.Context) error {
	if err := w.preflight(); err != nil {
		return err
	}
	w.dataDir = defaultData
	var loadErr error
	if w.h.exists(w.cfgPath) {
		w.old, loadErr = loadConfig(w.h.p(w.cfgPath))
		if w.old != nil {
			w.dataDir = w.old.DataDir
		}
	}
	if err := w.prepare(ctx); err != nil {
		return err
	}
	reconf := true
	if w.h.exists(w.cfgPath) {
		var err error
		if reconf, err = w.keepOrReconfigure(loadErr); err != nil {
			return err
		}
	}
	if err := w.installUnit(reconf); err != nil {
		return err
	}
	var p *plan
	if reconf {
		var err error
		if p, err = w.decide(ctx); err != nil {
			return err
		}
		if err := w.provision(ctx, p); err != nil {
			return err
		}
		if err := w.writeConfig(p); err != nil {
			return err
		}
		if err := w.cleanup(ctx, p); err != nil {
			return err
		}
		if err := w.firelink(ctx, "init"); err != nil {
			return err
		}
	} else {
		p = planFromConfig(w.old)
	}
	if w.o.dist != "" {
		// The hub runs without them; only adding computers waits.
		if err := w.release(ctx); err != nil {
			w.note("Publishing the bonfire builds failed: %v. Computers cannot use the one-line install until `firelink release <dist directory>` works.", err)
		}
	} else {
		w.note("No -dist: publish bonfire builds with `firelink release <dist directory>` before adding computers.")
	}
	if err := w.start(ctx); err != nil {
		return err
	}
	if err := w.waitHealthy(ctx, p); err != nil {
		return err
	}
	if !reconf {
		w.say("Done.")
		return nil
	}
	if len(w.notes) > 0 {
		w.say("")
		w.say("To note:")
		for _, n := range w.notes {
			w.say("  - %s", n)
		}
	}
	return w.firstDevice(ctx)
}

func (w *wizard) preflight() error {
	switch {
	case w.h.goos != "linux":
		return errors.New("firelink setup runs on Linux with systemd")
	case w.h.euid != 0:
		return errors.New("run firelink setup as root (sudo firelink setup)")
	case !w.h.exists("/run/systemd/system"):
		return errors.New("this system does not run systemd, which firelink setup needs")
	}
	if w.o.dist != "" {
		if st, err := os.Stat(w.o.dist); err != nil || !st.IsDir() {
			return fmt.Errorf("-dist %s is not a directory", w.o.dist)
		}
	}
	if w.o.port < 0 || w.o.port > 65535 {
		return fmt.Errorf("-port %d is not a port", w.o.port)
	}
	switch w.o.access {
	case "", "direct", "tunnel", "ip", "lan":
	default:
		return fmt.Errorf("-access %q: direct, tunnel, ip or lan", w.o.access)
	}
	return nil
}

// prepare makes the firelink user and directories, and installs this
// program where the unit runs it from.
func (w *wizard) prepare(ctx context.Context) error {
	if _, _, err := w.h.lookupUser(hubUser); err != nil {
		shell := "/bin/false"
		for _, s := range []string{"/usr/sbin/nologin", "/sbin/nologin"} {
			if w.h.exists(s) {
				shell = s
				break
			}
		}
		if _, err := w.h.run(ctx, command{args: []string{"useradd", "--system", "--user-group", "--home-dir", w.dataDir, "--no-create-home", "--shell", shell, hubUser}}); err != nil {
			return err
		}
		w.say("Added the system user %s.", hubUser)
	}
	if err := w.h.mkdir(etcDir, 0o750, "root", hubUser); err != nil {
		return err
	}
	if err := w.h.mkdir(w.dataDir, 0o700, hubUser, hubUser); err != nil {
		return err
	}
	if !w.h.exists(binPath) {
		b, err := os.ReadFile(w.h.self)
		if err != nil {
			return err
		}
		if err := w.h.writeFile(binPath, b, 0o755, "root", "root"); err != nil {
			return err
		}
		w.say("Installed %s.", binPath)
	}
	return nil
}

// distFile is a file from -dist if it has it, else the built-in one.
func (w *wizard) distFile(name string, builtin []byte) []byte {
	if w.o.dist != "" {
		if b, err := os.ReadFile(filepath.Join(w.o.dist, name)); err == nil {
			return b
		}
	}
	return builtin
}

// installUnit writes firelink.service when it is missing, or when setting
// up anew and it differs; a kept hub keeps the unit it has.
func (w *wizard) installUnit(reconf bool) error {
	unit := w.distFile("firelink.service", deploy.Unit)
	if w.cfgPath != defaultConfigPath {
		unit = []byte(strings.ReplaceAll(string(unit), defaultConfigPath, w.cfgPath))
	}
	have, err := w.h.readFile(unitPath)
	switch {
	case err == nil && string(have) == string(unit):
		return nil
	case err == nil && !reconf:
		w.say("Kept %s; this release's differs (firelink.service in the dist directory).", unitPath)
		return nil
	}
	return w.h.writeFile(unitPath, unit, 0o644, "root", "root")
}

// keepOrReconfigure asks what to do with a hub set up before.
func (w *wizard) keepOrReconfigure(loadErr error) (bool, error) {
	if w.o.reconfigure {
		return true, nil
	}
	if loadErr != nil {
		w.say("%s does not load: %v", w.cfgPath, loadErr)
		anew := false
		if !w.ask.yes {
			var err error
			if anew, err = w.ask.confirm("Set the hub up anew?", true); err != nil {
				return false, err
			}
		}
		if !anew {
			return false, errors.New("fix the config, or set the hub up anew (firelink setup -reconfigure)")
		}
		return true, nil
	}
	w.say("This hub is set up already: %s (tls %s).", w.old.URL, w.old.TLS.Mode)
	i, err := w.ask.choose("Keep it or set it up anew?", []string{"Keep the settings, publish the builds and restart", "Set it up anew"}, 0)
	return i == 1, err
}

// decide asks the questions.
func (w *wizard) decide(ctx context.Context) (*plan, error) {
	p := &plan{access: w.o.access}
	name := w.o.name
	if name == "" {
		def := ""
		if w.old != nil {
			def = w.old.Name
		}
		if def == "" {
			if hn, err := w.h.hostname(); err == nil {
				def, _, _ = strings.Cut(hn, ".")
			}
		}
		if def == "" {
			def = "home"
		}
		var err error
		if name, err = w.ask.text("Hub name, shown in the apps", def, "-name"); err != nil {
			return nil, err
		}
	}
	p.settings.Name = name

	pickTunnel := p.access == ""
	if p.access == "" {
		hasToken := w.o.tokenFile != "" || w.envToken != ""
		cf, err := w.ask.confirm("Is there a domain on Cloudflare for this hub?", hasToken)
		if err != nil {
			return nil, err
		}
		p.access = "direct"
		if !cf {
			lan, err := w.ask.confirm("Use it only inside a local network?", false)
			if err != nil {
				return nil, err
			}
			p.access = map[bool]string{true: "lan", false: "ip"}[lan]
		}
	}
	var err error
	switch p.access {
	case "direct", "tunnel":
		err = w.decideCloudflare(ctx, p, pickTunnel)
	case "ip":
		err = w.decidePublicIP(ctx, p)
	case "lan":
		err = w.decideLAN(ctx, p)
	}
	return p, err
}

// decidePublicIP: no domain, reached at the public address.
func (w *wizard) decidePublicIP(ctx context.Context, p *plan) error {
	ip, err := w.publicIP(ctx)
	if err != nil {
		return err
	}
	if p.port, err = w.askPort(ctx, ":"); err != nil {
		return err
	}
	p.ip, p.host = ip, ip
	p.settings.Listen = fmt.Sprintf(":%d", p.port)
	p.settings.URL = hubURL(ip, p.port)
	return nil
}

// decideLAN: a hub in a private network, with a self-signed certificate.
func (w *wizard) decideLAN(ctx context.Context, p *plan) error {
	addr := w.o.ip
	if addr == "" {
		def, _ := w.h.localIP()
		var err error
		if addr, err = w.ask.text("Address computers and phones reach this server at", def, "-ip"); err != nil {
			return err
		}
	}
	if net.ParseIP(addr) == nil && !hostName.MatchString(strings.ToLower(addr)) {
		return fmt.Errorf("%q is not an address or host name", addr)
	}
	var err error
	if p.port, err = w.askPort(ctx, ":"); err != nil {
		return err
	}
	p.host = addr
	p.settings.Listen = fmt.Sprintf(":%d", p.port)
	p.settings.URL = hubURL(addr, p.port)
	p.settings.TLS = tlsSettings{Mode: "self"}
	p.bindLow = p.port < 1024
	return nil
}

// publicIP is this server's public IPv4 address: -ip, else looked up,
// else asked.
func (w *wizard) publicIP(ctx context.Context) (string, error) {
	if w.o.ip != "" {
		if ip := net.ParseIP(w.o.ip); ip == nil || ip.To4() == nil {
			return "", fmt.Errorf("-ip %s is not an IPv4 address", w.o.ip)
		}
		return w.o.ip, nil
	}
	ip, err := w.h.publicIPv4(ctx)
	if err == nil {
		w.say("This server's public IPv4 address: %s", ip)
		return ip, nil
	}
	w.say("Could not look up this server's public IPv4 address: %v", err)
	for {
		s, err := w.ask.text("Public IPv4 address of this server", "", "-ip")
		if err != nil {
			return "", err
		}
		if ip := net.ParseIP(s); ip != nil && ip.To4() != nil {
			return ip.String(), nil
		}
	}
}

// askPort asks for the port to serve on, on host ("127.0.0.1:" or ":"),
// and checks it is free. The running hub may hold it.
func (w *wizard) askPort(ctx context.Context, host string) (int, error) {
	def := 8443
	if w.old != nil {
		if _, ps, err := net.SplitHostPort(w.old.Listen); err == nil {
			if n, err := strconv.Atoi(ps); err == nil && n > 0 {
				def = n
			}
		}
	}
	for {
		port := w.o.port
		if port == 0 {
			s, err := w.ask.text("Port for the hub", strconv.Itoa(def), "-port")
			if err != nil {
				return 0, err
			}
			if port, err = strconv.Atoi(s); err != nil || port < 1 || port > 65535 {
				w.say("%q is not a port.", s)
				continue
			}
		}
		err := w.h.canListen(fmt.Sprintf("%s%d", host, port))
		if err == nil || w.hubActive(ctx) {
			return port, nil
		}
		if w.o.port != 0 || w.ask.yes {
			return 0, fmt.Errorf("port %d is in use: %v", port, err)
		}
		w.say("Port %d is in use (%v); pick another.", port, err)
	}
}

func (w *wizard) hubActive(ctx context.Context) bool {
	_, err := w.h.run(ctx, command{args: []string{"systemctl", "is-active", "--quiet", "firelink"}})
	return err == nil
}

// hubURL is https://host:port, without the port for 443.
func hubURL(host string, port int) string {
	if port == 443 {
		if strings.Contains(host, ":") {
			return "https://[" + host + "]"
		}
		return "https://" + host
	}
	return "https://" + net.JoinHostPort(host, strconv.Itoa(port))
}

var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// provision does what the answers call for outside config.toml.
func (w *wizard) provision(ctx context.Context, p *plan) error {
	switch p.access {
	case "direct":
		return w.provisionDirect(ctx, p)
	case "tunnel":
		return w.provisionTunnel(ctx, p)
	case "ip":
		return w.provisionIPCert(ctx, p)
	}
	return nil
}

// provisionIPCert tries for a Let's Encrypt certificate for the public
// address. It needs port 80 (http-01) or 443 (tls-alpn-01) open to the
// world for a moment; without either the hub falls back to self-signed.
func (w *wizard) provisionIPCert(ctx context.Context, p *plan) error {
	if w.hubActive(ctx) {
		// It may hold port 80 or 443; it restarts at the end anyway.
		if _, err := w.h.run(ctx, command{args: []string{"systemctl", "stop", "firelink"}}); err != nil {
			return err
		}
	}
	challenge, port := "", 0
	switch {
	case p.port != 80 && w.h.canListen(certs.DefaultHTTPAddr) == nil:
		challenge, port = certs.HTTP01, 80
	case p.port != 443 && w.h.canListen(certs.DefaultTLSALPNAddr) == nil:
		// Not when the hub serves 443 itself.
		challenge, port = certs.TLSALPN01, 443
	}
	why := "ports 80 and 443 are both taken on this server"
	if challenge != "" {
		w.say("Asking Let's Encrypt for a certificate for %s (checks port %d from outside; up to 2 minutes)…", p.ip, port)
		dir := filepath.Join(w.dataDir, "acme")
		if err := w.h.mkdir(dir, 0o700, "root", "root"); err != nil {
			return err
		}
		ictx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err := w.h.issueIPCert(ictx, ipCertRequest{Dir: w.h.p(dir), IP: p.ip, Challenge: challenge, CA: w.o.acmeCA, Email: w.o.email})
		cancel()
		if err := w.h.chownAll(dir, hubUser); err != nil {
			return err
		}
		if err == nil {
			w.say("Got a certificate for %s.", p.ip)
			p.settings.TLS = tlsSettings{Mode: "acme", Domains: []string{p.ip}, Challenge: challenge, Profile: certs.ShortLived, CA: w.o.acmeCA, Email: w.o.email}
			p.bindLow = true
			w.note("Open TCP %d and %d in the firewall and the cloud provider's security group, and keep them open: apps connect on %d, and the certificate (about 6 days) renews over %d.", p.port, port, p.port, port)
			return nil
		}
		why = fmt.Sprintf("no certificate over port %d: %v", port, err)
	}
	p.settings.TLS = tlsSettings{Mode: "self"}
	p.bindLow = p.port < 1024
	w.note("Using a self-signed certificate (%s). Apps trust it by the pin in the pairing code; on iPhone, updating the app from inside the app may not work with it.", why)
	w.note("Open TCP %d in the firewall and the cloud provider's security group.", p.port)
	return nil
}

// writeConfig writes config.toml: the existing one, else the release's
// example, with the answers in it. The old one stays as config.toml.old.
func (w *wizard) writeConfig(p *plan) error {
	src, err := w.h.readFile(w.cfgPath)
	fresh := errors.Is(err, os.ErrNotExist)
	switch {
	case fresh:
		src = w.distFile("config.example.toml", deploy.ExampleConfig)
	case err != nil:
		return err
	}
	out := applySettings(src, p.settings)
	tmp := w.cfgPath + ".new"
	if err := w.h.writeFile(tmp, out, 0o640, "root", hubUser); err != nil {
		return err
	}
	_, err = loadConfig(w.h.p(tmp))
	w.h.remove(tmp)
	if err != nil {
		return fmt.Errorf("the config setup wrote does not load: %w", err)
	}
	if !fresh && string(src) != string(out) {
		if err := w.h.writeFile(w.cfgPath+".old", src, 0o640, "root", hubUser); err != nil {
			return err
		}
		w.say("Wrote %s (the old one is %s.old).", w.cfgPath, w.cfgPath)
	} else {
		w.say("Wrote %s.", w.cfgPath)
	}
	return w.h.writeFile(w.cfgPath, out, 0o640, "root", hubUser)
}

// dropin lets the hub bind ports below 1024: its own, or 80 and 443 to
// renew an IP address certificate. The unit allows no capabilities.
const dropin = `# Written by firelink setup: lets the hub bind ports below 1024, its own
# or 80 and 443 to renew an IP address certificate (docs/deploy.md §1.2).
[Service]
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
`

// cleanup removes what an earlier setup left that this one does not use.
func (w *wizard) cleanup(ctx context.Context, p *plan) error {
	if p.bindLow {
		if err := w.h.writeFile(dropinPath, []byte(dropin), 0o644, "root", "root"); err != nil {
			return err
		}
	} else if _, err := w.h.remove(dropinPath); err != nil {
		return err
	}
	if p.access != "direct" {
		if gone, err := w.h.remove(cfTokenPath); err != nil {
			return err
		} else if gone {
			w.say("Removed %s: the hub does not use it now.", cfTokenPath)
		}
	}
	if p.access != "tunnel" && w.h.exists(tunUnitPath) {
		if _, err := w.h.run(ctx, command{args: []string{"systemctl", "disable", "--now", "firelink-tunnel"}}); err != nil {
			return err
		}
		if _, err := w.h.remove(tunUnitPath); err != nil {
			return err
		}
		if _, err := w.h.remove(tunTokenPath); err != nil {
			return err
		}
		w.note("Stopped and removed firelink-tunnel. The tunnel is still in the Cloudflare dashboard (Networking › Tunnels); delete it there if nothing else uses it.")
	}
	return nil
}

// firelink runs a firelink command as the firelink user.
func (w *wizard) firelink(ctx context.Context, args ...string) error {
	out, err := w.h.run(ctx, command{user: hubUser, args: append([]string{binPath, args[0], "-config", w.cfgPath}, args[1:]...)})
	if err != nil {
		return err
	}
	fmt.Fprint(w.out, out)
	return nil
}

// release publishes the dist directory's bonfire builds with `firelink
// release`, as the firelink user. That user cannot read where install.sh
// downloads to, so the files go through a directory of its own.
func (w *wizard) release(ctx context.Context) error {
	tmp, err := os.MkdirTemp(w.h.p(w.dataDir), ".dist-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	rel := filepath.Join(w.dataDir, filepath.Base(tmp))
	ents, err := os.ReadDir(w.o.dist)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(w.o.dist, e.Name()))
		if err != nil {
			return err
		}
		if err := w.h.writeFile(filepath.Join(rel, e.Name()), b, 0o644, hubUser, hubUser); err != nil {
			return err
		}
	}
	if err := w.h.owner(rel, hubUser, hubUser); err != nil {
		return err
	}
	w.say("Publishing the bonfire builds for computers:")
	return w.firelink(ctx, "release", rel)
}

// start (re)starts the hub.
func (w *wizard) start(ctx context.Context) error {
	for _, args := range [][]string{
		{"systemctl", "daemon-reload"},
		{"systemctl", "enable", "firelink"},
		{"systemctl", "restart", "firelink"},
	} {
		if _, err := w.h.run(ctx, command{args: args}); err != nil {
			return err
		}
	}
	return nil
}

// planFromConfig is enough of a plan to check on a kept hub.
func planFromConfig(cfg *Config) *plan {
	p := &plan{settings: hubSettings{Name: cfg.Name, Listen: cfg.Listen, URL: cfg.URL, TLS: tlsSettings{Mode: cfg.TLS.Mode, CA: cfg.TLS.CA}}}
	if _, ps, err := net.SplitHostPort(cfg.Listen); err == nil {
		p.port, _ = strconv.Atoi(ps)
	}
	return p
}

// waitHealthy waits for the hub to answer on this machine, then tries the
// address apps use.
func (w *wizard) waitHealthy(ctx context.Context, p *plan) error {
	check := healthCheck{URL: p.settings.URL, Dial: fmt.Sprintf("127.0.0.1:%d", p.port), Insecure: p.settings.TLS.CA != ""}
	wait := 30 * time.Second
	switch p.settings.TLS.Mode {
	case "proxy":
		check = healthCheck{URL: fmt.Sprintf("http://127.0.0.1:%d", p.port)}
	case "acme":
		wait = 3 * time.Minute
		w.say("Starting the hub; the first certificate takes up to a minute…")
	default:
		w.say("Starting the hub…")
	}
	deadline := w.h.now().Add(wait)
	var err error
	for {
		if p.settings.TLS.Mode == "self" {
			check.Pin, err = w.selfPin()
		}
		if err == nil {
			if err = w.h.health(ctx, check); err == nil {
				break
			}
		}
		if w.h.now().After(deadline) || ctx.Err() != nil {
			logs, _ := w.h.run(ctx, command{args: []string{"journalctl", "-u", "firelink", "-n", "30", "--no-pager"}})
			fmt.Fprint(w.out, logs)
			return fmt.Errorf("the hub did not come up (%v); see journalctl -u firelink", err)
		}
		w.h.sleep(2 * time.Second)
	}
	w.say("The hub is up.")

	// From outside, as far as this server can tell.
	tries, unit := 0, "firelink"
	switch {
	case p.access == "direct" || (p.access == "ip" && p.settings.TLS.Mode == "acme"):
		tries = 3
	case p.access == "tunnel":
		tries, unit = 20, "firelink-tunnel"
	}
	for i := 0; i < tries; i++ {
		if err = w.h.health(ctx, healthCheck{URL: p.settings.URL, Insecure: check.Insecure}); err == nil {
			w.say("Reached it at %s.", p.settings.URL)
			return nil
		}
		w.h.sleep(3 * time.Second)
	}
	if tries > 0 {
		if p.access == "tunnel" {
			w.note("Could not reach %s from this server yet (%v). If phones cannot either, see journalctl -u %s.", p.settings.URL, err, unit)
		} else {
			w.note("Could not reach %s from this server (%v). If phones cannot either, open TCP %d in the firewall and the cloud provider's security group.", p.settings.URL, err, p.port)
		}
	}
	return nil
}

// selfPin is the pin of the certificate the hub made; an error until it
// has made it. Setup must not make it: the hub could not read it.
func (w *wizard) selfPin() (string, error) {
	b, err := w.h.readFile(filepath.Join(w.dataDir, "tls", "self.crt"))
	if err != nil {
		return "", err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return "", errors.New("self.crt is not PEM")
	}
	return certpin.Of(blk.Bytes), nil
}

// firstDevice prints a pairing code for the first phone.
func (w *wizard) firstDevice(ctx context.Context) error {
	w.say("")
	if err := w.firelink(ctx, "kindle", "device", w.o.device); err != nil {
		return err
	}
	w.say("")
	w.say("After scanning, the app walks you through adding your first computer.")
	return nil
}
