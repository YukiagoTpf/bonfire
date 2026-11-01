package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Files keeps what goes between phones and agents on this machine
// (docs/features.md §4): files sent from a phone, in the inbox, and images
// read from transcripts, until the hub fetches them. A nil *Files keeps
// nothing.
//
//	<home>/inbox/<agent>-<session>/<blob id>/<name>
//	<home>/blobs/<blob id>.<ext>
type Files struct {
	home string
	now  func() time.Time
}

const (
	filesKeep       = 7 * 24 * time.Hour
	filesSweepEvery = 6 * time.Hour
	maxBlobPart     = 1 << 20
	partPrefix      = ".part-"
)

// NewFiles keeps files under home.
func NewFiles(home string) *Files { return &Files{home: home, now: time.Now} }

func (f *Files) inbox() string { return filepath.Join(f.home, "inbox") }
func (f *Files) cache() string { return filepath.Join(f.home, "blobs") }

// sessionDir names a session's inbox: "claude:4f1c…" → "claude-4f1c2a9b".
func sessionDir(sessionID string) string {
	kind, id, _ := strings.Cut(sessionID, ":")
	if len(id) > 8 {
		id = id[:8]
	}
	return safeName(kind) + "-" + safeName(id)
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, s)
	if s == "" {
		return "x"
	}
	return s
}

// InboxRoot is the directory files sent from phones go under, made if
// need be; "" when files are off.
func (f *Files) InboxRoot() string {
	if f == nil || os.MkdirAll(f.inbox(), 0o700) != nil {
		return ""
	}
	return f.inbox()
}

// inboxPath is where a file sent for a session goes.
func (f *Files) inboxPath(sessionID string, a *pb.Attachment) (string, error) {
	if !protocol.ValidBlobID(a.GetBlobId()) {
		return "", protocol.Errorf(protocol.CodeInvalid, "bad file id")
	}
	return filepath.Join(f.inbox(), sessionDir(sessionID), a.GetBlobId(), protocol.CleanFileName(a.GetName())), nil
}

// Put writes a part of a file a phone sent for a session. Parts come in
// order; have is true once the whole file is there, also when it was
// there before the first part.
func (f *Files) Put(m *pb.PutFile) (have bool, err error) {
	if f == nil {
		return false, protocol.Errorf(protocol.CodeUnsupported, "files are off")
	}
	file := m.GetFile()
	final, err := f.inboxPath(m.GetSession().GetSessionId(), file)
	if err != nil {
		return false, err
	}
	if m.GetOffset() == 0 {
		if st, err := os.Stat(final); err == nil && uint64(st.Size()) == file.GetSize() {
			os.Chtimes(final, f.now(), f.now()) // sent again: keep it longer
			return true, nil
		}
	}
	dir := filepath.Dir(final)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	part := filepath.Join(dir, partPrefix+filepath.Base(final))
	flags := os.O_WRONLY | os.O_APPEND
	if m.GetOffset() == 0 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	w, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return false, err
	}
	st, err := w.Stat()
	if err == nil && uint64(st.Size()) != m.GetOffset() {
		err = protocol.Errorf(protocol.CodeInvalid, "part at %d, have %d bytes", m.GetOffset(), st.Size())
	}
	if err == nil {
		_, err = w.Write(m.GetData())
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil || !m.GetLast() {
		return false, err
	}
	if st, err := os.Stat(part); err != nil || uint64(st.Size()) != file.GetSize() {
		os.Remove(part)
		return false, protocol.Errorf(protocol.CodeInvalid, "the file came incomplete")
	}
	return true, os.Rename(part, final)
}

// Inbox returns where a file sent for a session is on this machine.
func (f *Files) Inbox(sessionID string, a *pb.Attachment) (string, error) {
	if f == nil {
		return "", protocol.Errorf(protocol.CodeUnsupported, "files are off")
	}
	p, err := f.inboxPath(sessionID, a)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err != nil {
		return "", protocol.Errorf(protocol.CodeNotFound, "%s is not on this machine; send it again", a.GetName())
	}
	return p, nil
}

// Keep stores the images read from a transcript that are not kept yet.
func (f *Files) Keep(blobs map[string]agent.Blob) {
	if f == nil || len(blobs) == 0 {
		return
	}
	dir := f.cache()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	for id, b := range blobs {
		if !protocol.ValidBlobID(id) {
			continue
		}
		p := filepath.Join(dir, id+extFor(b.Mime))
		if _, err := os.Stat(p); err == nil {
			continue
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, b.Data, 0o600); err != nil || os.Rename(tmp, p) != nil {
			os.Remove(tmp)
		}
	}
}

