package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/client"
	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/dist"
)

// appRelease is what the hub says about a release (docs/protocol.md §3.4).
type appRelease struct {
	Platform string `json:"platform"`
	Build    int64  `json:"build"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Notes    string `json:"notes"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	// A bonfire build's signed SHA256SUMS (docs/deploy.md §8).
	Sums    []byte `json:"sums,omitempty"`
	SumsSig []byte `json:"sums_sig,omitempty"`
}

// releaseCmd publishes an app build to the hub the command-line client is
// paired with (docs/architecture.md §14.3). Run in the repository, it
// takes the build number and commit from git: the number of commits, so
// that every release is newer than the last.
func releaseCmd(args []string) error {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	build := fs.Int64("build", 0, "build number (default: the number of commits in git)")
	version := fs.String("version", "", "version name shown in the app")
	commit := fs.String("commit", "", "commit (default: git HEAD)")
	notes := fs.String("notes", "", "what changed (default: commit subjects since the last release)")
	pos, err := parseArgs(fs, args)
	if err == nil && len(pos) == 2 && pos[0] == "dist" {
		return releaseDist(pos[1])
	}
	if err != nil || len(pos) != 2 || (pos[0] != "android" && pos[0] != "ios") {
		return errors.New("usage: bonfire release [-version v] [-build n] [-commit c] [-notes text] android|ios <package>\n" +
			"       bonfire release dist <dist directory>")
	}
	platform, path := pos[0], pos[1]
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *build == 0 || *commit == "" {
		if out, err := git("status", "--porcelain"); err != nil {
			return fmt.Errorf("not in the repository (or pass -build and -commit): %w", err)
		} else if out != "" {
			return errors.New("commit first: a release is built from a clean tree")
		}
		if *build == 0 {
			n, err := git("rev-list", "--count", "HEAD")
			if err != nil {
				return err
			}
			*build, _ = strconv.ParseInt(n, 10, 64)
		}
		if *commit == "" {
			if *commit, err = git("rev-parse", "--short", "HEAD"); err != nil {
				return err
			}
		}
	}
	pkg, err := os.Open(path)
	if err != nil {
		return err
	}
	defer pkg.Close()
	st, err := pkg.Stat()
	if err != nil {
		return err
	}

	home, err := daemon.Home()
	if err != nil {
		return err
	}
	creds, err := client.LoadCredentials(clientPath(home))
	if err != nil {
		return fmt.Errorf("pair the command-line client as an owner first (bonfire kindle -device): %w", err)
	}
	latest, err := latestRelease(ctx, creds, platform)
	if err != nil {
		return err
	}
	if latest != nil && latest.Build >= *build {
		return fmt.Errorf("the hub already has build %d (%s); commit something new first", latest.Build, latest.Commit)
	}
	if *notes == "" {
		*notes = releaseNotes(latest)
	}

	fmt.Printf("Publishing %s build %d (%s %s), %.1f MB, to %s\n", platform, *build, *version, *commit, float64(st.Size())/(1<<20), creds.HubName)
	if *notes != "" {
		fmt.Printf("\n%s\n\n", *notes)
	}
	rel, err := publish(ctx, creds, appRelease{Platform: platform, Build: *build, Version: *version, Commit: *commit, Notes: *notes}, pkg)
	if err != nil {
		return err
	}
	fmt.Printf("Published: build %d, sha256 %s\n", rel.Build, rel.SHA256)
	return nil
}

// releaseDist publishes the bonfire builds `make dist` made, checked
// against SHA256SUMS and its signature, which go along for the hub and
// the daemons to check; the hub's machines update themselves to them
// (docs/architecture.md §14.2, docs/deploy.md §8).
func releaseDist(dir string) error {
	d, err := dist.Open(dir, false)
	if err != nil {
		return err
	}
	m := &d.Manifest
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	creds, err := client.LoadCredentials(clientPath(home))
	if err != nil {
		return fmt.Errorf("pair the command-line client as an owner first (bonfire kindle -device): %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Printf("Publishing bonfire build %d (%s) to %s\n", m.Build, m.Version, creds.HubName)
	packages := append(append([]dist.Build(nil), d.Builds...), d.Holders...)
	for _, b := range packages {
		f, err := os.Open(b.Path)
		if err != nil {
			return err
		}
		_, err = publish(ctx, creds, appRelease{Platform: b.Platform, Build: m.Build, Version: m.Version, Commit: m.Commit, Sums: d.Sums, SumsSig: d.Sig}, f)
		f.Close()
		var he *httpError
		switch {
		case errors.As(err, &he) && he.status == http.StatusConflict:
			fmt.Printf("  %s: this build or a newer one is there already\n", b.Platform)
		case err != nil:
			return fmt.Errorf("%s: %w", b.Platform, err)
		default:
			fmt.Printf("  %s\n", b.Platform)
		}
	}
	fmt.Println("Machines update themselves within 30 minutes; `bonfire update` on one does it now.")
	return nil
}

// publish uploads one release to the hub.
func publish(ctx context.Context, creds *client.Credentials, meta appRelease, pkg io.Reader) (*appRelease, error) {
	mb, _ := json.Marshal(meta)
	body, w := io.Pipe()
	mw := multipart.NewWriter(w)
	go func() {
		err := mw.WriteField("meta", string(mb))
		if err == nil {
			var fw io.Writer
			if fw, err = mw.CreateFormFile("package", "package"); err == nil {
				_, err = io.Copy(fw, pkg)
			}
		}
		if err == nil {
			err = mw.Close()
		}
		w.CloseWithError(err)
	}()
	uctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(uctx, "POST", creds.HubURL+"/v1/app/releases", body)
	req.Header.Set("Authorization", "Bonfire "+creds.Token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var rel appRelease
	if err := doJSON(certpin.Client(creds.Pin), req, http.StatusCreated, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func latestRelease(ctx context.Context, creds *client.Credentials, platform string) (*appRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", creds.HubURL+"/v1/app/latest?platform="+platform, nil)
	req.Header.Set("Authorization", "Bonfire "+creds.Token)
	var rel appRelease
	err := doJSON(certpin.Client(creds.Pin), req, http.StatusOK, &rel)
	var he *httpError
	if errors.As(err, &he) && he.status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

// releaseNotes lists the commit subjects since the last release, or the
// last few when that commit is unknown here.
func releaseNotes(latest *appRelease) string {
	args := []string{"log", "--no-merges", "--format=%s", "-n", "30"}
	if latest != nil && latest.Commit != "" {
		if _, err := git("cat-file", "-e", latest.Commit+"^{commit}"); err == nil {
			args = append(args, latest.Commit+"..HEAD")
		} else {
			args[4] = "10"
		}
	} else {
		args[4] = "10"
	}
	out, _ := git(args...)
	return out
}

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return fmt.Sprintf("hub: %d %s", e.status, e.msg) }

func doJSON(c *http.Client, req *http.Request, want int, out any) error {
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&e)
		return &httpError{status: resp.StatusCode, msg: e.Error}
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func git(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	return strings.TrimSpace(string(out)), err
}
