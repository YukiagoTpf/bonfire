// Package jsonl tails append-only JSON Lines transcripts, the format of
// Claude Code, Codex, Pi and Antigravity CLI.
package jsonl

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"strconv"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// ParseFunc turns one line, found at byte offset off, into items. Items
// carry Source "o<off>#<n>" so that ReadAt can find them again. A title,
// if the line names the session, is returned too. What the line says of
// the session's settings and use goes into meta, unless it is nil.
type ParseFunc func(line []byte, off int64, meta *pb.SessionMeta) (items []*pb.Item, title string)

// ImagesFunc returns the bytes of the images on a line, by blob id. It is
// called only for lines whose items include images.
type ImagesFunc func(line []byte) map[string]agent.Blob

// Branches follows a transcript whose records form a tree: going back to
// an earlier message (Claude's /rewind) goes on from there, and the lines
// after that point stay in the file.
type Branches interface {
	// See notes the line at off. When the line goes on from an earlier
	// point than the conversation had reached, it returns the offset of the
	// first line left behind, else -1.
	See(line []byte, off int64) (leftFrom int64)
	// Reset forgets the lines seen.
	Reset()
}

// BranchMarker tells the hub that the conversation went back: the lines
// from offset from up to the line at at were left behind
// (docs/protocol.md §6.6).
func BranchMarker(from, at int64) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "branch",
		Text: fmt.Sprintf("%d %d", from, at), Source: fmt.Sprintf("o%d#branch", at)}
}

// File is a transcript as Reader reads it: an *os.File, or several files
// read as one (Codex after going back, codex.forks).
type File interface {
	io.ReadSeekCloser
	io.ReaderAt
	Stat() (fs.FileInfo, error)
}

// Reader reads a transcript incrementally. The agent only appends to it;
// if the file is replaced, reading starts over.
type Reader struct {
	Path   string
	prefix string
	parse  ParseFunc
	// Open, if set, opens the transcript instead of os.Open(Path).
	Open func() (File, error)
	// Images, if set, fills Batch.Blobs.
	Images ImagesFunc
	// Branches, if set, puts a BranchMarker before a line that goes back.
	Branches Branches
	// Meta, if set, adjusts what the lines said of the session's settings
	// before it goes out.
	Meta func(*pb.SessionMeta)
	// MaxLineBytes rejects a record larger than this limit. Zero leaves
	// the reader's existing unbounded line behavior in place.
	MaxLineBytes int
	offset       int64
	history      string
	// The settings of a transcript resumed midway were looked up.
	backfilled bool
	// Branches saw the lines before a resumed cursor.
	branched bool
}

// backfillBytes is how far back a resumed transcript is read for the
// session's settings.
const backfillBytes = 2 << 20

// Open prepares to read path. history identifies the file's content as
// "<prefix>-<crc32 of the first line>"; if it matches, reading resumes at
// cursor, otherwise from the beginning.
func Open(path, prefix, history, cursor string, parse ParseFunc) *Reader {
	r := &Reader{Path: path, prefix: prefix, parse: parse, history: history}
	if off, err := strconv.ParseInt(cursor, 10, 64); err == nil && history != "" {
		r.offset = off
	}
	return r
}

// History identifies the file's content; it changes if the file is replaced.
func (r *Reader) History() string { return r.history }

// Cursor is the byte offset of the next unread line.
func (r *Reader) Cursor() string { return strconv.FormatInt(r.offset, 10) }

// Read returns the records appended since the last call, up to roughly
// budget bytes of complete lines. A trailing partial line is left for later.
func (r *Reader) Read(budget int64) (*agent.Batch, error) {
	open := r.Open
	if open == nil {
		open = func() (File, error) { return os.Open(r.Path) }
	}
	f, err := open()
	if err != nil {
		return nil, err
	}
	defer f.Close()

	batch := &agent.Batch{}
	first, err := readFirstLine(f, r.MaxLineBytes)
	if err != nil {
		return nil, err
	}
	if first == nil {
		return batch, nil // empty file
	}
	hist := fmt.Sprintf("%s-%08x", r.prefix, crc32.ChecksumIEEE(first))
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if hist != r.history || st.Size() < r.offset {
		batch.Reset = r.history != "" || r.offset != 0
		r.history, r.offset = hist, 0
		if r.Branches != nil {
			r.Branches.Reset()
		}
	}

	if _, err := f.Seek(r.offset, io.SeekStart); err != nil {
		return nil, err
	}
	meta := &pb.SessionMeta{}
	if !r.backfilled {
		r.backfilled = true
		if r.offset > 0 {
			r.backfill(f, meta)
		}
	}
	if r.Branches != nil && !r.branched {
		r.branched = true
		if err := r.seeBefore(f); err != nil {
			return nil, err
		}
	}
	br := bufio.NewReaderSize(f, 256<<10)
	var read int64
	for read < budget {
		line, err := readLine(br, r.MaxLineBytes)
		if errors.Is(err, io.EOF) {
			break // partial or no line: wait for the rest
		}
		if err != nil {
			if r.MaxLineBytes > 0 && read > 0 {
				break // deliver complete records; retry this offset on the next read
			}
			return nil, err
		}
		off := r.offset
		r.offset += int64(len(line))
		read += int64(len(line))
		if r.Branches != nil {
			if from := r.Branches.See(bytes.TrimSpace(line), off); from >= 0 {
				batch.Items = append(batch.Items, BranchMarker(from, off))
			}
		}
		items, title := r.parse(bytes.TrimSpace(line), off, meta)
		batch.Items = append(batch.Items, items...)
		if r.Images != nil && hasImage(items) {
			for id, b := range r.Images(bytes.TrimSpace(line)) {
				if batch.Blobs == nil {
					batch.Blobs = map[string]agent.Blob{}
				}
				batch.Blobs[id] = b
			}
		}
		if title != "" {
			batch.Title = title
		}
	}
	batch.Cursor = r.Cursor()
	if r.Meta != nil {
		r.Meta(meta)
	}
	if !proto.Equal(meta, &pb.SessionMeta{}) {
		batch.Meta = meta
	}
	return batch, nil
}

