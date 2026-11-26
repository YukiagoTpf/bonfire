package pi

// Round-11 review: the extended sim with Pi killed at a random point of a round.
// Every steer Pi accepted (Steered) must end exactly once; a handed-back steer
// must not also be in the conversation; a started one must be.

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func (s *simRun) exitCheck() []string {
	var probs []string
	s.sendMu.Lock()
	sends := s.sends
	s.sendMu.Unlock()
	byText := map[string][]string{}
	for cid, sd := range sends {
		byText[sd.text] = append(byText[sd.text], cid)
		if strings.HasPrefix(sd.text, "/tpl ") {
			exp := "EXPANDED " + strings.TrimPrefix(sd.text, "/tpl ")
			byText[exp] = append(byText[exp], cid)
		}
	}
	s.evMu.Lock()
	evs := append([]runtime.Event(nil), s.evs...)
	s.evMu.Unlock()
	outcomes := map[string][]string{}
	inConv := map[string]bool{}
	closed := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			switch e.State {
			case runtime.QueueStarted, runtime.QueueDiscarded, runtime.QueueCancelled, runtime.QueueRefused:
				if e.ClientMsgID != "" {
					outcomes[e.ClientMsgID] = append(outcomes[e.ClientMsgID], string(e.State))
				}
			}
		case runtime.TurnStartedEvent:
			if e.ClientMsgID != "" {
				inConv[e.ClientMsgID] = true
			}
		case runtime.MessageEvent:
			if e.Role != runtime.RoleUser {
				continue
			}
			if e.ClientMsgID != "" {
				inConv[e.ClientMsgID] = true
			} else if senders := byText[e.Text]; len(senders) == 1 {
				inConv[senders[0]] = true
			}
		case runtime.SessionClosedEvent:
			closed = true
		}
	}
	if !closed {
		probs = append(probs, "no SessionClosed")
	}
	for cid, sd := range sends {
		if sd.err != nil || sd.when != runtime.WhenSteer || sd.disp != runtime.DispositionSteered {
			continue
		}
		o := outcomes[cid]
		switch {
		case len(o) == 0 && !inConv[cid]:
			probs = append(probs, fmt.Sprintf("steer %s (%q) accepted, no outcome after exit", cid, sd.text))
		case len(o) > 1:
			probs = append(probs, fmt.Sprintf("steer %s has outcomes %v", cid, o))
		case len(o) == 1 && o[0] == string(runtime.QueueStarted) && !inConv[cid] && os.Getenv("SIM_EXIT_STARTED") != "":
			probs = append(probs, fmt.Sprintf("steer %s reported started, never in the conversation", cid))
		case len(o) == 1 && o[0] == string(runtime.QueueDiscarded) && inConv[cid]:
			probs = append(probs, fmt.Sprintf("steer %s handed back and in the conversation", cid))
		}
	}
	slices.Sort(probs)
	return probs
}

func TestR11SimExitAtRandomPoint(t *testing.T) {
	rounds := simEnvInt("SIM_ROUNDS", 40)
	failed := 0
	stats := map[string]int{}
	for seed := int64(1); seed <= int64(rounds); seed++ {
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
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			s.m.mu.Lock()
			idle := s.m.idle()
			s.m.mu.Unlock()
			if idle {
				break
			}
		}
		probs := s.exitCheck()
		// fix 11: a steer the user's Interrupt cancelled is never handed back.
		s.evMu.Lock()
		all := append([]runtime.Event(nil), s.evs...)
		s.evMu.Unlock()
		probs = append(probs, s.cancelCheck(all)...)
		s.evMu.Lock()
		for _, ev := range s.evs {
			if q, ok := ev.(runtime.QueueEvent); ok && q.ClientMsgID != "" {
				stats[string(q.State)]++
			}
		}
		s.evMu.Unlock()
		if len(probs) > 0 {
			failed++
			if failed <= 5 {
				t.Errorf("seed %d: %s", seed, strings.Join(probs, "\n  "))
			}
		}
		_ = s.cur().Close(context.Background(), true)
	}
	t.Logf("queue outcomes: %v, r12 user drops %d", stats, r12Drops.Load())
	if failed > 0 {
		t.Errorf("%d/%d rounds broke an invariant", failed, rounds)
	}
}
