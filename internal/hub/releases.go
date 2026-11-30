package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
)

// App releases on the hub (docs/architecture.md §14.3), and the bonfire
// and holder builds that machines update themselves from (§14.2).
const (
	releasesKept = 3
	maxPackage   = 512 << 20
)

// AppPlatforms are the platforms the hub keeps app releases for.
var AppPlatforms = []string{"android", "ios"}

// DaemonPlatforms are bonfire's builds, "bonfire-<os>-<arch>".
var DaemonPlatforms = []string{
	"bonfire-darwin-arm64", "bonfire-darwin-amd64", "bonfire-linux-amd64", "bonfire-linux-arm64", "bonfire-windows-amd64",
}

// HolderPlatforms are bonfire-holder builds. The holder prefix stays distinct
// from bonfire so firelink versions from before holder distribution ignore it.
var HolderPlatforms = []string{
	"holder-darwin-arm64", "holder-darwin-amd64", "holder-linux-amd64", "holder-linux-arm64", "holder-windows-amd64",
}

// Release is a build published to the hub.
type Release struct {
	Platform  string `json:"platform"`
	Build     int64  `json:"build"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Notes     string `json:"notes"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Published int64  `json:"published_at_ms"`
	// The signed SHA256SUMS and, for desktop, its dist.json. The latter
	// authenticates the build number as well as the package bytes.
	Sums         []byte `json:"sums,omitempty"`
	SumsSig      []byte `json:"sums_sig,omitempty"`
	DistManifest []byte `json:"dist_manifest,omitempty"`
}

// ErrStaleBuild is returned for a release that is not newer than the
// latest one.
var ErrStaleBuild = errors.New("build is not newer than the latest release")

// ErrTooLarge is returned for packages over maxPackage.
var ErrTooLarge = errors.New("package too large")

// ErrBadRelease is returned for a release with missing or invalid fields.
var ErrBadRelease = errors.New("bad release")

// ErrUnsigned is returned for a signed platform without a valid signature
// (docs/deploy.md §8). It wraps ErrBadRelease.
var ErrUnsigned = fmt.Errorf("%w: no valid signature", ErrBadRelease)

// Releases keeps the last few app releases per platform in a directory:
// <platform>/<build>.json beside <build>.pkg. The JSON is written last, so
// a release exists once its JSON does.
type Releases struct {
	dir string
	now func() time.Time
	mu  sync.Mutex
}

// OpenReleases opens (and creates) the releases directory, removing
// uploads a crash left behind.
func OpenReleases(dir string) (*Releases, error) {
	platforms := append(slices.Clone(AppPlatforms), DaemonPlatforms...)
	platforms = append(platforms, HolderPlatforms...)
	platforms = append(platforms, dist.DesktopPlatforms...)
	for _, p := range platforms {
		pd := filepath.Join(dir, p)
		if err := os.MkdirAll(pd, 0o700); err != nil {
			return nil, err
		}
		tmp, _ := filepath.Glob(filepath.Join(pd, ".upload-*"))
		for _, f := range tmp {
			os.Remove(f)
		}
	}
	return &Releases{dir: dir, now: time.Now}, nil
}

func validPlatform(p string) bool {
	return slices.Contains(AppPlatforms, p) || isSignedPlatform(p)
}

func isSignedPlatform(p string) bool {
	return slices.Contains(DaemonPlatforms, p) || slices.Contains(HolderPlatforms, p) || dist.IsDesktopPlatform(p)
}

// list returns a platform's releases, newest first.
func (r *Releases) list(platform string) ([]*Release, error) {
	files, err := filepath.Glob(filepath.Join(r.dir, platform, "*.json"))
	if err != nil {
		return nil, err
	}
	var out []*Release
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var rel Release
		if err := json.Unmarshal(b, &rel); err != nil {
			continue
		}
		out = append(out, &rel)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Build > out[j].Build })
	return out, nil
}

