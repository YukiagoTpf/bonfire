package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/cloudflare"
)

// The Cloudflare side of `firelink setup`: with a domain on Cloudflare
// the hub is reached directly (an A record, a certificate over DNS-01) or
// through a Cloudflare Tunnel that setup makes with the API
// (docs/deploy.md §1.2).

// minCloudflared is the first cloudflared that reads its tunnel token
// from a file (--token-file), keeping it off the command line.
const minCloudflared = "2025.4.0"

// minSystemd is the first systemd with the %d specifier, the directory
// LoadCredential= puts the tunnel token in (systemd.exec, Credentials).
const minSystemd = 248

// decideCloudflare asks for the token, the zone and the name, and direct
// or tunnel when pick says to.
func (w *wizard) decideCloudflare(ctx context.Context, p *plan, pick bool) error {
	c, zones, err := w.cloudflareLogin(ctx)
	if err != nil {
		return err
	}
	p.cf = c
	if p.zone, err = w.pickZone(zones); err != nil {
		return err
	}
	sub := w.o.subdomain
	for {
		if sub == "" {
			if sub, err = w.ask.text("Name for the hub in "+p.zone.Name+" (@ for "+p.zone.Name+" itself)", "bonfire", "-subdomain"); err != nil {
				return err
			}
		}
		sub = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(sub), "."))
		p.host = p.zone.Name
		if sub != "@" {
			p.host = strings.TrimSuffix(sub, "."+p.zone.Name) + "." + p.zone.Name
		}
		if hostName.MatchString(p.host) {
			break
		}
		if w.o.subdomain != "" || w.ask.yes {
			return fmt.Errorf("%q is not a host name", p.host)
		}
		w.say("%q is not a host name.", p.host)
		sub = ""
	}
	if pick {
		i, err := w.ask.choose("How do apps reach "+p.host+"?", []string{
			"Directly (recommended): this server's public IP and an open port",
			"Cloudflare Tunnel: no open port, the server's IP stays hidden",
		}, 0)
		if err != nil {
			return err
		}
		p.access = map[int]string{0: "direct", 1: "tunnel"}[i]
	}

	if p.access == "tunnel" {
		// What a tunnel needs, before anything is made: systemd new enough
		// to hand cloudflared its token, and the token's permission.
		if err := w.checkSystemd(ctx); err != nil {
			return err
		}
		name := tunnelName(p.host)
		if p.tunnel, err = c.FindTunnel(ctx, p.zone.Account.ID, name); err != nil {
			return tunnelPermission(err)
		}
		p.port = w.o.port
		if p.port == 0 {
			p.port = 8443
			if w.old != nil && w.old.TLS.Mode == "proxy" {
				p.port = planFromConfig(w.old).port
			}
		}
		if err := w.h.canListen(fmt.Sprintf("127.0.0.1:%d", p.port)); err != nil && !w.hubActive(ctx) {
			return fmt.Errorf("port %d is in use (%v); pick another with -port", p.port, err)
		}
		p.settings.Listen = fmt.Sprintf("127.0.0.1:%d", p.port)
		p.settings.URL = "https://" + p.host
		p.settings.TLS = tlsSettings{Mode: "proxy"}
		return nil
	}

	if p.ip, err = w.publicIP(ctx); err != nil {
		return err
	}
	if p.port, err = w.askPort(ctx, ":"); err != nil {
		return err
	}
	p.settings.Listen = fmt.Sprintf(":%d", p.port)
	p.settings.URL = hubURL(p.host, p.port)
	p.settings.TLS = tlsSettings{Mode: "acme", CloudflareTokenFile: cfTokenPath, CA: w.o.acmeCA, Email: w.o.email}
	p.bindLow = p.port < 1024
	return nil
}

// checkSystemd makes sure systemd can give firelink-tunnel its token
// as a credential.
func (w *wizard) checkSystemd(ctx context.Context) error {
	out, err := w.h.run(ctx, command{args: []string{"systemctl", "--version"}})
	if err != nil {
		return err
	}
	m := systemdVersionRe.FindStringSubmatch(out)
	if m == nil {
		return fmt.Errorf("systemctl --version: no version in %q", strings.TrimSpace(out))
	}
	if v, _ := strconv.Atoi(m[1]); v < minSystemd {
		return fmt.Errorf("Cloudflare Tunnel needs systemd %d or newer to hand cloudflared its token as a credential, and this is systemd %d; reach the hub directly (-access direct), or upgrade the system", minSystemd, v)
	}
	return nil
}