func extFor(ctype string) string {
	switch ctype {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	if exts, _ := mime.ExtensionsByType(ctype); len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

func typeOf(name string) string {
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); t != "" {
		t, _, _ = strings.Cut(t, ";")
		return t
	}
	return "application/octet-stream"
}

// find locates a kept file by blob id.
func (f *Files) find(id string) (path, name string) {
	m, _ := filepath.Glob(filepath.Join(f.cache(), id+".*"))
	for _, p := range m {
		if !strings.HasSuffix(p, ".tmp") {
			return p, "image" + filepath.Ext(p)
		}
	}
	m, _ = filepath.Glob(filepath.Join(f.inbox(), "*", id, "*"))
	for _, p := range m {
		if !strings.HasPrefix(filepath.Base(p), partPrefix) {
			return p, filepath.Base(p)
		}
	}
	return "", ""
}

// Read returns part of a kept file, for the hub.
func (f *Files) Read(m *pb.ReadBlob) (*pb.BlobPart, error) {
	if f == nil || !protocol.ValidBlobID(m.GetBlobId()) {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no such file")
	}
	path, name := f.find(m.GetBlobId())
	if path == "" {
		return nil, protocol.Errorf(protocol.CodeNotFound, "the file is gone from the machine")
	}
	r, err := os.Open(path)
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeNotFound, "the file is gone from the machine")
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil {
		return nil, err
	}
	limit := int64(m.GetLimit())
	if limit <= 0 || limit > maxBlobPart {
		limit = maxBlobPart
	}
	buf := make([]byte, min(limit, max(0, st.Size()-int64(m.GetOffset()))))
	n, err := r.ReadAt(buf, int64(m.GetOffset()))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return &pb.BlobPart{Data: buf[:n], Size: uint64(st.Size()), Mime: typeOf(path), Name: name}, nil
}

// The note that names the files sent with a message, as the agent and the
// user at the computer see it (docs/features.md §4.2).
const (
	noteHead  = "附件："
	videoHint = "视频已保存在电脑上，请用你的工具查看；看不了视频就按需要抽帧或转写，并说明用的方法。"
)

type sentFile struct {
	path string
	a    *pb.Attachment
}

// note lists files after a message's text.
func note(files []sentFile) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n" + noteHead)
	video := false
	for _, s := range files {
		fmt.Fprintf(&b, "\n- %s（%s，%s）", s.path, s.a.GetMime(), humanSize(s.a.GetSize()))
		video = video || strings.HasPrefix(s.a.GetMime(), "video/")
	}
	if video {
		b.WriteString("\n" + videoHint)
	}
	return b.String()
}

func humanSize(n uint64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// Annotate finds the note in the user's messages and turns the files it
// names into attachments, cutting the note from the text.
func (f *Files) Annotate(items []*pb.Item) {
	if f == nil {
		return
	}
	root := f.inbox() + string(filepath.Separator)
	for _, it := range items {
		if it.Kind != pb.ItemKind_ITEM_KIND_TEXT || it.Role != pb.Role_ROLE_USER || !strings.Contains(it.Text, root) {
			continue
		}
		i := strings.LastIndex(it.Text, noteHead+"\n- ")
		if i < 0 {
			continue
		}
		var found []*pb.Attachment
		for _, line := range strings.Split(it.Text[i+len(noteHead):], "\n") {
			p, ok := strings.CutPrefix(strings.TrimSpace(line), "- ")
			if !ok {
				continue
			}
			if j := strings.LastIndex(p, "（"); j > 0 {
				p = p[:j]
			}
			if a := f.attachmentAt(root, p); a != nil {
				found = append(found, a)
			}
		}
		if len(found) == 0 {
			continue
		}
		it.Text = strings.TrimRight(it.Text[:i], " \n")
		it.Attachments = append(it.Attachments, found...)
	}
}

// attachmentAt describes an inbox file by its path.
func (f *Files) attachmentAt(root, p string) *pb.Attachment {
	rel, ok := strings.CutPrefix(p, root)
	if !ok {
		return nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 3 || !protocol.ValidBlobID(parts[1]) {
		return nil
	}
	a := &pb.Attachment{BlobId: parts[1], Name: parts[2], Mime: typeOf(parts[2])}
	if st, err := os.Stat(p); err == nil {
		a.Size = uint64(st.Size())
	}
	return a
}

// Run removes files older than a week, now and then.
func (f *Files) Run(ctx context.Context) {
	if f == nil {
		return
	}
	t := time.NewTicker(filesSweepEvery)
	defer t.Stop()
	for {
		f.sweep()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (f *Files) sweep() {
	cut := f.now().Add(-filesKeep)
	for _, root := range []string{f.inbox(), f.cache()} {
		var dirs []string
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root {
					dirs = append(dirs, p)
				}
				return nil
			}
			if info, err := d.Info(); err == nil && info.ModTime().Before(cut) {
				os.Remove(p)
			}
			return nil
		})
		// Deepest first; only empty ones go.
		for i := len(dirs) - 1; i >= 0; i-- {
			os.Remove(dirs[i])
		}
	}
}
