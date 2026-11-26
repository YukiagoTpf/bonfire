package daemon

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"regexp"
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
//	<home>/inbox/<agent>-<session>/<blob id>/<name>   sent from a phone
//	<home>/inbox/new/<blob id>/<name>                  for a session to start
//	<home>/blobs/<blob id>.<ext>                       images in transcripts
//	<home>/shared/<blob id>/<name>                     sent to the phone
type Files struct {
	home string
	now  func() time.Time
}

const (
	filesKeep       = 7 * 24 * time.Hour
	filesSweepEvery = 6 * time.Hour
	maxBlobPart     = 1 << 20
	partPrefix      = ".part-"
	// The largest file sent to a phone; above maxShareCopy it is linked,
	// not copied, when it can be.
	maxShare     = 500 << 20
	maxShareCopy = 20 << 20
)

// NewFiles keeps files under home.
func NewFiles(home string) *Files { return &Files{home: home, now: time.Now} }

func (f *Files) inbox() string  { return filepath.Join(f.home, "inbox") }
func (f *Files) cache() string  { return filepath.Join(f.home, "blobs") }
func (f *Files) shared() string { return filepath.Join(f.home, "shared") }

// startDir holds files sent for the first message of a session not
// started yet, until it starts (Adopt).
const startDir = "new"

// sessionDir names a session's inbox: "claude:4f1c…" → "claude-4f1c2a9b";
// no session yet: startDir.
func sessionDir(sessionID string) string {
	if sessionID == "" {
		return startDir
	}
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

// InboxDir returns the session's attachment inbox directory, creating it if
// needed; "" when files are off.
func (f *Files) InboxDir(sessionID string) string {
	if f == nil {
		return ""
	}
	dir := filepath.Join(f.inbox(), sessionDir(sessionID))
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	return dir
}

// StoreBlob persists image or binary bytes under <home>/blobs and returns its
// 32-hex SHA-256 blob id.
func (f *Files) StoreBlob(ctype string, data []byte) (string, error) {
	if f == nil {
		return "", protocol.Errorf(protocol.CodeUnsupported, "files are off")
	}
	id := agent.BlobID(data)
	dir := f.cache()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, id+extFor(ctype))
	if _, err := os.Stat(p); err == nil {
		return id, nil
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return id, nil
}

// ReadBlobBytes loads the full bytes and MIME type of an uploaded session
// attachment or cached blob by blob id.
func (f *Files) ReadBlobBytes(sessionID, blobID string) (string, []byte, error) {
	if f == nil || !protocol.ValidBlobID(blobID) {
		return "", nil, protocol.Errorf(protocol.CodeNotFound, "no such file")
	}
	if sessionID != "" {
		m, _ := filepath.Glob(filepath.Join(f.inbox(), sessionDir(sessionID), blobID, "*"))
		for _, p := range m {
			if b := filepath.Base(p); !strings.HasPrefix(b, partPrefix) && !strings.HasSuffix(b, ".tmp") {
				data, err := os.ReadFile(p)
				if err != nil {
					return "", nil, err
				}
				return typeOf(p), data, nil
			}
		}
	}
	p, _ := f.find(blobID)
	if p == "" {
		return "", nil, protocol.Errorf(protocol.CodeNotFound, "the file is gone from the machine")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", nil, err
	}
	return typeOf(p), data, nil
}

// Share stages path under <home>/shared so the hub can fetch it.
func (f *Files) Share(path string) (*pb.Attachment, error) {
	if f == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "files are off")
	}
	return ShareFile(f.home, path)
}

