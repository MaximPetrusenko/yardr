package hooks

import (
	"net/http"
	"strings"
	"time"

	"yardr.dev/yardr/internal/source"
)

// Issue is IssueWithHooks for a yard with no hook.
func Issue(raw string, decls ...*source.Declaration) (name, fixed string, err error) {
	return IssueWithHooks(raw, decls, nil)
}

// SetClock replaces the clock, so a test can refuse past a window or sign
// within one without waiting for it.
func (rc *Receiver) SetClock(now func() time.Time) { rc.now = now }

// Wait waits for the fetches of files under way: a fetch that takes
// nothing records nothing, so its end is seen no other way.
func (rc *Receiver) Wait() { rc.fetching.Wait() }

// SetJWKSTransport has the key sets of jwt hooks made from now on fetched
// through rt, which trusts a test's TLS stand-in.
func SetJWKSTransport(rt http.RoundTripper) {
	jwksMu.Lock()
	defer jwksMu.Unlock()
	jwksTransport = rt
}

// ForgetJWKS drops cached key sets for the stand-in at url.
func ForgetJWKS(url string) {
	jwksMu.Lock()
	defer jwksMu.Unlock()
	for cached := range jwksSets {
		if cached == url || strings.HasPrefix(cached, url+"/") {
			delete(jwksSets, cached)
		}
	}
}
