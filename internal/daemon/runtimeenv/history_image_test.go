package runtimeenv

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type pathShareStore struct {
	shared []string
}

func (f *pathShareStore) Put(*pb.PutFile) (bool, error)           { return false, nil }
func (f *pathShareStore) Read(*pb.ReadBlob) (*pb.BlobPart, error) { return nil, nil }
func (f *pathShareStore) Inbox(string, *pb.Attachment) (string, error) {
	return "", nil
}
func (f *pathShareStore) InboxDir(string) string         { return "" }
func (f *pathShareStore) Adopt(string, []*pb.Attachment) {}
func (f *pathShareStore) Annotate([]*pb.Item)            {}
func (f *pathShareStore) StoreBlob(string, []byte) (string, error) {
	return "", nil
}
func (f *pathShareStore) ReadBlobBytes(string, string) (string, []byte, error) {
	return "", nil, nil
}
func (f *pathShareStore) Fetchable(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".png")
}
func (f *pathShareStore) Share(path string) (*pb.Attachment, error) {
	f.shared = append(f.shared, path)
	return &pb.Attachment{BlobId: "blob-from-path", Name: filepath.Base(path), Mime: "image/png", Size: 12}, nil
}

func TestHistoryLocalImageGetsBlobID(t *testing.T) {
	path := "/home/me/inbox/shot.png"
	store := &pathShareStore{}
	got := toProtoAttachments([]runtime.Attachment{{Name: "shot.png", Path: path, Mime: "image/png"}}, store)
	if len(got) != 1 || got[0].GetBlobId() != "blob-from-path" || got[0].GetName() != "shot.png" {
		t.Fatalf("attachments %v", got)
	}
	if len(store.shared) != 1 || store.shared[0] != path {
		t.Fatalf("Share called with %v", store.shared)
	}
	it := translateCanonicalItem(runtime.MessageEvent{
		Role:        runtime.RoleUser,
		Text:        "look",
		Attachments: []runtime.Attachment{{Path: path, Mime: "image/png"}},
	}, store, time.Unix(0, 0))
	if it == nil || len(it.Attachments) != 1 || it.Attachments[0].GetBlobId() != "blob-from-path" {
		t.Fatalf("history item attachments %v", it)
	}
}
