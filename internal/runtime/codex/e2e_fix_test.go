package codex

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Found running the real Codex 0.172: account/rateLimits/updated carries one
// snapshot under rateLimits, not the rateLimitsByLimitId map of the read
// answer. It came out as a visible raw notice after every reply instead of
// the account's limits.
func TestE2ERateLimitsUpdatedIsQuota(t *testing.T) {
	r, tr := openFixture(t, "turn.jsonl")
	// The line as Codex 0.172 sent it (turn.jsonl records the same shape).
	tr.PushStdoutLine(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","limitName":null,"normalModelSlug":null,"primary":{"usedPercent":6,"windowDurationMins":10080,"resetsAt":1796167919},"secondary":{"usedPercent":40,"windowDurationMins":300,"resetsAt":1796100000},"credits":{"hasCredits":true,"unlimited":false,"balance":"1"},"individualLimit":null,"spendControlReached":null,"planType":"pro","rateLimitReachedType":null}},"emittedAtMs":1795791248981}`)
	var quotas []runtime.Quota
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && len(m.Quotas) > 0 {
			quotas = m.Quotas
			return true
		}
		return false
	})
	for _, ev := range evs {
		if raw, ok := ev.(runtime.RawEvent); ok && raw.RawType == "codex:account/rateLimits/updated" {
			t.Fatalf("rate limits came out raw: %+v", raw)
		}
	}
	if len(quotas) != 2 {
		t.Fatalf("quotas = %+v", quotas)
	}
	week, hours := quotas[0], quotas[1]
	if week.Agent != "codex" || week.Model != "" || week.Plan != "pro" || week.WindowMinutes != 10080 || week.UsedPercent != 6 || week.ResetsAt.Unix() != 1796167919 {
		t.Fatalf("primary = %+v", week)
	}
	if hours.Model != "" || hours.WindowMinutes != 300 || hours.UsedPercent != 40 {
		t.Fatalf("secondary = %+v", hours)
	}
}

func TestE2ERateLimitsMapStillRead(t *testing.T) {
	qs := quotaFrom([]byte(`{"rateLimits":{"planType":"plus"},"rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"usedPercent":77,"windowDurationMins":10080,"resetsAt":1795562145},"secondary":null}}}`))
	if len(qs) != 1 || qs[0].Model != "" || qs[0].Plan != "plus" || qs[0].UsedPercent != 77 {
		t.Fatalf("quotas = %+v", qs)
	}
}

// Review: the limit id "codex" is the account's limit, not one model's.
// Reporting it as Model "codex" showed the same limit twice next to the
// herdr transcript's (no model), since the hub keys quotas by window and
// model. A per-model limit keeps its name, and the map's secondary
// windows are reported like the single snapshot's.
func TestE2ERateLimitsAccountHasNoModel(t *testing.T) {
	qs := quotaFrom([]byte(`{"rateLimits":{"planType":"pro"},"rateLimitsByLimitId":{` +
		`"codex":{"limitId":"codex","limitName":null,"normalModelSlug":null,"primary":{"usedPercent":6,"windowDurationMins":10080,"resetsAt":1796167919},"secondary":{"usedPercent":40,"windowDurationMins":300,"resetsAt":1796100000}},` +
		`"codex_other":{"limitId":"codex_other","limitName":"Other Model","normalModelSlug":"other-model","primary":{"usedPercent":3,"windowDurationMins":300,"resetsAt":1796100000},"secondary":null}}}`))
	type key struct {
		model string
		mins  uint32
	}
	got := map[key]float64{}
	for _, q := range qs {
		got[key{q.Model, q.WindowMinutes}] = q.UsedPercent
	}
	want := map[key]float64{{"", 10080}: 6, {"", 300}: 40, {"Other Model", 300}: 3}
	if len(qs) != len(want) {
		t.Fatalf("quotas = %+v", qs)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Fatalf("quotas = %+v, want %v", qs, want)
		}
	}
	// Without a display name, the model's slug.
	qs = quotaFrom([]byte(`{"rateLimits":{"limitId":"codex_other","normalModelSlug":"other-model","primary":{"usedPercent":3,"windowDurationMins":300}}}`))
	if len(qs) != 1 || qs[0].Model != "other-model" {
		t.Fatalf("slug quotas = %+v", qs)
	}
}

// Found running the real Codex 0.172: every resume of a released session
// put a visible "thread/goal/cleared" notice in the conversation.
func TestE2EGoalClearedIsNoise(t *testing.T) {
	r, tr := openFixture(t, "turn.jsonl")
	tr.PushStdoutLine(`{"method":"thread/goal/cleared","params":{"threadId":"thr"}}`)
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		raw, ok := ev.(runtime.RawEvent)
		return ok && raw.RawType == "codex:thread/goal/cleared"
	})
	if raw := evs[len(evs)-1].(runtime.RawEvent); raw.Visible {
		t.Fatalf("goal cleared is visible: %+v", raw)
	}
}
