package main

// Windows: a scheduled task starts the daemon at logon, in the user's own
// session where herdr and the agents run (docs/architecture.md §12.1).
// No build constraint: it only calls schtasks, and the PE patching is
// tested on every platform.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"time"
	"unicode/utf16"
)

const taskName = "Bonfire" // daemon.TaskName runs it again after an update

func installTask(home, exe string) error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	// Windows will not replace a running binary; stop the daemon first, and
	// let it go before the new one starts (it holds the daemon's pipe).
	exec.Command("schtasks", "/End", "/TN", taskName).Run()
	waitGone("bonfirew.exe", 15*time.Second)
	gui := filepath.Join(filepath.Dir(exe), "bonfirew.exe")
	if err := writeGUICopy(exe, gui); err != nil {
		return fmt.Errorf("write %s: %w", gui, err)
	}
	logFile := filepath.Join(home, "daemon.log")
	def := filepath.Join(home, "task.xml")
	if err := os.WriteFile(def, utf16File(taskXML(u.Username, gui, logFile, home)), 0o600); err != nil {
		return err
	}
	defer os.Remove(def)
	if out, err := exec.Command("schtasks", "/Create", "/TN", taskName, "/XML", def, "/F").CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /Create: %v: %s", err, bytes.TrimSpace(out))
	}
	if out, err := exec.Command("schtasks", "/Run", "/TN", taskName).CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /Run: %v: %s", err, bytes.TrimSpace(out))
	}
	fmt.Printf("Installed the scheduled task %q; the daemon runs now and at logon. Log: %s\n", taskName, logFile)
	return nil
}

// waitGone waits until no process has this image name.
func waitGone(image string, limit time.Duration) {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq "+image, "/NH").Output()
		if err != nil || !bytes.Contains(bytes.ToLower(out), []byte(image)) {
			return
		}
	}
}

func uninstallTask() error {
	exec.Command("schtasks", "/End", "/TN", taskName).Run()
	if out, err := exec.Command("schtasks", "/Delete", "/TN", taskName, "/F").CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /Delete: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// taskXML defines the task: at this user's logon, with their normal
// (not elevated) rights, without the default 72-hour limit, restarted if
// it fails.
func taskXML(userID, exe, logFile, dir string) string {
	e := html.EscapeString
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Bonfire daemon: lets your phone see and drive the agents in herdr.</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>%[1]s</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>%[1]s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%[2]s</Command>
      <Arguments>daemon -log "%[3]s"</Arguments>
      <WorkingDirectory>%[4]s</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`, e(userID), e(exe), e(logFile), e(dir))
}

// utf16File encodes s as UTF-16LE with a byte order mark, which schtasks
// reads reliably.
func utf16File(s string) []byte {
	var b bytes.Buffer
	b.Write([]byte{0xFF, 0xFE})
	for _, u := range utf16.Encode([]rune(s)) {
		binary.Write(&b, binary.LittleEndian, u)
	}
	return b.Bytes()
}

// writeGUICopy writes src as a GUI-subsystem program: started by the task
// scheduler it gets no console window, and it logs to a file instead.
func writeGUICopy(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := setGUISubsystem(b); err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return err
	}
	return replaceFile(tmp, dst)
}

// setGUISubsystem patches a PE image's subsystem field to
// IMAGE_SUBSYSTEM_WINDOWS_GUI. The field is at the same offset in PE32
// and PE32+ optional headers.
func setGUISubsystem(b []byte) error {
	const (
		peOffsetAt    = 0x3c
		coffSize      = 20
		subsystemAt   = 68
		subsystemGUI  = 2
		subsystemCUI  = 3
		signatureSize = 4
	)
	if len(b) < peOffsetAt+4 || string(b[:2]) != "MZ" {
		return errors.New("not a Windows executable")
	}
	pe := int(binary.LittleEndian.Uint32(b[peOffsetAt:]))
	at := pe + signatureSize + coffSize + subsystemAt
	if pe < 0 || at+2 > len(b) || string(b[pe:pe+signatureSize]) != "PE\x00\x00" {
		return errors.New("not a Windows executable")
	}
	switch binary.LittleEndian.Uint16(b[at:]) {
	case subsystemCUI, subsystemGUI:
	default:
		return errors.New("unexpected PE subsystem")
	}
	binary.LittleEndian.PutUint16(b[at:], subsystemGUI)
	return nil
}
