package runtimeenv

import (
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func permissionCard(opts ...runtime.PermissionOption) *pendingInteraction {
	return buildPendingInteraction("runtime", "claude:s1", runtime.InteractionOpenedEvent{
		ID:         "ix-1",
		Kind:       runtime.InteractionPermission,
		Permission: &runtime.PermissionReq{ToolName: "Bash", Summary: "ls", Options: opts},
	}, time.Unix(0, 0))
}

func resolveScope(pi *pendingInteraction, allow bool, scope pb.PermissionScope) (string, error) {
	res, err := pi.toRuntimeResolution(&pb.Resolution{Decision: &pb.Resolution_Permission{
		Permission: &pb.PermissionDecision{Allow: allow, Scope: scope},
	}})
	if err != nil {
		return "", err
	}
	return res.Permission.OptionID, nil
}

// An answer by scope (no option id) never grants more than the scope asked
// for: "allow once" on a card whose only allow keeps a rule is refused, not
// turned into that rule.
func TestPermissionScopeNeverWidens(t *testing.T) {
	once := pb.PermissionScope_PERMISSION_SCOPE_ONCE
	session := pb.PermissionScope_PERMISSION_SCOPE_SESSION
	always := pb.PermissionScope_PERMISSION_SCOPE_ALWAYS
	unspecified := pb.PermissionScope_PERMISSION_SCOPE_UNSPECIFIED
	allowOnce := runtime.PermissionOption{ID: "a-once", Kind: runtime.PermAllowOnce}
	allowSession := runtime.PermissionOption{ID: "a-session", Kind: runtime.PermAllowSession}
	allowAlways := runtime.PermissionOption{ID: "a-always", Kind: runtime.PermAllowAlways}
	deny := runtime.PermissionOption{ID: "d-once", Kind: runtime.PermDenyOnce}

	cases := []struct {
		name  string
		opts  []runtime.PermissionOption
		scope pb.PermissionScope
		want  string // "" = refused
	}{
		{"once offered", []runtime.PermissionOption{allowOnce, allowAlways, deny}, once, "a-once"},
		{"unspecified is once", []runtime.PermissionOption{allowOnce, allowAlways, deny}, unspecified, "a-once"},
		{"only always, once asked", []runtime.PermissionOption{allowAlways, deny}, once, ""},
		{"only always, session asked", []runtime.PermissionOption{allowAlways, deny}, session, ""},
		{"only session, once asked", []runtime.PermissionOption{allowSession, deny}, once, ""},
		{"always asked, narrower given", []runtime.PermissionOption{allowOnce, allowSession, deny}, always, "a-session"},
		{"session asked, once given", []runtime.PermissionOption{allowOnce, deny}, session, "a-once"},
		{"always offered and asked", []runtime.PermissionOption{allowOnce, allowAlways, deny}, always, "a-always"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveScope(permissionCard(c.opts...), true, c.scope)
			if c.want == "" {
				if protocol.CodeOf(err) != protocol.CodeInvalid {
					t.Fatalf("got option %q, err %v; want it refused as invalid", got, err)
				}
				// The refusal says why, so the user looks at the wider options.
				if !strings.Contains(err.Error(), "不能只允许这一次") {
					t.Errorf("refusal %q does not say only wider grants are offered", err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got option %q, err %v; want %q", got, err, c.want)
			}
		})
	}
}

// A plain deny is for this request: deny_once, else cancel, and only
// then deny_always (which leaves a rule behind).
func TestPermissionDenyPrefersThisRequest(t *testing.T) {
	denyAlways := runtime.PermissionOption{ID: "d-always", Kind: runtime.PermDenyAlways}
	cancel := runtime.PermissionOption{ID: "c", Kind: runtime.PermCancel}
	denyOnce := runtime.PermissionOption{ID: "d-once", Kind: runtime.PermDenyOnce}
	allow := runtime.PermissionOption{ID: "a", Kind: runtime.PermAllowOnce}
	cases := []struct {
		opts []runtime.PermissionOption
		want string
	}{
		{[]runtime.PermissionOption{allow, denyAlways, cancel, denyOnce}, "d-once"},
		{[]runtime.PermissionOption{allow, denyAlways, cancel}, "c"},
		{[]runtime.PermissionOption{allow, denyAlways}, "d-always"},
	}
	for _, c := range cases {
		got, err := resolveScope(permissionCard(c.opts...), false, pb.PermissionScope_PERMISSION_SCOPE_UNSPECIFIED)
		if err != nil || got != c.want {
			t.Errorf("deny with %d options: got %q, err %v; want %q", len(c.opts), got, err, c.want)
		}
	}
}

// Every runtime's permission card says itself whether it is destructive:
// Claude and Codex never mark options, ACP agents sometimes do.
func TestPermissionCardDestructive(t *testing.T) {
	card := func(pr *runtime.PermissionReq) *pb.PermissionRequest {
		return buildPendingInteraction("runtime", "claude:s1", runtime.InteractionOpenedEvent{
			ID: "ix-1", Kind: runtime.InteractionPermission, Permission: pr,
		}, time.Unix(0, 0)).proto.GetPermission()
	}
	if p := card(&runtime.PermissionReq{ToolName: "Bash", Summary: "ls", Input: `{"command":"ls"}`}); p.Destructive {
		t.Fatalf("ls: %v", p)
	}
	if p := card(&runtime.PermissionReq{ToolName: "Bash", Summary: "rm -rf build", Input: `{"command":"rm -rf build"}`}); !p.Destructive || p.DestructiveReason == "" {
		t.Fatalf("claude rm -rf: %v", p)
	}
	if p := card(&runtime.PermissionReq{ToolName: "commandExecution", Summary: "git reset --hard", Input: "git reset --hard"}); !p.Destructive {
		t.Fatalf("codex reset --hard: %v", p)
	}
	if p := card(&runtime.PermissionReq{ToolName: "Execute `rm -rf x`", ToolKind: "execute", Input: `{"command":"rm -rf x"}`}); !p.Destructive {
		t.Fatalf("acp execute: %v", p)
	}
	p := card(&runtime.PermissionReq{ToolName: "run_command", Input: `{"CommandLine":"ls"}`,
		Options: []runtime.PermissionOption{{ID: "a", Kind: runtime.PermAllowOnce, Destructive: true}}})
	if !p.Destructive || p.DestructiveReason == "" || !p.Options[0].Destructive {
		t.Fatalf("an option the agent marks: %v", p)
	}
}

// A destructive card is allowed once at most: by scope or by an option
// whose kind keeps a rule, the daemon refuses.
func TestPermissionDestructiveOnlyOnce(t *testing.T) {
	pi := buildPendingInteraction("runtime", "claude:s1", runtime.InteractionOpenedEvent{
		ID: "ix-1", Kind: runtime.InteractionPermission,
		Permission: &runtime.PermissionReq{ToolName: "Bash", Summary: "rm -rf build", Input: `{"command":"rm -rf build"}`, Options: []runtime.PermissionOption{
			{ID: "once", Kind: runtime.PermAllowOnce}, {ID: "sess", Kind: runtime.PermAllowSession}, {ID: "always", Kind: runtime.PermAllowAlways}, {ID: "no", Kind: runtime.PermDenyOnce},
		}},
	}, time.Unix(0, 0))
	for _, scope := range []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_SESSION, pb.PermissionScope_PERMISSION_SCOPE_ALWAYS} {
		if _, err := resolveScope(pi, true, scope); err == nil {
			t.Errorf("scope %v allowed on a destructive card", scope)
		}
	}
	for _, id := range []string{"sess", "always"} {
		if _, err := pi.toRuntimeResolution(&pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: id}}}); err == nil {
			t.Errorf("option %s allowed on a destructive card", id)
		}
	}
	if id, err := resolveScope(pi, true, pb.PermissionScope_PERMISSION_SCOPE_ONCE); err != nil || id != "once" {
		t.Errorf("once: %q %v", id, err)
	}
	if id, err := resolveScope(pi, false, pb.PermissionScope_PERMISSION_SCOPE_UNSPECIFIED); err != nil || id != "no" {
		t.Errorf("deny: %q %v", id, err)
	}
}
