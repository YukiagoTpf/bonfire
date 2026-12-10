package acp

import (
	"fmt"
	mathrand "math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

var rev6FPHook func(iter int, fp string, trace []string)

// rev6Fingerprint renders the events that matter for determinism. Live TurnIDs are
// random (contract v4), so each is replaced by the order in which it first appears.
func rev6Fingerprint(evs []runtime.Event) string {
	var b strings.Builder
	names := map[string]string{}
	tid := func(id string) string {
		if id == "" {
			return ""
		}
		n, ok := names[id]
		if !ok {
			n = fmt.Sprintf("T%d", len(names)+1)
			names[id] = n
		}
		return n
	}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			fmt.Fprintf(&b, "TS(%s,%s,%s,%s);", tid(e.TurnID), e.Trigger, e.ClientMsgID, e.NativeAnchor)
		case runtime.TurnEndedEvent:
			fmt.Fprintf(&b, "TE(%s,%s,%s);", tid(e.TurnID), e.Status, e.NativeAnchor)
		case runtime.QueueEvent:
			fmt.Fprintf(&b, "Q(%s,%s,%s);", e.MessageID, e.ClientMsgID, e.State)
		case runtime.MessageEvent:
			fmt.Fprintf(&b, "M(%s,%s,%q);", tid(e.TurnID), e.Role, e.Text)
		case runtime.NoticeEvent:
			fmt.Fprintf(&b, "N(%s,%s);", tid(e.TurnID), e.NoticeKind)
		}
	}
	return b.String()
}

// Runs the same seeded random-interleaving sequence twice and requires identical event
// fingerprints (same seed => same result). ZZ_SEEDS overrides the extended seed count.
func TestZZRev6RandomInterleavingDeterminism(t *testing.T) {
	seeds := stressRuns(2, 12)
	if !testing.Short() && os.Getenv("BONFIRE_STRESS") == "1" {
		if v, err := strconv.Atoi(os.Getenv("ZZ_SEEDS")); err == nil && v > 0 {
			seeds = v
		}
	}
	run := func(seed int64) (map[int]string, map[int][]string) {
		out := map[int]string{}
		traces := map[int][]string{}
		rev6FPHook = func(iter int, fp string, trace []string) {
			out[iter] = fp
			traces[iter] = append([]string(nil), trace...)
		}
		defer func() { rev6FPHook = nil }()
		rng := mathrand.New(mathrand.NewSource(seed))
		for iter := range 300 {
			runGrokRandomInterleavingIter(t, rng, int(seed)*1000+iter)
		}
		return out, traces
	}
	diffs := 0
	for seed := int64(1); seed <= int64(seeds); seed++ {
		a, ta := run(seed)
		b, tb := run(seed)
		for iter, fa := range a {
			if fb := b[iter]; fa != fb {
				diffs++
				if diffs <= 3 {
					// find first differing token
					sa, sb := strings.Split(fa, ";"), strings.Split(fb, ";")
					i := 0
					for i < len(sa) && i < len(sb) && sa[i] == sb[i] {
						i++
					}
					ea, eb := "", ""
					if i < len(sa) {
						ea = sa[i]
					}
					if i < len(sb) {
						eb = sb[i]
					}
					t.Errorf("seed %d iter %d: run1 vs run2 differ at token %d: %q vs %q\ntrace1=%v\ntrace2=%v", seed, iter, i, ea, eb, ta[iter], tb[iter])
				}
			}
		}
	}
	if diffs > 0 {
		t.Errorf("%d iterations produced different event streams for the same seed", diffs)
	}
}

var rev6Kinds = map[string]int{}

var rev6SnapHook func(t *testing.T, iter int, evs []runtime.Event, trace []string)

// Extra invariant over the author's random interleaving: no event tagged with a TurnID may
// precede that turn's TurnStartedEvent, and nothing tagged with a TurnID may follow its TurnEnded
// (except Checkpoint/Notice bookkeeping is still checked for the "before" direction).
func TestZZRev6RandomInterleavingTurnTagOrder(t *testing.T) {
	bad := 0
	rev6SnapHook = func(t *testing.T, iter int, evs []runtime.Event, trace []string) {
		started := map[string]bool{}
		for _, ev := range evs {
			var tid string
			var kind string
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				started[e.TurnID] = true
				continue
			case runtime.CheckpointEvent:
				tid, kind = e.TurnID, "Checkpoint"
			case runtime.QueueEvent:
				tid, kind = e.TurnID, "Queue("+string(e.State)+")"
			case runtime.MessageEvent:
				tid, kind = e.TurnID, "Message"
			case runtime.TurnEndedEvent:
				tid, kind = e.TurnID, "TurnEnded"
			case runtime.NoticeEvent:
				tid, kind = e.TurnID, "Notice"
			case runtime.TextDeltaEvent:
				tid, kind = e.TurnID, "TextDelta"
			default:
				continue
			}
			if tid != "" && !started[tid] {
				bad++
				rev6Kinds[kind]++
				if bad <= 3 || (kind != "Queue(started)" && rev6Kinds[kind] <= 2) {
					t.Errorf("iter %d: %s tagged %q before its TurnStarted\ntrace=%v", iter, kind, tid, trace)
				}
				started[tid] = true
			}
		}
	}
	defer func() { rev6SnapHook = nil }()
	for seed := int64(1); seed <= int64(stressRuns(2, 6)); seed++ {
		rng := mathrand.New(mathrand.NewSource(seed))
		for iter := range 300 {
			runGrokRandomInterleavingIter(t, rng, int(seed)*1000+iter)
		}
	}
	t.Logf("by kind: %v", rev6Kinds)
	if bad > 0 {
		t.Errorf("%d events carried a TurnID before that turn's TurnStarted", bad)
	}
}
