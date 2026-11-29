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
		// L4: if any question option would be modified by redactSecrets, inline
		// quick-reply options must be omitted rather than leaking raw Key values.
		if d["options"] != "" {
			t.Fatalf("question options = %q, want empty", d["options"])
		}
		for k, v := range d {
			if strings.Contains(v, "sk-1234567890") {
				t.Fatalf("push field %q leaked raw secret: %q", k, v)
			}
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

func TestRedactSecretsSecurityFixes(t *testing.T) {
	t.Run("table cases H4 and M7", func(t *testing.T) {
		tests := []struct {
			name string
			in   string
			want string
		}{
			// H4: scheme-less Authorization / Proxy-Authorization with trailing text.
			{
				name: "H4 unquoted scheme-less Authorization with URL",
				in:   `curl -H Authorization:my_raw_secret_999 https://api.example.com`,
				want: `curl -H Authorization:•••`,
			},
			{
				name: "H4 unquoted scheme-less Proxy-Authorization with URL",
				in:   `curl -x https://p:8443 -H Proxy-Authorization:raw_proxy_secret_77 https://api.example.com`,
				want: `curl -x https://p:8443 -H Proxy-Authorization:•••`,
			},
			{
				name: "H4 non-allowlisted word before secret must mask whole value",
				in:   `Authorization: my_raw_secret_987654 Deployed successfully`,
				want: `Authorization: •••`,
			},
			// M7.1: quoted-value early termination in unquoted/non-JSON headers.
			{
				name: "M7 Cookie quoted prefix before session secret",
				in:   `Cookie: "a=1"; session=REAL_COOKIE_SECRET_999`,
				want: `Cookie: •••`,
			},
			{
				name: "M7 Authorization quoted word before secret",
				in:   `Authorization: "Bearer" REAL_BEARER_SECRET_999`,
				want: `Authorization: •••`,
			},
			// M7.2: asymmetric whitespace around =.
			{
				name: "M7 key= value",
				in:   `API_KEY= my_leaked_key_123`,
				want: `API_KEY= •••`,
			},
			{
				name: "M7 key =value",
				in:   `API_KEY =my_leaked_key_456`,
				want: `API_KEY =•••`,
			},
			// M7.3: single-dash flags and -u / --user.
			{
				name: "M7 single-dash CLI flags",
				in:   `tool -password sec1 -token sec2 -api-key sec3 -secret sec4`,
				want: `tool -password ••• -token ••• -api-key ••• -secret •••`,
			},
			{
				name: "M7 curl -u and --user user:pass",
				in:   `curl -u alice:super_secret_pw --user=bob:"pass word" --user carol:sec_3 https://api.example.com`,
				want: `curl -u alice:••• --user=bob:"•••" --user carol:••• https://api.example.com`,
			},
			{
				name: "M7 sudo -u username without colon unchanged",
				in:   `sudo -u firelink firelink link list`,
				want: `sudo -u firelink firelink link list`,
			},
			// M7.4: missing token shapes & standalone Bonfire scheme.
			{
				name: "M7 stripe keys",
				in:   `sk_live_1234567890abcdef sk_test_1234567890abcdef rk_live_1234567890abcdef`,
				want: `••• ••• •••`,
			},
			{
				name: "M7 AWS STS ASIA key exact 20 chars",
				in:   `ASIAIOSFODNN7EXAMPLE and ASIAIOSFODNN7EXAMPLE12`,
				want: `••• and ASIAIOSFODNN7EXAMPLE12`,
			},
			{
				name: "M7 Google API key and GitLab PAT",
				in:   `AIzaSyDaGmWKa4JsXZ-HjGw7ISLn_3namBGt123 and glpat-1234567890abcdefghij`,
				want: `••• and •••`,
			},
			{
				name: "M7 standalone Bonfire scheme vs ordinary Bonfire prose",
				in:   `header Bonfire abc123def456 and Bonfire "tok_123456" in Bonfire 桌面端`,
				want: `header Bonfire ••• and Bonfire "•••" in Bonfire 桌面端`,
			},
			{
				name: "M7 PEM private key block",
				in:   "key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAnotsosafe\n-----END RSA PRIVATE KEY-----\ndone",
				want: "key:\n•••\ndone",
			},
			{
				name: "M7 truncated PEM private key header and base64",
				in:   "key:\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmU=\n",
				want: "key:\n•••\n",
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
	})

	t.Run("H4 multiline markdown flattened across turn_done, plan, summary, and glance", func(t *testing.T) {
		md := "Authorization: raw_api_secret_987654\nDeployed successfully"
		r := newPushRig(t, nil)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "plan-h4",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_HOOK,
				Content: &pb.Interaction_Plan{Plan: &pb.PlanReview{PlanMarkdown: md}},
			},
		}}})
		waitFor(t, "plan h4 push", func() bool { return len(r.fs.kinds()) == 1 })
		gotPlan := r.fs.last().Data["text"]
		if strings.Contains(gotPlan, "raw_api_secret_987654") || gotPlan != "Authorization: ••• Deployed successfully" {
			t.Fatalf("plan leaked or over-redacted = %q", gotPlan)
		}

		// Close plan card so turn_done push fires without quiet interference.
		if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "plan-h4", Resolution: answer("OK")}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "plan h4 dismiss", func() bool { return len(r.fs.kinds()) == 2 })

		r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "fix login", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_DONE}))
		feedSession(t, r.d, []*pb.Item{
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: "go", TurnStart: true, TsMs: 2_000_000},
			{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: md, TsMs: 2_150_000},
			{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true, TsMs: 2_150_000},
		}, "", "1")
		waitFor(t, "turn_done h4 push", func() bool { return len(r.fs.kinds()) == 3 })
		if gotTurn := r.fs.last().Data["text"]; gotTurn != "Authorization: ••• Deployed successfully" {
			t.Fatalf("turn_done text = %q", gotTurn)
		}

		sum := BuildFleetSummary([]*pb.SessionSummary{{
			Ref:               &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "s1"},
			State:             pb.SessionState_SESSION_STATE_UNREAD,
			Title:             "done",
			LastTurnEndedAtMs: 500,
			LastText:          md,
		}}, nil, map[string]string{"m1": "my-mac"}, 5)
		if sum.Top[0].Text != "Authorization: ••• Deployed successfully" {
			t.Fatalf("summary unread = %q", sum.Top[0].Text)
		}

		// Summary needs_you plan also uses plainRedacted.
		pendingPlan := &pb.Interaction{
			Id:      "plan-sum-h4",
			Session: &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "s1"},
			State:   pb.InteractionState_INTERACTION_STATE_PENDING,
			Content: &pb.Interaction_Plan{Plan: &pb.PlanReview{PlanMarkdown: md}},
		}
		sumPlan := BuildFleetSummary([]*pb.SessionSummary{{
			Ref:   &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "s1"},
			State: pb.SessionState_SESSION_STATE_NEEDS_YOU,
			Title: "plan",
		}}, []*pb.Interaction{pendingPlan}, map[string]string{"m1": "my-mac"}, 5)
		if sumPlan.Top[0].Text != "Authorization: ••• Deployed successfully" {
			t.Fatalf("summary needs_you plan = %q", sumPlan.Top[0].Text)
		}

		g := glanceOf("h1", map[string]*pb.SessionSummary{
			"m1/native/s1": {
				Ref:               &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "s1"},
				State:             pb.SessionState_SESSION_STATE_UNREAD,
				Title:             "done",
				LastTurnEndedAtMs: 500,
				LastText:          md,
			},
		}, nil, map[string]string{"m1": "my-mac"})
		if g.Sessions[0].Text != "Authorization: ••• Deployed successfully" {
			t.Fatalf("glance unread = %q", g.Sessions[0].Text)
		}

		gPlan := glanceOf("h1", map[string]*pb.SessionSummary{
			"m1/native/s1": {
				Ref:   &pb.SessionRef{MachineId: "m1", EnvId: "native", SessionId: "s1"},
				State: pb.SessionState_SESSION_STATE_NEEDS_YOU,
				Title: "plan",
			},
		}, map[string]*pb.Interaction{"m1/native/s1": pendingPlan}, map[string]string{"m1": "my-mac"})
		if gPlan.Sessions[0].Text != "Authorization: ••• Deployed successfully" {
			t.Fatalf("glance needs_you plan = %q", gPlan.Sessions[0].Text)
		}
	})

	t.Run("L4 omits inline options when any question option contains a secret", func(t *testing.T) {
		r := newPushRig(t, nil)
		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "q-l4",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{
					Question: "Which key?",
					Options: []*pb.QuestionOption{
						{Label: "Use sk-1234567890abcdefghij"},
						{Label: "Cancel"},
					},
				}}}},
			},
		}}})
		waitFor(t, "question l4 push", func() bool { return len(r.fs.kinds()) == 1 })
		d := r.fs.last().Data
		if d["options"] != "" {
			t.Fatalf("expected inline options to be omitted, got %q", d["options"])
		}
		for k, v := range d {
			if strings.Contains(v, "sk-1234567890abcdefghij") {
				t.Fatalf("raw secret leaked in push field %q = %q", k, v)
			}
		}

		// Dismiss q-l4 and check safe options still emit inline quick replies.
		if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q-l4", Resolution: answer("Cancel")}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "question l4 dismiss", func() bool { return len(r.fs.kinds()) == 2 })

		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "q-safe",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{
					Question: "Which layout?",
					Options:  []*pb.QuestionOption{{Label: "Tabs"}, {Label: "One page"}},
				}}}},
			},
		}}})
		waitFor(t, "safe question push", func() bool { return len(r.fs.kinds()) == 3 })
		var opts []pushOption
		if err := json.Unmarshal([]byte(r.fs.last().Data["options"]), &opts); err != nil {
			t.Fatal(err)
		}
		if len(opts) != 2 || opts[0].Key != "Tabs" || opts[1].Key != "One page" {
			t.Fatalf("safe options = %+v", opts)
		}

		// Secret beyond pushOptions limit (option #5) still suppresses inline options,
		// and a Dialog whose Key triggers redaction also omits inline options.
		if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q-safe", Resolution: answer("Tabs")}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "q-safe dismiss", func() bool { return len(r.fs.kinds()) == 4 })

		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "q-l4-5th",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Question{Question: &pb.Questions{Questions: []*pb.Question{{
					Question: "Pick?",
					Options: []*pb.QuestionOption{
						{Label: "A"}, {Label: "B"}, {Label: "C"}, {Label: "D"},
						{Label: "Use sk-1234567890abcdefghij"},
					},
				}}}},
			},
		}}})
		waitFor(t, "q-l4-5th push", func() bool { return len(r.fs.kinds()) == 5 })
		if got := r.fs.last().Data["options"]; got != "" {
			t.Fatalf("5th-option secret did not suppress inline options: %q", got)
		}

		if err := r.resolve(r.phone, &pb.ResolveInteraction{InteractionId: "q-l4-5th", Resolution: answer("A")}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "q-l4-5th dismiss", func() bool { return len(r.fs.kinds()) == 6 })

		r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
			EnvId: "native",
			Interaction: &pb.Interaction{
				Id:      "d-l4-key",
				Session: &pb.SessionRef{SessionId: "claude:a"},
				Via:     pb.InteractionVia_INTERACTION_VIA_SCREEN,
				Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{
					Question: "Confirm?",
					Rev:      "r2",
					Options: []*pb.DialogOption{
						{Key: "sk-1234567890abcdefghij", Label: "Allow"},
					},
				}},
			},
		}}})
		waitFor(t, "d-l4-key push", func() bool { return len(r.fs.kinds()) == 7 })
		if got := r.fs.last().Data["options"]; got != "" {
			t.Fatalf("dialog secret Key did not suppress inline options: %q", got)
		}
	})
}
