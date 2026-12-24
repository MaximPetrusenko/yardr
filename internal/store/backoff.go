package store

import "time"

// Backoff is how long what has now failed tries times waits before it is tried
// again: base, doubled with each failure after the first, up to most. Every
// queue the yard sends from waits by it.
func Backoff(base, most time.Duration, tries int) time.Duration {
	for ; tries > 1 && base < most; tries-- {
		base *= 2
	}
	return min(base, most)
}
