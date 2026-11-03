package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// A gateway in front of Claude Code (ANTHROPIC_BASE_URL) may hold several
// accounts behind one key, and tell their limits at GET /me/usage; with
// the header X-Claude-Code-Session-Id it also marks the account a session
// is on (docs/protocol.md §5.1). A gateway without it answers 404: nothing
// to tell.

var gatewayClient = &http.Client{Timeout: 10 * time.Second}

// Accounts asks Claude's gateway, if there is one, for the accounts behind
// its key, and which of them each of sessions (Bonfire's ids) is on.
func (a *Adapter) Accounts(ctx context.Context, sessions []string) (*pb.AgentUsage, map[string]string, error) {
	base, token := gateway(a.ConfigDir)
	if base == "" || token == "" {
		return nil, nil, nil
	}
	u, err := fetchUsage(ctx, base, token, "")
	if err != nil || u == nil {
		return nil, nil, err
	}
	on := map[string]string{}
	for _, sid := range sessions {
		su, err := fetchUsage(ctx, base, token, strings.TrimPrefix(sid, "claude:"))
		if err != nil || su == nil {
			continue
		}
		for _, acc := range su.Accounts {
			if acc.Current {
				on[sid] = acc.ID
			}
		}
	}
	return u.proto(), on, nil
}

// gateway reads where Claude sends its requests, and with what key: from
// the user's settings, else from the environment.
func gateway(configDir string) (base, token string) {
	var s struct {
		Env map[string]string `json:"env"`
	}
	if b, err := os.ReadFile(filepath.Join(configDir, "settings.json")); err == nil {
		json.Unmarshal(b, &s)
	}
	get := func(k string) string {
		if v := s.Env[k]; v != "" {
			return v
		}
		return os.Getenv(k)
	}
	base = get("ANTHROPIC_BASE_URL")
	token = get("ANTHROPIC_AUTH_TOKEN")
	if token == "" {
		token = get("ANTHROPIC_API_KEY")
	}
	return strings.TrimRight(base, "/"), token
}

type usageResponse struct {
	GeneratedAt string `json:"generated_at"`
	Today       struct {
		Cost float64 `json:"cost_usd"`
	} `json:"today"`
	Week struct {
		Cost float64 `json:"cost_usd"`
	} `json:"week"`
	Accounts []struct {
		ID          string `json:"account_id"`
		Provider    string `json:"provider"`
		Plan        string `json:"plan"`
		State       string `json:"state"`
		Reason      string `json:"unavailable_reason"`
		AvailableAt string `json:"available_at"`
		Current     bool   `json:"current"`
		Windows     []struct {
			Kind      string   `json:"kind"`
			Scope     string   `json:"scope"`
			Model     string   `json:"scoped_model"`
			UsedRatio *float64 `json:"used_ratio"`
			ResetsAt  string   `json:"resets_at"`
			CheckedAt string   `json:"checked_at"`
		} `json:"windows"`
	} `json:"accounts"`
}

// fetchUsage asks the gateway; nil if it does not answer this question.
func fetchUsage(ctx context.Context, base, token, session string) (*usageResponse, error) {
	u := base + "/me/usage"
	if tz := localZone(); tz != "" {
		u += "?timezone=" + url.QueryEscape(tz)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if session != "" {
		req.Header.Set("X-Claude-Code-Session-Id", session)
	}
	resp, err := gatewayClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("gateway usage: %s", resp.Status)
	}
	var r usageResponse
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("gateway usage: %w", err)
	}
	return &r, nil
}