var systemdVersionRe = regexp.MustCompile(`(?m)^systemd (\d+)\b`)

func tunnelPermission(err error) error {
	if cloudflare.IsForbidden(err) {
		return fmt.Errorf("%w\nA tunnel needs a token with both %q and %q (docs/deploy.md §1.1)", err, cloudflare.PermTunnel, cloudflare.PermDNS)
	}
	return err
}

// tunnelName is the tunnel's name on Cloudflare: one per hub address, so
// setup run again finds it.
func tunnelName(host string) string { return "firelink-" + strings.ReplaceAll(host, ".", "-") }

// cloudflareLogin gets a token that works and the zones it sees: from
// -cloudflare-token-file or CLOUDFLARE_API_TOKEN, else asked for.
func (w *wizard) cloudflareLogin(ctx context.Context) (*cloudflare.Client, []cloudflare.Zone, error) {
	token, asked := w.envToken, false
	if w.o.tokenFile != "" {
		b, err := os.ReadFile(w.o.tokenFile)
		if err != nil {
			return nil, nil, err
		}
		token = strings.TrimSpace(string(b))
	}
	for tries := 1; ; tries++ {
		if token == "" {
			if tries == 1 {
				w.say("Setup needs a Cloudflare API token: the \"Edit zone DNS\" template, and for a tunnel")
				w.say("also %s (docs/deploy.md §1.1).", cloudflare.PermTunnel)
			}
			var err error
			if token, err = w.ask.password("Cloudflare API token", "-cloudflare-token-file or CLOUDFLARE_API_TOKEN"); err != nil {
				return nil, nil, err
			}
			asked = true
		}
		c := &cloudflare.Client{Token: token, Base: w.h.urls.Cloudflare, HTTP: w.h.http}
		zones, err := checkToken(ctx, c)
		if err == nil {
			w.say("The token works.")
			return c, zones, nil
		}
		var ce *cloudflare.Error
		if !asked || tries >= 3 || !errors.As(err, &ce) || !ce.Invalid() {
			return nil, nil, err
		}
		w.say("%v", err)
		token = ""
	}
}

// checkToken verifies the token and lists its active zones. A token made
// under an account is not known to the verify endpoint, so listing zones
// is what decides.
func checkToken(ctx context.Context, c *cloudflare.Client) ([]cloudflare.Zone, error) {
	verr := c.Verify(ctx)
	var ce *cloudflare.Error
	if verr != nil && !(errors.As(verr, &ce) && ce.Invalid()) {
		return nil, verr
	}
	zones, err := c.Zones(ctx)
	if err != nil {
		if verr != nil {
			return nil, verr
		}
		return nil, err
	}
	if len(zones) == 0 {
		return nil, fmt.Errorf("the token sees no domain: give it %q with the domain under Zone Resources", cloudflare.PermDNS)
	}
	return zones, nil
}

// pickZone is -zone, the only zone, or the one chosen.
func (w *wizard) pickZone(zones []cloudflare.Zone) (cloudflare.Zone, error) {
	var active []cloudflare.Zone
	var names []string
	for _, z := range zones {
		if want := strings.ToLower(strings.TrimSuffix(w.o.zone, ".")); want != "" && z.Name == want {
			if z.Status != "active" {
				return z, fmt.Errorf("%s is %s on Cloudflare; finish adding it (its name servers) first", z.Name, z.Status)
			}
			return z, nil
		}
		if z.Status == "active" {
			active = append(active, z)
			names = append(names, z.Name)
		}
	}
	switch {
	case w.o.zone != "":
		return cloudflare.Zone{}, fmt.Errorf("the token does not see %s; it sees %s", w.o.zone, strings.Join(names, ", "))
	case len(active) == 0:
		return cloudflare.Zone{}, errors.New("none of the token's domains is active on Cloudflare yet")
	case len(active) == 1:
		w.say("Domain: %s", active[0].Name)
		return active[0], nil
	case w.ask.yes:
		return cloudflare.Zone{}, fmt.Errorf("-y: give -zone, one of %s", strings.Join(names, ", "))
	}
	i, err := w.ask.choose("Which domain?", names, 0)
	return active[i], err
}

