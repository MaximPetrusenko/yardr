package server

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// listenerConn is the key under which a request of the yard's listener
// carries its connection.
type listenerConn struct{}

// deliveries counts the webhook deliveries the yard's listener has in hand,
// so that its stop can wait for them: not every service sends a delivery that
// failed again by itself, and the server is replaced at every install.
//
// A delivery is in hand until the listener is done with its answer, not until
// the handler returns: net/http writes the answer out after that, and
// Server.Close would cut it off.
type deliveries struct {
	grace time.Duration // the most a stop waits for them

	mu       sync.Mutex
	stopping bool
	open     map[net.Conn]bool // the connections with a delivery in hand
	wg       sync.WaitGroup
}

// count is h with the requests that came on the listener counted, and turned
// away with 503 once the stop has begun, which a connection kept alive can
// still bring. The edge link serves the same handler, and its requests carry
// no connection of the listener's: they pass as they are.
func (d *deliveries) count(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, ok := r.Context().Value(listenerConn{}).(net.Conn); ok && !d.take(c) {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// take counts the delivery on c, or says false once the stop has begun. The
// lock puts every Add ahead of the stop's Wait.
func (d *deliveries) take(c net.Conn) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopping {
		return false
	}
	if d.open == nil {
		d.open = map[net.Conn]bool{}
	}
	d.open[c] = true
	d.wg.Add(1)
	return true
}

// connContext and connState are what the listener's http.Server calls for
// its connections.
func (d *deliveries) connContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, listenerConn{}, c)
}

// connState ends the count of the delivery on c: a connection goes idle once
// its answer is written out, and is closed once the server is done with it.
func (d *deliveries) connState(c net.Conn, state http.ConnState) {
	if state != http.StateIdle && state != http.StateClosed {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open[c] {
		delete(d.open, c)
		d.wg.Done()
	}
}

// settle turns further deliveries away, closes ln so that nothing new is
// accepted, and waits for those in hand, at most d.grace; false when that ran
// out.
func (d *deliveries) settle(ln net.Listener) bool {
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
	ln.Close()
	return waitWithin(&d.wg, d.grace)
}
