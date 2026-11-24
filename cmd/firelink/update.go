package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/hub"
	"github.com/YukiagoTpf/bonfire/internal/hubupdate"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// UpdateConfig is about newer firelink releases ([update],
// docs/architecture.md §14.1).
type UpdateConfig struct {
	// Check has the running hub look for a newer firelink a few minutes
	// after it starts and then daily, and tell the owner devices. On by
	// default. The hub never replaces itself: `firelink update` does.
	Check bool `toml:"check"`
	// URL is where releases are: SHA256SUMS, its signature, dist.json and
	// the programs. The project's GitHub releases by default.
	URL string `toml:"url"`
}

// Where a packaged hub lives (docs/deploy.md §1).
const (
	updateBin  = "/usr/local/bin/firelink"
	updateUser = "firelink"
	updateUnit = "firelink"
)

// startUpdateChecks has the running hub look for a newer firelink, unless
// [update] check is off.
func startUpdateChecks(ctx context.Context, cfg *Config, h *hub.Hub) error {
	if !cfg.Update.Check {
		return nil
	}
	src, err := hubupdate.NewSource(cfg.Update.URL)
	if err != nil {
		return err
	}
	go h.RunUpdateChecks(ctx, func(ctx context.Context) (string, int64, error) {
		rel, err := src.Latest(ctx)
		if err != nil {
			return "", 0, err
		}
		return rel.Version, rel.Build, nil
	}, version.BuildNumber())
	return nil
}

// updateCmd installs a newer firelink from the release address, run by
// hand as root (docs/deploy.md §1.4); -check only says whether there is one.
func updateCmd(args []string) error {
	fs := flag.NewFlagSet("firelink", flag.ContinueOnError)
	check := fs.Bool("check", false, "only say whether there is a newer firelink")
	pos, path := flags(fs, args)
	if len(pos) != 0 {
		return errors.New("usage: firelink update [-check]")
	}
	if !*check && os.Geteuid() != 0 {
		return errors.New("firelink update replaces the program and restarts the service: run it as root (sudo firelink update)")
	}
	cfg, err := loadConfig(*path)
	if err != nil {
		return err
	}
	src, err := hubupdate.NewSource(cfg.Update.URL)
	if err != nil {
		return err
	}
	config, err := filepath.Abs(*path)
	if err != nil {
		return err
	}
	u := &selfUpdate{
		src: src, build: version.BuildNumber(), version: version.Version, goos: runtime.GOOS, goarch: runtime.GOARCH,
		bin: updateBin, config: config, user: updateUser, unit: updateUnit, run: runUpdateCommand, out: os.Stdout,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *check {
		return u.check(ctx)
	}
	return u.update(ctx)
}

// updateCommand is a program firelink update runs, as root or as user.
type updateCommand struct {
	user string
	name string
	args []string
}

func (c updateCommand) String() string { return strings.Join(append([]string{c.name}, c.args...), " ") }

// runUpdateCommand runs a command and returns what it printed.
func runUpdateCommand(ctx context.Context, c updateCommand) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.name, c.args...)
	if c.user != "" {
		if err := runAsUser(cmd, c.user); err != nil {
			return nil, err
		}
	}
	return cmd.CombinedOutput()
}

// selfUpdate replaces an installed firelink with a newer release.
type selfUpdate struct {
	src *hubupdate.Source
	// This firelink.
	build        int64
	version      string
	goos, goarch string
	// The installed program, the config, the service's user and unit.
	bin, config, user, unit string
	// run runs commands: the new program, firelink release, systemctl.
	run func(ctx context.Context, c updateCommand) ([]byte, error)
	out io.Writer
	// tmp is where the release is downloaded to; the system's when empty.
	tmp string
}

// latest finds the release, and says plainly why it will not do.
func (u *selfUpdate) latest(ctx context.Context) (*hubupdate.Release, error) {
	rel, err := u.src.Latest(ctx)
	switch {
	case errors.Is(err, hubupdate.ErrNotFound):
		return nil, fmt.Errorf("no firelink release at %s", u.src.URL)
	case errors.Is(err, dist.ErrUnsigned):
		return nil, fmt.Errorf("the release at %s is not signed (no SHA256SUMS.sig); not using it", u.src.URL)
	case err != nil:
		return nil, fmt.Errorf("the release at %s: %w", u.src.URL, err)
	}
	return rel, nil
}