// replaceRecords asks before deleting records in the way.
func (w *wizard) replaceRecords(host string) func([]cloudflare.Record) bool {
	return func(rs []cloudflare.Record) bool {
		if w.o.replaceDNS {
			return true
		}
		var s []string
		for _, r := range rs {
			s = append(s, r.String())
		}
		ok, err := w.ask.confirm(fmt.Sprintf("%s has %s. Replace it?", host, strings.Join(s, ", ")), false)
		return err == nil && ok
	}
}

func (w *wizard) putRecord(ctx context.Context, p *plan, r cloudflare.Record) error {
	r.TTL, r.Comment = 1, "Bonfire hub (firelink setup)"
	did, err := p.cf.PutRecord(ctx, p.zone.ID, r, w.replaceRecords(p.host))
	if err != nil {
		if w.ask.yes && !w.o.replaceDNS && strings.Contains(err.Error(), "replace it") {
			err = fmt.Errorf("%w (-replace-dns)", err)
		}
		return err
	}
	w.say("DNS: %s.", did)
	return nil
}

// provisionDirect points the name at this server and keeps the token for
// the hub's DNS-01 renewals.
func (w *wizard) provisionDirect(ctx context.Context, p *plan) error {
	if err := w.putRecord(ctx, p, cloudflare.Record{Type: "A", Name: p.host, Content: p.ip}); err != nil {
		return err
	}
	if err := w.h.writeFile(cfTokenPath, []byte(p.cf.Token+"\n"), 0o640, "root", hubUser); err != nil {
		return err
	}
	w.say("Saved the token in %s for the hub's certificate renewals.", cfTokenPath)
	w.note("Open TCP %d in the firewall and the cloud provider's security group.", p.port)
	return nil
}

// provisionTunnel makes (or finds) the tunnel, routes the name through it
// to the hub and runs cloudflared as a service. The API token is not kept.
func (w *wizard) provisionTunnel(ctx context.Context, p *plan) error {
	c, acc := p.cf, p.zone.Account.ID
	tun, token := p.tunnel, ""
	var err error
	if tun == nil {
		if tun, err = c.CreateTunnel(ctx, acc, tunnelName(p.host)); err != nil {
			return tunnelPermission(err)
		}
		token = tun.Token
		w.say("Made the tunnel %s.", tun.Name)
	} else {
		w.say("Using the tunnel %s.", tun.Name)
	}
	if token == "" {
		if token, err = c.TunnelToken(ctx, acc, tun.ID); err != nil {
			return tunnelPermission(err)
		}
	}
	rules := []cloudflare.Ingress{{Hostname: p.host, Service: fmt.Sprintf("http://127.0.0.1:%d", p.port)}}
	if err := c.SetIngress(ctx, acc, tun.ID, rules); err != nil {
		return tunnelPermission(err)
	}
	if err := w.putRecord(ctx, p, cloudflare.Record{Type: "CNAME", Name: p.host, Content: cloudflare.TunnelTarget(tun.ID), Proxied: true}); err != nil {
		return err
	}
	bin, err := w.installCloudflared(ctx)
	if err != nil {
		return err
	}
	if err := w.h.writeFile(tunTokenPath, []byte(token+"\n"), 0o600, "root", "root"); err != nil {
		return err
	}
	if err := w.h.writeFile(tunUnitPath, []byte(tunnelUnit(bin)), 0o644, "root", "root"); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"systemctl", "daemon-reload"},
		{"systemctl", "enable", "firelink-tunnel"},
		{"systemctl", "restart", "firelink-tunnel"},
	} {
		if _, err := w.h.run(ctx, command{args: args}); err != nil {
			return err
		}
	}
	w.say("Started firelink-tunnel (cloudflared).")
	w.note("The Cloudflare API token was not saved; setup needs one again to change the tunnel.")
	return nil
}

