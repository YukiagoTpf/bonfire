package claude

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// content builds the message content for one turn input: a plain string when there are
// no images (so slash commands still run), content blocks otherwise. Non-image files are
// named by path; the agent reads them itself.
func (r *runner) content(in runtime.TurnInput) (any, error) {
	text := in.Text
	var images []map[string]any
	var files []string
	for _, a := range in.Attachments {
		if isImageMime(a.Mime) && a.BlobID != "" {
			mime, data, err := r.host.ReadBlob(r.Ref().SessionID(), a.BlobID)
			if err != nil {
				return nil, fmt.Errorf("claude: attachment %s: %w", a.Name, runtime.ErrInvalidAttachment)
			}
			mime = firstNonEmpty(a.Mime, mime)
			images = append(images, map[string]any{
				"type":   "image",
				"source": map[string]any{"type": "base64", "media_type": mime, "data": base64.StdEncoding.EncodeToString(data)},
			})
			continue
		}
		if a.Path == "" {
			return nil, fmt.Errorf("claude: attachment %s has no path: %w", a.Name, runtime.ErrInvalidAttachment)
		}
		files = append(files, a.Path)
	}
	if len(files) > 0 {
		var sb strings.Builder
		sb.WriteString(text)
		if text != "" {
			sb.WriteString("\n\n")
		}
		sb.WriteString("Attached files:")
		for _, f := range files {
			sb.WriteString("\n- " + f)
		}
		text = sb.String()
	}
	if len(images) == 0 {
		return text, nil
	}
	blocks := make([]any, 0, len(images)+1)
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, im := range images {
		blocks = append(blocks, im)
	}
	return blocks, nil
}

func isImageMime(m string) bool {
	switch m {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

func (r *runner) transcript() (string, error) {
	return findTranscript(r.host, r.launcher, r.Ref().NativeID)
}

// Rewind cuts the conversation before the target turn. Claude cannot drop turns in a
// running process: the conversation continues under a new id (--resume-session-at
// with --fork-session), which RewindResult.NewRef names and which exists once
// RuntimeEnv opens it. RestoreCode rewinds files in-process first (rewind_files).
func (r *runner) Rewind(ctx context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	caps := r.Caps()
	if !caps.RewindConversation || (req.RestoreCode && !caps.RewindFiles) {
		return nil, runtime.ErrUnsupported
	}
	r.mu.Lock()
	busy := r.busyLocked()
	r.mu.Unlock()
	if busy {
		return nil, runtime.ErrTurnBusy
	}
	path, err := r.transcript()
	if err != nil {
		return nil, err
	}
	userUUID, err := resolveTurn(path, req.Target)
	if err != nil {
		return nil, err
	}
	res := &runtime.RewindResult{}
	if req.RestoreCode {
		raw, err := r.control(ctx, map[string]any{"subtype": "rewind_files", "user_message_id": userUUID, "dry_run": req.DryRun})
		if err != nil {
			return nil, err
		}
		var fr struct {
			CanRewind    bool     `json:"canRewind"`
			Error        string   `json:"error"`
			FilesChanged []string `json:"filesChanged"`
			Insertions   uint32   `json:"insertions"`
			Deletions    uint32   `json:"deletions"`
		}
		_ = json.Unmarshal(raw, &fr)
		if !fr.CanRewind {
			return nil, fmt.Errorf("claude: files cannot be rewound to that message: %s", firstNonEmpty(fr.Error, "no checkpoint"))
		}
		res.FilesChanged, res.Insertions, res.Deletions = fr.FilesChanged, fr.Insertions, fr.Deletions
		res.CodeRestored = !req.DryRun
	}
	if req.DryRun {
		return res, nil
	}
	resumeAt, empty, err := cutPoint(path, runtime.TurnRef{Anchor: userUUID})
	if err != nil {
		return nil, err
	}
	newID := r.ad.newID()
	rec := forkRecord{Source: r.Ref().NativeID, ResumeAt: resumeAt, Empty: empty}
	if err := r.ad.writeFork(r.host, newID, rec); err != nil {
		return nil, err
	}
	res.NewRef = &runtime.SessionRef{Agent: runtime.KindClaude, NativeID: newID}
	return res, nil
}

// Fork hands out the id of a branch of this conversation (through the end of turn at,
// or the latest point). Like Rewind, the branch is created when RuntimeEnv opens it.
func (r *runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	caps := r.Caps()
	fromTurn := at.TurnID != "" || at.Anchor != "" || at.Prompt != ""
	if (fromTurn && !caps.ForkFromTurn) || (!fromTurn && !caps.Fork) {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	rec := forkRecord{Source: r.Ref().NativeID}
	if fromTurn {
		path, err := r.transcript()
		if err != nil {
			return runtime.SessionRef{}, err
		}
		end, err := turnEnd(path, at)
		if err != nil {
			return runtime.SessionRef{}, err
		}
		rec.ResumeAt = end
	}
	newID := r.ad.newID()
	if err := r.ad.writeFork(r.host, newID, rec); err != nil {
		return runtime.SessionRef{}, err
	}
	return runtime.SessionRef{Agent: runtime.KindClaude, NativeID: newID}, nil
}
