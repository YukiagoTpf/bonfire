package runtimeenv

// White-box tests for the review 11 fixes.

import (
	"testing"
)

// The place of the mark's last turn decides even at the first turn: the
// same turn there means the count holds, another one there may be the
// head's.
func TestJ11FixHeadAfterOneTurn(t *testing.T) {
	one := 1
	for _, c := range []struct {
		name string
		last string
		want int
	}{{"same turn", "t1", headNotTaken}, {"another turn", "t0", headTaken}} {
		s := &rtSession{
			queue: []queuedMsg{{ClientMsgID: "qa", Text: "A", State: queueStateSending, TurnsAtSend: &one, LastTurnAtSend: c.last}},
			turns: []recordedTurn{makeRecordedTurn("t1", "t1", "A")},
		}
		if _, v := headVerdictLocked(s); v != c.want {
			t.Fatalf("%s: verdict %d, want %d", c.name, v, c.want)
		}
	}
}
