package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/holder/holderbin"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

func installFreshDaemon() error {
	status, err := currentDesktopStatus()
	if err != nil {
		return err
	}
	if status.State != "missing" {
		return errors.New("a first install requires an unused Bonfire home and service name")
	}
	return installFreshAt(status.Home, inspectDesktopService)
}

func installFreshAt(home string, inspect func(context.Context, string) serviceState) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if inspectDesktop(ctx, home, inspect).State != "missing" {
		return errors.New("the Bonfire home or service changed before install")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	files := map[string]string{desktopBinary(home): self}
	if holder := holderbin.FindBeside(self, holderprotocol.Version, runtime.GOOS, runtime.GOARCH); holder != "" {
		files[holderbin.InstalledPath(home, holderprotocol.Version, runtime.GOOS)] = holder
	}
	if runtime.GOOS == "windows" {
		if linux := linuxBeside(self); linux != "" {
			files[filepath.Join(home, "bin", "bonfire-linux")] = linux
		}
		if holder := holderbin.FindLinuxBeside(self); holder != "" {
			files[filepath.Join(home, "bin", "holder-linux")] = holder
		}
	}
	// Reserve a new home. Every destination and service registration is
	// created exclusively, including if another installer races this one.
	if err := os.Mkdir(home, 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(home, "bin"), 0o700); err != nil {
		return err
	}
	for dest, source := range files {
		if err := copyDesktopFile(dest, source); err != nil {
			return err
		}
	}
	exe := desktopBinary(home)
	switch runtime.GOOS {
	case "darwin":
		plist, err := launchdPlistPath()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
			return err
		}
		body := launchdPlist(exe, filepath.Join(home, "daemon.log"), serviceEnv())
		if err := writeDesktopFile(plist, strings.NewReader(body), 0o644); err != nil {
			return err
		}
		_, err = runDesktopService(ctx, "/bin/launchctl", "bootstrap", desktopLaunchDomain(), plist)
		return err
	case "windows":
		return registerDesktopTask(ctx, home, exe)
	}
	return errors.New("first desktop install is unsupported on this platform")
}

func copyDesktopFile(dest, source string) error {
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeDesktopFile(dest, f, 0o755)
}

func writeDesktopFile(dest string, content io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, writeErr := io.Copy(f, content)
	closeErr := f.Close()
	return errors.Join(writeErr, closeErr)
}

func startDaemonCmd(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: bonfire start-daemon")
	}
	status, err := currentDesktopStatus()
	if err != nil {
		return err
	}
	if status.State != "stopped" || status.Version == "" {
		return errors.New("no recognised stopped Bonfire service to start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		return startDesktopLaunchAgent(ctx, status.Home)
	case "windows":
		_, err := desktopPowerShell(ctx, taskLookup+`
if ($task -and $task.State -eq 3 -and $task.Definition.Actions.Count -eq 1) {
  $definition = $task.Definition
  $action = $definition.Actions.Item(1)
  if ($action.Path -ieq $env:BONFIRE_DESKTOP_TASK_EXE -and $action.Arguments -ceq $env:BONFIRE_DESKTOP_TASK_ARGS -and (TaskSid $definition.Principal.UserId) -eq $env:BONFIRE_DESKTOP_TASK_USER) {
    $task.Run($null) | Out-Null
    exit 0
  }
}
exit 1
`, desktopTaskEnv(status.Home))
		return err
	}
	return errors.New("starting a desktop daemon is unsupported on this platform")
}

func inspectDesktopService(ctx context.Context, home string) serviceState {
	switch runtime.GOOS {
	case "darwin":
		return inspectDesktopLaunchAgent(ctx, home)
	case "windows":
		return inspectDesktopTask(ctx, home)
	}
	return serviceUnknown
}

func runDesktopService(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	sysproc.HideWindow(cmd)
	return cmd.CombinedOutput()
}

func desktopLaunchDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func launchJob(ctx context.Context) (out string, missing bool, err error) {
	b, err := runDesktopService(ctx, "/bin/launchctl", "print", launchdTarget())
	var status *exec.ExitError
	if errors.As(err, &status) && status.ExitCode() == 113 && strings.Contains(string(b), "Could not find service ") {
		return "", true, nil
	}
	return string(b), false, err
}

func inspectDesktopLaunchAgent(ctx context.Context, home string) serviceState {
	plist, err := launchdPlistPath()
	if err != nil {
		return serviceUnknown
	}
	job, missing, err := launchJob(ctx)
	if err != nil {
		return serviceUnknown
	}
	info, err := os.Lstat(plist)
	if os.IsNotExist(err) && missing {
		return serviceAbsent
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return serviceUnknown
	}
	b, err := runDesktopService(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", "--", plist)
	var settings struct {
		Label                string
		Program              string
		ProgramArguments     []string
		EnvironmentVariables map[string]string
	}
	exe := desktopBinary(home)
	if err != nil || json.Unmarshal(b, &settings) != nil || settings.Label != launchdLabel ||
		len(settings.ProgramArguments) != 2 || settings.ProgramArguments[1] != "daemon" ||
		!sameDesktopPath(settings.ProgramArguments[0], exe) || (settings.Program != "" && !sameDesktopPath(settings.Program, exe)) {
		return serviceUnknown
	}
	if configured := settings.EnvironmentVariables["BONFIRE_HOME"]; configured != "" && !sameDesktopPath(configured, home) {
		return serviceUnknown
	}
	if missing {
		return serviceStopped
	}
	fields := make(map[string]string)
	for _, line := range strings.Split(job, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), " = "); ok && fields[key] == "" {
			fields[key] = value
		}
	}
	if !sameDesktopPath(fields["path"], plist) || !sameDesktopPath(fields["program"], exe) {
		return serviceUnknown
	}
	switch fields["state"] {
	case "running":
		return serviceActive
	case "not running", "waiting":
		return serviceStopped
	}
	return serviceUnknown
}

