package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
)

// Where a hub lives (docs/architecture.md §14.1).
const (
	etcDir       = "/etc/firelink"
	defaultData  = "/var/lib/firelink"
	binPath      = "/usr/local/bin/firelink"
	unitPath     = "/etc/systemd/system/firelink.service"
	dropinDir    = "/etc/systemd/system/firelink.service.d"
	dropinPath   = dropinDir + "/setup-bind.conf"
	cfTokenPath  = etcDir + "/cloudflare-token"
	tunTokenPath = etcDir + "/tunnel-token"
	tunUnitPath  = "/etc/systemd/system/firelink-tunnel.service"
	hubUser      = "firelink"
)

// host is the machine `firelink setup` works on. Every outside effect goes
// through it, so tests run setup against a temporary root, a fake command
// runner and fake web services.
type host struct {
	// root is "/" on a real machine; paths below are joined to it.
	root string
	goos string
	arch string
	euid int
	// self is this program, installed as binPath when that is missing.
	self string
	urls setupURLs

	run        func(ctx context.Context, c command) (string, error)
	http       *http.Client
	lookupUser func(name string) (uid, gid int, err error)
	chown      func(path string, uid, gid int) error
	// canListen tries to listen on a TCP address and closes it again.
	canListen func(addr string) error
	localIP   func() (string, error)
	hostname  func() (string, error)
	// issueIPCert gets the first IP address certificate, as root.
	issueIPCert func(ctx context.Context, r ipCertRequest) error
	health      func(ctx context.Context, c healthCheck) error
	now         func() time.Time
	sleep       func(time.Duration)
}

// setupURLs are the outside services setup talks to.
type setupURLs struct {
	Cloudflare string
	// IP returns the address a request comes from: a Cloudflare trace
	// ("ip=203.0.113.7" among other lines) or just the address.
	IP string
	// cloudflared's apt key and the GitHub releases it is downloaded from
	// on systems without apt.
	CloudflaredKey      string
	CloudflaredReleases string
}

var defaultSetupURLs = setupURLs{
	Cloudflare:          "https://api.cloudflare.com/client/v4",
	IP:                  "https://1.1.1.1/cdn-cgi/trace",
	CloudflaredKey:      "https://pkg.cloudflare.com/cloudflare-main.gpg",
	CloudflaredReleases: "https://github.com/cloudflare/cloudflared/releases/latest/download",
}

// command is a program setup runs.
type command struct {
	// user runs it as that user (with runuser); root when empty.
	user string
	args []string
}

func (c command) String() string {
	s := strings.Join(c.args, " ")
	if c.user != "" {
		s = "(as " + c.user + ") " + s
	}
	return s
}

// ipCertRequest asks for an IP address certificate.
type ipCertRequest struct {
	Dir       string
	IP        string
	Challenge string
	CA        string
	Email     string
}

// healthCheck is how setup sees whether the hub came up.
type healthCheck struct {
	// URL is the hub's address; /v1/health is added.
	URL string
	// Dial, when set, connects there instead of to URL's host: the hub on
	// this machine, before DNS or the firewall play a part.
	Dial string
	// Pin is the self-signed certificate's pin.
	Pin string
	// Insecure skips checking the certificate (a staging CA's).
	Insecure bool
}

func realHost() *host {
	self, _ := os.Executable()
	return &host{
		root:        "/",
		goos:        runtime.GOOS,
		arch:        runtime.GOARCH,
		euid:        os.Geteuid(),
		self:        self,
		urls:        defaultSetupURLs,
		run:         runCommand,
		http:        &http.Client{Timeout: 2 * time.Minute},
		lookupUser:  lookupUser,
		chown:       os.Lchown,
		canListen:   canListen,
		localIP:     localIP,
		hostname:    os.Hostname,
		issueIPCert: issueIPCert,
		health:      checkHealth,
		now:         time.Now,
		sleep:       time.Sleep,
	}
}

func runCommand(ctx context.Context, c command) (string, error) {
	args := c.args
	if c.user != "" {
		args = append([]string{"runuser", "-u", c.user, "--"}, args...)
	}
	out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 2000 {
			msg = "…" + msg[len(msg)-2000:]
		}
		if msg != "" {
			err = fmt.Errorf("%s: %w\n%s", c, err, msg)
		} else {
			err = fmt.Errorf("%s: %w", c, err)
		}
	}
	return string(out), err
}

func lookupUser(name string) (int, int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	return uid, gid, err
}

func canListen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}

// localIP is the address this machine reaches others on: the source of
// its default route, else the first private IPv4 address.
func localIP() (string, error) {
	// A UDP "connection" only picks a route; nothing is sent.
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		ip := c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
		if !ip.IsLoopback() {
			return ip.String(), nil
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", err
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String(), nil
		}
	}
	return "", errors.New("no local network address found")
}

// checkHealth asks the hub's /v1/health once.
func checkHealth(ctx context.Context, c healthCheck) error {
	tr := &http.Transport{Proxy: nil, TLSClientConfig: certpin.TLSConfig(c.Pin)}
	if c.Insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	if c.Dial != "" {
		d := &net.Dialer{Timeout: 5 * time.Second}
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, c.Dial)
		}
	}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(c.URL, "/")+"/v1/health", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"ok":true`) {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// p is a path on the host.
func (h *host) p(path string) string { return filepath.Join(h.root, path) }

func (h *host) exists(path string) bool {
	_, err := os.Stat(h.p(path))
	return err == nil
}

func (h *host) readFile(path string) ([]byte, error) { return os.ReadFile(h.p(path)) }

// ids are a user's uid and gid; root is 0, 0.
func (h *host) ids(name string) (int, int, error) {
	if name == "root" {
		return 0, 0, nil
	}
	return h.lookupUser(name)
}

// owner sets a path's owner and group, by name.
func (h *host) owner(path, owner, group string) error {
	uid, _, err := h.ids(owner)
	if err != nil {
		return err
	}
	_, gid, err := h.ids(group)
	if err != nil {
		return err
	}
	return h.chown(h.p(path), uid, gid)
}

// mkdir makes a directory, or fixes the mode and owner of one there.
func (h *host) mkdir(path string, mode os.FileMode, owner, group string) error {
	if err := os.MkdirAll(h.p(path), mode); err != nil {
		return err
	}
	if err := os.Chmod(h.p(path), mode); err != nil {
		return err
	}
	return h.owner(path, owner, group)
}

// writeFile replaces a file atomically with this mode and owner.
func (h *host) writeFile(path string, data []byte, mode os.FileMode, owner, group string) error {
	full := h.p(path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".setup-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), full); err != nil {
		return err
	}
	// Root's until here: only ever less readable than it ends up.
	return h.owner(path, owner, group)
}

// remove deletes a file; one that is not there is fine.
func (h *host) remove(path string) (bool, error) {
	err := os.Remove(h.p(path))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// chownAll gives a directory tree to a user.
func (h *host) chownAll(path, owner string) error {
	uid, gid, err := h.ids(owner)
	if err != nil {
		return err
	}
	return filepath.WalkDir(h.p(path), func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return h.chown(p, uid, gid)
	})
}

// get downloads a URL.
func (h *host) get(ctx context.Context, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := h.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", url, max)
	}
	return b, nil
}

// publicIPv4 asks a web service which address this machine's requests
// come from.
func (h *host) publicIPv4(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b, err := h.get(ctx, h.urls.IP, 64<<10)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	for _, l := range strings.Split(s, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "ip="); ok {
			s = v
			break
		}
	}
	ip := net.ParseIP(s)
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("%s did not give an IPv4 address", h.urls.IP)
	}
	return ip.String(), nil
}
