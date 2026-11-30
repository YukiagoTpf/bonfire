package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
	"github.com/YukiagoTpf/bonfire/internal/hub"
)

func TestReleaseChecksTheSignature(t *testing.T) {
	data := t.TempDir()
	cfg := writeConfig(t, strings.Replace(baseConfig, `data_dir = "/var/lib/firelink"`, `data_dir = "`+data+`"`, 1))
	files := map[string][]byte{
		"bonfire-linux-amd64":  []byte("linux"),
		"holder-linux-amd64":   []byte("holder"),
		"firelink-linux-amd64": []byte("hub"),
	}
	latest := func() *hub.Release {
		t.Helper()
		rels, err := hub.OpenReleases(filepath.Join(data, "releases"))
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := rels.Latest("bonfire-linux-amd64")
		return rel
	}
	latestHolder := func() *hub.Release {
		t.Helper()
		rels, err := hub.OpenReleases(filepath.Join(data, "releases"))
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := rels.Latest("holder-linux-amd64")
		return rel
	}

	unsigned := t.TempDir()
	disttest.WriteDist(t, unsigned, nil, 20, files)
	if err := releaseCmd([]string{"-config", cfg, unsigned}); err == nil || !strings.Contains(err.Error(), "not signed") || !strings.Contains(err.Error(), "-unsigned") {
		t.Fatalf("unsigned: %v", err)
	}
	if latest() != nil {
		t.Fatal("an unsigned dist was published")
	}
	// -unsigned publishes it, with no signature for the daemons.
	if err := releaseCmd([]string{"-config", cfg, "-unsigned", unsigned}); err != nil {
		t.Fatal(err)
	}
	if rel := latest(); rel == nil || rel.Build != 20 || rel.SumsSig != nil {
		t.Fatalf("published %+v", rel)
	}

	signed := t.TempDir()
	disttest.WriteDist(t, signed, disttest.Key(t), 21, files)
	if err := releaseCmd([]string{signed, "-config", cfg}); err != nil {
		t.Fatal(err)
	}
	if rel := latest(); rel == nil || rel.Build != 21 || rel.SumsSig == nil || rel.Sums == nil {
		t.Fatalf("published %+v", rel)
	}
	if rel := latestHolder(); rel == nil || rel.Build != 21 || rel.SumsSig == nil {
		t.Fatalf("published holder %+v", rel)
	}

	// An install.sh from before holder distribution downloads only the
	// bonfire builds: they are published, the holder stays where it was.
	withoutHolder := t.TempDir()
	disttest.WriteDist(t, withoutHolder, disttest.Key(t), 22, files)
	if err := os.Remove(filepath.Join(withoutHolder, "holder-linux-amd64")); err != nil {
		t.Fatal(err)
	}
	if err := releaseCmd([]string{"-config", cfg, withoutHolder}); err != nil {
		t.Fatalf("a dist without its holder: %v", err)
	}
	if rel := latest(); rel == nil || rel.Build != 22 {
		t.Fatalf("published %+v", rel)
	}
	if rel := latestHolder(); rel == nil || rel.Build != 21 {
		t.Fatalf("holder %+v", rel)
	}
}

func TestReleaseDesktopPackages(t *testing.T) {
	data := t.TempDir()
	cfg := writeConfig(t, strings.Replace(baseConfig, `data_dir = "/var/lib/firelink"`, `data_dir = "`+data+`"`, 1))
	mac := "desktop-darwin-arm64.zip"
	win := "desktop-windows-amd64.exe"
	manifest := []byte(`{"version":"v23","build":23,"commit":"abc1234","desktop_version":"0.4.2"}`)
	files := map[string][]byte{
		"dist.json": manifest, mac: []byte("mac desktop"), win: []byte("windows desktop"),
		"bonfire-linux-amd64": []byte("linux daemon"),
	}

	unsigned := t.TempDir()
	disttest.WriteDist(t, unsigned, nil, 23, files)
	if err := releaseCmd([]string{unsigned, "-config", cfg, "-unsigned"}); err == nil {
		t.Fatal("accepted an unsigned desktop dist")
	}

	signed := t.TempDir()
	disttest.WriteDist(t, signed, disttest.Key(t), 23, files)
	macPath := filepath.Join(signed, mac)
	if err := os.Remove(macPath); err != nil {
		t.Fatal(err)
	}
	if err := releaseCmd([]string{signed, "-config", cfg}); err == nil || !strings.Contains(err.Error(), mac+" is missing") {
		t.Fatalf("missing desktop package: %v", err)
	}
	if err := os.WriteFile(macPath, []byte("wrong package"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := releaseCmd([]string{signed, "-config", cfg}); err == nil || !strings.Contains(err.Error(), mac+" does not match") {
		t.Fatalf("changed desktop package: %v", err)
	}

	if err := os.WriteFile(macPath, files[mac], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := releaseCmd([]string{signed, "-config", cfg}); err != nil {
		t.Fatal(err)
	}
	rels, err := hub.OpenReleases(filepath.Join(data, "releases"))
	if err != nil {
		t.Fatal(err)
	}
	for _, platform := range dist.DesktopPlatforms {
		rel, f, err := rels.Package(platform, 23)
		if err != nil || rel == nil || f == nil {
			t.Fatalf("%s: package not published: %v", platform, err)
		}
		pkg, err := io.ReadAll(f)
		f.Close()
		if err != nil || rel.Version != "0.4.2" || rel.SumsSig == nil ||
			!bytes.Equal(rel.DistManifest, manifest) || !bytes.Equal(pkg, files[dist.PlatformFile(platform)]) {
			t.Fatalf("%s: published %+v, %q, %v", platform, rel, pkg, err)
		}
	}
}
