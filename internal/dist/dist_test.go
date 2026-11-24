package dist_test

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
	"github.com/YukiagoTpf/bonfire/internal/dist/internal/legacymain"
)

func TestRead(t *testing.T) {
	key := disttest.Key(t)
	dir := t.TempDir()
	disttest.WriteDist(t, dir, key, 140, map[string][]byte{
		"bonfire-darwin-arm64":      []byte("mac"),
		"holder-darwin-arm64":       []byte("holder"),
		"bonfire-windows-amd64.exe": []byte("win"),
		"holder-windows-amd64.exe":  []byte("win holder"),
		"firelink-linux-amd64":      []byte("hub"),
		"firelink-linux-arm64":      []byte("arm hub"),
	})

	m, builds, err := dist.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Build != 140 || m.Version != "v140" {
		t.Fatalf("manifest %+v", m)
	}
	var got []string
	for _, b := range builds {
		got = append(got, b.Platform)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"bonfire-darwin-arm64", "bonfire-windows-amd64"}) {
		t.Fatalf("builds %v", got)
	}
	d, err := dist.Open(dir, false)
	if err != nil || len(d.Holders) != 2 {
		t.Fatalf("holders %+v: %v", d, err)
	}

	// Holder builds are optional, like the hubs: an install.sh from before
	// holder distribution does not download them.
	os.Remove(filepath.Join(dir, "holder-windows-amd64.exe"))
	d, err = dist.Open(dir, false)
	if err != nil || len(d.Holders) != 1 || d.Holders[0].Platform != "holder-darwin-arm64" {
		t.Fatalf("without a holder: %+v, %v", d, err)
	}
	os.Remove(filepath.Join(dir, "holder-darwin-arm64"))
	if d, err = dist.Open(dir, false); err != nil || len(d.Holders) != 0 || len(d.Builds) != 2 {
		t.Fatalf("without holders: %+v, %v", d, err)
	}
	// But one that is there must match.
	os.WriteFile(filepath.Join(dir, "holder-darwin-arm64"), []byte("tampered"), 0o755)
	if _, err := dist.Open(dir, false); err == nil || !strings.Contains(err.Error(), "holder-darwin-arm64 does not match") {
		t.Fatalf("a changed holder: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "holder-darwin-arm64"), []byte("holder"), 0o755)

	// The hub for the other architecture is not needed to publish.
	os.Remove(filepath.Join(dir, "firelink-linux-arm64"))
	if _, _, err := dist.Read(dir); err != nil {
		t.Fatalf("without the other hub: %v", err)
	}
	// But what is there must match.
	os.WriteFile(filepath.Join(dir, "firelink-linux-amd64"), []byte("tampered"), 0o644)
	if _, _, err := dist.Read(dir); err == nil {
		t.Fatal("a changed hub passed")
	}
	os.WriteFile(filepath.Join(dir, "firelink-linux-amd64"), []byte("hub"), 0o644)
	// A file changed after the sums were taken.
	os.WriteFile(filepath.Join(dir, "bonfire-darwin-arm64"), []byte("tampered"), 0o644)
	if _, _, err := dist.Read(dir); err == nil {
		t.Fatal("a changed file passed")
	}
	// Only some of the builds downloaded.
	os.Remove(filepath.Join(dir, "bonfire-darwin-arm64"))
	if _, _, err := dist.Read(dir); err == nil || !strings.Contains(err.Error(), "bonfire-darwin-arm64 is missing") {
		t.Fatalf("a missing file: %v", err)
	}
}

// A firelink from before holder distribution (legacymain: main's dist.go,
// frozen) takes a dist with holder builds: it publishes the same bonfire
// builds as before and does not take a holder for a daemon platform, with
// the holders downloaded or not (an old install.sh does not).
func TestNewDistOpensWithMainsDistOpen(t *testing.T) {
	files := map[string][]byte{"firelink-linux-amd64": []byte("hub")}
	for _, p := range []string{"darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64"} {
		files["bonfire-"+p] = []byte("bonfire " + p)
		files["holder-"+p] = []byte("holder " + p)
	}
	files["bonfire-windows-amd64.exe"] = []byte("bonfire windows")
	files["holder-windows-amd64.exe"] = []byte("holder windows")
	dir := t.TempDir()
	disttest.WriteDist(t, dir, disttest.Key(t), 9, files)

	want := []string{"bonfire-darwin-amd64", "bonfire-darwin-arm64", "bonfire-linux-amd64", "bonfire-linux-arm64", "bonfire-windows-amd64"}
	platforms := func(builds []legacymain.Build) []string {
		var got []string
		for _, b := range builds {
			got = append(got, b.Platform)
		}
		slices.Sort(got)
		return got
	}
	old, err := legacymain.Open(dir, false)
	if err != nil {
		t.Fatalf("main's Open: %v", err)
	}
	if got := platforms(old.Builds); !slices.Equal(got, want) {
		t.Fatalf("main's Open takes %v for bonfire builds", got)
	}
	for _, p := range []string{"darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64"} {
		os.Remove(filepath.Join(dir, "holder-"+p))
	}
	os.Remove(filepath.Join(dir, "holder-windows-amd64.exe"))
	if old, err = legacymain.Open(dir, false); err != nil || !slices.Equal(platforms(old.Builds), want) {
		t.Fatalf("main's Open without the holders: %+v, %v", old, err)
	}
	// The name holder builds do not have: main takes it for bonfire.
	bad := t.TempDir()
	disttest.WriteDist(t, bad, disttest.Key(t), 9, map[string][]byte{
		"bonfire-linux-amd64": []byte("daemon"), "bonfire-holder-linux-amd64": []byte("holder"),
	})
	if old, err = legacymain.Open(bad, false); err != nil || len(old.Builds) != 2 {
		t.Fatalf("main's Open of bonfire-holder-*: %+v, %v", old, err)
	}
}

func TestReadChecksTheSignature(t *testing.T) {
	key := disttest.Key(t)
	files := map[string][]byte{"bonfire-linux-amd64": []byte("linux")}

	unsigned := t.TempDir()
	disttest.WriteDist(t, unsigned, nil, 7, files)
	if _, _, err := dist.Read(unsigned); !errors.Is(err, dist.ErrUnsigned) {
		t.Fatalf("unsigned: %v", err)
	}
	d, err := dist.Open(unsigned, true)
	if err != nil || d.Sig != nil || len(d.Builds) != 1 {
		t.Fatalf("unsigned, allowed: %+v %v", d, err)
	}

	// Signed by a key this build does not trust.
	_, other, _ := dist.GenerateKey()
	stranger := t.TempDir()
	disttest.WriteDist(t, stranger, other, 7, files)
	if _, _, err := dist.Read(stranger); !errors.Is(err, dist.ErrBadSignature) {
		t.Fatalf("another key: %v", err)
	}
	if d, err := dist.Open(stranger, true); err != nil || d.Sig != nil {
		t.Fatalf("another key, allowed: %v", err)
	}

	// SHA256SUMS changed after signing, files and all.
	signed := t.TempDir()
	disttest.WriteDist(t, signed, key, 7, files)
	os.WriteFile(filepath.Join(signed, "bonfire-linux-amd64"), []byte("evil"), 0o755)
	os.WriteFile(filepath.Join(signed, dist.SumsFile), disttest.Sums(map[string][]byte{
		"bonfire-linux-amd64": []byte("evil"),
		"dist.json":           mustRead(t, filepath.Join(signed, "dist.json")),
	}), 0o644)
	if _, _, err := dist.Read(signed); !errors.Is(err, dist.ErrBadSignature) {
		t.Fatalf("changed sums: %v", err)
	}

	good := t.TempDir()
	disttest.WriteDist(t, good, key, 7, files)
	d, err = dist.Open(good, false)
	if err != nil || len(d.Sig) != ed25519.SignatureSize || string(d.Sums) != string(mustRead(t, filepath.Join(good, dist.SumsFile))) {
		t.Fatalf("signed: %+v %v", d, err)
	}
}

func TestVerifyFile(t *testing.T) {
	key := disttest.Key(t)
	sums, sig := disttest.Signed(key, map[string][]byte{"bonfire-windows-amd64.exe": []byte("win"), "dist.json": []byte("{}")})
	all, err := dist.ParseSums(sums)
	if err != nil {
		t.Fatal(err)
	}
	win := all["bonfire-windows-amd64.exe"]
	name := dist.PlatformFile("bonfire-windows-amd64")
	if err := dist.VerifyFile(sums, sig, name, strings.ToUpper(win)); err != nil {
		t.Fatalf("good: %v", err)
	}
	if err := dist.VerifyFile(sums, sig, name, all["dist.json"]); err == nil {
		t.Fatal("another file's hash passed")
	}
	if err := dist.VerifyFile(sums, sig, "bonfire-linux-amd64", win); err == nil {
		t.Fatal("a file the sums do not list passed")
	}
	if err := dist.VerifyFile(sums, nil, name, win); !errors.Is(err, dist.ErrUnsigned) {
		t.Fatalf("no signature: %v", err)
	}
	bad := append([]byte(nil), sig...)
	bad[0] ^= 1
	if err := dist.VerifyFile(sums, bad, name, win); !errors.Is(err, dist.ErrBadSignature) {
		t.Fatalf("bad signature: %v", err)
	}
	if err := dist.VerifyFile(sums, sig[:10], name, win); !errors.Is(err, dist.ErrBadSignature) {
		t.Fatalf("short signature: %v", err)
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	got, err := dist.ParseSums([]byte(h + "  a\n" + strings.ToUpper(h) + " *b\n\n"))
	if err != nil || len(got) != 2 || got["a"] != h || got["b"] != h {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{
		"", "nothing here\n", h + "\n", h + "  ../etc/passwd\n", h + "  a\n" + h + "  a\n",
		strings.Repeat("zz", 32) + "  a\n", h[:10] + "  a\n",
	} {
		if _, err := dist.ParseSums([]byte(bad)); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}

func TestPublicKeys(t *testing.T) {
	keys, err := dist.PublicKeys()
	if err != nil || len(keys) == 0 {
		t.Fatalf("the built-in keys: %v %v", keys, err)
	}
	pub, _, _ := dist.GenerateKey()
	two, err := dist.ParsePublicKeys(dist.EncodePublicKey(keys[0]) + ", " + dist.EncodePublicKey(pub))
	if err != nil || len(two) != 2 || !pub.Equal(two[1]) {
		t.Fatalf("two keys: %v", err)
	}
	for _, bad := range []string{"", ",", "not base64!", "AAAA"} {
		if _, err := dist.ParsePublicKeys(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if dist.Trusted(pub) {
		t.Fatal("a new key is trusted")
	}
	restore := dist.TrustKeys(pub)
	if !dist.Trusted(pub) || dist.Trusted(keys[0]) {
		t.Fatal("TrustKeys")
	}
	restore()
	if dist.Trusted(pub) || !dist.Trusted(keys[0]) {
		t.Fatal("restore")
	}
}

func TestSign(t *testing.T) {
	pub, priv, _ := dist.GenerateKey()
	t.Cleanup(dist.TrustKeys(pub))
	pemKey, err := dist.MarshalPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	back, err := dist.ParsePrivateKey(pemKey)
	if err != nil || !back.Equal(priv) {
		t.Fatalf("PEM round trip: %v", err)
	}
	if _, err := dist.ParsePrivateKey([]byte("-----BEGIN PUBLIC KEY-----\nAA==\n-----END PUBLIC KEY-----\n")); err == nil {
		t.Fatal("a public key parsed as private")
	}

	dir := t.TempDir()
	disttest.WriteDist(t, dir, nil, 3, map[string][]byte{
		"bonfire-linux-arm64":  []byte("arm"),
		"holder-linux-arm64":   []byte("holder"),
		"firelink-linux-arm64": []byte("hub"),
	})
	if err := dist.Sign(dir, back); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dist.Read(dir); err != nil {
		t.Fatalf("read after signing: %v", err)
	}
	os.Remove(filepath.Join(dir, "holder-linux-arm64"))
	if err := dist.Sign(dir, back); err == nil || !strings.Contains(err.Error(), "holder-linux-arm64 is missing") {
		t.Fatalf("signed with a holder missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "holder-linux-arm64"), []byte("holder"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Signing checks every file first, the hub's too.
	os.Remove(filepath.Join(dir, "firelink-linux-arm64"))
	if err := dist.Sign(dir, back); err == nil || !strings.Contains(err.Error(), "firelink-linux-arm64 is missing") {
		t.Fatalf("signed with a file missing: %v", err)
	}
}

// TestOpenSSLVerifies checks that the signature is what install.sh
// checks with openssl, when there is an openssl that does ed25519.
func TestOpenSSLVerifies(t *testing.T) {
	out, err := exec.Command("openssl", "version").Output()
	var major int
	if err == nil {
		fmt.Sscanf(string(out), "OpenSSL %d.", &major)
	}
	if major < 3 {
		t.Skipf("no OpenSSL 3 or later here (%q)", out)
	}
	pub, priv, _ := dist.GenerateKey()
	t.Cleanup(dist.TrustKeys(pub))
	dir := t.TempDir()
	disttest.WriteDist(t, dir, priv, 3, map[string][]byte{"bonfire-linux-arm64": []byte("arm")})
	pem := "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA" + dist.EncodePublicKey(pub) + "\n-----END PUBLIC KEY-----\n"
	os.WriteFile(filepath.Join(dir, "pub.pem"), []byte(pem), 0o644)
	verify := func() error {
		return exec.Command("openssl", "pkeyutl", "-verify", "-pubin", "-inkey", filepath.Join(dir, "pub.pem"), "-rawin",
			"-in", filepath.Join(dir, dist.SumsFile), "-sigfile", filepath.Join(dir, dist.SigFile)).Run()
	}
	if err := verify(); err != nil {
		t.Fatalf("openssl: %v", err)
	}
	os.WriteFile(filepath.Join(dir, dist.SumsFile), append(mustRead(t, filepath.Join(dir, dist.SumsFile)), '\n'), 0o644)
	if err := verify(); err == nil {
		t.Fatal("openssl took a changed SHA256SUMS")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
