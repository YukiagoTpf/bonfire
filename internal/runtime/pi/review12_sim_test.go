package pi

// Round-12 review: trace one exit-sim round that hits SIM_TRACE.

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func r12ExitRound(t *testing.T, seed int64) (*simRun, []string) {
	s := newSimRun(t, seed)
	rng := rand.New(rand.NewSource(seed * 7919))
	killAt := time.Duration(rng.Intn(simEnvInt("SIM_KILL_US", 12000))) * time.Microsecond
	restartAt := time.Duration(rng.Intn(simEnvInt("SIM_KILL_US", 12000))) * time.Microsecond
	doRestart := os.Getenv("SIM_EXIT_RESTART") != "" && rng.Intn(2) == 0
	kill := make(chan struct{})
	go func() {
		defer close(kill)
		time.Sleep(killAt)
		s.m.mu.Lock()
		s.m.tr.PushExit(137, "killed")
		s.m.mu.Unlock()
	}()
	restarted := make(chan struct{})
	go func() {
		defer close(restarted)
		if doRestart {
			time.Sleep(restartAt)
			s.restart()
		}
	}()
	s.drive(simEnvInt("SIM_OPS", 10), 0)
	<-kill
	<-restarted
	s.curMu.Lock()
	done := s.done
	s.curMu.Unlock()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Errorf("seed %d: events never closed after the exit", seed)
	}
	probs := s.exitCheck()
	s.evMu.Lock()
	all := append([]runtime.Event(nil), s.evs...)
	s.evMu.Unlock()
	probs = append(probs, s.cancelCheck(all)...)
	return s, probs
}

func TestR12ExitTrace(t *testing.T) {
	want := os.Getenv("SIM_TRACE")
	if want == "" {
		t.Skip("set SIM_TRACE")
	}
	for seed := int64(1); seed <= int64(simEnvInt("SIM_ROUNDS", 2000)); seed++ {
		s, probs := r12ExitRound(t, seed)
		hit := ""
		for _, p := range probs {
			if strings.Contains(p, want) {
				hit = p
			}
		}
		if hit == "" {
			_ = s.cur().Close(context.Background(), true)
			continue
		}
		t.Logf("seed %d swaps %d intrStart %d intrSeq %d: %s", seed, s.swaps, s.intrStart, s.intrSeq, hit)
		for _, c := range s.cancels {
			t.Logf("cancel eligible %v at seq %d", c.cids, c.seq)
		}
		s.evMu.Lock()
		for i, ev := range s.evs {
			switch e := ev.(type) {
			case runtime.QueueEvent:
				t.Logf("%3d ev seq %d queue %s %s %q", i, e.Seq, e.State, e.ClientMsgID, e.Text)
			case runtime.CheckpointEvent:
				var st adapterState
				_ = json.Unmarshal(e.State.AdapterState, &st)
				ids := func(items []queuedItem) string {
					var o []string
					for _, it := range items {
						o = append(o, fmt.Sprintf("%s/%s/b%v/h%v", it.ID, it.ClientMsgID, it.Bound, it.Handed))
					}
					return strings.Join(o, ",")
				}
				t.Logf("%3d cp seq %d last %d q[%s] limbo[%s] clears %v settle %v uc %v", i, st.EventSeq, e.State.LastSeq, ids(st.Queue), ids(st.Limbo), st.ClearCmds, st.SettleClears, st.UserCancelledIDs)
			case runtime.TurnStartedEvent:
				t.Logf("%3d ev seq %d turn start %s %s", i, e.Seq, e.TurnID, e.ClientMsgID)
			case runtime.TurnEndedEvent:
				t.Logf("%3d ev seq %d turn end %s %s", i, e.Seq, e.TurnID, e.Status)
			case runtime.MessageEvent:
				if e.Role == runtime.RoleUser {
					t.Logf("%3d ev seq %d user %s %q interj=%v", i, e.Seq, e.ClientMsgID, e.Text, e.Interjection)
				}
			case runtime.SessionClosedEvent:
				t.Logf("%3d ev seq %d closed", i, e.Seq)
			}
		}
		s.evMu.Unlock()
		for _, w := range s.tr.WriteLines() {
			t.Logf("write %s", w)
		}
		t.FailNow()
	}
	t.Logf("no round hit %q", want)
}
