// Package holderbin installs versioned bonfire-holder executables.
package holderbin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
)

// installTempPrefix starts the name of the file Install writes before it
// renames it into place.
const installTempPrefix = ".holder-new-"

// InstalledName is the stable path new sessions use for a protocol major.
func InstalledName(major int, goos string) string {
	name := "bonfire-holder-" + strconv.Itoa(major)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func InstalledPath(home string, major int, goos string) string {
	return filepath.Join(home, "bin", InstalledName(major, goos))
}

// FindBeside finds a native holder shipped beside bonfire by make dist,
// make build, or a previous install.
func FindBeside(executable string, major int, goos, goarch string) string {
	dir := filepath.Dir(executable)
	for _, name := range []string{
		dist.PlatformFile(dist.HolderPlatform(goos, goarch)),
		"bonfire-holder" + executableSuffix(goos),
		InstalledName(major, goos),
	} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// FindLinuxBeside finds the Linux holder shipped beside a Windows bonfire.
func FindLinuxBeside(executable string) string {
	dir := filepath.Dir(executable)
	for _, name := range []string{"holder-linux", "holder-linux-amd64"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// Install copies source into the versioned holder path through an atomic
// replacement. The platform replacement keeps a running Windows image under
// a unique old name instead of overwriting it.
func Install(home, source string, major int, goos string) (string, error) {
	destination := InstalledPath(home, major, goos)
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return "", err
	}
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(destination), installTempPrefix+"*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o755); err == nil {
		_, err = io.Copy(tmp, in)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err := replace(tmpPath, destination); err != nil {
		return "", err
	}
	return destination, nil
}

// staleInstall is how old an Install's temporary file must be before
// Cleanup takes it for one a crash left behind, not one being written.
const staleInstall = time.Hour

// Cleanup removes the temporary files of installs that crashed, then
// obsolete protocol majors and Windows replacement files, those only when
// no holder is running. This is conservative: one live holder postpones
// their deletion until a later install or update.
func Cleanup(home string, keepMajor int, goos string) error {
	removeStaleInstalls(filepath.Join(home, "bin"))
	entries, issues, err := discovery.ScanWithIssues(filepath.Join(home, "sessions"))
	if err != nil {
		return err
	}
	if len(issues) != 0 {
		return fmt.Errorf("holder discovery has %d unreadable entries", len(issues))
	}
	for _, entry := range entries {
		if entry.Metadata.Status == discovery.StatusRunning {
			return nil
		}
	}
	dir := filepath.Join(home, "bin")
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keep := InstalledName(keepMajor, goos)
	for _, file := range files {
		if file.IsDir() || file.Name() == keep || !strings.HasPrefix(file.Name(), "bonfire-holder-") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, file.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// removeStaleInstalls removes Install's temporary files (.holder-new-*)
// older than staleInstall. No holder runs from one, so this does not wait
// for the running holders to end.
func removeStaleInstalls(dir string) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasPrefix(file.Name(), installTempPrefix) {
			continue
		}
		if info, err := file.Info(); err == nil && time.Since(info.ModTime()) > staleInstall {
			_ = os.Remove(filepath.Join(dir, file.Name()))
		}
	}
}

func executableSuffix(goos string) string {
	if goos == "windows" {
		return ".exe"
	}
	return ""
}
