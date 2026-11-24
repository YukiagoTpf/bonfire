package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	holderprotocol "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// WSL distributions are environments of a Windows machine, each served by
// a bonfire inside it while the distribution runs (docs/architecture.md
// §12.2); Remotes follows them.

// WSLList is the file naming the distributions this machine follows,
// written by `bonfire wsl install`.
func WSLList(home string) string { return filepath.Join(home, "wsl.json") }

// WSLEnvID is the environment id of a distribution.
func WSLEnvID(distro string) string { return "wsl:" + distro }

// followed reads the list of distributions.
func (w *Remotes) followed() []string {
	l, err := WSLFollowed(w.home)
	if err != nil {
		w.log.Warn("unreadable WSL list", "path", WSLList(w.home), "err", err)
	}
	return l
}

type wslList struct {
	Distros []string `json:"distros"`
}

// WSLFollowed lists the distributions this machine follows.
func WSLFollowed(home string) ([]string, error) {
	b, err := os.ReadFile(WSLList(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l wslList
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	return l.Distros, nil
}

// SetWSLFollowed adds a distribution to the list or removes it. The daemon
// picks the change up at its next look.
func SetWSLFollowed(home, distro string, follow bool) error {
	l, err := WSLFollowed(home)
	if err != nil {
		return err
	}
	l = slices.DeleteFunc(l, func(d string) bool { return strings.EqualFold(d, distro) })
	if follow {
		l = append(l, distro)
	}
	b, err := json.MarshalIndent(wslList{Distros: l}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	return os.WriteFile(WSLList(home), append(b, '\n'), 0o600)
}

// --- wsl.exe

// runningDistros asks wsl.exe which distributions are running.
func runningDistros(ctx context.Context) ([]string, error) {
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--running", "--quiet")
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		// With nothing running, wsl.exe says so and exits non-zero.
		if len(bytes.TrimSpace(out)) == 0 {
			return nil, nil
		}
		return nil, err
	}
	return parseDistros(out), nil
}

// parseDistros reads wsl.exe's list, in UTF-8 or (older versions) UTF-16.
func parseDistros(out []byte) []string {
	if len(out) >= 2 && (out[1] == 0 || out[0] == 0xFF && out[1] == 0xFE) {
		u := make([]uint16, len(out)/2)
		for i := range u {
			u[i] = uint16(out[2*i]) | uint16(out[2*i+1])<<8
		}
		out = []byte(string(utf16.Decode(u)))
	}
	var names []string
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(l, "\ufeff"))
		if l != "" {
			names = append(names, l)
		}
	}
	return names
}

// WSLInstallScript copies bonfire from stdin into a distribution, through
// stdin so no paths need translating between Windows and WSL.
const WSLInstallScript = "mkdir -p $HOME/.bonfire/bin && cat > $HOME/.bonfire/bin/bonfire.new && " +
	"chmod 755 $HOME/.bonfire/bin/bonfire.new && mv -f $HOME/.bonfire/bin/bonfire.new $HOME/.bonfire/bin/bonfire"

// WSLHolderInstallScript installs the Linux holder on its stdin as this
// daemon's protocol major, once the holder says it speaks that protocol:
// the Windows daemon cannot run it to check (Updater.fetchLinuxHolder),
// and one for another major must not take this major's name.
//
// Like WSLInstallScript it has no quotes: wsl.exe gets it as one argument
// through the Windows command line, where double quotes are escaped. The
// word of a case is not split, and the pattern escapes its space and ')'.
func WSLHolderInstallScript() string {
	name := fmt.Sprintf("bonfire-holder-%d", holderprotocol.Version)
	next := "$HOME/.bonfire/bin/" + name + ".new"
	return "mkdir -p $HOME/.bonfire/bin && cat > " + next + " && chmod 755 " + next + " && " +
		"case $(" + next + " -version 2>/dev/null) in " +
		fmt.Sprintf(`*protocol\ %d\)) mv -f `, holderprotocol.Version) + next + " $HOME/.bonfire/bin/" + name + " ;; " +
		"*) rm -f " + next + fmt.Sprintf("; echo this holder build does not speak holder protocol %d >&2; exit 1 ;; esac", holderprotocol.Version)
}

// syncLinux copies the Linux build kept beside this program into a
// running distribution when its copy differs: an update brought a new one
// (docs/architecture.md §14.2).
func (w *Remotes) syncLinux(ctx context.Context, distro string) {
	w.syncLinuxFile(ctx, distro, filepath.Join(w.home, "bin", "bonfire-linux"), "$HOME/.bonfire/bin/bonfire", WSLInstallScript, "bonfire")
	name := fmt.Sprintf("bonfire-holder-%d", holderprotocol.Version)
	w.syncLinuxFile(ctx, distro, filepath.Join(w.home, "bin", "holder-linux"), "$HOME/.bonfire/bin/"+name, WSLHolderInstallScript(), "bonfire-holder")
}

func (w *Remotes) syncLinuxFile(ctx context.Context, distro, src, destination, script, label string) {
	want, err := dist.FileSHA256(src)
	if err != nil {
		return // none kept
	}
	sum := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "-e", "sh", "-c", "sha256sum "+destination+" 2>/dev/null | cut -c1-64")
	sysproc.HideWindow(sum)
	if out, err := sum.Output(); err == nil && strings.TrimSpace(string(out)) == want {
		return
	}
	f, err := os.Open(src)
	if err != nil {
		return
	}
	defer f.Close()
	cp := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "-e", "sh", "-c", script)
	cp.Env = append(os.Environ(), "WSL_UTF8=1")
	cp.Stdin = f
	sysproc.HideWindow(cp)
	if out, err := cp.CombinedOutput(); err != nil {
		w.log.Warn("copying the new program into WSL failed", "program", label, "distro", distro, "err", err, "out", strings.TrimSpace(string(out)))
		return
	}
	w.log.Info("copied the new program into WSL", "program", label, "distro", distro)
}

// spawnWSL starts `bonfire env --stdio` inside a distribution, through a
// login shell so its PATH is the user's.
func (w *Remotes) spawnWSL(ctx context.Context, distro, envID string) (*envProcess, error) {
	w.syncLinux(ctx, distro)
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", distro, "-e", "sh", "-lc",
		"exec $HOME/.bonfire/bin/bonfire env --stdio --id $0", envID)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1") // its own warnings, readable
	sysproc.HideWindow(cmd)
	return w.start(cmd, "WSL "+distro)
}
