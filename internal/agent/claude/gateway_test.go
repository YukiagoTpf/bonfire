package claude

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const usageJSON = `{"generated_at":"2026-10-31T17:10:53Z","today":{"cost_usd":27.77},"week":{"cost_usd":2143.11},"accounts":[
 {"account_id":"a1","provider":"claude","state":"unavailable","unavailable_reason":"refresh_failed","windows":[],"current":false},
 {"account_id":"a2","provider":"claude","plan":"max","state":"available","current":%s,"windows":[
  {"kind":"five_hour","scope":"account","used_ratio":0.04,"resets_at":"2026-10-31T21:40:00Z","checked_at":"2026-10-31T17:10:48Z"},
  {"kind":"weekly","scope":"account","used_ratio":0.43,"resets_at":"2026-11-05T21:00:00Z"},
  {"kind":"weekly_fable","scope":"model","scoped_model":"Fable","used_ratio":0,"resets_at":"2026-11-05T21:00:00Z"}]},
 {"account_id":"a3","provider":"kiro","plan":"unknown","state":"available","windows":[{"kind":"monthly","used_ratio":0.18}]}]}`

func TestAccounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/me/usage" || r.Header.Get("Authorization") != "Bearer k1" {
			http.NotFound(w, r)
			return
		}
		current := "false"
		if r.Header.Get("X-Claude-Code-Session-Id") == "s1" {
			current = "true"
		}
		w.Write([]byte(fmt.Sprintf(usageJSON, current)))
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+srv.URL+`/","ANTHROPIC_AUTH_TOKEN":"k1"}}`), 0o600)

	u, on, err := (&Adapter{ConfigDir: dir}).Accounts(context.Background(), []string{"claude:s1", "claude:s2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Accounts) != 3 || u.TodayCostUsd != 27.77 || u.WeekCostUsd != 2143.11 || u.UpdatedAtMs == 0 {
		t.Fatalf("usage %v", u)
	}
	a1, a2, a3 := u.Accounts[0], u.Accounts[1], u.Accounts[2]
	if a1.State != "unavailable" || a1.Reason != "refresh_failed" || len(a1.Windows) != 0 {
		t.Fatalf("a1 %v", a1)
	}
	if a2.Plan != "max" || len(a2.Windows) != 3 || a2.Windows[0].WindowMinutes != 300 || a2.Windows[0].UsedPercent != 4 ||
		a2.Windows[1].WindowMinutes != 10080 || a2.Windows[2].Model != "Fable" || a2.Windows[0].ResetsAtMs == 0 {
		t.Fatalf("a2 %v", a2)
	}
	if a3.Provider != "kiro" || a3.Windows[0].WindowMinutes != 43200 {
		t.Fatalf("a3 %v", a3)
	}
	if len(on) != 1 || on["claude:s1"] != "a2" {
		t.Fatalf("sessions on %v", on)
	}

	// A gateway without the question, or none at all: nothing to tell.
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"env":{"ANTHROPIC_BASE_URL":"`+srv.URL+`/v1","ANTHROPIC_AUTH_TOKEN":"k1"}}`), 0o600)
	if u, _, err := (&Adapter{ConfigDir: dir}).Accounts(context.Background(), nil); u != nil || err != nil {
		t.Fatalf("404: %v, %v", u, err)
	}
	t.Setenv("ANTHROPIC_BASE_URL", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	if u, _, err := (&Adapter{ConfigDir: t.TempDir()}).Accounts(context.Background(), nil); u != nil || err != nil {
		t.Fatalf("no gateway: %v, %v", u, err)
	}
}
