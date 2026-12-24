package dispatch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/edgelink"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/testload"
	"yardr.dev/yardr/internal/yardkey"
)

// edgeCall is one peer request the edge was sent, and what it handed back.
type edgeCall struct {
	method, target string
	body, answer   []byte
	status         int
}

// keptEdge is a stand-in edge on a listener of this machine, over plain http,
// that keeps the peer requests sent through it, and the targets each yard's
// link handed its listener.
type keptEdge struct {
	stand *standin.Edge
	url   string

	mu    sync.Mutex
	calls []edgeCall
	got   map[string][]string // by the yard's name
}

func newKeptEdge(t *testing.T) *keptEdge {
	t.Helper()
	stand, err := standin.NewEdge()
	must(t, err)
	e := &keptEdge{stand: stand, got: map[string][]string{}}
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)
	e.url = srv.URL
	return e
}

// ServeHTTP keeps what crosses the edge for a yard; the edge's own calls, the
// link's websocket among them, go to the stand-in as they are.
func (e *keptEdge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/peers/") {
		e.stand.ServeHTTP(w, r)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	answer := httptest.NewRecorder()
	e.stand.ServeHTTP(answer, r)
	e.mu.Lock()
	e.calls = append(e.calls, edgeCall{method: r.Method, target: r.RequestURI, body: body, answer: answer.Body.Bytes(), status: answer.Code})
	e.mu.Unlock()
	maps.Copy(w.Header(), answer.Header())
	w.WriteHeader(answer.Code)
	_, _ = w.Write(answer.Body.Bytes())
}

// connect enrols y at the edge under the account ada, by y's own name, and
// keeps a link to it with y's listener behind it, as yardr edge connect and
// yardr server do. It returns once the edge holds the link: a peer is
// answered "away" until then.
func (e *keptEdge) connect(t *testing.T, y *peerYard) {
	t.Helper()
	ctx := context.Background()
	e.stand.Behave(func(b *standin.EdgeBehaviour) { b.Handle, b.Name = "ada", y.name })
	key, err := store.Load(y.d.PeerKey)
	must(t, err)
	client := &edgelink.Client{URL: e.url, Poll: time.Millisecond}
	edgeKey, err := client.Key(ctx)
	must(t, err)
	en, err := client.Enrol(ctx, edgeKey, key, y.enc, y.name, false)
	must(t, err)
	must(t, en.Wait(ctx))
	listener := y.srv.Config.Handler
	link := &edgelink.Link{
		Edge: store.Edge{URL: e.url, Key: edgeKey, Handle: en.Handle, Name: en.Name},
		Key:  key,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			e.mu.Lock()
			e.got[y.name] = append(e.got[y.name], r.RequestURI)
			e.mu.Unlock()
			listener.ServeHTTP(w, r)
		}),
		Backoff: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond,
	}
	up, stop := context.WithCancel(ctx)
	over := make(chan struct{})
	go func() { defer close(over); link.Run(up) }()
	t.Cleanup(func() { stop(); <-over })
	for deadline := time.After(testload.Scale(20 * time.Second)); ; {
		select {
		case held := <-e.stand.Links():
			if held.Header.Get(yardkey.HeaderKey) == y.pub {
				return
			}
		case <-deadline:
			t.Fatalf("the link of %s to the edge never came up", y.name)
		}
	}
}

// sealedAlone fails the test unless body is the sealed envelope and nothing
// else, and holds none of words.
func sealedAlone(t *testing.T, what string, body []byte, words []string) {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(body, &env); err != nil || env["v"] != 2.0 || env["enc"] == nil || env["ct"] == nil || len(env) != 3 {
		t.Errorf("%s = %s, %v: not the sealed envelope alone", what, body, err)
	}
	for _, word := range words {
		if bytes.Contains(body, []byte(word)) {
			t.Errorf("%s holds %q in the clear: %s", what, word, body)
		}
	}
}

