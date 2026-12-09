package daemon

import (
	"crypto/sha256"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/screen"
)

type screenWarning struct {
	pane string
	rows [sha256.Size]byte
}

func (a *Actions) terminalInteractionPending(sid, status string) bool {
	if status == "" {
		status = a.env.statusOfSession(sid)
	}
	return status == herdr.StatusBlocked || a.pendingCard != nil && a.pendingCard(sid)
}

func (a *Actions) unrecognizedScreen(pane, agent, ansi string) error {
	rows := screenLogRows(ansi)
	key := screenWarning{pane: pane, rows: sha256.Sum256([]byte(strings.Join(rows, "\n")))}
	if a.rememberScreenWarning(key) {
		a.log.Warn("terminal screen unrecognized", "agent", agent, "pane", pane, "rows", rows)
	}
	return &protocol.Error{Msg: &pb.Error{
		Code: protocol.CodeRefused, Message: "the prompt box is not on screen",
		Detail: &pb.Error_Refusal{Refusal: &pb.SendRefusal{
			Refusal: pb.Refusal_REFUSAL_DIALOG_OPEN, Delivery: pb.Delivery_DELIVERY_NONE, ScreenUnrecognized: true,
		}},
	}}
}

func (a *Actions) rememberScreenWarning(key screenWarning) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if at, ok := a.screenWarnings[key]; ok && now.Sub(at) < time.Minute {
		return false
	}
	for k, at := range a.screenWarnings {
		if now.Sub(at) >= time.Minute {
			delete(a.screenWarnings, k)
		}
	}
	// A stream of changing screens cannot grow the log or the cache without bound.
	if len(a.screenWarnings) >= 1024 {
		return false
	}
	if a.screenWarnings == nil {
		a.screenWarnings = make(map[screenWarning]time.Time)
	}
	a.screenWarnings[key] = now
	return true
}

func screenLogRows(ansi string) []string {
	const maxRows, maxRunes = 8, 160
	rows := make([]string, 0, maxRows)
	for ansi != "" && len(rows) < maxRows {
		i := strings.LastIndexByte(ansi, '\n')
		row := strings.TrimRightFunc(screen.Parse(ansi[i+1:])[0].Text(), unicode.IsSpace)
		ansi = ansi[:max(0, i)]
		row = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\t' {
				return -1
			}
			return r
		}, row)
		if strings.TrimSpace(row) == "" {
			continue
		}
		n := 0
		for end := range row {
			if n == maxRunes {
				row = row[:end]
				break
			}
			n++
		}
		rows = append(rows, row)
	}
	slices.Reverse(rows)
	return rows
}