func (r *usageResponse) proto() *pb.AgentUsage {
	at := ms(r.GeneratedAt)
	u := &pb.AgentUsage{Agent: "claude", TodayCostUsd: r.Today.Cost, WeekCostUsd: r.Week.Cost, UpdatedAtMs: at}
	for _, a := range r.Accounts {
		acc := &pb.Account{Id: a.ID, Provider: a.Provider, Plan: a.Plan, State: a.State, Reason: a.Reason, AvailableAtMs: ms(a.AvailableAt)}
		for _, w := range a.Windows {
			minutes := windowMinutes(w.Kind)
			if minutes == 0 || w.UsedRatio == nil {
				continue
			}
			q := &pb.Quota{Agent: "claude", WindowMinutes: minutes, UsedPercent: *w.UsedRatio * 100, ResetsAtMs: ms(w.ResetsAt), Plan: a.Plan, UpdatedAtMs: ms(w.CheckedAt)}
			if w.Scope == "model" {
				q.Model = w.Model
			}
			acc.Windows = append(acc.Windows, q)
		}
		u.Accounts = append(u.Accounts, acc)
	}
	return u
}

// windowMinutes reads a window's kind ("five_hour", "weekly",
// "weekly_fable", "monthly"); 0 if unknown.
func windowMinutes(kind string) uint32 {
	switch {
	case kind == "five_hour":
		return 300
	case strings.HasPrefix(kind, "daily"):
		return 1440
	case strings.HasPrefix(kind, "weekly"):
		return 10080
	case strings.HasPrefix(kind, "monthly"):
		return 43200
	}
	return 0
}

func ms(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// localZone names this computer's time zone ("Asia/Shanghai"), so that
// "today" is the user's; "" if it cannot tell.
func localZone() string {
	if tz := os.Getenv("TZ"); tz != "" {
		return strings.TrimPrefix(tz, ":")
	}
	if name := time.Local.String(); name != "Local" && name != "" {
		return name
	}
	if link, err := os.Readlink("/etc/localtime"); err == nil {
		if _, zone, ok := strings.Cut(link, "zoneinfo/"); ok {
			return zone
		}
	}
	return ""
}

// gatewayDiscovery turns on Claude Code's own listing of a gateway's
// models in its /model picker (docs/features.md §3.9).
const gatewayDiscovery = "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY"

// NewSessionModels lists what a new session may start with: the models
// behind the gateway when Claude talks to one, else the aliases of the
// latest models (agent.NewSessionModels).
func (a *Adapter) NewSessionModels(ctx context.Context) ([]*pb.ModelOption, error) {
	if base, token := gateway(a.ConfigDir); base != "" && token != "" {
		if ms, err := gatewayModels(ctx, base, token); err == nil && len(ms) > 0 {
			return ms, nil
		}
	}
	return []*pb.ModelOption{
		{Label: "opus", Description: "最新的 Opus"},
		{Label: "sonnet", Description: "最新的 Sonnet"},
		{Label: "haiku", Description: "最新的 Haiku"},
	}, nil
}

// gatewayModel is one model as the gateway lists it.
type gatewayModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	MaxInput    uint64 `json:"max_input_tokens"`
}

