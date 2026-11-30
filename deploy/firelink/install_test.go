// Tests for install.sh: run with a stand-in root, systemctl, firelink and
// download server (docs/deploy.md §8).
package deploy_test

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
)

// fakeFirelink logs how it is run, with the files of the dist directory
// it is given.
const fakeFirelink = `#!/bin/sh
echo "%s ${0##*/} $*" >>"$FAKE_LOG"
case $1 in
version) echo "firelink %s" ;;
setup) echo " $(ls "$3" | tr '\n' ' ')" >>"$FAKE_LOG" ;;
release) [ -z "${FAKE_RELEASE_FAILS:-}" ] || exit 1; echo " $(ls "$4" | tr '\n' ' ')" >>"$FAKE_LOG" ;;
esac
`

func firelink(name string) []byte { return fmt.Appendf(nil, fakeFirelink, name, name) }

type rig struct {
	t      *testing.T
	shell  string
	root   string
	dist   string
	log    string
	env    []string
	server *httptest.Server
}

func newRig(t *testing.T, shell string, key ed25519.PrivateKey) *rig {
	t.Helper()
	r := &rig{t: t, shell: shell, root: t.TempDir(), dist: t.TempDir()}
	r.log = filepath.Join(t.TempDir(), "log")
	disttest.WriteDist(t, r.dist, key, 30, map[string][]byte{
		"firelink-linux-amd64":      firelink("new"),
		"firelink-linux-arm64":      []byte("the other hub"),
		"bonfire-linux-amd64":       []byte("linux"),
		"bonfire-windows-amd64.exe": []byte("win"),
		"holder-linux-amd64":        []byte("linux holder"),
		"holder-windows-amd64.exe":  []byte("win holder"),
		"desktop-darwin-arm64.zip":  []byte("mac desktop"),
		"desktop-windows-amd64.exe": []byte("win desktop"),
		"dist.json":                 []byte(`{"version":"v30","build":30,"desktop_version":"0.4.2"}`),
		"firelink.service":          []byte("[Service]\n"),
		"config.example.toml":       []byte("# example\n"),
	})
	r.server = httptest.NewServer(http.FileServer(http.Dir(r.dist)))
	t.Cleanup(r.server.Close)
	systemctl := filepath.Join(t.TempDir(), "systemctl")
	os.WriteFile(systemctl, []byte("#!/bin/sh\necho \"systemctl $*\" >>\"$FAKE_LOG\"\n"), 0o755)
	r.env = append(os.Environ(),
		"BONFIRE_INSTALL_ROOT="+r.root,
		"BONFIRE_INSTALL_SYSTEMCTL="+systemctl,
		"BONFIRE_INSTALL_UNAME=Linux x86_64",
		"BONFIRE_DOWNLOAD_URL="+r.server.URL+"/",
		"FAKE_LOG="+r.log,
	)
	if key != nil {
		r.env = append(r.env, "BONFIRE_RELEASE_PUBKEY="+dist.EncodePublicKey(key.Public().(ed25519.PublicKey)))
	}
	return r
}

