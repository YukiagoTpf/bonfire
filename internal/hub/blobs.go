package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
)

// Files on the hub (docs/protocol.md §3.4): uploads from phones on their
// way to a machine, and copies of files machines keep (images from
// transcripts), fetched the first time someone looks.
const (
	// DefaultBlobsMax is the default room for all files together.
	DefaultBlobsMax = 2 << 30
	// Files nobody fetched for this long are removed.
	blobKeep       = 7 * 24 * time.Hour
	blobSweepEvery = time.Hour
	// Writing a file's last use is skipped within this.
	blobTouchEvery = time.Hour
)

// ErrBlobsFull is returned when a file does not fit even after the least
// recently used ones are removed.
var ErrBlobsFull = errors.New("no room for the file")

// ErrBlobMismatch is returned when a file's content is not what its id
// says.
var ErrBlobMismatch = errors.New("the file does not match its id")

// BlobMeta describes a stored file.
type BlobMeta struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Mime    string `json:"mime"`
	Size    int64  `json:"size"`
	Created int64  `json:"created_at_ms"`
	Used    int64  `json:"used_at_ms"`
}

// Blobs keeps files in a directory, by content: <id> beside <id>.json.
// The id is the first 32 hex digits of the content's SHA-256, so the same
// file is kept once.
type Blobs struct {
	dir string
	max int64
	now func() time.Time

	mu    sync.Mutex
	index map[string]*BlobMeta
	total int64
	swept time.Time
}

// OpenBlobs opens (and creates) the directory, removing what a crash left
// half written. max is the room for all files together.
func OpenBlobs(dir string, max int64) (*Blobs, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	b := &Blobs{dir: dir, max: max, now: time.Now, index: map[string]*BlobMeta{}}
	tmp, _ := filepath.Glob(filepath.Join(dir, ".put-*"))
	for _, f := range tmp {
		os.Remove(f)
	}
	metas, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range metas {
		raw, err := os.ReadFile(f)
		var m BlobMeta
		if err != nil || json.Unmarshal(raw, &m) != nil || !protocol.ValidBlobID(m.ID) {
			os.Remove(f)
			continue
		}
		if st, err := os.Stat(b.path(m.ID)); err != nil || st.Size() != m.Size {
			os.Remove(f)
			os.Remove(b.path(m.ID))
			continue
		}
		b.index[m.ID] = &m
		b.total += m.Size
	}
	return b, nil
}

// BlobID is the id of content with this SHA-256.
func BlobID(sum []byte) string { return hex.EncodeToString(sum)[:32] }

func (b *Blobs) path(id string) string { return filepath.Join(b.dir, id) }

// Put stores what r holds, up to limit bytes (ErrTooLarge beyond), under
// name and mime. With want set, the content must have that id
// (ErrBlobMismatch). A file kept already is not stored twice.
func (b *Blobs) Put(name, mime string, r io.Reader, limit int64, want string) (*BlobMeta, error) {
	tmp, err := os.CreateTemp(b.dir, ".put-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, limit+1))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if n > limit {
		return nil, ErrTooLarge
	}
	id := BlobID(h.Sum(nil))
	if want != "" && id != want {
		return nil, ErrBlobMismatch
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now().UnixMilli()
	if m := b.index[id]; m != nil {
		m.Used = now
		b.writeMeta(m)
		return copyMeta(m), nil
	}
	if err := b.makeRoomLocked(n); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), b.path(id)); err != nil {
		return nil, err
	}
	m := &BlobMeta{ID: id, Name: name, Mime: mime, Size: n, Created: now, Used: now}
	if err := b.writeMeta(m); err != nil {
		os.Remove(b.path(id))
		return nil, err
	}
	b.index[id] = m
	b.total += n
	return copyMeta(m), nil
}

// makeRoomLocked removes the least recently used files until n more bytes
// fit.
func (b *Blobs) makeRoomLocked(n int64) error {
	if n > b.max {
		return ErrBlobsFull
	}
	if b.total+n <= b.max {
		return nil
	}
	all := make([]*BlobMeta, 0, len(b.index))
	for _, m := range b.index {
		all = append(all, m)
	}
	slices.SortFunc(all, func(x, y *BlobMeta) int { return int(x.Used - y.Used) })
	for _, m := range all {
		if b.total+n <= b.max {
			break
		}
		b.removeLocked(m.ID)
	}
	if b.total+n > b.max {
		return ErrBlobsFull
	}
	return nil
}

func (b *Blobs) removeLocked(id string) {
	m := b.index[id]
	if m == nil {
		return
	}
	os.Remove(b.path(id) + ".json")
	os.Remove(b.path(id))
	delete(b.index, id)
	b.total -= m.Size
}

func (b *Blobs) writeMeta(m *BlobMeta) error {
	raw, _ := json.Marshal(m)
	return writeFileAtomic(b.path(m.ID)+".json", raw)
}

// Open returns a stored file and notes that it was used; nil when there is
// no such file.
func (b *Blobs) Open(id string) (*BlobMeta, *os.File, error) {
	if !protocol.ValidBlobID(id) {
		return nil, nil, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.index[id]
	if m == nil {
		return nil, nil, nil
	}
	f, err := os.Open(b.path(id))
	if errors.Is(err, os.ErrNotExist) {
		b.removeLocked(id)
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	now := b.now()
	if now.Sub(time.UnixMilli(m.Used)) > blobTouchEvery {
		m.Used = now.UnixMilli()
		b.writeMeta(m)
	}
	return copyMeta(m), f, nil
}

// Has reports whether a file is stored.
func (b *Blobs) Has(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.index[id] != nil
}

// Sweep removes files nobody used for a week, at most once an hour.
func (b *Blobs) Sweep() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if now.Sub(b.swept) < blobSweepEvery {
		return
	}
	b.swept = now
	for id, m := range b.index {
		if now.Sub(time.UnixMilli(m.Used)) > blobKeep {
			b.removeLocked(id)
		}
	}
}

func copyMeta(m *BlobMeta) *BlobMeta {
	c := *m
	return &c
}

// String is for logs.
func (m *BlobMeta) String() string { return fmt.Sprintf("%s (%s, %d bytes)", m.ID, m.Mime, m.Size) }