// Latest returns a platform's newest release, or nil.
func (r *Releases) Latest(platform string) (*Release, error) {
	if !validPlatform(platform) {
		return nil, fmt.Errorf("unknown platform %q", platform)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all, err := r.list(platform)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return all[0], nil
}

// BuildOf is the build of a platform's release with this version; 0 when
// the hub no longer has it.
func (r *Releases) BuildOf(platform, version string) int64 {
	if !validPlatform(platform) || version == "" {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all, _ := r.list(platform)
	for _, rel := range all {
		if rel.Version == version {
			return rel.Build
		}
	}
	return 0
}

// Package opens a release's package; nil when there is no such release.
func (r *Releases) Package(platform string, build int64) (*Release, *os.File, error) {
	if !validPlatform(platform) {
		return nil, nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	base := filepath.Join(r.dir, platform, strconv.FormatInt(build, 10))
	b, err := os.ReadFile(base + ".json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var rel Release
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(base + ".pkg")
	if err != nil {
		return nil, nil, err
	}
	return &rel, f, nil
}

// Publish stores a package read from pkg under meta, which names the
// platform, build, version, commit and notes. Size, hash and time are
// the hub's own. Older releases beyond the last few are removed.
//
// A signed platform comes with the SHA256SUMS it is listed in and that
// file's signature, from a release key this hub trusts; the hub keeps
// both beside it for the clients (docs/deploy.md §8).
func (r *Releases) Publish(meta Release, pkg io.Reader) (*Release, error) {
	return r.publish(meta, pkg, false)
}

// PublishUnsigned is Publish for `firelink release -unsigned`: a bonfire
// build without a valid signature is stored without one, and daemons that
// check signatures do not take it. For development only.
func (r *Releases) PublishUnsigned(meta Release, pkg io.Reader) (*Release, error) {
	return r.publish(meta, pkg, true)
}

func (r *Releases) publish(meta Release, pkg io.Reader, allowUnsigned bool) (*Release, error) {
	if !validPlatform(meta.Platform) {
		return nil, fmt.Errorf("%w: unknown platform %q", ErrBadRelease, meta.Platform)
	}
	if meta.Build <= 0 {
		return nil, fmt.Errorf("%w: build must be a positive number", ErrBadRelease)
	}
	desktop := dist.IsDesktopPlatform(meta.Platform)
	if !desktop {
		meta.DistManifest = nil
	}
	if err := r.checkNewer(meta); err != nil {
		return nil, err
	}
	pd := filepath.Join(r.dir, meta.Platform)
	tmp, err := os.CreateTemp(pd, ".upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(pkg, maxPackage+1))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if n > maxPackage {
		return nil, ErrTooLarge
	}
	if n == 0 {
		return nil, fmt.Errorf("%w: empty package", ErrBadRelease)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if !isSignedPlatform(meta.Platform) {
		meta.Sums, meta.SumsSig = nil, nil
	} else if err := dist.VerifyFile(meta.Sums, meta.SumsSig, dist.PlatformFile(meta.Platform), sum); err != nil {
		if !allowUnsigned || desktop {
			return nil, fmt.Errorf("%w: %s: %v", ErrUnsigned, meta.Platform, err)
		}
		meta.Sums, meta.SumsSig = nil, nil
	}
	if desktop {
		hash := sha256.Sum256(meta.DistManifest)
		if err := dist.VerifyFile(meta.Sums, meta.SumsSig, "dist.json", hex.EncodeToString(hash[:])); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadRelease, err)
		}
		var manifest dist.Manifest
		if err := json.Unmarshal(meta.DistManifest, &manifest); err != nil || manifest.Build != meta.Build ||
			manifest.DesktopVersion == "" || manifest.DesktopVersion != meta.Version || manifest.Commit != meta.Commit {
			return nil, fmt.Errorf("%w: desktop metadata does not match the signed dist.json", ErrBadRelease)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// Another upload may have won meanwhile.
	if err := r.checkNewerLocked(meta); err != nil {
		return nil, err
	}
	rel := meta
	rel.Notes = strings.TrimSpace(rel.Notes)
	rel.Size, rel.SHA256, rel.Published = n, sum, r.now().UnixMilli()
	base := filepath.Join(pd, strconv.FormatInt(rel.Build, 10))
	if err := os.Rename(tmp.Name(), base+".pkg"); err != nil {
		return nil, err
	}
	b, _ := json.MarshalIndent(&rel, "", "  ")
	if err := writeFileAtomic(base+".json", b); err != nil {
		os.Remove(base + ".pkg")
		return nil, err
	}
	all, err := r.list(rel.Platform)
	if err == nil && len(all) > releasesKept {
		for _, old := range all[releasesKept:] {
			ob := filepath.Join(pd, strconv.FormatInt(old.Build, 10))
			os.Remove(ob + ".json")
			os.Remove(ob + ".pkg")
		}
	}
	return &rel, nil
}

func (r *Releases) checkNewer(meta Release) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.checkNewerLocked(meta)
}

func (r *Releases) checkNewerLocked(meta Release) error {
	all, err := r.list(meta.Platform)
	if err != nil {
		return err
	}
	if len(all) > 0 && meta.Build <= all[0].Build {
		return fmt.Errorf("%w: %d ≤ %d", ErrStaleBuild, meta.Build, all[0].Build)
	}
	return nil
}

func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
