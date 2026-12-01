package claude

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestOpenReportsAppliedEffort(t *testing.T) {
	for _, tc := range []struct {
		name, launchEffort, settings, want string
	}{
		{"default", "", `{"applied":{"effort":"medium"}}`, "medium"},
		{"configured", "", `{"effective":{"effortLevel":"low"},"applied":{"effort":"high"}}`, "high"},
		{"launch flag", "low", `{"applied":{"effort":"low"}}`, "low"},
		{"launch fallback", "low", `{}`, "low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := manualScenario(map[string]func(map[string]any) []string{
				"get_settings": success(tc.settings),
			}).Transport
			req := defaultReq()
			req.Options.Effort = tc.launchEffort
			_, _, r := openOn(t, tr, req)
			evs := until[runtime.SessionMetaEvent](t, ctx5(t), r, nil)
			meta := find[runtime.SessionMetaEvent](evs)[0]
			if meta.Effort != tc.want || len(meta.Efforts) == 0 {
				t.Fatalf("startup meta: effort = %q, choices = %q, want effort %q with choices", meta.Effort, meta.Efforts, tc.want)
			}
			if got := r.State().Options.Effort; got != tc.want {
				t.Fatalf("checkpoint effort = %q, want %q", got, tc.want)
			}
		})
	}
}
