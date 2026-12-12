package daemon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestFilesInbox(t *testing.T) {
	f := NewFiles(t.TempDir())
	data := []byte("%PDF-1.7 hello")
	file := &pb.Attachment{BlobId: agent.BlobID(data), Name: "../report 1.pdf", Mime: "application/pdf", Size: uint64(len(data))}
	put := func(off int, part []byte, last bool) bool {
		t.Helper()
		have, err := f.Put(&pb.PutFile{Session: s1, File: file, Offset: uint64(off), Data: part, Last: last})
		if err != nil {
			t.Fatal(err)
		}
		return have
	}
	if put(0, data[:5], false) {
		t.Fatal("not whole yet")
	}
	if _, err := f.Put(&pb.PutFile{Session: s1, File: file, Offset: 3, Data: data[3:], Last: true}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("a part out of order: %v", err)
	}
	if !put(5, data[5:], true) {
		t.Fatal("whole")
	}
	p, err := f.Inbox("claude:s1", file)
	want := filepath.Join(f.home, "inbox", "claude-s1", file.BlobId, "report_1.pdf")
	if err != nil || p != want {
		t.Fatalf("inbox path %q, %v; want %q", p, err, want)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, data) {
		t.Fatalf("content %q", got)
	}
	if !put(0, data[:5], false) {
		t.Fatal("sent again: the machine has it")
	}

	part, err := f.Read(&pb.ReadBlob{BlobId: file.BlobId, Offset: 9, Limit: 100})
	if err != nil || string(part.Data) != "hello" || part.Size != uint64(len(data)) || part.Mime != "application/pdf" || part.Name != "report_1.pdf" {
		t.Fatalf("read: %v %v", part, err)
	}
	if _, err := f.Read(&pb.ReadBlob{BlobId: agent.BlobID([]byte("x"))}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("unknown: %v", err)
	}

	f.now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	f.sweep()
	if _, err := f.Inbox("claude:s1", file); err == nil {
		t.Fatal("a week later the inbox is empty")
	}
	if _, err := os.Stat(filepath.Join(f.home, "inbox", "claude-s1")); !os.IsNotExist(err) {
		t.Fatalf("empty folders go too: %v", err)
	}
}

func TestFilesKeepTranscriptImages(t *testing.T) {
	f := NewFiles(t.TempDir())
	png := []byte("\x89PNG fake")
	id := agent.BlobID(png)
	f.Keep(map[string]agent.Blob{id: {Mime: "image/png", Data: png}})
	part, err := f.Read(&pb.ReadBlob{BlobId: id})
	if err != nil || !bytes.Equal(part.Data, png) || part.Mime != "image/png" || part.Name != "image.png" {
		t.Fatalf("read: %v %v", part, err)
	}
}

func TestFilesNote(t *testing.T) {
	f := NewFiles(t.TempDir())
	root := filepath.Join(f.home, "inbox")
	id1, id2 := agent.BlobID([]byte("a")), agent.BlobID([]byte("b"))
	files := []sentFile{
		{path: filepath.Join(root, "claude-s1", id1, "log.txt"), a: &pb.Attachment{BlobId: id1, Mime: "text/plain", Size: 2048}},
		{path: filepath.Join(root, "claude-s1", id2, "clip.mp4"), a: &pb.Attachment{BlobId: id2, Mime: "video/mp4", Size: 3 << 20}},
	}
	text := "看看这两个" + note(files)
	want := "看看这两个\n\n附件：\n- " + files[0].path + "（text/plain，2 KB）\n- " + files[1].path + "（video/mp4，3.0 MB）"
	if text != want {
		t.Fatalf("note:\n%s", text)
	}
	items := []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text}}
	f.Annotate(items)
	if it := items[0]; it.Text != "看看这两个" || len(it.Attachments) != 2 || it.Attachments[0].Name != "log.txt" ||
		it.Attachments[1].BlobId != id2 || it.Attachments[1].Mime != "video/mp4" {
		t.Fatalf("annotated: %q %v", it.Text, it.Attachments)
	}
	// A path outside the inbox is the user's own text.
	plain := []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "附件：\n- /etc/hosts（text/plain，1 KB）"}}
	f.Annotate(plain)
	if len(plain[0].Attachments) != 0 {
		t.Fatalf("not ours: %v", plain[0].Attachments)
	}
}

func TestSendMessageWithAttachments(t *testing.T) {
	r := newActionRig(t)
	r.env.files = NewFiles(t.TempDir())
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	put := func(name, mime string, data []byte) *pb.Attachment {
		a := &pb.Attachment{BlobId: agent.BlobID(data), Name: name, Mime: mime, Size: uint64(len(data))}
		if _, err := r.env.files.Put(&pb.PutFile{Session: s1, File: a, Data: data, Last: true}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	img := put("shot.png", "image/png", []byte("png"))
	pdf := put("spec.pdf", "application/pdf", []byte("pdf"))
	imgPath, _ := r.env.files.Inbox("claude:s1", img)
	pdfPath, _ := r.env.files.Inbox("claude:s1", pdf)

	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "看图", Attachments: []*pb.Attachment{img, pdf}}); err != nil {
		t.Fatal(err)
	}
	log := r.host.sentLog()
	if countPrefix(log, "input w1:p1 "+imgPath) != 1 {
		t.Fatalf("Claude gets the image path pasted on its own: %q", log)
	}
	last := log[len(log)-1]
	if !strings.HasPrefix(last, "prompt w1:p1 看图\n\n附件：\n- "+pdfPath+"（application/pdf") || strings.Contains(last, imgPath) {
		t.Fatalf("the note names the PDF, not the pasted image: %q", last)
	}

	// Only an image: paste it and press Enter.
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Attachments: []*pb.Attachment{img}}); err != nil {
		t.Fatal(err)
	}
	if log := r.host.sentLog(); log[len(log)-1] != "keys w1:p1 enter" {
		t.Fatalf("image only: %q", log[len(log)-2:])
	}

	gone := &pb.Attachment{BlobId: agent.BlobID([]byte("gone")), Name: "gone.png", Mime: "image/png"}
	n := len(r.host.sentLog())
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "x", Attachments: []*pb.Attachment{gone}}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("a file not on the machine: %v", err)
	}
	if len(r.host.sentLog()) != n {
		t.Fatal("nothing is typed when a file is missing")
	}
}