// seeBefore shows Branches the lines before a resumed cursor, so that going
// back to one of them is noticed.
func (r *Reader) seeBefore(f File) error {
	if r.offset == 0 {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	defer f.Seek(r.offset, io.SeekStart)
	br := bufio.NewReaderSize(f, 256<<10)
	for off := int64(0); off < r.offset; {
		line, err := br.ReadBytes('\n')
		if err != nil {
			return nil // shorter than the cursor: Read starts over
		}
		r.Branches.See(bytes.TrimSpace(line), off)
		off += int64(len(line))
	}
	return nil
}

// backfill reads what the lines before the cursor last said of the
// session's settings: resumed after a restart, the daemon has not seen
// them. Costs add up and were counted already; they are left out.
func (r *Reader) backfill(f File, meta *pb.SessionMeta) {
	start := max(0, r.offset-backfillBytes)
	buf := make([]byte, r.offset-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return
	}
	if start > 0 {
		// The first line is cut.
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return
		}
		buf = buf[i+1:]
	}
	for len(buf) > 0 {
		line := buf
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			line, buf = buf[:i], buf[i+1:]
		} else {
			buf = nil
		}
		r.parse(bytes.TrimSpace(line), 0, meta)
	}
	meta.CostUsd = 0
}

func hasImage(items []*pb.Item) bool {
	for _, it := range items {
		// Images a message taken in mid-turn came with ride on its text.
		if it.Kind == pb.ItemKind_ITEM_KIND_IMAGE || len(it.Attachments) > 0 {
			return true
		}
	}
	return false
}

func readFirstLine(f File, limit int) ([]byte, error) {
	r := bufio.NewReader(f)
	line, err := readLine(r, limit)
	if errors.Is(err, io.EOF) {
		return nil, nil // no complete first line yet
	}
	if _, serr := f.Seek(0, io.SeekStart); serr != nil {
		return nil, serr
	}
	return line, err
}

// Source names the n-th item parsed from the line at off.
func Source(off int64, n int) string { return fmt.Sprintf("o%d#%d", off, n) }

// ReadAt re-reads the line an item came from, for its full text.
func ReadAt(path, source string, parse ParseFunc) (*pb.Item, error) {
	return ReadAtLimit(path, source, 0, parse)
}

// ReadAtLimit re-reads an item's line with the same optional bound as Reader.
func ReadAtLimit(path, source string, limit int, parse ParseFunc) (*pb.Item, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readAtFile(f, source, limit, parse)
}

// ReadAtFile is ReadAt on a transcript opened already.
func ReadAtFile(f File, source string, parse ParseFunc) (*pb.Item, error) {
	return readAtFile(f, source, 0, parse)
}

func readAtFile(f File, source string, limit int, parse ParseFunc) (*pb.Item, error) {
	var off int64
	var n int
	if _, err := fmt.Sscanf(source, "o%d#%d", &off, &n); err != nil {
		return nil, fmt.Errorf("bad source %q", source)
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	line, err := readLine(bufio.NewReader(f), limit)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	items, _ := parse(bytes.TrimSpace(line), off, nil)
	for _, it := range items {
		if it.Source == source {
			return it, nil
		}
	}
	return nil, fmt.Errorf("no item at %s", source)
}

func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	if limit <= 0 {
		return r.ReadBytes('\n')
	}
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(part) > limit-len(line) {
			return nil, fmt.Errorf("transcript record exceeds %d bytes", limit)
		}
		if len(line) == 0 && !errors.Is(err, bufio.ErrBufferFull) {
			return part, err
		}
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}
