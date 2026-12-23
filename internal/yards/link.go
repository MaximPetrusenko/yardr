package yards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/webfinger"
	"yardr.dev/yardr/internal/yardkey"
)

// PathLink is where a yard that is no peer yet asks to be linked by address:
// it signs {"address": "<its own>"} with its key, and this yard looks the
// address up to see that the key is that yard's. The ask makes no link and
// waits nowhere: it is told as peer_link_asked, and this yard's operator links
// the other with yardr peer link <address>, as the asker's did.
const PathLink = "/peers/link"

// What an ask is answered.
const (
	LinkLinked = "linked" // the asker is a peer here already
	LinkAsked  = "asked"  // its address holds, and this yard was told
)

// The bounds on what a stranger can cause, for a key costs nothing to make:
// what is read of an ask, how many addresses are looked up in linkHour for one
// host, for one key and in all, how long a result stands for the next ask of
// that address, and how many asks are told in linkDay.
const (
	maxLinkBody    = 4 << 10
	linkHour       = time.Hour
	linkHostLookup = 5
	linkKeyLookup  = 5
	linkAllLookup  = 60
	linkKept       = 5 * time.Minute
	linkDay        = 24 * time.Hour
	linkTold       = 32
)

// LinkStore is what taking an ask needs of the yard besides Store: the edge it
// is connected to, and its log.
type LinkStore interface {
	Settings(ctx context.Context) (map[string]string, error)
	LogEvent(ctx context.Context, bead, kind, actor string, data map[string]any) error
}

// linkAsks is what the receiver remembers of the asks it took, in memory
// alone: a server that restarts starts counting again.
type linkAsks struct {
	st LinkStore
	// lookup is webfinger's; a test's own counts what is looked up.
	lookup func(ctx context.Context, c webfinger.Client, address string) (store.Invite, error)

	mu sync.Mutex
	// looked are the lookups of the last linkHour, at most linkAllLookup.
	looked []linkLookup
	// kept is a whole address -> what looking it up said, for linkKept.
	kept map[string]linkResult
	// told is a key -> when its ask was logged, for linkDay.
	told map[string]time.Time
}

type linkLookup struct {
	at        time.Time
	host, key string
}

type linkResult struct {
	at  time.Time
	inv store.Invite
	err error
}

func newLinkAsks(st LinkStore) *linkAsks {
	return &linkAsks{st: st, kept: map[string]linkResult{}, told: map[string]time.Time{},
		lookup: func(ctx context.Context, c webfinger.Client, address string) (store.Invite, error) {
			return c.Lookup(ctx, address)
		}}
}

// errLinkLimit is an ask whose address is not looked up, since as many were
// as the limits allow.
var errLinkLimit = errors.New("over the limit on lookups")

// look is the invite of the yard at a, from the last lookup of that whole
// address or from a new one, which counts against the limits. A failure is
// kept as a success is, so that asking again costs no fetch either.
func (l *linkAsks) look(ctx context.Context, c webfinger.Client, a webfinger.Address, key string, now time.Time) (store.Invite, error) {
	if res, ok, err := l.take(a, key, now); ok || err != nil {
		return res.inv, errors.Join(err, res.err)
	}
	// The asker may hang up: the result is kept for the next ask all the
	// same, and must be of the address and not of the hanging up.
	inv, err := l.lookup(context.WithoutCancel(ctx), c, a.URL)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept[a.URL] = linkResult{at: now, inv: inv, err: err}
	return inv, err
}

// take is the kept result of a, or a place among the lookups for a new one.
func (l *linkAsks) take(a webfinger.Address, key string, now time.Time) (res linkResult, ok bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for address, res := range l.kept {
		if now.Sub(res.at) >= linkKept {
			delete(l.kept, address)
		}
	}
	if res, ok := l.kept[a.URL]; ok {
		return res, true, nil
	}
	recent, host, same := l.looked[:0], 0, 0
	for _, was := range l.looked {
		if now.Sub(was.at) >= linkHour {
			continue
		}
		recent = append(recent, was)
		if was.host == a.Host {
			host++
		}
		if was.key == key {
			same++
		}
	}
	l.looked = recent
	if len(recent) >= linkAllLookup || host >= linkHostLookup || same >= linkKeyLookup {
		return linkResult{}, false, errLinkLimit
	}
	l.looked = append(l.looked, linkLookup{at: now, host: a.Host, key: key})
	return linkResult{}, false, nil
}

// tell logs the ask of the yard inv, once a day for a key and linkTold times a
// day for all: past that nothing is logged, and the asker is not told.
func (l *linkAsks) tell(ctx context.Context, address string, inv store.Invite, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, at := range l.told {
		if now.Sub(at) >= linkDay {
			delete(l.told, key)
		}
	}
	if _, ok := l.told[inv.Key]; ok || len(l.told) >= linkTold {
		return nil
	}
	if err := l.st.LogEvent(ctx, "", "peer_link_asked", "yard", map[string]any{"address": address, "name": inv.Name, "key": inv.Key}); err != nil {
		return err
	}
	l.told[inv.Key] = now
	return nil
}

