package jsonl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// PromptLog reads a bounded suffix independently of the hub's cursor.
// Open includes the base files of a forked Codex rollout. Active selects
// the entries of the current branch in a Pi session.
type PromptLog struct {
	Path   string
	Open   func() (File, error)
	Parse  ParseFunc
	Active func([]byte) func([]byte) bool
}

// PromptLog is used on a freshly opened transcript, never the live reader.
func (r *Reader) PromptLog() PromptLog {
	return PromptLog{Path: r.Path, Open: r.Open, Parse: r.parse}
}

func (l PromptLog) file() (File, error) {
	if l.Open != nil {
		return l.Open()
	}
	return os.Open(l.Path)
}

func (l PromptLog) End() (int64, error) {
	f, err := l.file()
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// Find checks complete records starting at from. A negative from looks
// back by timestamp (a retry after restart). complete is false if a read
// limit or a partial record prevents ruling out a match.
func (l PromptLog) Find(ctx context.Context, from, since int64, match func([]*pb.Item) *pb.Item) (found *pb.Item, next int64, complete bool) {
	const maxBytes = 8 << 20
	f, err := l.file()
	if err != nil {
		return nil, from, from == 0 && errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || ctx.Err() != nil {
		return nil, from, false
	}
	end := info.Size()
	if from > end { // replaced or truncated
		from = -1
	}
	start := max(0, from, end-maxBytes)
	complete = start == max(0, from)
	if start == end {
		return nil, end, complete
	}
	// Include the preceding byte to tell a line boundary from a partial line.
	readFrom := max(0, start-1)
	data := make([]byte, end-readFrom)
	if n, err := f.ReadAt(data, readFrom); n != len(data) || err != nil && err != io.EOF {
		return nil, from, false
	}
	if start > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return nil, from, false
		}
		start = readFrom + int64(i+1)
		data = data[i+1:]
	}
	last := bytes.LastIndexByte(data, '\n') + 1
	partial := last < len(data)
	data = data[:last]
	var active func([]byte) bool
	if l.Active != nil {
		active = l.Active(data)
	}
	for line := range bytes.Lines(data) {
		if ctx.Err() != nil {
			return nil, from, false
		}
		off := start
		start += int64(len(line))
		if active != nil && !active(line) {
			continue
		}
		items, _ := l.Parse(bytes.TrimSpace(line), off, nil)
		if from < 0 && len(items) > 0 && items[0].TsMs > 0 && items[0].TsMs < since {
			complete = true // the suffix reaches back before the requested time window
		}
		if it := match(items); it != nil {
			if from >= 0 || it.TsMs >= since {
				return it, start, true
			}
			if it.TsMs == 0 {
				return nil, from, false
			} // cannot date a possible duplicate
		}
	}
	return nil, start, complete && !partial
}
