package runtimeenv

import "testing"

func TestOrch2ReportsParent(t *testing.T) {
	e := &Env{}
	s := &rtSession{id: "child", parentSession: "leader"}
	if got := e.daemonSessionLocked(s).ParentSessionId; got != "leader" {
		t.Fatalf("parent %q", got)
	}
}