// Files for the first message come before the session has an inbox: they
// wait in the start folder and move into the session's when it is ready.
func TestFirstPromptWithAttachments(t *testing.T) {
	r := newActionRig(t)
	r.env.files = NewFiles(t.TempDir())
	if !r.act.ListLaunchers().GetTakesFiles() {
		t.Fatal("a machine with an inbox takes files with the first message")
	}
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	data := []byte("pdf")
	pdf := &pb.Attachment{BlobId: agent.BlobID(data), Name: "spec.pdf", Mime: "application/pdf", Size: uint64(len(data))}
	if _, err := r.env.files.Put(&pb.PutFile{Session: &pb.SessionRef{EnvId: "native"}, File: pdf, Data: data, Last: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.env.files.home, "inbox", startDir, pdf.BlobId, "spec.pdf")); err != nil {
		t.Fatalf("waits in the start folder: %v", err)
	}
	r.act.firstPrompt(r.ctx, "claude:s1", "w1:p1", nil, "看这个", []*pb.Attachment{pdf})
	p, err := r.env.files.Inbox("claude:s1", pdf)
	if err != nil {
		t.Fatalf("moved into the session's inbox: %v", err)
	}
	log := r.host.sentLog()
	if last := log[len(log)-1]; !strings.HasPrefix(last, "prompt w1:p1 看这个\n\n附件：\n- "+p+"（application/pdf") {
		t.Fatalf("typed %q", log)
	}

	if _, err := r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", Launcher: "claude",
		Attachments: []*pb.Attachment{{BlobId: "../../etc"}}}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("a bad file id: %v", err)
	}
}

func TestShareFile(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(t.TempDir(), "report final.pdf")
	os.WriteFile(src, []byte("%PDF report"), 0o600)
	a, err := ShareFile(home, src)
	if err != nil || a.BlobId != agent.BlobID([]byte("%PDF report")) || a.Name != "report_final.pdf" || a.Mime != "application/pdf" || a.Size != 11 {
		t.Fatalf("share: %v %v", a, err)
	}
	line := ShareLine(a)
	if line != "已添加到会话附件：report_final.pdf（application/pdf，11 B）bonfire-share:"+a.BlobId+"/report_final.pdf" {
		t.Fatalf("line %q", line)
	}
	// The line, in the agent's tool output, puts the file in the conversation.
	f := NewFiles(home)
	items := []*pb.Item{{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Text: "$ bonfire share out/report.pdf\n" + line + "\n"}}
	f.Annotate(items)
	if got := items[0].Attachments; len(got) != 1 || got[0].BlobId != a.BlobId || got[0].Size != 11 || got[0].Name != "report_final.pdf" {
		t.Fatalf("annotated: %v", got)
	}
	part, err := f.Read(&pb.ReadBlob{BlobId: a.BlobId})
	if err != nil || string(part.Data) != "%PDF report" || part.Name != "report_final.pdf" {
		t.Fatalf("read: %v %v", part, err)
	}
	if _, err := ShareFile(home, t.TempDir()); err == nil {
		t.Fatal("a folder is not a file")
	}
}

func TestFetchFile(t *testing.T) {
	r := newActionRig(t)
	r.env.files = NewFiles(t.TempDir())
	_, _, ident, _ := r.env.lookup("claude:s1")
	dir := t.TempDir()
	shot := filepath.Join(dir, "shot.png")
	os.WriteFile(shot, []byte("png"), 0o600)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("txt"), 0o600)
	// The answer names the screenshot.
	tr, _ := os.OpenFile(ident.Transcript, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintf(tr, `{"type":"assistant","message":{"content":[{"type":"text","text":"截图在 %s，笔记在 %s/notes.txt"}]}}`+"\n", shot, dir)
	tr.Close()

	a, err := r.act.FetchFile(&pb.FetchFile{Session: s1, Path: shot})
	if err != nil || a.BlobId != agent.BlobID([]byte("png")) || a.Mime != "image/png" {
		t.Fatalf("fetch: %v %v", a, err)
	}
	if _, err := r.env.files.Read(&pb.ReadBlob{BlobId: a.BlobId}); err != nil {
		t.Fatalf("the hub can read it now: %v", err)
	}
	other := filepath.Join(dir, "other.png")
	os.WriteFile(other, []byte("png2"), 0o600)
	if _, err := r.act.FetchFile(&pb.FetchFile{Session: s1, Path: other}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("a file the conversation does not name: %v", err)
	}
	if _, err := r.act.FetchFile(&pb.FetchFile{Session: s1, Path: dir + "/notes.txt"}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("not an image, video or PDF: %v", err)
	}
}