// tunnelUnit runs cloudflared for the hub. The token reaches it as a
// systemd credential, so it is in no command line or unit file; %d is
// where systemd puts credentials (248 and newer, checkSystemd).
func tunnelUnit(bin string) string {
	return `# Cloudflare Tunnel to the Bonfire hub, written by firelink setup
# (docs/deploy.md §1.2). The tunnel's routes live on Cloudflare; its token
# is in ` + tunTokenPath + `.
[Unit]
Description=Cloudflare Tunnel to the Bonfire hub (firelink)
After=network-online.target
Wants=network-online.target

[Service]
DynamicUser=yes
LoadCredential=tunnel-token:` + tunTokenPath + `
ExecStart=` + bin + ` --no-autoupdate tunnel run --token-file %d/tunnel-token
Restart=on-failure
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
`
}

// installCloudflared finds cloudflared, new enough, or installs it: from
// Cloudflare's apt repository on Debian and Ubuntu, else the program from
// its GitHub releases.
func (w *wizard) installCloudflared(ctx context.Context) (string, error) {
	for _, bin := range []string{"/usr/bin/cloudflared", "/usr/local/bin/cloudflared"} {
		if w.h.exists(bin) {
			if v, err := w.cloudflaredVersion(ctx, bin); err == nil && versionAtLeast(v, minCloudflared) {
				w.say("Using cloudflared %s.", v)
				return bin, nil
			}
		}
	}
	var bin string
	if w.debianLike() {
		w.say("Installing cloudflared from Cloudflare's apt repository…")
		key, err := w.h.get(ctx, w.h.urls.CloudflaredKey, 1<<20)
		if err != nil {
			return "", err
		}
		if err := w.h.writeFile("/usr/share/keyrings/cloudflare-main.gpg", key, 0o644, "root", "root"); err != nil {
			return "", err
		}
		list := "deb [signed-by=/usr/share/keyrings/cloudflare-main.gpg] https://pkg.cloudflare.com/cloudflared any main\n"
		if err := w.h.writeFile("/etc/apt/sources.list.d/cloudflared.list", []byte(list), 0o644, "root", "root"); err != nil {
			return "", err
		}
		for _, args := range [][]string{
			{"apt-get", "update"},
			{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "cloudflared"},
		} {
			if _, err := w.h.run(ctx, command{args: args}); err != nil {
				return "", err
			}
		}
		bin = "/usr/bin/cloudflared"
	} else {
		if w.h.arch != "amd64" && w.h.arch != "arm64" {
			return "", fmt.Errorf("no cloudflared download for %s; install cloudflared %s or newer and run setup again", w.h.arch, minCloudflared)
		}
		w.say("Downloading cloudflared from its GitHub releases…")
		b, err := w.h.get(ctx, w.h.urls.CloudflaredReleases+"/cloudflared-linux-"+w.h.arch, 256<<20)
		if err != nil {
			return "", err
		}
		bin = "/usr/local/bin/cloudflared"
		if err := w.h.writeFile(bin, b, 0o755, "root", "root"); err != nil {
			return "", err
		}
		w.note("cloudflared in %s does not update itself; run setup again, or replace it, for a new one.", bin)
	}
	v, err := w.cloudflaredVersion(ctx, bin)
	if err != nil {
		return "", err
	}
	if !versionAtLeast(v, minCloudflared) {
		return "", fmt.Errorf("cloudflared %s is older than %s, the first that reads its token from a file", v, minCloudflared)
	}
	w.say("Installed cloudflared %s.", v)
	return bin, nil
}

var cloudflaredVersionRe = regexp.MustCompile(`\b(\d{4}\.\d+\.\d+)\b`)

func (w *wizard) cloudflaredVersion(ctx context.Context, bin string) (string, error) {
	out, err := w.h.run(ctx, command{args: []string{bin, "--version"}})
	if err != nil {
		return "", err
	}
	m := cloudflaredVersionRe.FindStringSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("%s --version: no version in %q", bin, strings.TrimSpace(out))
	}
	return m[1], nil
}

// versionAtLeast compares year.month.patch versions.
func versionAtLeast(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range b {
		var x, y int
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		y, _ = strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return true
}

// debianLike: Debian, Ubuntu and their kin, with apt.
func (w *wizard) debianLike() bool {
	b, err := w.h.readFile("/etc/os-release")
	if err != nil || !w.h.exists("/usr/bin/apt-get") {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok || (k != "ID" && k != "ID_LIKE") {
			continue
		}
		for _, id := range strings.Fields(strings.Trim(v, `"'`)) {
			if id == "debian" || id == "ubuntu" {
				return true
			}
		}
	}
	return false
}
