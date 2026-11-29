package main

// `bonfire install` runs the daemon in the background at login
// (docs/architecture.md §14.2): a LaunchAgent on macOS, a systemd user
// service on Linux, a scheduled task on Windows.

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
)

const (
	launchdLabel = "bonfire.daemon"
	systemdUnit  = "bonfire.service"
)

func installCmd(args []string) error {
	if len(args) == 1 && args[0] == "--fresh" {
		return installFreshDaemon()
	}
	if len(args) != 0 {
		return errors.New("usage: bonfire install [--fresh]")
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	if _, err := os.Stat(daemon.CredentialsPath(home)); err != nil {
		fmt.Println("Note: not paired with a hub yet; the daemon runs locally until you run `bonfire kindle`.")
	}
	exe, err := installBinary(home)
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		return installLaunchd(home, exe)
	case "linux":
		return installSystemd(home, exe)
	case "windows":
		return installTask(home, exe)
	}
	return fmt.Errorf("bonfire install does not support %s yet", runtime.GOOS)
}

func uninstallCmd(args []string) error {
	switch runtime.GOOS {
	case "darwin":
		plist, err := launchdPlistPath()
		if err != nil {
			return err
		}
		exec.Command("launchctl", "bootout", launchdTarget()).Run()
		if err := os.Remove(plist); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	case "linux":
		exec.Command("systemctl", "--user", "disable", "--now", systemdUnit).Run()
		unit, err := systemdUnitPath()
		if err != nil {
			return err
		}
		if err := os.Remove(unit); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		exec.Command("systemctl", "--user", "daemon-reload").Run()
	case "windows":
		if err := uninstallTask(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("bonfire uninstall does not support %s yet", runtime.GOOS)
	}
	fmt.Println("The daemon no longer starts at login. Pairing and settings stay in place.")
	return nil
}

// installBinary copies this binary to <home>/bin/bonfire, so the service
// and the agents' hooks keep working when the build directory changes.
// Running `bonfire install` from a newer build upgrades it.
func installBinary(home string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return "", err
	}
	name := "bonfire"
	if runtime.GOOS == "windows" {
		name = "bonfire.exe"
	}
	dst := filepath.Join(home, "bin", name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	if same, _ := filepath.EvalSymlinks(dst); same != self {
		if err := copyInto(self, dst); err != nil {
			return "", err
		}
	}
	// The Linux build beside it, for WSL: kept with the program, which
	// copies it into the distributions (docs/architecture.md §14.2).
	if runtime.GOOS == "windows" {
		if linux := linuxBeside(self); linux != "" {
			if err := copyInto(linux, filepath.Join(home, "bin", "bonfire-linux")); err != nil {
				return "", err
			}
		}
		if linuxHolder := holderbin.FindLinuxBeside(self); linuxHolder != "" {
			if err := copyInto(linuxHolder, filepath.Join(home, "bin", "holder-linux")); err != nil {
				return "", err
			}
		}
	}
	if err := installHolderBeside(home, self, runtime.GOOS, runtime.GOARCH, os.Stdout); err != nil {
		return "", err
	}
	return dst, nil
}

// installHolderBeside installs the holder shipped beside bonfire, if any.
// Removing obsolete holders afterwards only warns when it fails, as the
// updater does: they are removed at a later install or update.
func installHolderBeside(home, executable, goos, goarch string, out io.Writer) error {
	source := holderbin.FindBeside(executable, holderprotocol.Version, goos, goarch)
	if source == "" {
		return nil
	}
	if _, err := holderbin.Install(home, source, holderprotocol.Version, goos); err != nil {
		return err
	}
	if err := holderbin.Cleanup(home, holderprotocol.Version, goos); err != nil {
		fmt.Fprintf(out, "Note: old holder builds stay for now (%v); a later install or update removes them.\n", err)
	}
	return nil
}

// linuxBeside finds the Linux build next to a Windows program, as `make
// build-windows` or `make dist` names it; "" if there is none.
func linuxBeside(self string) string {
	for _, n := range []string{"bonfire-linux", "bonfire-linux-amd64"} {
		p := filepath.Join(filepath.Dir(self), n)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// copyInto copies a program to dst through a temporary file.
func copyInto(srcPath, dst string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return replaceFile(tmp, dst)
}

// replaceFile renames src over dst. A running program keeps its open copy;
// Windows does not allow replacing a running binary but does allow
// renaming it, so the old one moves aside first.
func replaceFile(src, dst string) error {
	if runtime.GOOS == "windows" {
		old := dst + ".old"
		os.Remove(old) // fails while that one still runs; fine
		if err := os.Rename(dst, old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(src, dst)
}

// serviceEnv passes on settings the daemon needs that a login session may
// not have, as name=value pairs in a fixed order.
func serviceEnv() [][2]string {
	var env [][2]string
	// PATH: services start with a minimal one, without where herdr lives.
	for _, k := range []string{"PATH", "BONFIRE_HOME", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "CLAUDE_CONFIG_DIR"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, [2]string{k, v})
		}
	}
	return env
}

// envNote says which settings the service took from this shell: each
// install writes them afresh, and an update leaves them as they are.
func envNote(env [][2]string) {
	names := make([]string, len(env))
	for i, kv := range env {
		names[i] = kv[0]
	}
	fmt.Printf("Its environment is this shell's %s; install again from a shell with the right ones when they change.\n", strings.Join(names, ", "))
}

// --- macOS

func launchdPlistPath() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "Library", "LaunchAgents", launchdLabel+".plist"), nil
}

func launchdTarget() string { return fmt.Sprintf("gui/%d/%s", os.Getuid(), launchdLabel) }

func installLaunchd(home, exe string) error {
	plist, err := launchdPlistPath()
	if err != nil {
		return err
	}
	logFile := filepath.Join(home, "daemon.log")
	senv := serviceEnv()
	body := launchdPlist(exe, logFile, senv)
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(plist, []byte(body), 0o644); err != nil {
		return err
	}
	// Reload: bootout fails harmlessly when it was not loaded. It returns
	// before the old service is gone, and bootstrap fails (error 5) until
	// then, so wait and retry.
	exec.Command("launchctl", "bootout", launchdTarget()).Run()
	for i := 0; i < 50 && exec.Command("launchctl", "print", launchdTarget()).Run() == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	var out []byte
	for i := 0; i < 5; i++ {
		if out, err = exec.Command("launchctl", "bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), plist).CombinedOutput(); err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return fmt.Errorf("launchctl bootstrap: %v: %s", err, bytes.TrimSpace(out))
	}
	fmt.Printf("Installed %s; the daemon runs now and at login. Log: %s\n", plist, logFile)
	envNote(senv)
	return nil
}

func launchdPlist(exe, logFile string, senv [][2]string) string {
	var env strings.Builder
	for _, kv := range senv {
		fmt.Fprintf(&env, "\t\t<key>%s</key><string>%s</string>\n", html.EscapeString(kv[0]), html.EscapeString(kv[1]))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array><string>%s</string><string>daemon</string></array>
	<key>EnvironmentVariables</key>
	<dict>
%s	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>AbandonProcessGroup</key><true/>
	<key>ThrottleInterval</key><integer>10</integer>
	<key>StandardOutPath</key><string>%s</string>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, launchdLabel, html.EscapeString(exe), env.String(), html.EscapeString(logFile), html.EscapeString(logFile))
}

// --- Linux

func systemdUnitPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "systemd", "user", systemdUnit), nil
}

func installSystemd(home, exe string) error {
	unit, err := systemdUnitPath()
	if err != nil {
		return err
	}
	senv := serviceEnv()
	var env strings.Builder
	for _, kv := range senv {
		fmt.Fprintf(&env, "Environment=%q\n", kv[0]+"="+kv[1])
	}
	body := fmt.Sprintf(`[Unit]
Description=Bonfire daemon
After=network-online.target

[Service]
ExecStart=%q daemon
%sRestart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, exe, env.String())
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(unit, []byte(body), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", systemdUnit}, {"restart", systemdUnit}} {
		if out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl --user %s: %v: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
		}
	}
	fmt.Printf("Installed %s; the daemon runs now and at login. Log: journalctl --user -u bonfire\n", unit)
	envNote(senv)
	if out, _ := exec.Command("loginctl", "show-user", os.Getenv("USER"), "--property=Linger").Output(); !bytes.Contains(out, []byte("Linger=yes")) {
		fmt.Println("To keep it running after you log out (e.g. on a server): sudo loginctl enable-linger " + os.Getenv("USER"))
	}
	return nil
}
