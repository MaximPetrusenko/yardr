package cli

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/edgelink"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/testload"
	"yardr.dev/yardr/internal/yardkey"
)

// linkEdge is a stand-in edge on this machine, over plain http, with the
// yards connected to it under the account ada, each by its own name.
func linkEdge(t *testing.T, yards ...*cliYard) (*standin.Edge, string) {
	t.Helper()
	edge, err := standin.NewEdge()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(edge)
	t.Cleanup(srv.Close)
	for _, y := range yards {
		name := y.home[strings.LastIndexByte(y.home, '/')+1:]
		edge.Behave(func(b *standin.EdgeBehaviour) { b.Handle, b.Name = "ada", name })
		y.a.edgePoll = time.Millisecond
		y.edge(t, "connect", srv.URL, "--as", name)
	}
	return edge, srv.URL
}

func (y *cliYard) edge(t *testing.T, args ...string) string {
	t.Helper()
	out, err := run(t, y.a.edgeCmd(), args...)
	if err != nil {
		t.Fatalf("yardr edge %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// up keeps y's link to stand for the test, as yardr server does, with the
// peers' listener behind it. It returns once stand holds the link, not once
// the yard has its welcome: the edge records a link only after it has welcomed
// it, and answers a peer "away" until then.
func (y *cliYard) up(t *testing.T, stand *standin.Edge) {
	t.Helper()
	settings, err := y.st.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e, _, err := store.EdgeOf(settings)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.Load(y.a.cfg.PeerKey())
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	l := &edgelink.Link{Edge: e, Key: key, Handler: y.srv.Config.Handler, Backoff: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond}
	go func() { defer close(over); l.Run(ctx) }()
	t.Cleanup(func() { stop(); <-over })
	for deadline := time.After(testload.Scale(20 * time.Second)); ; {
		select {
		case held := <-stand.Links():
			if held.Header.Get(yardkey.HeaderKey) == store.Public(key) {
				return
			}
		case <-deadline:
			t.Fatal("the link to the edge never came up")
		}
	}
}

func (y *cliYard) asks(t *testing.T) []store.Event {
	t.Helper()
	evs, err := y.st.EventsOfKind(context.Background(), "peer_link_asked", 10)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// Two findable yards link by address: each operator runs one command with the
// other's address, the first ask is told to the other yard, the second is
// answered linked, and a ping then crosses both ways through the edge.
func TestPeerLink(t *testing.T) {
	t.Parallel()
	north, south := newCLIYard(t, "north"), newCLIYard(t, "south")
	cliEnv(t, north, south)
	stand, edge := linkEdge(t, north, south)
	for _, y := range []*cliYard{north, south} {
		y.edge(t, "findable", "on")
		y.up(t, stand)
	}
	ctx := context.Background()

	out := north.must(t, "link", edge+"/ada/south")
	wantText(t, out, "peer south added, with both its keys pinned", "called at "+edge+"/peers/ada/south", "asked: south was told", "yardr peer link "+edge+"/ada/north", "peer allow south --send ping --receive ping")
	p, err := north.st.GetPeer(ctx, "south")
	if err != nil || !p.Sealed() || p.Public || p.URL != edge+"/peers/ada/south" || p.Calls != "south" || len(p.Send)+len(p.Receive) != 0 {
		t.Fatalf("south as linked = %+v, %v; a stand-in edge's peer is not marked", p, err)
	}
	evs := south.asks(t)
	northKey, _, err := yardkey.Ensure(north.a.cfg.PeerKey())
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Data["address"] != edge+"/ada/north" || evs[0].Data["name"] != "north" || evs[0].Data["key"] != store.Public(northKey) {
		t.Fatalf("south was told %+v", evs)
	}
	if ps, _ := south.st.Peers(ctx); len(ps) != 0 {
		t.Fatalf("an ask linked by itself: %+v", ps)
	}
	// Again: only the ask, which is not told a second time.
	out = north.must(t, "link", edge+"/ada/south")
	wantText(t, out, "peer south is linked here already", "asked: south was told")
	if n := len(south.asks(t)); n != 1 {
		t.Fatalf("south was told %d times in a day", n)
	}

	// The other side, under a name of its own.
	south.a.json = true
	var got peerLinked
	if err := json.Unmarshal([]byte(south.must(t, "link", edge+"/ada/north", "--name", "attic")), &got); err != nil ||
		!got.Added || got.State != "linked" || got.Name != "attic" || got.Key != store.Public(northKey) || got.Run != "" || got.Invite != "" {
		t.Fatalf("link --json from south = %+v, %v", got, err)
	}
	south.a.json = false
	wantText(t, north.must(t, "link", edge+"/ada/south"), "linked: south has this yard as a peer too")
	if n := len(north.asks(t)); n != 0 {
		t.Fatalf("north was told of a yard it has linked: %d", n)
	}

	// Each yard's digits are of the same four keys, whoever computes them.
	digits := north.digits(t, "south")
	south.a.json = true
	var verified struct{ Peer, Digits string }
	if err := json.Unmarshal([]byte(south.must(t, "verify", "attic")), &verified); err != nil ||
		verified.Peer != "attic" || verified.Digits != digits {
		t.Fatalf("verify --json from south = %+v, %v; north shows %s", verified, err, digits)
	}
	south.a.json = false

	north.must(t, "allow", "south", "--send", "ping", "--receive", "ping")
	south.must(t, "allow", "attic", "--send", "ping", "--receive", "ping")
	pass, stop := context.WithCancel(ctx)
	done := make(chan struct{}, 2)
	for _, y := range []*cliYard{north, south} {
		d := &dispatch.Dispatcher{Store: y.st, Runners: map[string]dispatch.Runner{}, PeerKey: y.a.cfg.PeerKey()}
		go func() {
			defer func() { done <- struct{}{} }()
			for pass.Err() == nil {
				_ = d.Reconcile(pass)
				time.Sleep(20 * time.Millisecond)
			}
		}()
	}
	defer func() { stop(); <-done; <-done }()
	wantText(t, north.must(t, "ping", "south", "--timeout", "20s"), "pong from south in ")
	wantText(t, south.must(t, "ping", "attic", "--timeout", "20s"), "pong from attic in ")
}

// Who may not add a peer adds nothing and sends nothing: the command prints
// the line an operator approves on a card, which the card takes as it is, and
// the same command asks once the card is approved.
func TestPeerLinkByACrewMember(t *testing.T) {
	t.Parallel()
	north, b := runYardCLI(t, "north", airyKey(t))
	south := newCLIYard(t, "south")
	cliEnv(t, south)
	stand, edge := linkEdge(t, north, south)
	for _, y := range []*cliYard{north, south} {
		y.edge(t, "findable", "on")
		y.up(t, stand)
	}
	ctx := context.Background()
	north.a.actor = "yardmaster"
	out := north.must(t, "link", edge+"/ada/south")
	wantText(t, out, "only the operator adds a peer, so nothing was added and nothing sent")
	var line string
	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, "peer add south yardr-peer-2,south,") {
			line = strings.TrimSpace(l)
		}
	}
	if line == "" {
		t.Fatalf("no line for a card in:\n%s", out)
	}
	if _, err := north.st.GetPeer(ctx, "south"); err == nil {
		t.Fatal("a crew member's run added the peer")
	}
	if n := len(south.asks(t)); n != 0 {
		t.Fatalf("a crew member's run sent %d asks", n)
	}
	north.a.actor = "jo"
	if _, err := north.as(t, "yardmaster", "ask", b.ID, "Link south?", "--context", "it feeds us builds", "--run", line); err != nil {
		t.Fatalf("the card refuses the line: %v", err)
	}
	if _, err := north.as(t, "jo", "answer", b.ID, "1", "--approve"); err != nil {
		t.Fatal(err)
	}
	// Linked now, the ask is anyone's to send again.
	north.a.actor = "yardmaster"
	wantText(t, north.must(t, "link", edge+"/ada/south"), "peer south is linked here already", "asked: south was told")
	north.a.actor = "jo"
	if n := len(south.asks(t)); n != 1 {
		t.Fatalf("south was told %d times", n)
	}
}

// A yard that is not findable has no address to ask from: it adds the peer,
// sends nothing, and prints its own invite, which the other yard adds. A name
// that is a peer with another key is refused with both keys, and so is an
// address no yard is found at. A peer with no encryption key has no digits to
// verify, and one pinned with another encryption key shows other digits.
func TestPeerLinkWithoutAnAddressAndWithAnotherKey(t *testing.T) {
	t.Parallel()
	north, south := newCLIYard(t, "north"), newCLIYard(t, "south")
	cliEnv(t, north, south)
	stand, edge := linkEdge(t, north, south)
	south.up(t, stand)
	if _, err := north.peer(t, "link", edge+"/ada/south"); err == nil || !strings.Contains(err.Error(), "yardr edge findable on") {
		t.Fatalf("linking a yard that is not findable = %v", err)
	}
	south.edge(t, "findable", "on")

	ctx, other := context.Background(), airyKey(t)
	if _, err := north.st.AddPeer(ctx, store.Peer{Name: "south", Key: other}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := north.peer(t, "verify", "south"); err == nil || err.Error() != store.ReLinkLine("south") {
		t.Fatalf("verify of a peer with no encryption key = %v", err)
	}
	southKey, err := store.Load(south.a.cfg.PeerKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := north.peer(t, "link", edge+"/ada/south"); err == nil || !strings.Contains(err.Error(), other) || !strings.Contains(err.Error(), store.Public(southKey)) {
		t.Fatalf("a name with another key = %v, want both keys named", err)
	}

	out := north.must(t, "link", edge+"/ada/south", "--name", "attic")
	wantText(t, out, "peer attic added", "this yard is not findable, so attic was not asked", "edge findable on", "peer allow attic")
	var own store.Invite
	for l := range strings.Lines(out) {
		if inv, err := store.ParseInvite(l); err == nil {
			own = inv
		}
	}
	if own.URL != edge+"/peers/ada/north" || own.Public {
		t.Fatalf("the invite printed = %+v in:\n%s", own, out)
	}
	if n := len(south.asks(t)); n != 0 {
		t.Fatalf("a yard with no address asked %d times", n)
	}

	// north's signing key with an encryption key that is not north's, as a
	// host that serves the record could make it: other digits than north's.
	_, wrong, err := store.GenerateEnc()
	if err != nil {
		t.Fatal(err)
	}
	swapped := own
	swapped.Enc = wrong
	south.must(t, "add", "north", swapped.String())
	digits := north.digits(t, "attic")
	if got := south.digits(t, "north"); got == digits {
		t.Errorf("a swapped encryption key shows the same digits, %s", got)
	}
	south.must(t, "rm", "north")
	south.must(t, "add", "north", own.String())
	if got := south.digits(t, "north"); got != digits {
		t.Errorf("south shows %s, north %s", got, digits)
	}
}

// The invite of a yard that was looked up, typed at a terminal, links it with
// its mark, as the card does; show says what the mark means, until a URL is
// typed.
func TestPeerAddKeepsThePublicMark(t *testing.T) {
	t.Parallel()
	north := newCLIYard(t, "north")
	cliEnv(t, north)
	_, enc, err := store.GenerateEnc()
	if err != nil {
		t.Fatal(err)
	}
	inv := store.Invite{Name: "laptop", Key: airyKey(t), Enc: enc, URL: "https://my.example.com/peers/ada/laptop", Public: true}
	north.must(t, "add", "laptop", inv.String())
	if p, err := north.st.GetPeer(context.Background(), "laptop"); err != nil || !p.Public || p.URL != inv.URL {
		t.Fatalf("laptop as added = %+v, %v; want it marked", p, err)
	}
	const says = "called at a public address only"
	wantText(t, north.must(t, "show", "laptop"), inv.URL+" (looked up, and "+says+")")
	north.must(t, "set", "laptop", "--url", "http://10.0.0.5:8790")
	if out := north.must(t, "show", "laptop"); strings.Contains(out, says) {
		t.Fatalf("show of a peer whose URL was typed:\n%s", out)
	}
	// This yard's own invite is never marked: it is the operator's to give.
	if own := north.must(t, "invite", "--url", "https://my.example.com/peers/ada/north"); !strings.HasPrefix(own, "yardr-peer-2,") {
		t.Fatalf("peer invite printed %q", own)
	}
}
