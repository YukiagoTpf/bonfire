package main

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
)

type desktopStatus struct {
	daemon.LocalStatus
	State        string `json:"state"`
	Home         string `json:"bonfire_home"`
	Installed    bool   `json:"installed"`
	Running      bool   `json:"service_running"`
	IPCReachable bool   `json:"ipc_reachable"`
	Finding      string `json:"finding,omitempty"`
}

type serviceState int

const (
	serviceUnknown serviceState = iota
	serviceAbsent
	serviceStopped
	serviceActive
)

func statusCmd(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	jsonOutput := flags.Bool("json", false, "write machine-readable daemon status")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: bonfire status [--json]")
	}
	status, err := currentDesktopStatus()
	if err != nil {
		return err
	}
	if *jsonOutput {
		return json.NewEncoder(out).Encode(status)
	}
	_, err = fmt.Fprintf(out, "Daemon: %s (%s)\n", status.State, status.Home)
	return err
}

func currentDesktopStatus() (desktopStatus, error) {
	home, err := daemon.Home()
	if err != nil {
		return desktopStatus{}, err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return desktopStatus{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	status := inspectDesktop(ctx, home, desktopService(home))
	return status, nil
}

// Custom homes can serve independent IPC endpoints but do not own a
// separate LaunchAgent or scheduled-task name.
func desktopService(home string) func(context.Context, string) serviceState {
	userHome, err := os.UserHomeDir()
	if err != nil || !sameDesktopPath(home, filepath.Join(userHome, ".bonfire")) {
		return nil
	}
	return inspectDesktopService
}

func sameDesktopPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func desktopBinary(home string) string {
	name := "bonfire"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(home, "bin", name)
}

func inspectDesktop(ctx context.Context, home string, service func(context.Context, string) serviceState) desktopStatus {
	status := desktopStatus{State: "unknown", Home: home}
	binary := desktopBinary(home)
	status.Installed = regularDesktopFile(binary)
	live, connected, err := daemon.ProbeLocalStatus(ctx, home)
	status.IPCReachable = connected
	if connected && err == nil {
		status.LocalStatus = live
		status.State, status.Running = "running", true
		if live.Version != "" && (live.HubID == "" || live.HubURL != "") {
			return status
		}
	}
	if status.Installed && status.Version == "" {
		status.Version, status.Build = desktopBuild(binary)
	}
	if info, e := os.Stat(daemon.CredentialsPath(home)); e == nil && info.Mode().IsRegular() && info.Size() <= 64<<10 {
		if creds, e := daemon.LoadCredentials(daemon.CredentialsPath(home)); e == nil {
			if status.HubID == "" || (status.HubID == creds.HubID && status.Machine == creds.MachineID) {
				status.HubID, status.Machine = creds.HubID, creds.MachineID
				status.HubURL, status.Pin = creds.DesktopPairingAddress()
			}
		}
	}
	if status.Running {
		return status
	}
	if connected || (err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED)) {
		status.Finding = "ipc_unavailable"
		return status
	}
	if service == nil {
		status.Finding = "custom_home"
		return status
	}
	switch service(ctx, home) {
	case serviceStopped:
		if status.Installed {
			status.State = "stopped"
			return status
		}
		status.Finding = "binary_missing"
	case serviceActive:
		status.Running, status.Finding = true, "ipc_unavailable"
	case serviceAbsent:
		if _, err := os.Lstat(home); os.IsNotExist(err) {
			status.State = "missing"
			return status
		}
		status.Finding = "files_present"
	default:
		status.Finding = "service_unknown"
	}
	return status
}

func regularDesktopFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// Read metadata only. An installed executable may be newer than the
// bundled CLI and must never be launched just to determine its version.
func desktopBuild(binary string) (string, int64) {
	info, err := buildinfo.ReadFile(binary)
	if err != nil || info.Path != "github.com/YukiagoTpf/bonfire/cmd/bonfire" {
		return "", 0
	}
	version, build := info.Main.Version, int64(0)
	for _, setting := range info.Settings {
		if setting.Key != "-ldflags" {
			continue
		}
		for _, word := range strings.Fields(setting.Value) {
			if value, ok := strings.CutPrefix(word, "github.com/YukiagoTpf/bonfire/internal/version.Version="); ok {
				version = value
			}
			if value, ok := strings.CutPrefix(word, "github.com/YukiagoTpf/bonfire/internal/version.Build="); ok {
				build, _ = strconv.ParseInt(value, 10, 64)
			}
		}
	}
	return version, build
}