func startDesktopLaunchAgent(ctx context.Context, home string) error {
	if inspectDesktopLaunchAgent(ctx, home) != serviceStopped {
		return errors.New("the LaunchAgent changed before start")
	}
	_, missing, err := launchJob(ctx)
	if err != nil {
		return err
	}
	if missing {
		plist, err := launchdPlistPath()
		if err != nil {
			return err
		}
		_, err = runDesktopService(ctx, "/bin/launchctl", "bootstrap", desktopLaunchDomain(), plist)
		return err
	}
	// Do not kick a daemon out if it started between the probe and this call.
	_, err = runDesktopService(ctx, "/bin/launchctl", "kickstart", launchdTarget())
	return err
}

const taskLookup = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$scheduler = New-Object -ComObject Schedule.Service
$scheduler.Connect()
$folder = $scheduler.GetFolder('\')
function TaskSid($name) {
  if ($name -match '^S-1-') { return $name }
  return [Security.Principal.NTAccount]::new($name).Translate([Security.Principal.SecurityIdentifier]).Value
}
$task = $null
try { $task = $folder.GetTask('Bonfire') }
catch {
  for ($failure = $_.Exception; $failure -and $failure.HResult -ne -2147024894; $failure = $failure.InnerException) {}
  if (!$failure) { throw }
}
`

func desktopTaskEnv(home string) []string {
	u, err := user.Current()
	if err != nil {
		return nil
	}
	return []string{
		"BONFIRE_DESKTOP_TASK_EXE=" + filepath.Join(home, "bin", "bonfirew.exe"),
		"BONFIRE_DESKTOP_TASK_ARGS=" + fmt.Sprintf(`daemon -log "%s"`, filepath.Join(home, "daemon.log")),
		"BONFIRE_DESKTOP_TASK_USER=" + u.Uid,
	}
}

func desktopPowerShell(ctx context.Context, script string, env []string) ([]byte, error) {
	root := os.Getenv("SystemRoot")
	if !filepath.IsAbs(root) || len(env) == 0 {
		return nil, errors.New("Task Scheduler is unavailable")
	}
	exe := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	sysproc.HideWindow(cmd)
	cmd.Env = append(os.Environ(), env...)
	return cmd.Output()
}

func inspectDesktopTask(ctx context.Context, home string) serviceState {
	out, err := desktopPowerShell(ctx, taskLookup+`
if (!$task) { 'absent'; exit 0 }
$definition = $task.Definition
if ($definition.Actions.Count -ne 1) { exit 1 }
$action = $definition.Actions.Item(1)
if ($action.Path -ine $env:BONFIRE_DESKTOP_TASK_EXE -or $action.Arguments -cne $env:BONFIRE_DESKTOP_TASK_ARGS -or (TaskSid $definition.Principal.UserId) -ne $env:BONFIRE_DESKTOP_TASK_USER) { exit 1 }
if ($task.State -eq 4) { 'running' }
elseif ($task.State -eq 3) { 'stopped' }
`, desktopTaskEnv(home))
	if err != nil {
		return serviceUnknown
	}
	switch strings.TrimSpace(string(out)) {
	case "absent":
		return serviceAbsent
	case "running":
		return serviceActive
	case "stopped":
		if regularDesktopFile(filepath.Join(home, "bin", "bonfirew.exe")) {
			return serviceStopped
		}
	}
	return serviceUnknown
}

func registerDesktopTask(ctx context.Context, home, exe string) error {
	env := desktopTaskEnv(home)
	if len(env) == 0 {
		return errors.New("cannot identify the current Windows user")
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	if err := dist.SetGUISubsystem(data); err != nil {
		return err
	}
	gui := filepath.Join(home, "bin", "bonfirew.exe")
	if err := writeDesktopFile(gui, bytes.NewReader(data), 0o755); err != nil {
		return err
	}
	definition := filepath.Join(home, "desktop-task.xml")
	xml := taskXML(u.Uid, gui, filepath.Join(home, "daemon.log"), home)
	if err := writeDesktopFile(definition, bytes.NewReader(utf16File(xml)), 0o600); err != nil {
		return err
	}
	defer os.Remove(definition)
	// TASK_CREATE (2) refuses an existing task. INTERACTIVE_TOKEN (3)
	// uses the logged-in user without a password or a console window.
	_, err = desktopPowerShell(ctx, taskLookup+`
if ($task) { exit 1 }
$xml = [IO.File]::ReadAllText($env:BONFIRE_DESKTOP_TASK_FILE)
$task = $folder.RegisterTask('Bonfire', $xml, 2, $env:BONFIRE_DESKTOP_TASK_USER, $null, 3, $null)
$task.Run($null) | Out-Null
`, append(env, "BONFIRE_DESKTOP_TASK_FILE="+definition))
	return err
}
