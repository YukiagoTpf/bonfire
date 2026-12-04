package folders

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

func marked(t *testing.T, base, name string) string {
	t.Helper()
	dir := mkdir(t, base, name)
	gitdir := mkdir(t, dir, ".git")
	if err := os.WriteFile(filepath.Join(gitdir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func scanned(t *testing.T, home string, allowed []string, budget int) []string {
	t.Helper()
	var got []string
	scanCheckouts(t.Context(), home, newScope(allowed), budget, func(dir string) { got = append(got, dir) })
	slices.Sort(got)
	return got
}

func TestScanDepthSkipsAndCheckoutBoundary(t *testing.T) {
	home := folderHome(t)
	want := []string{
		marked(t, home, "direct"), marked(t, home, "plain/a/b"),
		marked(t, home, "code/forge/group/project"), marked(t, home, "Documents/GitHub/org/project"),
	}
	broken := mkdir(t, home, "broken")
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: missing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want = append(want, marked(t, broken, "child"))
	marked(t, home, "direct/nested")
	marked(t, home, "plain/too/deep/repo")
	marked(t, home, "code/also/too/deep/repo")
	for _, dir := range []string{".config", "node_modules", "vendor", "Library", "AppData", "cache", "Caches", "__pycache__"} {
		marked(t, home, dir+"/skip")
	}
	win := marked(t, home, "source/repos/forge/org/project")
	if runtime.GOOS == "windows" {
		want = append(want, win)
	}
	slices.Sort(want)
	if got := scanned(t, home, nil, scanDirs); !slices.Equal(got, want) {
		t.Errorf("scan %v, want %v", got, want)
	}
	allowed := filepath.Join(home, "code", "forge")
	if got := scanned(t, home, []string{allowed}, scanDirs); !slices.Equal(got, []string{filepath.Join(allowed, "group", "project")}) {
		t.Errorf("allowed subtree: %v", got)
	}
	marked(t, home, "Documents")
	if got := scanned(t, home, []string{filepath.Join(home, "Documents")}, scanDirs); !slices.Equal(got, []string{filepath.Join(home, "Documents")}) {
		t.Errorf("scanned through Documents checkout: %v", got)
	}
	marked(t, home, ".")
	if got := scanned(t, home, nil, scanDirs); !slices.Equal(got, []string{home}) {
		t.Errorf("scanned through home checkout: %v", got)
	}
}

func TestScanBudgets(t *testing.T) {
	home := folderHome(t)
	for i := range 120 {
		marked(t, home, fmt.Sprintf("checkout-%03d", i))
	}
	if got := scanned(t, home, nil, 17); len(got) != 16 {
		t.Errorf("visited root plus %d checkouts with a budget of 17", len(got))
	}
	ctx, cancel := context.WithCancel(t.Context())
	var n int
	scanCheckouts(ctx, home, nil, scanDirs, func(string) { n++; cancel() })
	if n != 1 {
		t.Errorf("kept walking after cancellation, found %d checkouts", n)
	}
	if scanDirs > 4000 || scanTime > 1500*time.Millisecond {
		t.Errorf("scan limits %d dirs, %v", scanDirs, scanTime)
	}
}

func TestScanCachePerEnvironment(t *testing.T) {
	home := folderHome(t)
	first := marked(t, home, "first")
	var native, other Browser
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got := native.scan(t.Context(), home, nil); !slices.Equal(got, []string{first}) {
				t.Errorf("concurrent scan = %v", got)
			}
		})
	}
	wg.Wait()
	second := marked(t, home, "second")
	if got := native.scan(t.Context(), home, nil); !slices.Equal(got, []string{first}) {
		t.Fatalf("cache changed within TTL: %v", got)
	}
	want := []string{first, second}
	if got := other.scan(t.Context(), home, nil); !slices.Equal(got, want) {
		t.Fatalf("second environment reused first scan: %v", got)
	}
	native.scanMu.Lock()
	native.lastScan.expires = time.Now().Add(-time.Second)
	native.scanMu.Unlock()
	if got := native.scan(t.Context(), home, nil); !slices.Equal(got, want) {
		t.Fatalf("expired cache: %v", got)
	}
}
