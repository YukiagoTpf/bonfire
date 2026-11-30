// Package disttest signs releases in tests with a key made for the test,
// which the code under test trusts until the test ends.
package disttest

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/dist"
)

// key is the one test key of the process, so that every Key call in a
// test trusts the same one.
var key = sync.OnceValue(func() ed25519.PrivateKey {
	_, priv, err := dist.GenerateKey()
	if err != nil {
		panic(err)
	}
	return priv
})

// Key is a release key made for the tests, trusted for the rest of the
// test instead of the built-in ones.
func Key(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	k := key()
	t.Cleanup(dist.TrustKeys(k.Public().(ed25519.PublicKey)))
	return k
}

// Sums is SHA256SUMS for files (name → content), as shasum writes it.
func Sums(files map[string][]byte) []byte {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, n := range names {
		sum := sha256.Sum256(files[n])
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), n)
	}
	return []byte(b.String())
}

// Signed is SHA256SUMS for files and its signature.
func Signed(key ed25519.PrivateKey, files map[string][]byte) (sums, sig []byte) {
	sums = Sums(files)
	return sums, ed25519.Sign(key, sums)
}

// WriteDist writes a dist directory: the files, dist.json for build,
// SHA256SUMS and, with a key, SHA256SUMS.sig.
func WriteDist(t testing.TB, dir string, key ed25519.PrivateKey, build int64, files map[string][]byte) {
	t.Helper()
	files = maps.Clone(files)
	if files == nil {
		files = map[string][]byte{}
	}
	if _, ok := files["dist.json"]; !ok {
		files["dist.json"] = fmt.Appendf(nil, `{"version": "v%d", "build": %d, "commit": "abc1234"}`+"\n", build, build)
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sums := Sums(files)
	if err := os.WriteFile(filepath.Join(dir, dist.SumsFile), sums, 0o644); err != nil {
		t.Fatal(err)
	}
	if key != nil {
		if err := os.WriteFile(filepath.Join(dir, dist.SigFile), ed25519.Sign(key, sums), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
