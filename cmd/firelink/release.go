package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/hub"
)

// releaseCmd publishes bonfire, holder and desktop builds from `make dist`, checked
// against SHA256SUMS and its signature; the hub's machines update
// themselves to them (docs/architecture.md §14.2, docs/deploy.md §8).
// The running hub needs no restart.
func releaseCmd(args []string) error {
	fs := flag.NewFlagSet("firelink", flag.ContinueOnError)
	unsigned := fs.Bool("unsigned", false, "publish without a valid SHA256SUMS.sig (development only)")
	pos, path := flags(fs, args)
	if len(pos) != 1 {
		return errors.New("usage: firelink release [-unsigned] <dist directory>")
	}
	cfg, err := loadConfig(*path)
	if err != nil {
		return err
	}
	d, err := dist.Open(pos[0], *unsigned)
	if errors.Is(err, dist.ErrUnsigned) || errors.Is(err, dist.ErrBadSignature) {
		return fmt.Errorf("%w\n(firelink release -unsigned publishes it anyway, for development: daemons that check signatures will not take it)", err)
	}
	if err != nil {
		return err
	}
	if len(d.Desktop) > 0 && d.Sig == nil {
		return errors.New("desktop packages require a signed dist")
	}
	rels, err := hub.OpenReleases(filepath.Join(cfg.DataDir, "releases"))
	if err != nil {
		return err
	}
	publish := rels.Publish
	if d.Sig == nil {
		fmt.Fprintf(os.Stderr, "warning: %s is not signed by a release key this firelink trusts; publishing it unsigned, and daemons that check signatures will not update to it\n", pos[0])
		publish = rels.PublishUnsigned
	}
	m := d.Manifest
	packages := slices.Concat(d.Builds, d.Holders, d.Desktop)
	for _, b := range packages {
		f, err := os.Open(b.Path)
		if err != nil {
			return err
		}
		meta := hub.Release{Platform: b.Platform, Build: m.Build, Version: m.Version, Commit: m.Commit, Sums: d.Sums, SumsSig: d.Sig}
		if dist.IsDesktopPlatform(b.Platform) {
			meta.Version = m.DesktopVersion
			meta.DistManifest = d.ManifestJSON
		}
		_, err = publish(meta, f)
		f.Close()
		switch {
		case errors.Is(err, hub.ErrStaleBuild):
			fmt.Printf("  %s: this build or a newer one is there already\n", b.Platform)
		case err != nil:
			return fmt.Errorf("%s: %w", b.Platform, err)
		default:
			fmt.Printf("  %s: build %d (%s)\n", b.Platform, meta.Build, meta.Version)
		}
	}
	fmt.Println("Machines update themselves within 30 minutes; `bonfire update` on one does it now.")
	return nil
}
