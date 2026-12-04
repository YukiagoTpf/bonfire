// Command firelink is the hub (docs/architecture.md §3).
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certs"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/hubplugin"
	"github.com/YukiagoTpf/bonfire/internal/pairing"
	"github.com/YukiagoTpf/bonfire/internal/pluginstore"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/push/apns"
	"github.com/YukiagoTpf/bonfire/internal/push/fcm"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

const usage = `usage:
  firelink setup [-dist <dir>] [-y] ...            set this server up as a hub, as root (firelink setup -h)
  firelink init [-name <hub name>]                 create the database
  firelink serve                                   run the hub
  firelink projects unsplit                        restore pre-migration projects with the hub stopped
  firelink kindle machine <name>                   pairing code for a machine
  firelink kindle device <name> [-limited]         pairing code for a phone, tablet or CLI
  firelink devices                                 list paired machines and devices
  firelink release <dist directory>                publish bonfire builds for machines to update to
  firelink update [-check]                         install a newer firelink (as root)
  firelink link token|add|list|drop|up ...         chain hubs (firelink link for more)
  firelink plugin <command> ...                   manage plugins on this hub
  firelink revoke <device id>
  firelink version

All commands take -config <path> (default /etc/firelink/config.toml,
or FIRELINK_CONFIG). FIRELINK_LOG=debug for verbose logs.
`

// pairCodeTTL is how long a pairing code works (docs/architecture.md §13.3).
const pairCodeTTL = hub.InviteTTL

func main() {
	// -config may also come before the command.
	if len(os.Args) > 2 && os.Args[1] == "-config" {
		os.Setenv("FIRELINK_CONFIG", os.Args[2])
		os.Args = append(os.Args[:1], os.Args[3:]...)
	} else if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "-config=") {
		os.Setenv("FIRELINK_CONFIG", strings.TrimPrefix(os.Args[1], "-config="))
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	args := os.Args[2:]
	switch os.Args[1] {
	case "version":
		fmt.Println("firelink", version.Version)
		return
	case "setup":
		err = setupCmd(args)
	case "init":
		err = initCmd(args)
	case "serve":
		err = serveCmd(args)
	case "projects":
		err = projectsCmd(args)
	case "plugin":
		err = firelinkPluginCmd(args)
	case hubplugin.BootstrapCommand:
		err = hubplugin.SandboxExec(args)
	case "kindle":
		err = kindleCmd(args)
	case "devices":
		err = devicesCmd(args)
	case "revoke":
		err = revokeCmd(args)
	case "release":
		err = releaseCmd(args)
	case "link":
		err = linkCmd(args)
	case "update":
		err = updateCmd(args)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "firelink:", err)
		os.Exit(1)
	}
}