// Fetchable reports whether path's MIME type may be fetched by a phone.
func (f *Files) Fetchable(path string) bool {
	return fetchable(typeOf(path))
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

// Adopt moves files sent before a session started into its inbox; those
// not there are left for Inbox to report.
func (f *Files) Adopt(sessionID string, atts []*pb.Attachment) {
	if f == nil || sessionID == "" {
		return
	}
	for _, a := range atts {
		if !protocol.ValidBlobID(a.GetBlobId()) {
			continue
		}
		src := filepath.Join(f.inbox(), startDir, a.GetBlobId())
		dst := filepath.Join(f.inbox(), sessionDir(sessionID), a.GetBlobId())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if os.MkdirAll(filepath.Dir(dst), 0o700) == nil {
			os.Rename(src, dst)
		}
	}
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
	shared, _ := filepath.Glob(filepath.Join(f.shared(), id, "*"))
	for _, p := range append(m, shared...) {
		if b := filepath.Base(p); !strings.HasPrefix(b, partPrefix) && !strings.HasSuffix(b, ".tmp") {
			return p, b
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
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT && strings.Contains(it.Text, shareMark) {
			it.Attachments = append(it.Attachments, f.sharedIn(it.Text)...)
			continue
		}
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

// shareMark ends the line `bonfire share` prints for each file:
// "bonfire-share:<blob id>/<name>". In the agent's tool output it tells the
// daemon what was sent (docs/features.md §4.4).
const shareMark = "bonfire-share:"

var shareRef = regexp.MustCompile(shareMark + `([0-9a-f]{32})/(\S+)`)

// sharedIn finds the files `bonfire share` sent in a tool's output.
func (f *Files) sharedIn(text string) []*pb.Attachment {
	var out []*pb.Attachment
	for _, m := range shareRef.FindAllStringSubmatch(text, -1) {
		name := protocol.CleanFileName(m[2])
		a := &pb.Attachment{BlobId: m[1], Name: name, Mime: typeOf(name)}
		if st, err := os.Stat(filepath.Join(f.shared(), m[1], name)); err == nil {
			a.Size = uint64(st.Size())
		}
		out = append(out, a)
	}
	return out
}

// ShareFile puts a file where the hub can fetch it for a phone,
// <home>/shared/<blob id>/<name>, and describes it. Small files are
// copied; large ones are linked when they can be, as copying a video
// takes a while.
func ShareFile(home, path string) (*pb.Attachment, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	if st.Size() > maxShare {
		return nil, fmt.Errorf("%s is larger than %d MB", path, maxShare>>20)
	}
	id, err := hashFile(path)
	if err != nil {
		return nil, err
	}
	name := protocol.CleanFileName(filepath.Base(path))
	a := &pb.Attachment{BlobId: id, Name: name, Mime: typeOf(name), Size: uint64(st.Size())}
	if strings.HasPrefix(a.Mime, "image/") {
		if r, err := os.Open(path); err == nil {
			if c, _, err := image.DecodeConfig(r); err == nil {
				a.Width, a.Height = uint32(c.Width), uint32(c.Height)
			}
			r.Close()
		}
	}
	dst := filepath.Join(home, "shared", id, name)
	if have, err := os.Stat(dst); err == nil && have.Size() == st.Size() {
		os.Chtimes(dst, time.Now(), time.Now()) // shared again: keep it longer
		return a, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return nil, err
	}
	if st.Size() > maxShareCopy && os.Link(path, dst) == nil {
		return a, nil
	}
	return a, copyFile(path, dst)
}

func hashFile(path string) (string, error) {
	r, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}

func copyFile(src, dst string) error {
	r, err := os.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := dst + ".tmp"
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// ShareLine is what `bonfire share` prints for a file: for the agent, and
// with the mark the daemon looks for.
func ShareLine(a *pb.Attachment) string {
	return fmt.Sprintf("已发到手机上的对话里：%s（%s，%s）%s%s/%s", a.GetName(), a.GetMime(), humanSize(a.GetSize()), shareMark, a.GetBlobId(), a.GetName())
}

// fetchable tells the files an answer names that a phone may fetch:
// images, videos and PDFs (docs/features.md §4.4).
func fetchable(mime string) bool {
	return strings.HasPrefix(mime, "image/") || strings.HasPrefix(mime, "video/") || mime == "application/pdf"
}

// fileContains reports whether a file holds s, reading it in parts.
func fileContains(path, s string) (bool, error) {
	r, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer r.Close()
	want := []byte(s)
	br := bufio.NewReaderSize(r, 1<<20)
	buf := make([]byte, 0, 2<<20)
	chunk := make([]byte, 1<<20)
	for {
		n, err := br.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if bytes.Contains(buf, want) {
			return true, nil
		}
		if keep := len(want) - 1; len(buf) > keep {
			buf = append(buf[:0], buf[len(buf)-keep:]...)
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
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
	for _, root := range []string{f.inbox(), f.cache(), f.shared()} {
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
