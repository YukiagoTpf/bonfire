package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
)

// Going back to an earlier prompt (rewind.go, or Esc Esc on the computer)
// makes Codex 0.166 write on in a new rollout file (recorded 2026-11-03):
//
//	rollout-<time>-<thread id>_<file id>.jsonl
//
// Its session_meta has the thread's id and where the conversation went
// back to, in the file it went on from (the base):
//
//	"history_base": {"thread_id": "<base file id>", "end_ordinal_exclusive": 79, "end_byte_offset": 210112}
//
// The base's id is the thread id for the first file, else the id after
// "_". The conversation is the base's records before that byte, then the
// new file's after its session_meta; going back again chains. The
// transcript reads the chain as one file, its history changing with each
// new file, so the hub reads the conversation again as it is now.

// segment is a part of a rollout file: [from, to), to < 0 for to its end.
type segment struct {
	path     string
	from, to int64
}

// maxForks bounds the chain.
const maxForks = 64

type historyBase struct {
	ThreadID string `json:"thread_id"`
	EndByte  int64  `json:"end_byte_offset"`
}

func readBase(path string) (*historyBase, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	line, err := bufio.NewReaderSize(f, 64<<10).ReadBytes('\n')
	if err != nil {
		return nil, 0, err
	}
	var r struct {
		Type    string `json:"type"`
		Payload struct {
			Base *historyBase `json:"history_base"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &r) != nil || r.Type != "session_meta" {
		return nil, 0, errors.New("no session_meta")
	}
	return r.Payload.Base, int64(len(line)), nil
}

// chain returns the parts of the files a rollout's conversation is in,
// oldest first.
func chain(path string) ([]segment, error) {
	segs := []segment{{path: path, to: -1}}
	for range maxForks {
		cur := &segs[0]
		base, head, err := readBase(cur.path)
		if err != nil {
			if len(segs) == 1 {
				return segs, nil // no complete first line yet
			}
			return nil, err
		}
		if base == nil || base.ThreadID == "" {
			return segs, nil
		}
		bp, err := findBase(cur.path, base.ThreadID)
		if err != nil {
			return nil, err
		}
		cur.from = head
		segs = append([]segment{{path: bp, to: base.EndByte}}, segs...)
	}
	return nil, errors.New("rollout forks too deep")
}

// findBase finds a base file by its id, under the sessions directory the
// rollout is in (sessions/YYYY/MM/DD/).
func findBase(path, id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\*?[`) {
		return "", fmt.Errorf("bad rollout id %q", id)
	}
	sessions := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path))))
	for _, pat := range []string{"rollout-*-" + id + ".jsonl", "rollout-*_" + id + ".jsonl"} {
		if m, _ := filepath.Glob(filepath.Join(sessions, "*", "*", "*", pat)); len(m) > 0 {
			return m[0], nil
		}
	}
	return "", fmt.Errorf("rollout %s: %w", id, os.ErrNotExist)
}

// historyPrefix names a chain: the plain prefix for one file, else with the
// last file's name, so that each new file reads as a new history.
func historyPrefix(path string, segs []segment) string {
	if len(segs) <= 1 {
		return "x1"
	}
	return fmt.Sprintf("x1f%08x", crc32.ChecksumIEEE([]byte(filepath.Base(path))))
}

// openChain opens the parts as one file.
func openChain(segs []segment) (jsonl.File, error) {
	if len(segs) == 1 && segs[0].from == 0 && segs[0].to < 0 {
		return os.Open(segs[0].path)
	}
	c := &chainFile{}
	for _, s := range segs {
		f, err := os.Open(s.path)
		if err != nil {
			c.Close()
			return nil, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			c.Close()
			return nil, err
		}
		to := s.to
		if to < 0 || to > st.Size() {
			to = st.Size()
		}
		from := min(s.from, to)
		c.parts = append(c.parts, part{f: f, from: from, size: to - from})
		c.size += to - from
	}
	return c, nil
}

type part struct {
	f          *os.File
	from, size int64
}

// chainFile reads parts of files as one.
type chainFile struct {
	parts []part
	size  int64
	off   int64
}

func (c *chainFile) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for _, pt := range c.parts {
		if len(p) == 0 {
			break
		}
		if off >= pt.size {
			off -= pt.size
			continue
		}
		want := min(int64(len(p)), pt.size-off)
		m, err := pt.f.ReadAt(p[:want], pt.from+off)
		n += m
		p = p[m:]
		if err != nil && !errors.Is(err, io.EOF) {
			return n, err
		}
		if int64(m) < want {
			return n, io.ErrUnexpectedEOF
		}
		off = 0
	}
	if len(p) > 0 {
		return n, io.EOF
	}
	return n, nil
}

func (c *chainFile) Read(p []byte) (int, error) {
	if c.off >= c.size {
		return 0, io.EOF
	}
	n, err := c.ReadAt(p[:min(int64(len(p)), c.size-c.off)], c.off)
	c.off += int64(n)
	if errors.Is(err, io.EOF) && n > 0 {
		err = nil
	}
	return n, err
}

func (c *chainFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += c.off
	case io.SeekEnd:
		offset += c.size
	}
	if offset < 0 {
		return 0, errors.New("negative position")
	}
	c.off = offset
	return offset, nil
}

func (c *chainFile) Close() error {
	for _, pt := range c.parts {
		pt.f.Close()
	}
	return nil
}

func (c *chainFile) Stat() (fs.FileInfo, error) { return chainInfo{c.size}, nil }

type chainInfo struct{ size int64 }

func (i chainInfo) Name() string       { return "rollout" }
func (i chainInfo) Size() int64        { return i.size }
func (i chainInfo) Mode() fs.FileMode  { return 0o444 }
func (i chainInfo) ModTime() time.Time { return time.Time{} }
func (i chainInfo) IsDir() bool        { return false }
func (i chainInfo) Sys() any           { return nil }

// latest returns the newest file of a thread: after going back, the file
// it went on in.
func latest(home, threadID, path string) string {
	forks, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+threadID+"_*.jsonl"))
	best, bestAt := path, time.Time{}
	if st, err := os.Stat(path); err == nil {
		bestAt = st.ModTime()
	}
	for _, f := range forks {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(bestAt) {
			best, bestAt = f, st.ModTime()
		}
	}
	return best
}
