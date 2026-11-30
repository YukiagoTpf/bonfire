// Package dist reads what `make dist` builds: bonfire and holder for every
// system, with dist.json and SHA256SUMS, to publish on a hub that machines
// update themselves from (docs/architecture.md §14.2), and signs and checks it
// (sign.go).
package dist

import (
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
	"slices"
	"strings"
)

// Manifest is dist.json.
type Manifest struct {
	Version        string `json:"version"`
	Build          int64  `json:"build"`
	Commit         string `json:"commit"`
	DesktopVersion string `json:"desktop_version,omitempty"`
}

// Build is one platform package in a dist directory.
type Build struct {
	// As the hub names it, e.g. "bonfire-linux-amd64".
	Platform string
	Path     string
}

// Platform is how the hub names bonfire built for an os and arch.
func Platform(goos, goarch string) string { return "bonfire-" + goos + "-" + goarch }

// HolderPlatform is how the hub names bonfire-holder built for an os and arch.
// It deliberately does not start with "bonfire-", so old firelink releases do
// not mistake it for a daemon platform.
func HolderPlatform(goos, goarch string) string { return "holder-" + goos + "-" + goarch }

// DesktopPlatforms are the systems with a packaged desktop app.
var DesktopPlatforms = []string{"desktop-darwin-arm64", "desktop-windows-amd64"}

func desktopPlatform(name string) string {
	for _, platform := range DesktopPlatforms {
		if name == PlatformFile(platform) {
			return platform
		}
	}
	return ""
}

// IsDesktopPlatform reports whether this is a packaged desktop app.
func IsDesktopPlatform(platform string) bool { return slices.Contains(DesktopPlatforms, platform) }

// Dir is a dist directory, checked.
type Dir struct {
	Manifest     Manifest
	ManifestJSON []byte
	Builds       []Build
	Holders      []Build
	Desktop      []Build
	// Sums is SHA256SUMS as it is; Sig its signature, nil when the
	// directory is unsigned (Open with allowUnsigned).
	Sums []byte
	Sig  []byte
}

// Read checks a dist directory's signature and files, then returns the
// manifest and the bonfire builds in it.
func Read(dir string) (*Manifest, []Build, error) {
	d, err := Open(dir, false)
	if err != nil {
		return nil, nil, err
	}
	return &d.Manifest, d.Builds, nil
}

// Open checks a dist directory: SHA256SUMS.sig against the release keys
// this build trusts (docs/deploy.md §8), then the files SHA256SUMS lists.
// dist.json and every bonfire or desktop package it lists must be there.
// The holder builds, hubs, unit and config example are checked if present.
// Holders lists only the builds that an install.sh actually downloaded.
// With allowUnsigned, a missing or bad signature leaves Sig nil instead
// of failing: for development only.
func Open(dir string, allowUnsigned bool) (*Dir, error) {
	sums, err := os.ReadFile(filepath.Join(dir, SumsFile))
	if err != nil {
		return nil, err
	}
	sig, err := os.ReadFile(filepath.Join(dir, SigFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := VerifySums(sums, sig); err != nil {
		if !allowUnsigned {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		sig = nil
	}
	all, err := checkFiles(dir, sums, false)
	if err != nil {
		return nil, err
	}
	if _, ok := all["dist.json"]; !ok {
		return nil, fmt.Errorf("SHA256SUMS does not list dist.json")
	}
	b, err := os.ReadFile(filepath.Join(dir, "dist.json"))
	if err != nil {
		return nil, err
	}
	d := &Dir{Sums: sums, Sig: sig, ManifestJSON: b}
	if err := json.Unmarshal(b, &d.Manifest); err != nil || d.Manifest.Build <= 0 || d.Manifest.Version == "" {
		return nil, fmt.Errorf("dist.json has no version or build")
	}
	for name := range all {
		p, ok := strings.CutSuffix(name, ".exe")
		if strings.HasPrefix(p, "bonfire-") && !strings.HasPrefix(p, "bonfire-holder-") && (!ok || strings.HasSuffix(p, "-windows-amd64")) {
			d.Builds = append(d.Builds, Build{Platform: p, Path: filepath.Join(dir, name)})
		} else if strings.HasPrefix(p, "holder-") && (!ok || strings.HasSuffix(p, "-windows-amd64")) {
			path := filepath.Join(dir, name)
			if _, err := os.Stat(path); err == nil {
				d.Holders = append(d.Holders, Build{Platform: p, Path: path})
			}
		} else if platform := desktopPlatform(name); platform != "" {
			d.Desktop = append(d.Desktop, Build{Platform: platform, Path: filepath.Join(dir, name)})
		}
	}
	if len(d.Desktop) > 0 && d.Manifest.DesktopVersion == "" {
		return nil, fmt.Errorf("dist.json has no desktop_version")
	}
	if len(d.Builds) == 0 {
		return nil, fmt.Errorf("no bonfire builds in %s", dir)
	}
	return d, nil
}

// checkFiles parses SHA256SUMS and checks the files it lists against it.
// Unless every file must be there, only dist.json and the bonfire and
// desktop packages must.
func checkFiles(dir string, sums []byte, every bool) (map[string]string, error) {
	all, err := ParseSums(sums)
	if err != nil {
		return nil, err
	}
	for name, want := range all {
		got, err := FileSHA256(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			switch {
			case every:
				return nil, fmt.Errorf("%s is missing", name)
			case name == "dist.json" || strings.HasPrefix(name, "bonfire-"):
				return nil, fmt.Errorf("%s is missing; download every bonfire build SHA256SUMS lists, and dist.json", name)
			case desktopPlatform(name) != "":
				return nil, fmt.Errorf("%s is missing; download every desktop package SHA256SUMS lists", name)
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if got != want {
			return nil, fmt.Errorf("%s does not match SHA256SUMS", name)
		}
	}
	return all, nil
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
