package cli

import (
	"regexp"
	"strings"
	"testing"
)

// digits is the six digits yardr peer verify <name> prints first on y.
func (y *cliYard) digits(t *testing.T, name string) string {
	t.Helper()
	first, _, _ := strings.Cut(y.must(t, "verify", name), "\n")
	if !regexp.MustCompile(`^\d{3} \d{3}$`).MatchString(first) {
		t.Fatalf("peer verify %s printed %q", name, first)
	}
	return first
}

// The digits are of the four keys alone, so that yards on different builds show
// the same: this vector was worked out with shasum, not with the code. Either
// yard computes it, and any one key changed changes it.
func TestPeerVerifyDigits(t *testing.T) {
	t.Parallel()
	// north's signing key is the lower by its text ("0" is before "A"), which
	// is not the order of the bytes it encodes.
	north := [2]string{"0DkXw3mVbq1tQ8hFz6yLrJ2nPc4sGe7uKaT9oBiHxWd", "7Kq3wP9sDfGhJkLzXcVbNmAsDfGhJkLzXcVbNmQwErt"}
	laptop := [2]string{"A8tUnLBerkUE5hhF7C4ejE-GeV12GYuXpfNf1Jw1grY", "2WsX5EdC8RfV3TgB6YhN9UjM4IkO1LpQ7AzS0DxFvGb"}
	// The first 16 hex digits of shasum -a 256 over the lines
	// yardr-peer-verify-1, north's two keys and laptop's two, as a number,
	// modulo 1,000,000.
	const want = "755 972"
	for _, got := range []string{verifyDigits(north, laptop), verifyDigits(laptop, north)} {
		if got != want {
			t.Errorf("digits = %q, want %q", got, want)
		}
	}
	for i := range 4 {
		keys := [2][2]string{north, laptop}
		keys[i/2][i%2] += "x"
		if got := verifyDigits(keys[0], keys[1]); got == want {
			t.Errorf("key %d of yard %d changed, and the digits are still %s", i%2, i/2, got)
		}
	}
}
