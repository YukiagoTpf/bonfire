package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/gif" // image.DecodeConfig for GIFs
	_ "image/jpeg"
	_ "image/png"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Blob is an image read from a transcript. The daemon keeps it so that
// phones can see it (docs/features.md §4.4).
type Blob struct {
	Mime string
	Data []byte
}

// BlobID is what the hub calls content: the first 32 hex digits of its
// SHA-256.
func BlobID(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:32]
}

// Image describes an image's bytes for an item: its blob id, size and,
// for PNG, JPEG and GIF, its dimensions.
func Image(mime string, data []byte) *pb.Image {
	img := &pb.Image{Mime: mime, BlobId: BlobID(data), Size: uint64(len(data))}
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		img.Width, img.Height = uint32(c.Width), uint32(c.Height)
	}
	return img
}

// PastedImages is implemented by agents that take an image when its path
// is pasted on its own (Claude Code, Codex; docs/features.md §4.1).
type PastedImages interface {
	// ImagesInTranscript: the transcript keeps a pasted image itself, so
	// the note that names the files sent with a message leaves it out.
	ImagesInTranscript() bool
}
