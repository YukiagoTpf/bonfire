package dist

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Release signing (docs/deploy.md §8): SHA256SUMS.sig is the ed25519
// signature of SHA256SUMS as it is, 64 raw bytes, so that
//
//	openssl pkeyutl -verify -pubin -inkey pub.pem -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig
//
// checks it too. SHA256SUMS does not list the signature.
const (
	SumsFile = "SHA256SUMS"
	SigFile  = "SHA256SUMS.sig"
)

// releaseKeys are the public keys this build trusts: raw 32-byte ed25519
// keys in base64, comma-separated. A fork sets its own at build time with
// `make RELEASE_PUBKEYS=<key>[,<key>…]`, which passes
// -X github.com/YukiagoTpf/bonfire/internal/dist.releaseKeys=….
var releaseKeys = "hz0TqjXCrUNdDrvNhLVIY2pkzycbLARkskZiL6N5rxM="

// trusted overrides releaseKeys in tests (TrustKeys).
var trusted atomic.Pointer[[]ed25519.PublicKey]

var (
	// ErrUnsigned is returned for SHA256SUMS without a signature.
	ErrUnsigned = errors.New("SHA256SUMS is not signed")
	// ErrBadSignature is returned for a signature that is not from a key
	// this build trusts, or not of this SHA256SUMS.
	ErrBadSignature = errors.New("the signature of SHA256SUMS does not match a release key this build trusts")
)

// PublicKeys are the release keys this build trusts.
func PublicKeys() ([]ed25519.PublicKey, error) {
	if p := trusted.Load(); p != nil {
		return *p, nil
	}
	return ParsePublicKeys(releaseKeys)
}

// TrustKeys replaces the trusted release keys until restore is called.
// For tests, which sign with keys of their own.
func TrustKeys(keys ...ed25519.PublicKey) (restore func()) {
	old := trusted.Swap(&keys)
	return func() { trusted.Store(old) }
}

// ParsePublicKeys reads comma-separated base64 ed25519 public keys.
func ParsePublicKeys(s string) ([]ed25519.PublicKey, error) {
	var out []ed25519.PublicKey
	for k := range strings.SplitSeq(s, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("release key %q is not a base64 ed25519 public key", k)
		}
		out = append(out, ed25519.PublicKey(b))
	}
	if len(out) == 0 {
		return nil, errors.New("this build trusts no release keys")
	}
	return out, nil
}

// EncodePublicKey is a public key as RELEASE_PUBKEYS takes it.
func EncodePublicKey(k ed25519.PublicKey) string { return base64.StdEncoding.EncodeToString(k) }

// VerifySums checks that sig is a trusted key's signature of sums.
func VerifySums(sums, sig []byte) error {
	if len(sig) == 0 {
		return ErrUnsigned
	}
	keys, err := PublicKeys()
	if err != nil {
		return err
	}
	if len(sig) != ed25519.SignatureSize {
		return ErrBadSignature
	}
	for _, k := range keys {
		if ed25519.Verify(k, sums, sig) {
			return nil
		}
	}
	return ErrBadSignature
}

// ParseSums reads SHA256SUMS: file name → SHA-256 in lowercase hex.
// Lines are "<hex>  <name>" as sha256sum and shasum write them; a "*"
// before the name (binary mode) is allowed.
func ParseSums(sums []byte) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(string(sums), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimSpace(name), "*")
		if !ok || len(sum) != sha256.Size*2 || !isHex(sum) {
			return nil, fmt.Errorf("SHA256SUMS line %d is not \"<sha256>  <file>\"", i+1)
		}
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
			return nil, fmt.Errorf("SHA256SUMS line %d names %q, not a file in the directory", i+1, name)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("SHA256SUMS lists %s twice", name)
		}
		out[name] = strings.ToLower(sum)
	}
	if len(out) == 0 {
		return nil, errors.New("SHA256SUMS lists no files")
	}
	return out, nil
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// VerifyFile checks that sums is signed by a trusted key and lists the
// file name with this SHA-256 (hex): what a daemon needs before it runs
// a build the hub hands it.
func VerifyFile(sums, sig []byte, name, sum string) error {
	if err := VerifySums(sums, sig); err != nil {
		return err
	}
	all, err := ParseSums(sums)
	if err != nil {
		return err
	}
	want, ok := all[name]
	if !ok {
		return fmt.Errorf("the signed SHA256SUMS does not list %s", name)
	}
	if !strings.EqualFold(want, sum) {
		return fmt.Errorf("%s is not the file the signed SHA256SUMS lists", name)
	}
	return nil
}

// PlatformFile is a platform's file name in a dist directory.
func PlatformFile(platform string) string {
	if platform == "desktop-darwin-arm64" {
		return platform + ".zip"
	}
	if strings.HasSuffix(platform, "-windows-amd64") || strings.HasSuffix(platform, "-windows-arm64") {
		return platform + ".exe"
	}
	return platform
}

// GenerateKey makes a release key pair.
func GenerateKey() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// MarshalPrivateKey writes a private key as PKCS#8 PEM.
func MarshalPrivateKey(k ed25519.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// ParsePrivateKey reads a PKCS#8 PEM ed25519 private key, as
// `openssl genpkey -algorithm ed25519` and MarshalPrivateKey write it.
func ParsePrivateKey(b []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(b)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("not a PKCS#8 PEM private key (-----BEGIN PRIVATE KEY-----)")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("not an ed25519 key")
	}
	return ek, nil
}

// Sign signs a dist directory: it checks every file SHA256SUMS lists,
// then writes SHA256SUMS.sig.
func Sign(dir string, key ed25519.PrivateKey) error {
	sums, err := os.ReadFile(filepath.Join(dir, SumsFile))
	if err != nil {
		return err
	}
	if _, err := checkFiles(dir, sums, true); err != nil {
		return err
	}
	sig := ed25519.Sign(key, sums)
	return os.WriteFile(filepath.Join(dir, SigFile), sig, 0o644)
}

// Trusted reports whether this build trusts a public key.
func Trusted(k ed25519.PublicKey) bool {
	keys, err := PublicKeys()
	if err != nil {
		return false
	}
	for _, t := range keys {
		if bytes.Equal(t, k) {
			return true
		}
	}
	return false
}
