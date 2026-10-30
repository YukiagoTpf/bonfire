// Package jsonl tails append-only JSON Lines transcripts, the format of
// Claude Code, Codex and Pi.
package jsonl

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"strconv"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// ParseFunc turns one line, found at byte offset off, into items. Items
// carry Source "o<off>#<n>" so that ReadAt can find them again. A title,
// if the line names the session, is returned too.
type ParseFunc func(line []byte, off int64) (items []*pb.Item, title string)

// Reader reads a transcript incrementally. The agent only appends to it;
// if the file is replaced, reading starts over.
type Reader struct {
	Path    string
	prefix  string
	parse   ParseFunc
	offset  int64
	history string
}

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
	f, err := os.Open(r.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	batch := &agent.Batch{}
	first, err := readFirstLine(f)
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
	}

	if _, err := f.Seek(r.offset, io.SeekStart); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(f, 256<<10)
	var read int64
	for read < budget {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // partial or no line: wait for the rest
		}
		if err != nil {
			return nil, err
		}
		off := r.offset
		r.offset += int64(len(line))
		read += int64(len(line))
		items, title := r.parse(bytes.TrimSpace(line), off)
		batch.Items = append(batch.Items, items...)
		if title != "" {
			batch.Title = title
		}
	}
	batch.Cursor = r.Cursor()
	return batch, nil
}

func readFirstLine(f *os.File) ([]byte, error) {
	r := bufio.NewReader(f)
	line, err := r.ReadBytes('\n')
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
	var off int64
	var n int
	if _, err := fmt.Sscanf(source, "o%d#%d", &off, &n); err != nil {
		return nil, fmt.Errorf("bad source %q", source)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	items, _ := parse(bytes.TrimSpace(line), off)
	for _, it := range items {
		if it.Source == source {
			return it, nil
		}
	}
	return nil, fmt.Errorf("no item at %s", source)
}