// link takes an ask to be linked. The key that signed is the asker's own word
// until its address, looked up, names the same key, so everything a stranger
// can do without one comes first and costs no lookup: the signature from the
// headers alone, as verify has it, then a small body. Until the signature
// holds an answer is a plain 401; after it each is signed, in clear, since the
// asker's encryption key is not known, and says one word.
func (rc *Receiver) link(w http.ResponseWriter, r *http.Request) {
	key, err := store.Load(rc.key)
	if err != nil {
		rc.reject(w, "", "no_key", http.StatusUnauthorized, err)
		return
	}
	asker, err := store.PeerSigKeyID(r.Header.Get(yardkey.HeaderSigInput))
	if err != nil {
		rc.reject(w, "", "unauthorized", http.StatusUnauthorized, err)
		return
	}
	desc, err := described(r)
	if err == nil && desc.To != store.Public(key) {
		err = fmt.Errorf("signed for %s, not for this yard", clipKey(desc.To))
	}
	if err == nil {
		err = yardkey.VerifyPeerRequest(asker, desc, r.Header.Get(yardkey.HeaderSigInput), r.Header.Get(yardkey.HeaderSignature), rc.now())
	}
	if err != nil {
		rc.reject(w, "", "unauthorized", http.StatusUnauthorized, err)
		return
	}
	answer := func(code int, field, word string) {
		body, _ := json.Marshal(map[string]string{field: word})
		writeSigned(w, key, desc, code, body)
	}
	refuse := func(code int, reason string, err error) {
		rc.log.Warn("peer link ask refused", "key", clipKey(asker), "reason", reason, "status", code, "err", err)
		answer(code, "refused", reason)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLinkBody))
	if err == nil && store.ContentDigest(body) != desc.Digest {
		err = errors.New("the body is not its signed digest")
	}
	var ask struct {
		Address string `json:"address"`
	}
	if err == nil {
		err = json.Unmarshal(body, &ask)
	}
	if err != nil {
		refuse(http.StatusBadRequest, "bad_request", err)
		return
	}
	if _, err := rc.st.PeerByKey(r.Context(), asker); err == nil {
		answer(http.StatusOK, "state", LinkLinked)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		refuse(http.StatusInternalServerError, "failed", err)
		return
	}
	settings, err := rc.asks.st.Settings(r.Context())
	if err != nil {
		refuse(http.StatusInternalServerError, "failed", err)
		return
	}
	// An edge setting this build does not read is no edge: the address is
	// then held to the rules of any other.
	edge, _, _ := store.EdgeOf(settings)
	finger := webfinger.Client{Edge: edge.URL}
	address, err := finger.Parse(ask.Address)
	if err != nil {
		refuse(http.StatusBadRequest, "bad_address", err)
		return
	}
	now := rc.now()
	inv, err := rc.asks.look(r.Context(), finger, address, asker, now)
	if err == nil && inv.Key != asker {
		err = fmt.Errorf("%s is the address of the key %s", address.URL, clipKey(inv.Key))
	}
	switch {
	case errors.Is(err, errLinkLimit):
		refuse(http.StatusTooManyRequests, "rate_limited", err)
		return
	case err != nil:
		refuse(http.StatusForbidden, "not_found_there", err)
		return
	}
	if err := rc.asks.tell(r.Context(), address.URL, inv, now); err != nil {
		refuse(http.StatusInternalServerError, "failed", err)
		return
	}
	answer(http.StatusAccepted, "state", LinkAsked)
}

// AskLink asks the yard p, as a lookup found it, to link this one, which is
// found at address: LinkLinked when p has this yard as a peer already, and
// LinkAsked when its operator has yet to add it. The answer is held to p's
// key, as any answer is.
func (c *Caller) AskLink(ctx context.Context, p store.Peer, address string) (string, error) {
	body, err := json.Marshal(map[string]string{"address": address})
	if err != nil {
		return "", err
	}
	ans, err := c.send(ctx, p, http.MethodPost, PathLink, body, maxLinkBody)
	if errors.Is(err, ErrUnsigned) {
		return "", fmt.Errorf("%s answered %d, %w: it is away, its yardr is from before links by address, the clocks are more than %s apart, or something between the two answered",
			p.Name, ans.status, ErrUnsigned, yardkey.MaxSkew)
	} else if err != nil {
		return "", err
	}
	var said struct {
		State string `json:"state"`
	}
	_ = json.Unmarshal(ans.wire, &said)
	switch {
	case ans.status == http.StatusOK && said.State == LinkLinked, ans.status == http.StatusAccepted && said.State == LinkAsked:
		return said.State, nil
	case ans.status == http.StatusForbidden:
		return "", fmt.Errorf("%s refused it (403): looking up %s did not show it this yard's key", p.Name, address)
	case ans.status == http.StatusTooManyRequests:
		return "", fmt.Errorf("%s takes no more asks for now (429): ask again in an hour", p.Name)
	}
	return "", fmt.Errorf("%s answered %d", p.Name, ans.status)
}
