package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestRedactSecrets(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// HTTP auth headers (with quotes, without quotes, case-insensitive).
		{
			name: "auth header bearer quoted",
			in:   `curl -H "Authorization: Bearer abc123def456" https://api.example.com`,
			want: `curl -H "Authorization: Bearer •••" https://api.example.com`,
		},
		{
			name: "auth header basic single quoted",
			in:   `curl -H 'Authorization: Basic dXNlcjpwYXNz' https://api.example.com`,
			want: `curl -H 'Authorization: Basic •••' https://api.example.com`,
		},
		{
			name: "auth header no scheme",
			in:   `authorization: rawtoken123`,
			want: `authorization: •••`,
		},
		{
			name: "auth header json",
			in:   `{"Authorization": "Bearer tok123", "ok": true}`,
			want: `{"Authorization": "Bearer •••", "ok": true}`,
		},
		{
			name: "proxy authorization with scheme",
			in:   `Proxy-Authorization: Basic dXNlcjpwYXNz`,
			want: `Proxy-Authorization: Basic •••`,
		},
		{
			name: "proxy authorization without scheme",
			in:   `Proxy-Authorization: rawsecret`,
			want: `Proxy-Authorization: •••`,
		},
		{
			name: "x-api-key quoted and unquoted",
			in:   `curl -H "X-Api-Key: secret123" https://api.example.com`,
			want: `curl -H "X-Api-Key: •••" https://api.example.com`,
		},
		{
			name: "x-api-key unquoted",
			in:   `x-api-key: secret123`,
			want: `x-api-key: •••`,
		},
		{
			name: "x-auth-token",
			in:   `curl -H 'X-Auth-Token: tok123' https://api.example.com`,
			want: `curl -H 'X-Auth-Token: •••' https://api.example.com`,
		},
		{
			name: "cookie header with semicolons",
			in:   `curl -H "Cookie: session=abc; theme=dark" https://api.example.com`,
			want: `curl -H "Cookie: •••" https://api.example.com`,
		},
		{
			name: "set-cookie unquoted line",
			in:   "Set-Cookie: sid=xyz; Path=/; HttpOnly\nContent-Type: text/plain",
			want: "Set-Cookie: •••\nContent-Type: text/plain",
		},

		// Standalone Bearer / Basic / token.
		{
			name: "bearer unquoted and quoted",
			in:   `use bearer abc123 and Bearer "my tok"`,
			want: `use bearer ••• and Bearer "•••"`,
		},
		{
			name: "basic unquoted base64 and quoted",
			in:   `Basic dXNlcjpwYXNz and basic "user:pass"`,
			want: `Basic ••• and basic "•••"`,
		},
		{
			name: "token with digits and letters",
			in:   `pass token abc123 here`,
			want: `pass token ••• here`,
		},
		{
			name: "token 16+ chars without digits",
			in:   `pass token abcdefghijklmnop here`,
			want: `pass token ••• here`,
		},
		{
			name: "token quoted with digits and letters",
			in:   `token "abc123def"`,
			want: `token "•••"`,
		},
		{
			name: "token bucket ordinary prose unchanged",
			in:   `implement a token bucket and token 4096 limit`,
			want: `implement a token bucket and token 4096 limit`,
		},
		{
			name: "bearer token and basic setup prose unchanged",
			in:   `use bearer token for basic auth setup`,
			want: `use bearer token for basic auth setup`,
		},

		// key=value / key: value / --flag value.
		{
			name: "env vars and suffixes",
			in:   `GITHUB_TOKEN=tok123 MY_SECRET="s 1" password=p1 passwd='p2' pwd=p3`,
			want: `GITHUB_TOKEN=••• MY_SECRET="•••" password=••• passwd='•••' pwd=•••`,
		},
		{
			name: "api key access key private key client secret",
			in:   `api_key=k1 apikey: "k2" access_key=k3 private_key='k4' client_secret: k5`,
			want: `api_key=••• apikey: "•••" access_key=••• private_key='•••' client_secret: •••`,
		},
		{
			name: "cli flags with equals and spaces",
			in:   `deploy --password=p1 --password="p 2" --api-key k3 --client-secret 'k 4' --flag`,
			want: `deploy --password=••• --password="•••" --api-key ••• --client-secret '•••' --flag`,
		},
		{
			name: "flag followed by another flag",
			in:   `tool --show-token --json --api-key mysecret`,
			want: `tool --show-token --json --api-key •••`,
		},
		{
			name: "key value inside outer quotes",
			in:   `bash -c "API_KEY=secret123"`,
			want: `bash -c "API_KEY=•••"`,
		},
		{
			name: "non-matching pwd command and count var",
			in:   `pwd && TOKEN_COUNT=10 ls -la`,
			want: `pwd && TOKEN_COUNT=10 ls -la`,
		},

		// URL userinfo.
		{
			name: "https userinfo",
			in:   `curl https://user:pass@host/v1/items`,
			want: `curl https://user:•••@host/v1/items`,
		},
		{
			name: "empty username url",
			in:   `redis://:mysecret@127.0.0.1:6379/0`,
			want: `redis://:•••@127.0.0.1:6379/0`,
		},
		{
			name: "git clone x-access-token url preserves host",
			in:   `git clone https://x-access-token:ghp_1234567890abcdefghij@github.com/org/repo.git`,
			want: `git clone https://x-access-token:•••@github.com/org/repo.git`,
		},
		{
			name: "url without password unchanged",
			in:   `git clone https://git@github.com/org/repo.git https://example.com:8080/a@b`,
			want: `git clone https://git@github.com/org/repo.git https://example.com:8080/a@b`,
		},

		// Well-known token shapes without a key.
		{
			name: "github tokens",
			in:   `ghp_1234567890abcdefghij gho_1234567890abcdefghij ghs_1234567890abcdefghij github_pat_11AAAAAA_BBBBBBBBBBBBBB`,
			want: `••• ••• ••• •••`,
		},
		{
			name: "openai and anthropic sk tokens",
			in:   `sk-1234567890abcdefghij and "sk-ant-api03-1234567890abcdefghij"`,
			want: `••• and "•••"`,
		},
		{
			name: "task- prefix must not trigger sk- rule",
			in:   `run task-1234567890abcdefghij now`,
			want: `run task-1234567890abcdefghij now`,
		},
		{
			name: "slack tokens",
			in:   `xoxa-1234567890 xoxb-1234567890-abcdef xoxp-1234567890 xoxr-1234567890`,
			want: `••• ••• ••• •••`,
		},
		{
			name: "aws access key id exact 20 chars",
			in:   `AKIAIOSFODNN7EXAMPLE and AKIAIOSFODNN7EXAMPLE12`,
			want: `••• and AKIAIOSFODNN7EXAMPLE12`,
		},
		{
			name: "jwt token",
			in:   `jwt="eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTYifQ.sig_part_123"`,
			want: `jwt="•••"`,
		},

		// Multiple secrets & plain / Chinese text.
		{
			name: "multiple secrets in one line",
			in:   `curl -H "Authorization: Bearer tok123" -H "X-Api-Key: key456" https://user:pass@api.example.com?client_secret=cs789`,
			want: `curl -H "Authorization: Bearer •••" -H "X-Api-Key: •••" https://user:•••@api.example.com?client_secret=•••`,
		},
		{
			name: "chinese and ordinary text unchanged",
			in:   `在目录 /home/me/project 里修复 token bucket 限流，跑 go test ./...`,
			want: `在目录 /home/me/project 里修复 token bucket 限流，跑 go test ./...`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := redactSecrets(tc.in)
			if got != tc.want {
				t.Fatalf("redactSecrets(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
			if again := redactSecrets(got); again != got {
				t.Fatalf("redactSecrets not idempotent: %q -> %q", got, again)
			}
		})
	}
}