// fetchGatewayModels asks the gateway for its models (GET /v1/models, as
// the Anthropic API answers it).
func fetchGatewayModels(ctx context.Context, base, token string) ([]gatewayModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models?limit=100", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-api-key", token)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := gatewayClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gateway models: %s", resp.Status)
	}
	var r struct {
		Data []gatewayModel `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("gateway models: %w", err)
	}
	return r.Data, nil
}

// gatewayModels lists the gateway's models as options: by family, the
// latest first (the gateway lists them by name), with their context.
func gatewayModels(ctx context.Context, base, token string) ([]*pb.ModelOption, error) {
	ms, err := fetchGatewayModels(ctx, base, token)
	if err != nil {
		return nil, err
	}
	var out []*pb.ModelOption
	for _, m := range ms {
		var desc []string
		if m.DisplayName != "" && m.DisplayName != m.ID {
			desc = append(desc, m.DisplayName)
		}
		if m.MaxInput > 0 {
			desc = append(desc, "上下文 "+contextSize(m.MaxInput))
		}
		out = append(out, &pb.ModelOption{Label: m.ID, Description: strings.Join(desc, " · ")})
	}
	slices.SortStableFunc(out, func(a, b *pb.ModelOption) int {
		fa, va := modelVersion(a.Label)
		fb, vb := modelVersion(b.Label)
		if c := strings.Compare(fa, fb); c != 0 {
			return c
		}
		return slices.Compare(vb, va)
	})
	return out, nil
}

// The gateway's context windows by model, looked up at most hourly: a
// model without "[1m]" gets the window Claude Code gives it, which the
// gateway tells (Opus 4.7: a million; Haiku 4.5: 200K), not a guess.
var gatewayWindows struct {
	sync.Mutex
	base     string
	at       time.Time
	fetching bool
	windows  map[string]uint64
}

const gatewayWindowsTTL = time.Hour

// gatewayWindow is the context window the gateway gives model, or 0 when
// it is not known yet; a stale table is refreshed in the background. The
// model may be named as Claude Code shows it: /model says "Set model to
// Opus 5.5", even for the gateway's "claude-opus-5-5" (ui-polish.md F24).
func gatewayWindow(configDir, model string) uint64 {
	base, token := gateway(configDir)
	if base == "" || token == "" {
		return 0
	}
	g := &gatewayWindows
	g.Lock()
	defer g.Unlock()
	if g.base != base {
		g.base, g.windows, g.at = base, nil, time.Time{}
	}
	if time.Since(g.at) > gatewayWindowsTTL && !g.fetching {
		g.fetching = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			ms, err := fetchGatewayModels(ctx, base, token)
			g.Lock()
			defer g.Unlock()
			g.fetching = false
			if err != nil || g.base != base {
				g.at = time.Now().Add(-gatewayWindowsTTL + time.Minute) // try again in a minute
				return
			}
			g.windows, g.at = map[string]uint64{}, time.Now()
			for _, m := range ms {
				if m.MaxInput > 0 {
					g.windows[m.ID] = m.MaxInput
				}
			}
		}()
	}
	if w, ok := g.windows[model]; ok {
		return w
	}
	// By the shown name: the smallest of the ids that show so, not to
	// promise room there may not be.
	var w uint64
	for id, n := range g.windows {
		if shownName(id) == model && (w == 0 || n < w) {
			w = n
		}
	}
	return w
}

// fitWindow sets the context window the gateway gives the session's model,
// when the model is named without "[1m]" (which asks for a million).
func (a *Adapter) fitWindow(m *pb.SessionMeta) {
	if m.Model == "" || strings.HasSuffix(strings.ToLower(m.Model), "[1m]") {
		return
	}
	if w := gatewayWindow(a.ConfigDir, m.Model); w > 0 {
		m.ContextWindow = w
	}
}

// contextSize writes a context window short: 1M, 200K.
func contextSize(n uint64) string {
	if n >= 1_000_000 && n%1_000_000 == 0 {
		return fmt.Sprintf("%dM", n/1_000_000)
	}
	return fmt.Sprintf("%dK", n/1000)
}

// shownName is a model id as Claude Code shows it: "claude-haiku-4-5-
// 20251001" as "Haiku 4.5".
func shownName(id string) string {
	family, version := modelVersion(id)
	if family == "" || len(version) == 0 || !strings.HasPrefix(id, "claude-") {
		return id
	}
	v := make([]string, len(version))
	for i, n := range version {
		v[i] = strconv.Itoa(n)
	}
	return strings.ToUpper(family[:1]) + family[1:] + " " + strings.Join(v, ".")
}

// modelVersion reads "claude-opus-4-5-20251101" as "opus" and [4 5]; a
// date at the end is not part of the version.
func modelVersion(id string) (family string, version []int) {
	for _, p := range strings.Split(strings.TrimPrefix(id, "claude-"), "-") {
		n, err := strconv.Atoi(p)
		switch {
		case err != nil && family == "":
			family = p
		case err == nil && len(p) < 8:
			version = append(version, n)
		}
	}
	return family, version
}
