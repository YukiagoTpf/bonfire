// Package hubupdate finds and downloads firelink releases at the project's
// download address (docs/architecture.md §14.1). The hub looks for a newer
// one now and then and tells its owner devices; `firelink update` installs
// it. A release counts only when SHA256SUMS carries a good signature
// (internal/dist) and every file matches SHA256SUMS.
package hubupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/version"
)

// DefaultURL is where releases are unless the hub's config says otherwise
// ([update] url). A fork builds in its own:
//
//	go build -ldflags "-X github.com/YukiagoTpf/bonfire/internal/hubupdate.DefaultURL=https://..."
var DefaultURL = "https://github.com/YukiagoTpf/bonfire/releases/latest/download"

// The files every release has besides the programs.
const (
	SumsFile     = "SHA256SUMS"
	SigFile      = "SHA256SUMS.sig"
	ManifestFile = "dist.json"
)

const (
	// SHA256SUMS, its signature and dist.json are small.
	maxSmall = 1 << 20
	maxFile  = 512 << 20
	// How long finding the newest release may take, and one download.
	checkTimeout = time.Minute
	fetchTimeout = 15 * time.Minute
)

var (
	// ErrNotFound means there is no release at the address: GitHub
	// answers so while the repository is not public.
	ErrNotFound = errors.New("no release there")
	// ErrUnsigned means the release has no SHA256SUMS.sig.
	ErrUnsigned = errors.New("the release is not signed (no SHA256SUMS.sig)")
)

// Source is a download address of releases.
type Source struct {
	// URL is the address the files are under: URL + "/SHA256SUMS".
	URL string
	// HTTP fetches them; http.DefaultClient when nil.
	HTTP *http.Client
	// Verify checks SHA256SUMS against its signature; dist.VerifySums,
	// with the keys built in, when nil.
	Verify func(sums, sig []byte) error
}

// NewSource checks a download address; "" is DefaultURL.
func NewSource(addr string) (*Source, error) {
	if addr == "" {
		addr = DefaultURL
	}
	u, err := url.Parse(addr)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("update url %q is not an http(s) address", addr)
	}
	return &Source{URL: strings.TrimRight(addr, "/")}, nil
}

// Release is a release whose signature checked out.
type Release struct {
	dist.Manifest
	// Sums is SHA256SUMS: file name → SHA-256 in hex.
	Sums map[string]string
	// SHA256SUMS and SHA256SUMS.sig as they came.
	SumsFile, Sig []byte
}

// Latest finds the release at the address: SHA256SUMS, its signature and
// dist.json, checked.
func (s *Source) Latest(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	sums, err := s.read(ctx, SumsFile)
	if err != nil {
		return nil, err
	}
	sig, err := s.read(ctx, SigFile)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrUnsigned
	}
	if err != nil {
		return nil, err
	}
	verify := s.Verify
	if verify == nil {
		verify = dist.VerifySums
	}
	if err := verify(sums, sig); err != nil {
		return nil, fmt.Errorf("the release's signature does not check out: %w", err)
	}
	list, err := dist.ParseSums(sums)
	if err != nil {
		return nil, err
	}
	want, ok := list[ManifestFile]
	if !ok {
		return nil, errors.New("SHA256SUMS does not list dist.json")
	}
	b, err := s.read(ctx, ManifestFile)
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != want {
		return nil, errors.New("dist.json does not match SHA256SUMS")
	}
	rel := &Release{Sums: list, SumsFile: sums, Sig: sig}
	if err := json.Unmarshal(b, &rel.Manifest); err != nil || rel.Build <= 0 || rel.Version == "" {
		return nil, errors.New("dist.json has no version or build")
	}
	return rel, nil
}

// Fetch downloads one of the release's files to path and checks it
// against SHA256SUMS. The file is readable by all: releases are public.
func (s *Source) Fetch(ctx context.Context, rel *Release, name, path string) error {
	want, ok := rel.Sums[name]
	if !ok {
		return fmt.Errorf("the release has no %s", name)
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	resp, err := s.get(ctx, name)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxFile+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(path, 0o644)
	}
	switch {
	case err != nil:
		return fmt.Errorf("downloading %s: %w", name, err)
	case n > maxFile:
		return fmt.Errorf("%s is too big", name)
	case hex.EncodeToString(h.Sum(nil)) != want:
		return fmt.Errorf("%s does not match SHA256SUMS", name)
	}
	return nil
}

// FetchAll downloads the whole release into dir as `firelink release`
// takes it: every file SHA256SUMS lists, SHA256SUMS and its signature.
func (s *Source) FetchAll(ctx context.Context, rel *Release, dir string) error {
	names := make([]string, 0, len(rel.Sums))
	for name := range rel.Sums {
		if name == "." || name == ".." {
			return fmt.Errorf("SHA256SUMS lists %q", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := s.Fetch(ctx, rel, name, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	for name, b := range map[string][]byte{SumsFile: rel.SumsFile, SigFile: rel.Sig} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
		if err := os.Chmod(p, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// read fetches a small file whole.
func (s *Source) read(ctx context.Context, name string) ([]byte, error) {
	resp, err := s.get(ctx, name)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSmall+1))
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", name, err)
	}
	if len(b) > maxSmall {
		return nil, fmt.Errorf("%s is too big", name)
	}
	return b, nil
}

// get starts downloading a file of the release; the body is the caller's
// to close.
func (s *Source) get(ctx context.Context, name string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.URL, "/")+"/"+url.PathEscape(name), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "firelink/"+version.Version)
	c := s.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return resp, nil
	case http.StatusNotFound:
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %w", name, ErrNotFound)
	}
	resp.Body.Close()
	return nil, fmt.Errorf("downloading %s: %s", name, resp.Status)
}