func TestRedactSecretsInputCap(t *testing.T) {
	// Multi-byte Chinese text past 4096 bytes stays valid UTF-8 and bounded.
	big := strings.Repeat("密", 2000)
	got := redactSecrets(big)
	if len(got) > redactInputLimit || !utf8.ValidString(got) {
		t.Fatalf("capped len=%d valid=%v", len(got), utf8.ValidString(got))
	}

	// Secret crossing pushText (200 runes) must be redacted before clip runs.
	prefix := strings.Repeat("a ", 95) // 190 runes
	secret := "sk-1234567890abcdefghij1234567890"
	clipped := clip(redactSecrets(prefix + secret))
	if strings.Contains(clipped, "sk-") || strings.Contains(clipped, "123456") {
		t.Fatalf("clip leaked partial secret: %q", clipped)
	}
	if !strings.HasSuffix(clipped, "•••") {
		t.Fatalf("expected redacted suffix, got %q", clipped)
	}
}

func TestPushNeedsYouRedactsSecrets(t *testing.T) {
	t.Run("bash permission authorization header", func(t *testing.T) {
		r := newPushRig(t, nil)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "p-auth",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_HOOK,
				Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
					ToolName: "Bash",
					Summary:  `curl -H "Authorization: Bearer abc123def456" https://api.example.com`,
					Scopes:   []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE},
				}},
			},
		}}})
		waitFor(t, "card push", func() bool { return len(r.fs.kinds()) == 1 })
		got := r.fs.last().Data["text"]
		want := `Bash: curl -H "Authorization: Bearer •••" https://api.example.com`
		if got != want {
			t.Fatalf("needsYou text = %q, want %q", got, want)
		}
	})

	t.Run("question dialog plan and option labels", func(t *testing.T) {
		r := newPushRig(t, nil)

		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "q-sec",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{
					Question: "Use GITHUB_TOKEN=ghp_1234567890abcdefghij?",
					Options: []*pb.QuestionOption{
						{Label: "Use sk-1234567890abcdefghij"},
						{Label: "Cancel"},
					},
				}}}},
			},
		}}})
		waitFor(t, "question push", func() bool { return len(r.fs.kinds()) == 1 })
		d := r.fs.last().Data
		if d["text"] != "Use GITHUB_TOKEN=•••?" {
			t.Fatalf("question text = %q", d["text"])
		}
		var opts []pushOption
		if err := json.Unmarshal([]byte(d["options"]), &opts); err != nil {
			t.Fatal(err)
		}
		if opts[0].Key != "Use sk-1234567890abcdefghij" || opts[0].Label != "Use •••" {
			t.Fatalf("question options = %+v", opts)
		}

		// Close q-sec so the next card pushes.
		if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q-sec", Resolution: answer("Cancel")}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "question dismiss", func() bool { return len(r.fs.kinds()) == 2 })

		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "plan-sec",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_HOOK,
				Content: &pb.Interaction_Plan{Plan: &pb.PlanReview{
					PlanMarkdown: "## Plan\n\nRun `curl -H \"X-Api-Key: secret123\" https://api.example.com`",
				}},
			},
		}}})
		waitFor(t, "plan push", func() bool { return len(r.fs.kinds()) == 3 })
		if got := r.fs.last().Data["text"]; got != `Plan Run curl -H "X-Api-Key: •••" https://api.example.com` {
			t.Fatalf("plan text = %q", got)
		}
	})

	t.Run("dialog and crossing clip boundary", func(t *testing.T) {
		r := newPushRig(t, nil)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "d-sec",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{
					Question: "Connect https://user:secretpass@db.example.com?",
					Rev:      "r1",
					Options: []*pb.DialogOption{
						{Key: "1", Label: "Allow --password=secretpass"},
					},
				}},
			},
		}}})
		waitFor(t, "dialog push", func() bool { return len(r.fs.kinds()) == 1 })
		d := r.fs.last().Data
		if d["text"] != "Connect https://user:•••@db.example.com?" {
			t.Fatalf("dialog text = %q", d["text"])
		}
		if d["options"] != `[{"key":"1","label":"Allow --password=•••"}]` {
			t.Fatalf("dialog options = %q", d["options"])
		}
	})

	t.Run("bash secret crossing 200-rune clip boundary", func(t *testing.T) {
		r := newPushRig(t, nil)
		longCmd := strings.Repeat("x", 185) + " sk-1234567890abcdefghij1234567890"
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "p-clip",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_HOOK,
				Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
					ToolName: "Bash",
					Summary:  longCmd,
					Scopes:   []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE},
				}},
			},
		}}})
		waitFor(t, "clip push", func() bool { return len(r.fs.kinds()) == 1 })
		got := r.fs.last().Data["text"]
		if strings.Contains(got, "sk-") || strings.Contains(got, "123456") || !strings.HasSuffix(got, "•••") {
			t.Fatalf("clip leaked or missed secret: %q", got)
		}
	})

	t.Run("turn done redacts last text", func(t *testing.T) {
		r := newPushRig(t, nil)
		r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
		feedSession(t, r.d, []*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true, TsMs: 1_000_000},
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: "Used Bearer mytoken123 successfully", TsMs: 1_150_000},
			{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, TsMs: 1_150_000},
		}, "", "1")
		waitFor(t, "turn_done push", func() bool { return len(r.fs.kinds()) == 1 })
		if got := r.fs.last().Data["text"]; got != "Used Bearer ••• successfully" {
			t.Fatalf("turn_done text = %q", got)
		}
	})
}