// Mail between the yardmasters, a question and a bead cross between two yards
// that reach each other only through an edge, each way: every body is sealed,
// and every signature holds over the path as it was sent, unstripped
// (docs/peers.md, The requests).
func TestPeersThroughAnEdge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := newClock()
	north, south := newPeerYard(t, "north", clock), newPeerYard(t, "south", clock)
	link(t, north, south, false, false)
	edge := newKeptEdge(t)
	edge.connect(t, north)
	edge.connect(t, south)

	// What goes each way, in words that are easy to find in what crossed.
	ways := []struct {
		from, to                                *peerYard
		mail, option, answer, title, note, done string
	}{
		{north, south, "the heron waits at the north quay", "Paint it ochre", "tar the ropes first", "Count the buoys", "the buoys are numbered", "every buoy is counted"},
		{south, north, "the otter waits at the south quay", "Paint it umber", "mend the nets first", "Sound the shoals", "the chart is old", "every shoal is sounded"},
	}
	// The words the helpers write of their own, then those of each way.
	words := []string{"Move the links", "Move them now?", "The links file declares the new source.", "As a CSV."}
	for _, way := range ways {
		words = append(words, way.mail, way.option, way.answer, way.title, way.note, way.done)
		y, peer := way.from, way.to.name
		// The other yard's address at the edge is the only one it has here.
		_, err := y.api.SetPeerURL(ctx, peer, edge.url+"/peers/ada/"+peer, "jo")
		must(t, err)
		y.yardmaster(t, peer)
		_, err = y.api.AddUser(ctx, "mckean", "jo")
		must(t, err)
		_, err = y.api.AllowPeer(ctx, peer, store.PeerAllow{Send: []string{"ask"}, Receive: []string{"ask"}, Expose: []string{"mckean"}}, "jo")
		must(t, err)
		y.sends(t, peer, nil)
		y.takes(t, peer, "in")
	}

	for _, way := range ways {
		from, to := way.from, way.to

		_, err := from.api.MailPeer(ctx, "yardmaster", to.name, way.mail, "yardmaster")
		must(t, err)
		from.pass(t)
		if !slices.ContainsFunc(to.mails(t), func(e store.Event) bool { return e.Actor == "yardmaster@"+from.name && e.Data["text"] == way.mail }) {
			t.Fatalf("the mail of %s is not in the inbox of %s: %+v", from.name, to.name, to.mails(t))
		}

		bead, seq := from.question(t, to, way.option)
		must(t, to.api.AnswerAsk(ctx, bead+"@"+from.name, seq, 1, way.answer, "mckean", false, nil, 0))
		to.pass(t)
		if r := from.resolved(t, bead, seq); r.State != store.AskAnswered || r.Current.Note.Author != "mckean@"+to.name ||
			r.Current.Answer.Option != 1 || r.Current.Answer.Words != way.answer {
			t.Fatalf("the question of %s after the answer of %s = %+v", from.name, to.name, r)
		}

		mine := from.bead(t, way.title)
		must(t, from.api.AddNote(ctx, mine.ID, way.note, "yardmaster"))
		from.pass(t)
		theirs := to.from(t, from.name)
		if ns := to.notes(t, theirs.ID); theirs.Title != way.title || theirs.Stage != "work" || len(ns) != 1 || ns[0].Text != way.note {
			t.Fatalf("the bead of %s at %s = %+v, notes %+v", from.name, to.name, theirs, ns)
		}
		_, err = to.api.Done(ctx, theirs.ID, "done", way.done, store.Expect{}, "builder")
		must(t, err)
		to.pass(t)
		from.settled(t, mine.ID, "review")
		if ns := from.notes(t, mine.ID); len(ns) != 2 || ns[1].Author != "builder@"+to.name || ns[1].Text != way.done {
			t.Fatalf("the notes of the bead of %s after the done of %s = %+v", from.name, to.name, ns)
		}
	}
	// What a settle or an answer queued of its own crosses before the outboxes
	// are looked at.
	for range 2 {
		north.pass(t)
		south.pass(t)
	}

	edge.mu.Lock()
	calls, got := slices.Clone(edge.calls), maps.Clone(edge.got)
	edge.mu.Unlock()
	for _, c := range calls {
		what := c.method + " " + c.target
		if c.status != http.StatusOK {
			t.Errorf("%s was answered %d: %s", what, c.status, c.answer)
		}
		if c.method == http.MethodPost {
			sealedAlone(t, "the body of "+what, c.body, words)
		} else if len(c.body) != 0 {
			t.Errorf("%s had a body: %s", what, c.body)
		}
		sealedAlone(t, "the answer to "+what, c.answer, words)
	}
	for _, way := range ways {
		y := way.from
		var sent []string
		for _, c := range calls {
			if strings.HasPrefix(c.target, "/peers/ada/"+y.name+"/") {
				sent = append(sent, c.target)
			}
		}
		if len(sent) == 0 || !slices.Equal(got[y.name], sent) {
			t.Errorf("%s received %q, want what the edge was sent for it, unstripped: %q", y.name, got[y.name], sent)
		}
		if n := len(y.events(t, "peer_message_refused")) + len(y.events(t, "peer_message_failed")); n != 0 {
			t.Errorf("%s refused or gave up %d messages", y.name, n)
		}
		if w := y.waiting(t, way.to.name); len(w) != 0 {
			t.Errorf("messages still wait at %s for %s: %+v", y.name, way.to.name, w)
		}
	}
}

// A proxy in front of a yard that takes the prefix off the path leaves the
// yard a target the caller did not sign: the yard is not reached, and the
// message waits until the proxy passes the path on as it came.
func TestPeersThroughAProxyThatStripsThePath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := newClock()
	north, south := newPeerYard(t, "north", clock), newPeerYard(t, "south", clock)
	link(t, north, south, false, false)
	var intact atomic.Bool
	listener := south.srv.Config.Handler
	stripped := http.StripPrefix("/south", listener)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if intact.Load() {
			listener.ServeHTTP(w, r)
			return
		}
		stripped.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	_, err := north.api.SetPeerURL(ctx, "south", proxy.URL+"/south", "jo")
	must(t, err)

	id := north.send(t, "south")
	north.pass(t)
	if w := north.waiting(t, "south"); len(w) != 1 || w[0].ID != id || !strings.Contains(w[0].Error, "answered 401, not signed with its key") {
		t.Fatalf("behind a proxy that strips the path: %+v", w)
	}
	if got := south.events(t, "peer_message_received"); len(got) != 0 {
		t.Fatalf("south took what came over a stripped path: %+v", got)
	}

	intact.Store(true)
	clock.now = clock.now.Add(time.Minute)
	north.pass(t)
	if w := north.waiting(t, "south"); len(w) != 0 || len(south.events(t, "peer_message_received")) != 1 {
		t.Fatalf("behind the same proxy passing the path on: %+v waits, south took %+v", w, south.events(t, "peer_message_received"))
	}
}
