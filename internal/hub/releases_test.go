package hub

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/dist"
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
)

func TestPublishChecksTheSignature(t *testing.T) {
	rels, err := OpenReleases(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := disttest.Key(t)
	prog := []byte("mac bonfire")
	meta := Release{Platform: "bonfire-darwin-arm64", Build: 5, Version: "v5"}

	// Without sums, with sums signed by another key, or for another file.
	_, other, _ := dist.GenerateKey()
	for name, m := range map[string]Release{
		"unsigned":     meta,
		"another key":  signed(other, meta, prog),
		"another file": signed(key, meta, []byte("another program")),
	} {
		if _, err := rels.Publish(m, bytes.NewReader(prog)); !errors.Is(err, ErrUnsigned) || !errors.Is(err, ErrBadRelease) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if rel, _ := rels.Latest(meta.Platform); rel != nil {
		t.Fatalf("a refused build was kept: %+v", rel)
	}

	// firelink release -unsigned keeps it, without the bad signature.
	rel, err := rels.PublishUnsigned(signed(other, meta, prog), bytes.NewReader(prog))
	if err != nil || rel.Sums != nil || rel.SumsSig != nil {
		t.Fatalf("unsigned: %+v %v", rel, err)
	}
	// A good signature is kept, -unsigned or not.
	meta.Build = 6
	if rel, err = rels.PublishUnsigned(signed(key, meta, prog), bytes.NewReader(prog)); err != nil || rel.SumsSig == nil {
		t.Fatalf("signed, -unsigned: %+v %v", rel, err)
	}
	meta.Build = 7
	if _, err = rels.Publish(signed(key, meta, prog), bytes.NewReader(prog)); err != nil {
		t.Fatal(err)
	}
	latest, _ := rels.Latest(meta.Platform)
	if latest.Build != 7 || dist.VerifyFile(latest.Sums, latest.SumsSig, "bonfire-darwin-arm64", latest.SHA256) != nil {
		t.Fatalf("stored %+v", latest)
	}

	// App releases need no signature and keep no sums.
	app, err := rels.Publish(signed(key, Release{Platform: "android", Build: 1}, prog), strings.NewReader("apk"))
	if err != nil || app.Sums != nil {
		t.Fatalf("android: %+v %v", app, err)
	}
}
