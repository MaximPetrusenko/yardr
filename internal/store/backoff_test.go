package store

import (
	"testing"
	"time"
)

// The wait doubles from the base with each failure up to the most, and stays
// there however many follow.
func TestBackoff(t *testing.T) {
	t.Parallel()
	for tries, want := range map[int]time.Duration{
		1: 30 * time.Second, 2: time.Minute, 7: 32 * time.Minute, 8: time.Hour, 30: time.Hour, 1000: time.Hour,
	} {
		if got := Backoff(30*time.Second, time.Hour, tries); got != want {
			t.Errorf("after %d tries: %v, want %v", tries, got, want)
		}
	}
	if got := Backoff(time.Hour, time.Minute, 1); got != time.Minute {
		t.Errorf("a base over the most: %v", got)
	}
}
