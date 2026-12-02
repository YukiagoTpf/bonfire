package daemon

import (
	"context"
	"strings"
	"testing"
)

func TestDoctorHerdrReadyToAutostart(t *testing.T) {
	d := fakeDoctor(
		map[string]string{"herdr": "/bin/herdr", "claude": "/bin/claude"},
		map[string]string{"/bin/herdr --version": "herdr 0.9.5", "/bin/herdr integration status": integrations},
		"")
	r := d.Check(context.Background())
	if r.Failed() || !r.Setup.GetHerdrOk() || !strings.Contains(item(r, "herdr").Detail, "the daemon starts it when a session opens") {
		t.Fatalf("installed herdr should be ready: %+v", item(r, "herdr"))
	}
}
