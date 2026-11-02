// Package dist reads what `make dist` builds: bonfire for every system,
// with dist.json and SHA256SUMS, to publish on a hub that machines update
// themselves from (docs/architecture.md §14.2).
package dist

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Manifest is dist.json.
type Manifest struct {
	Version string `json:"version"`
	Build   int64  `json:"build"`
	Commit  string `json:"commit"`
}

// Build is one platform's bonfire in a dist directory.
type Build struct {
	// As the hub names it: "bonfire-<os>-<arch>".
	Platform string
	Path     string
}

// Platform is how the hub names bonfire built for an os and arch.
func Platform(goos, goarch string) string { return "bonfire-" + goos + "-" + goarch }

// Read checks every file SHA256SUMS lists, then returns the manifest and
// the bonfire builds in dir.
func Read(dir string) (*Manifest, []Build, error) {
	sums, err := readSums(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return nil, nil, err
	}
	for name, want := range sums {
		got, err := FileSHA256(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("%s is missing; download every file SHA256SUMS lists", name)
		}
		if err != nil {
			return nil, nil, err
		}
		if got != want {
			return nil, nil, fmt.Errorf("%s does not match SHA256SUMS", name)
		}
	}
	if _, ok := sums["dist.json"]; !ok {
		return nil, nil, fmt.Errorf("SHA256SUMS does not list dist.json")
	}
	b, err := os.ReadFile(filepath.Join(dir, "dist.json"))
	if err != nil {
		return nil, nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil || m.Build <= 0 || m.Version == "" {
		return nil, nil, fmt.Errorf("dist.json has no version or build")
	}
	var builds []Build
	for name := range sums {
		p, ok := strings.CutSuffix(name, ".exe")
		if strings.HasPrefix(p, "bonfire-") && (!ok || strings.HasSuffix(p, "-windows-amd64")) {
			builds = append(builds, Build{Platform: p, Path: filepath.Join(dir, name)})
		}
	}
	if len(builds) == 0 {
		return nil, nil, fmt.Errorf("no bonfire builds in %s", dir)
	}
	return &m, builds, nil
}

func readSums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		sum, name, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		name = strings.TrimPrefix(strings.TrimSpace(name), "*")
		if !ok || len(sum) != sha256.Size*2 || name == "" || strings.ContainsAny(name, `/\`) {
			continue
		}
		out[name] = strings.ToLower(sum)
	}
	return out, sc.Err()
}

// FileSHA256 is a file's SHA-256 in hex.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SetGUISubsystem patches a PE image's subsystem field to
// IMAGE_SUBSYSTEM_WINDOWS_GUI, for a copy the Windows task starts
// without a console window. The field is at the same offset in PE32 and
// PE32+ optional headers.
func SetGUISubsystem(b []byte) error {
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