func TestPushSummaryAndGlanceRedactSecrets(t *testing.T) {
	r := newSummaryRig(t)
	r.d.send(t, sessionsReport(&pb.DaemonSession{
		SessionId:  "claude:a",
		Agent:      "claude",
		Title:      "deploy token=abc123",
		PaneId:     "p1",
		HostStatus: pb.HostStatus_HOST_STATUS_WORKING,
	}))
	waitFor(t, "working summary", func() bool { return len(r.fs.kinds()) == 1 })
	if top := r.top(t, r.fs.last()); top[0].Title != "deploy token=•••" {
		t.Fatalf("summary title = %q", top[0].Title)
	}

	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id:      "p-sum",
			Session: &pb.SessionRef{SessionId: "claude:a"},
			Via:     pb.InteractionVia_INTERACTION_VIA_HOOK,
			Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
				ToolName: "Bash",
				Summary:  `curl -H "Authorization: Bearer secret999" https://api.example.com`,
			}},
		},
	}}})
	waitFor(t, "needs-you summary", func() bool { return len(r.fs.kinds()) == 2 })
	top := r.top(t, r.fs.last())
	if strings.Contains(top[0].Text, "secret999") || !strings.Contains(top[0].Text, "Bearer •••") {
		t.Fatalf("summary needs_you text = %q", top[0].Text)
	}

	// Glance (iPhone Live Activity) also redacts working command and last text.
	ref := &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "s1"}
	sessions := map[string]*pb.SessionSummary{
		sessionKey(ref): {
			Ref:      ref,
			Agent:    "claude",
			Title:    "test",
			State:    pb.SessionState_SESSION_STATE_WORKING,
			Activity: `curl -H "X-Api-Key: sk-1234567890abcdefghij" https://api.example.com`,
		},
	}
	g := glanceOf("h1", sessions, nil, map[string]string{"m1": "my-mac"})
	if strings.Contains(g.Sessions[0].Text, "sk-") || !strings.Contains(g.Sessions[0].Text, "X-Api-Key: •••") {
		t.Fatalf("glance working text = %q", g.Sessions[0].Text)
	}

	// Summary also redacts unread LastText before clipping.
	sum := BuildFleetSummary([]*pb.SessionSummary{{
		Ref:               ref,
		State:             pb.SessionState_SESSION_STATE_UNREAD,
		Title:             "done",
		LastTurnEndedAtMs: 500,
		LastText:          "Created token ghp_1234567890abcdefghij",
	}}, nil, map[string]string{"m1": "my-mac"}, 5)
	if sum.Top[0].Text != "Created token •••" {
		t.Fatalf("summary unread text = %q", sum.Top[0].Text)
	}
}
