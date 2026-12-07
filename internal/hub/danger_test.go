package hub

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func permit(allow bool, scope pb.PermissionScope) *pb.Resolution {
	return &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Allow: allow, Scope: scope}}}
}

// A Worker's card that cannot be undone goes to the user, not its Leader;
// the Leader cannot allow it, only deny it. The hub judges it itself when
// the daemon is too old to.
func TestDestructiveWorkerCardIsTheUsers(t *testing.T) {
	r := keeperLeaderWorker(t)
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: r.envOf("claude:s2"),
		Interaction: &pb.Interaction{
			Id: "ix_rm", Session: &pb.SessionRef{SessionId: "claude:s2"}, Via: pb.InteractionVia_INTERACTION_VIA_HOOK,
			Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{
				ToolName: "Bash", Summary: "rm -rf build", Input: `{"command":"rm -rf build"}`,
				Scopes: []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE, pb.PermissionScope_PERMISSION_SCOPE_SESSION},
			}},
		},
	}}})
	waitFor(t, "card", func() bool { return r.fleet.ix("ix_rm") != nil })
	ix := r.fleet.ix("ix_rm")
	if p := ix.GetPermission(); !p.GetDestructive() || !strings.Contains(p.GetDestructiveReason(), "rm -rf build") {
		t.Fatalf("the hub did not judge the card: %v", p)
	}
	if ix.HandledBy != nil {
		t.Fatalf("card handed to %v, want the user", ix.HandledBy)
	}
	for _, scope := range []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE, pb.PermissionScope_PERMISSION_SCOPE_SESSION} {
		_, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Answer{Answer: &pb.TeamAnswer{InteractionId: "ix_rm", Resolution: permit(true, scope)}}})
		if code(err) != protocol.CodeForbidden || !strings.Contains(err.Error(), "only the user") {
			t.Fatalf("leader allowed (%v): %v", scope, err)
		}
	}
	if st := r.fleet.ix("ix_rm").State; st != pb.InteractionState_INTERACTION_STATE_PENDING {
		t.Fatalf("card %v after the leader's try", st)
	}
	// Nobody, not even the user, allows it for the session.
	if err := r.resolve(&Device{ID: "d1", Name: "phone"}, &pb.ResolveInteraction{InteractionId: "ix_rm", Resolution: permit(true, pb.PermissionScope_PERMISSION_SCOPE_SESSION)}); code(err) != protocol.CodeInvalid {
		t.Fatalf("session scope: %v", err)
	}
	// The leader may deny it.
	if _, err := r.team(t, "claude:s1", &pb.TeamRequest{Op: &pb.TeamRequest_Answer{Answer: &pb.TeamAnswer{InteractionId: "ix_rm", Resolution: permit(false, 0)}}}); err != nil {
		t.Fatal(err)
	}
	if got := <-r.d.resolves; got.InteractionId != "ix_rm" || got.GetResolution().GetPermission().GetAllow() {
		t.Fatalf("resolved %v", got)
	}
}