func (r *rig) run(env ...string) (string, error) {
	r.t.Helper()
	os.Remove(r.log)
	cmd := exec.Command(r.shell, "install.sh", "-y", "-name", "my hub")
	cmd.Env = append(append([]string(nil), r.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *rig) logged() string {
	b, _ := os.ReadFile(r.log)
	return string(b)
}

func (r *rig) file(path string) string {
	b, err := os.ReadFile(filepath.Join(r.root, path))
	if err != nil {
		return ""
	}
	return string(b)
}

// shells are the POSIX shells here: sh, and dash as Debian's sh.
func shells(t *testing.T) []string {
	var out []string
	for _, s := range []string{"sh", "dash"} {
		if _, err := exec.LookPath(s); err == nil {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		t.Skip("no sh")
	}
	return out
}

func hasOpenSSL3() bool {
	out, err := exec.Command("openssl", "version").Output()
	var major int
	if err == nil {
		fmt.Sscanf(string(out), "OpenSSL %d.", &major)
	}
	return major >= 3
}

func TestInstallSyntax(t *testing.T) {
	for _, sh := range shells(t) {
		if out, err := exec.Command(sh, "-n", "install.sh").CombinedOutput(); err != nil {
			t.Fatalf("%s -n: %v %s", sh, err, out)
		}
	}
}

func TestInstallFirstTimeAndUpgrade(t *testing.T) {
	for _, sh := range shells(t) {
		t.Run(sh, func(t *testing.T) {
			r := newRig(t, sh, disttest.Key(t))

			// The first time: install the program, then firelink setup with
			// the downloaded release and the script's arguments.
			out, err := r.run()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if r.file("usr/local/bin/firelink") != string(firelink("new")) {
				t.Fatal("firelink not installed")
			}
			log := r.logged()
			if !strings.Contains(log, "new firelink setup -dist /tmp/firelink-install.") || !strings.Contains(log, " -y -name my hub\n") {
				t.Fatalf("setup:\n%s\n%s", log, out)
			}
			// It has the whole release but the hub for the other architecture.
			for _, f := range []string{"SHA256SUMS", "SHA256SUMS.sig", "bonfire-linux-amd64", "bonfire-windows-amd64.exe",
				"holder-linux-amd64", "holder-windows-amd64.exe", "desktop-darwin-arm64.zip", "desktop-windows-amd64.exe",
				"config.example.toml", "dist.json", "firelink-linux-amd64", "firelink.service"} {
				if !strings.Contains(log, " "+f+" ") {
					t.Fatalf("setup got no %s:\n%s", f, log)
				}
			}
			if strings.Contains(log, "firelink-linux-arm64") {
				t.Fatalf("downloaded the other hub:\n%s", log)
			}
			if strings.Contains(log, "systemctl") {
				t.Fatalf("restarted on the first install:\n%s", log)
			}
			if hasOpenSSL3() && !strings.Contains(out, "Checked the signature") {
				t.Fatalf("signature not checked:\n%s", out)
			}
			// The download is gone.
			dir := strings.Fields(log[strings.Index(log, "-dist ")+6:])[0]
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("left %s behind", dir)
			}

			// Set up: publish the builds with the new program, replace the
			// old one, restart.
			os.MkdirAll(filepath.Join(r.root, "etc/firelink"), 0o750)
			os.WriteFile(filepath.Join(r.root, "etc/firelink/config.toml"), []byte("# set up\n"), 0o640)
			os.WriteFile(filepath.Join(r.root, "usr/local/bin/firelink"), firelink("old"), 0o755)
			if out, err = r.run(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			log = r.logged()
			if !strings.Contains(log, "new firelink.new release -config "+r.root+"/etc/firelink/config.toml /tmp/firelink-install.") ||
				!strings.Contains(log, "systemctl restart firelink") || strings.Contains(log, "setup") {
				t.Fatalf("upgrade:\n%s\n%s", log, out)
			}
			if r.file("usr/local/bin/firelink") != string(firelink("new")) || r.file("usr/local/bin/firelink.old") != string(firelink("old")) {
				t.Fatal("not replaced, or the old one not kept")
			}

			// Again with the same release: publish only.
			if out, err = r.run(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if log = r.logged(); !strings.Contains(log, "new firelink release") || strings.Contains(log, "systemctl") {
				t.Fatalf("same release:\n%s\n%s", log, out)
			}

			// A release that firelink refuses leaves the old program.
			os.WriteFile(filepath.Join(r.root, "usr/local/bin/firelink"), firelink("old"), 0o755)
			if out, err = r.run("FAKE_RELEASE_FAILS=1"); err == nil || !strings.Contains(out, "firelink was left as it was") {
				t.Fatalf("release failed: %v\n%s", err, out)
			}
			if r.file("usr/local/bin/firelink") != string(firelink("old")) || r.file("usr/local/bin/firelink.new") != "" || strings.Contains(r.logged(), "systemctl") {
				t.Fatalf("changed after a failed release:\n%s", r.logged())
			}
		})
	}
}

func TestInstallRefuses(t *testing.T) {
	key := disttest.Key(t)
	for name, c := range map[string]struct {
		change func(r *rig)
		env    []string
		want   string
	}{
		"a changed file": {
			change: func(r *rig) { os.WriteFile(filepath.Join(r.dist, "bonfire-linux-amd64"), []byte("evil"), 0o644) },
			want:   "bonfire-linux-amd64 does not match SHA256SUMS",
		},
		"a changed holder": {
			change: func(r *rig) { os.WriteFile(filepath.Join(r.dist, "holder-linux-amd64"), []byte("evil"), 0o644) },
			want:   "holder-linux-amd64 does not match SHA256SUMS",
		},
		"no signature": {
			change: func(r *rig) { os.Remove(filepath.Join(r.dist, dist.SigFile)) },
			want:   "this release is not signed",
		},
		"a version that is not there": {
			change: func(r *rig) { os.Remove(filepath.Join(r.dist, dist.SumsFile)) },
			want:   "could not download",
		},
		"macOS": {
			env:  []string{"BONFIRE_INSTALL_UNAME=Darwin arm64"},
			want: "runs on Linux (amd64, arm64) only, not on Darwin",
		},
		"32-bit arm": {
			env:  []string{"BONFIRE_INSTALL_UNAME=Linux armv7l"},
			want: "not on armv7l",
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "sh", key)
			if c.change != nil {
				c.change(r)
			}
			out, err := r.run(c.env...)
			if err == nil || !strings.Contains(out, c.want) {
				t.Fatalf("%v\n%s", err, out)
			}
			if r.file("usr/local/bin/firelink") != "" || r.logged() != "" {
				t.Fatalf("installed anyway:\n%s", r.logged())
			}
		})
	}
}

func TestInstallChecksTheSignature(t *testing.T) {
	if !hasOpenSSL3() {
		t.Skip("no OpenSSL 3 or later here")
	}
	// Signed by another key than the script trusts.
	_, other, _ := dist.GenerateKey()
	r := newRig(t, "sh", other)
	pub, _, _ := dist.GenerateKey()
	out, err := r.run("BONFIRE_RELEASE_PUBKEY=" + dist.EncodePublicKey(pub))
	if err == nil || !strings.Contains(out, "does not match the Bonfire release key") || r.file("usr/local/bin/firelink") != "" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestInstallWithoutOpenSSL leaves openssl off the PATH: the script
// checks sha256 only and says how to check by hand.
func TestInstallWithoutOpenSSL(t *testing.T) {
	bin := t.TempDir()
	for _, tool := range []string{"sh", "curl", "sha256sum", "shasum", "perl", "cut", "tr", "mktemp", "chmod", "cp", "mv", "mkdir", "rm", "cmp", "id", "ls", "cat"} {
		if p, err := exec.LookPath(tool); err == nil {
			os.Symlink(p, filepath.Join(bin, tool))
		}
	}
	r := newRig(t, "sh", disttest.Key(t))
	out, err := r.run("PATH=" + bin)
	if err != nil || !strings.Contains(out, "gh attestation verify firelink-linux-amd64 -R YukiagoTpf/bonfire") ||
		r.file("usr/local/bin/firelink") == "" {
		t.Fatalf("%v\n%s", err, out)
	}
	if bytes.Contains([]byte(out), []byte("Checked the signature")) {
		t.Fatal("claims a signature check")
	}
}
