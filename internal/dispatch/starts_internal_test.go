package dispatch

import (
	"context"
	"testing"
)

// A start that lands in the middle of a pass is in flight until a pass drains
// it: reap would otherwise judge its session, read before the start's outcome
// was written, as one nobody is starting.
func TestLandedStartIsInFlightUntilDrained(t *testing.T) {
	ctx := context.Background()
	landed := make(chan struct{})
	p := starts{run: ctx, notify: func() { close(landed) }}
	applied := false
	p.hand(ctx, "group", "session", func(context.Context) func(context.Context) {
		return func(context.Context) { applied = true }
	})
	<-landed
	p.settle(ctx) // under Run a pass leaves the start to the next one's drain
	if applied || !p.starting("session") {
		t.Fatalf("landed start: applied = %v, starting = %v, want it in flight and not applied", applied, p.starting("session"))
	}
	p.drain(ctx)
	if !applied || p.starting("session") || len(p.inFlight) != 0 {
		t.Fatalf("drained start: applied = %v, in flight = %v, want it applied and gone", applied, p.inFlight)
	}
}