// check says whether there is a newer firelink.
func (u *selfUpdate) check(ctx context.Context) error {
	rel, err := u.latest(ctx)
	if err != nil {
		return err
	}
	switch {
	case u.build <= 0:
		fmt.Fprintf(u.out, "This firelink (%s) is a local build with no build number. The newest release is build %d (%s).\n", u.version, rel.Build, rel.Version)
	case rel.Build > u.build:
		fmt.Fprintf(u.out, "A newer firelink is out: build %d (%s); this is build %d (%s).\nInstall it with: sudo firelink update\n", rel.Build, rel.Version, u.build, u.version)
	default:
		fmt.Fprintf(u.out, "firelink is up to date: build %d (%s).\n", u.build, u.version)
	}
	return nil
}

// update downloads the newer release and checks it, publishes its bonfire and
// holder builds with the new firelink, puts that in place of the old one (kept as
// .old) and restarts the service.
func (u *selfUpdate) update(ctx context.Context) error {
	if u.goos != "linux" {
		return errors.New("firelink update is for the hub's Linux server")
	}
	if u.build <= 0 {
		return fmt.Errorf("this firelink (%s) is a local build with no build number; install a release by hand (docs/deploy.md §1)", u.version)
	}
	if _, err := os.Stat(u.bin); err != nil {
		return fmt.Errorf("no firelink at %s to update: %w", u.bin, err)
	}
	rel, err := u.latest(ctx)
	if err != nil {
		return err
	}
	if rel.Build <= u.build {
		fmt.Fprintf(u.out, "firelink is up to date: build %d (%s).\n", u.build, u.version)
		return nil
	}
	name := "firelink-linux-" + u.goarch
	if _, ok := rel.Sums[name]; !ok {
		return fmt.Errorf("build %d has no %s", rel.Build, name)
	}
	fmt.Fprintf(u.out, "Updating firelink from build %d (%s) to build %d (%s).\n", u.build, u.version, rel.Build, rel.Version)

	dir, err := os.MkdirTemp(u.tmp, "firelink-update-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	// firelink release runs as the service's user, which reads it.
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	fmt.Fprintf(u.out, "Downloading %d files from %s\n", len(rel.Sums), u.src.URL)
	if err := u.src.FetchAll(ctx, rel, dir); err != nil {
		return err
	}
	fmt.Fprintln(u.out, "Signature and SHA256SUMS check out.")

	// Beside the old program, so it runs there and takes its place in one
	// rename.
	next := u.bin + ".new"
	defer os.Remove(next)
	if err := copyUpdateFile(filepath.Join(dir, name), next, 0o755); err != nil {
		return err
	}
	out, err := u.run(ctx, updateCommand{name: next, args: []string{"version"}})
	if err != nil || !strings.HasPrefix(string(out), "firelink ") {
		return fmt.Errorf("build %d does not run here: %v %s", rel.Build, err, strings.TrimSpace(string(out)))
	}
	release := updateCommand{user: u.user, name: next, args: []string{"release", "-config", u.config, dir}}
	out, err = u.run(ctx, release)
	u.out.Write(out)
	if err != nil {
		keep = true
		return fmt.Errorf("publishing the bonfire and holder builds failed (%v); nothing is replaced. The release is in %s", err, dir)
	}
	if err := keepOld(u.bin, u.bin+".old"); err != nil {
		return err
	}
	if err := os.Rename(next, u.bin); err != nil {
		return err
	}
	fmt.Fprintf(u.out, "firelink build %d is in %s; the old one is %s.old.\n", rel.Build, u.bin, u.bin)
	restart := updateCommand{name: "systemctl", args: []string{"restart", u.unit}}
	if out, err := u.run(ctx, restart); err != nil {
		return fmt.Errorf("%s: %v %s\nTo go back: mv %s.old %s && systemctl restart %s", restart, err, strings.TrimSpace(string(out)), u.bin, u.bin, u.unit)
	}
	fmt.Fprintf(u.out, "Restarted %s; apps reconnect by themselves.\n", u.unit)
	return nil
}

// keepOld leaves a copy of the program as old: a hard link when it can.
func keepOld(bin, old string) error {
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if os.Link(bin, old) == nil {
		return nil
	}
	return copyUpdateFile(bin, old, 0o755)
}

func copyUpdateFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	os.Remove(to)
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(to, mode)
	}
	return err
}