// flags parses flags that may come before or after positional arguments.
func flags(fs *flag.FlagSet, args []string) ([]string, *string) {
	def := os.Getenv("FIRELINK_CONFIG")
	if def == "" {
		def = defaultConfigPath
	}
	cfg := fs.String("config", def, "config file")
	fs.SetOutput(os.Stderr)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			os.Exit(2)
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, cfg
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

func openStore(cfg *Config) (*hub.Store, error) { return openStoreWith(cfg, hub.OpenStore) }

func openStoreWith(cfg *Config, open func(string) (*hub.Store, error)) (*hub.Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(cfg.DataDir, "hub.db")
	s, err := open(path)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	return s, nil
}

func setup(args []string, extra func(*flag.FlagSet)) (*Config, *hub.Store, []string, error) {
	fs := flag.NewFlagSet("firelink", flag.ContinueOnError)
	if extra != nil {
		extra(fs)
	}
	pos, path := flags(fs, args)
	cfg, err := loadConfig(*path)
	if err != nil {
		return nil, nil, nil, err
	}
	s, err := openStore(cfg)
	return cfg, s, pos, err
}

func initCmd(args []string) error {
	var name *string
	cfg, s, _, err := setup(args, func(fs *flag.FlagSet) { name = fs.String("name", "", "hub name shown in apps") })
	if err != nil {
		return err
	}
	defer s.Close()
	n := *name
	if n == "" {
		n = cfg.Name
	}
	id, hubName, err := s.Init(n)
	if err != nil {
		return err
	}
	fmt.Printf("hub %s (%s) ready in %s\n", id, hubName, cfg.DataDir)
	return nil
}

func serveCmd(args []string) error {
	_, configPath := flags(flag.NewFlagSet("serve", flag.ContinueOnError), args)
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	lock, err := lockHub(cfg.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	s, err := openStoreWith(cfg, hub.OpenServerStore)
	if err != nil {
		return err
	}
	defer s.Close()
	level := slog.LevelInfo
	if os.Getenv("FIRELINK_LOG") == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.Name != "" {
		if _, _, err := s.Init(cfg.Name); err != nil {
			return err
		}
	}
	h, err := hub.New(s, log)
	if err != nil {
		return err
	}
	plugins, err := pluginstore.NewHub(cfg.DataDir, cfg.path)
	if err != nil {
		return err
	}
	defer h.StartHubPlugins(ctx, plugins)()
	rel, err := hub.OpenReleases(filepath.Join(cfg.DataDir, "releases"))
	if err != nil {
		return err
	}
	h.SetReleases(rel)
	h.AllowDaemonUploads(cfg.Releases.BonfireUploads)
	if cfg.TLS.Mode == "proxy" {
		h.BehindProxy(cfg.TLS.ClientIPHeader)
	}
	if cfg.Web.Dir != "" {
		web, err := hub.OpenWeb(cfg.Web.Dir)
		if err != nil {
			return err
		}
		h.SetWeb(web)
		log.Info("web client on", "dir", cfg.Web.Dir)
	}
	if len(cfg.Web.AllowedOrigins) > 0 {
		if err := h.SetAllowedOrigins(cfg.Web.AllowedOrigins); err != nil {
			return err
		}
		log.Info("web cross-origin access on", "allowed_origins", len(cfg.Web.AllowedOrigins))
	}
	blobsMax := int64(hub.DefaultBlobsMax)
	if cfg.FilesMaxMB > 0 {
		blobsMax = int64(cfg.FilesMaxMB) << 20
	}
	blobs, err := hub.OpenBlobs(filepath.Join(cfg.DataDir, "blobs"), blobsMax)
	if err != nil {
		return err
	}
	h.SetBlobs(blobs)
	if f := cfg.Push.FCMServiceAccountFile; f != "" {
		sender, err := fcm.Load(f)
		if err != nil {
			return err
		}
		h.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_FCM, fcmSender{sender})
		log.Info("pushes on", "fcm_project", sender.ProjectID)
	}
	if p := cfg.Push; p.APNsKeyFile != "" {
		sender, err := apns.Load(p.APNsKeyFile, p.APNsKeyID, p.APNsTeamID)
		if err != nil {
			return err
		}
		h.SetPushSender(pb.PushPlatform_PUSH_PLATFORM_APNS, apnsSender{sender})
		log.Info("pushes on", "apns_key", p.APNsKeyID)
	}
	tlsCfg, err := tlsConfig(ctx, cfg, log)
	if err != nil {
		return err
	}
	if cfg.URL != "" {
		addr, err := hubAddress(cfg)
		if err == nil {
			err = h.SetAddress(addr)
		}
		if err != nil {
			log.Warn("adding machines and devices from the app is off", "err", err)
		}
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	go h.Run(ctx)
	if err := startUpdateChecks(ctx, cfg, h); err != nil {
		return err
	}
	links := make([]hub.LinkConfig, 0, len(cfg.Links))
	for _, l := range cfg.Links {
		links = append(links, l.hub())
	}
	h.RunLinks(ctx, links)
	log.Info("firelink serving", "version", version.Version, "hub", h.ID, "listen", ln.Addr().String(), "tls", cfg.TLS.Mode, "links", len(links))
	err = hub.Serve(ctx, ln, h.Handler(), tlsCfg, log)
	h.Drain(5 * time.Second)
	return err
}

func tlsConfig(ctx context.Context, cfg *Config, log *slog.Logger) (*tls.Config, error) {
	switch cfg.TLS.Mode {
	case "off":
		log.Warn("TLS is off; use this for local development only")
		return nil, nil
	case "proxy":
		proxyMode(cfg, log)
		return nil, nil
	case "files":
		f := &certs.Files{CertFile: cfg.TLS.CertFile, KeyFile: cfg.TLS.KeyFile}
		if _, err := f.GetCertificate(nil); err != nil {
			return nil, err
		}
		return &tls.Config{GetCertificate: f.GetCertificate}, nil
	case "self":
		c, err := selfCert(cfg)
		if err != nil {
			return nil, err
		}
		log.Info("self-signed certificate; pairing codes carry its pin", "pin", c.Pin())
		return &tls.Config{GetCertificate: c.GetCertificate}, nil
	}
	a, err := acmeCerts(cfg, log)
	if err != nil {
		return nil, err
	}
	if err := a.Ensure(ctx); err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	go a.Run(ctx)
	return &tls.Config{GetCertificate: a.GetCertificate}, nil
}

// selfCert is the hub's self-signed certificate, made the first time.
func selfCert(cfg *Config) (*certs.Self, error) {
	c := &certs.Self{Hosts: cfg.TLS.Domains, Dir: filepath.Join(cfg.DataDir, "tls")}
	if err := c.Ensure(); err != nil {
		return nil, fmt.Errorf("self-signed certificate: %w", err)
	}
	return c, nil
}

func kindleCmd(args []string) error {
	var limited *bool
	cfg, s, pos, err := setup(args, func(fs *flag.FlagSet) { limited = fs.Bool("limited", false, "a device that may not start sessions") })
	if err != nil {
		return err
	}
	defer s.Close()
	if len(pos) != 2 || (pos[0] != "machine" && pos[0] != "device") {
		return errors.New("usage: firelink kindle machine|device <name>")
	}
	if cfg.URL == "" {
		return errors.New("set url in the config first")
	}
	role := pb.DeviceRole_DEVICE_ROLE_OWNER
	switch {
	case pos[0] == "machine":
		role = pb.DeviceRole_DEVICE_ROLE_MACHINE
	case *limited:
		role = pb.DeviceRole_DEVICE_ROLE_LIMITED
	}
	if _, _, err := s.Init(""); err != nil {
		return err
	}
	code, err := s.CreatePairCode(role, pos[1], pairCodeTTL)
	if err != nil {
		return err
	}
	// A self-signed hub: clients trust its certificate by the pin.
	addr, err := hubAddress(cfg)
	if err != nil {
		return err
	}
	inv := hub.InviteFor(addr, role, code, time.Now().Add(pairCodeTTL))
	fmt.Printf("Pairing code for %q (%s), valid for %v and once:\n\n", pos[1], pairing.RoleName(role), pairCodeTTL)
	if role == pb.DeviceRole_DEVICE_ROLE_MACHINE {
		if addr.Check() == nil {
			fmt.Printf("On a new machine, one command downloads bonfire from this hub, pairs and installs it.\nmacOS, Linux:\n\n  %s\n\nWindows (in PowerShell):\n\n  %s\n\nWith bonfire there already:\n\n", inv.InstallSh, inv.InstallPs1)
		}
		fmt.Printf("  %s\n", inv.Cli)
		return nil
	}
	fmt.Println("Scan with the app:")
	fmt.Println()
	if qr, err := qrText(inv.Link); err == nil {
		fmt.Print(qr)
		fmt.Println()
	}
	fmt.Printf("  %s\n\nor for the command-line client:\n\n  %s\n", inv.Link, inv.Cli)
	return nil
}

// hubAddress is how machines and devices reach the hub: its url, and for
// a self-signed hub the pins of its certificate.
func hubAddress(cfg *Config) (hub.Address, error) {
	a := hub.Address{URL: cfg.URL}
	if cfg.TLS.Mode == "self" {
		c, err := selfCert(cfg)
		if err != nil {
			return a, err
		}
		a.Pin, a.KeyPin = c.Pin(), c.PublicKeyPin()
	}
	return a, nil
}

func devicesCmd(args []string) error {
	_, s, _, err := setup(args, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	devs, err := s.Devices()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tNAME\tROLE\tPLATFORM\tLAST SEEN\tSTATUS\tREACHES")
	for _, d := range devs {
		seen := "never"
		if d.LastSeen.UnixMilli() > 0 {
			seen = d.LastSeen.Format(time.DateTime)
		}
		status := "active"
		if d.Revoked {
			status = "revoked"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.ID, d.Name, pairing.RoleName(d.Role), d.Platform, seen, status, reaches(d))
	}
	return w.Flush()
}

// reaches is what a hublink token reaches, in short.
func reaches(d *hub.Device) string {
	if d.Role != pb.DeviceRole_DEVICE_ROLE_HUBLINK {
		return ""
	}
	sc, err := hub.ParseLinkScope(d.Scope)
	if err != nil {
		return "?"
	}
	parts := sc.Envs
	if sc.All {
		parts = append([]string{"all"}, parts...)
	}
	out := strings.Join(parts, ",")
	if sc.Limited {
		out += " (limited)"
	}
	return out
}

func revokeCmd(args []string) error {
	_, s, pos, err := setup(args, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	if len(pos) != 1 {
		return errors.New("usage: firelink revoke <device id>")
	}
	if err := s.RevokeDevice(pos[0]); err != nil {
		return err
	}
	fmt.Println("revoked; a running hub closes its connections within a minute")
	return nil
}
