// Package agy integrates Antigravity CLI sessions running in herdr panes.
package agy

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

const Integration = "antigravity-cli"
const sessionSource = "herdr:antigravity_cli"

// Adapter reads local Antigravity CLI transcripts. BrainDir contains the
// conversation directories named by the herdr integration.
type Adapter struct {
	BrainDir string
}

var _ agent.Adapter = (*Adapter)(nil)

func BrainDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "brain"), nil
}

func (*Adapter) Kind() string { return "agy" }

func (*Adapter) DialogsWhileIdle() bool { return true }

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && id == u.String() && u != uuid.Nil
}

func isAgent(name string) bool {
	switch strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/"))) {
	case "agy", "agy.exe":
		return true
	}
	return false
}

func (a *Adapter) Identify(pane *herdr.Pane, info *herdr.ProcessInfo) (*agent.Identity, error) {
	if pane == nil || pane.Agent != a.Kind() || pane.PaneID == "" || info == nil || (info.PaneID != "" && info.PaneID != pane.PaneID) {
		return nil, errors.New("no agy pane or process information")
	}
	var proc herdr.Process
	for _, p := range info.Foreground {
		if p.PID <= 1 || !(isAgent(p.Name) || isAgent(p.Argv0) || len(p.Argv) > 0 && isAgent(p.Argv[0])) {
			continue
		}
		if proc.PID != 0 {
			return nil, errors.New("more than one foreground agy process")
		}
		proc = p
	}
	if proc.PID == 0 {
		return nil, errors.New("agy is not in the foreground")
	}
	id := &agent.Identity{PID: proc.PID, Cwd: proc.Cwd}
	if id.Cwd == "" {
		id.Cwd = pane.ForegroundCwd
	}
	if id.Cwd == "" {
		id.Cwd = pane.Cwd
	}
	report := pane.AgentSession
	if report == nil {
		id.SessionID, id.Provisional = "pane-"+pane.PaneID, true
		return id, nil
	}
	if report.Agent != a.Kind() || report.Kind != "id" || report.Source != sessionSource || !validID(report.Value) {
		return nil, errors.New("unexpected agy session report")
	}
	id.SessionID = report.Value
	file := filepath.Join(a.BrainDir, id.SessionID, ".system_generated", "logs", "transcript_full.jsonl")
	if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
		id.Transcript = file
	}
	return id, nil
}

func (*Adapter) OpenTranscript(path, history, cursor string) agent.Transcript {
	pairing := &toolPairing{}
	r := jsonl.Open(path, "agy", history, cursor, pairing.parseLine)
	r.MaxLineBytes = maxRecordBytes
	r.Branches = pairing
	return r
}

func (*Adapter) ReadItem(path, source string) (*pb.Item, error) {
	loc, callID, _ := strings.Cut(source, resultSourceSeparator)
	item, err := jsonl.ReadAtLimit(path, loc, maxRecordBytes, func(line []byte, off int64, meta *pb.SessionMeta) ([]*pb.Item, string) {
		return parseLine(line, off, meta, callID)
	})
	if err == nil {
		item.Source = source
	}
	return item, err
}

func (*Adapter) ParseScreen(ansi string) *screen.State { return ParseScreen(ansi) }
func (*Adapter) InterruptKeys() []string               { return []string{"esc"} }
func (*Adapter) ExitCommand() string                   { return "/exit" }

func (*Adapter) DecodeHook([]byte) (agent.Hook, error) {
	return nil, errors.New("agy uses herdr's session integration")
}

func (*Adapter) Launch(req agent.LaunchRequest) (*agent.LaunchSpec, error) {
	argv := slices.Clone(req.Launcher.Command)
	if len(argv) == 0 {
		argv = []string{"agy"}
	}
	argv = agent.DropFlags(argv, "--conversation", "--resume", "-r")
	argv = append(argv[:1], slices.DeleteFunc(argv[1:], func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return name == "--continue" || name == "-c"
	})...)
	if req.ResumeSessionID != "" {
		if !validID(req.ResumeSessionID) {
			return nil, errors.New("invalid agy conversation ID")
		}
		argv = append(argv, "--conversation", req.ResumeSessionID)
	}
	if req.Model != "" {
		if !modelID.MatchString(req.Model) {
			return nil, fmt.Errorf("invalid agy model %q", req.Model)
		}
		argv = append(agent.DropFlags(argv, "--model"), "--model="+req.Model)
	}
	if req.Effort != "" {
		switch req.Effort {
		case "low", "medium", "high", "xhigh", "max":
			argv = append(agent.DropFlags(argv, "--effort"), "--effort="+req.Effort)
		default:
			return nil, fmt.Errorf("unsupported agy effort %q", req.Effort)
		}
	}
	if req.PermissionMode != "" {
		switch req.PermissionMode {
		case "accept-edits", "auto", "plan":
			argv = append(agent.DropFlags(argv, "--mode"), "--mode="+req.PermissionMode)
		default:
			return nil, fmt.Errorf("unsupported agy launch mode %q", req.PermissionMode)
		}
	}
	return &agent.LaunchSpec{Argv: argv, Env: req.Launcher.Env, SessionID: req.ResumeSessionID}, nil
}
