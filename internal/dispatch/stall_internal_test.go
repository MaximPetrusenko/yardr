package dispatch

import "testing"

func TestStallHeldForgetsClearedNudgeText(t *testing.T) {
	d := &Dispatcher{stalls: stallsUntaken{m: map[string]*stallUntaken{
		"session": {text: "held nudge"},
	}}}

	if d.stallHeld("session", nil) {
		t.Fatal("a cleared hold with no handle is still held")
	}
	if len(d.stalls.m) != 1 {
		t.Fatalf("a nil handle probe dropped held nudge text: %+v", d.stalls.m)
	}
	if d.stallHeld("session", map[string]any{}) {
		t.Fatal("a manually cleared hold is still held")
	}
	if len(d.stalls.m) != 0 {
		t.Fatalf("manually cleared nudge text remains in memory: %+v", d.stalls.m)
	}
}
