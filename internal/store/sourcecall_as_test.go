package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// asYard is crmYard with the crew member yardmaster and the users ada and
// bia, ada's credential holding the token the stand-in takes while the
// source's file holds a wrong one: a call that succeeds as ada read ada's
// file, and a plain call still reads the source's.
func asYard(t *testing.T, s store.API) context.Context {
	t.Helper()
	ctx := crmYard(t, s)
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "bia"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.KeyUserCredential(ctx, "ada", "crm", map[string]string{"CRM_TOKEN": crmToken}, "ada"); err != nil {
		t.Fatal(err)
	}
	wrong := filepath.Join(t.TempDir(), "crm.env")
	if err := os.WriteFile(wrong, []byte("CRM_TOKEN=tok-wrong-not-to-be-seen\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSource(ctx, "crm", store.SourceEnvFile, wrong, "jo"); err != nil {
		t.Fatal(err)
	}
	return ctx
}

// crewPane is the context of the test process in the crew member's pane,
// whose handle names it.
func crewPane(t *testing.T, s store.API, ctx context.Context, crew string) context.Context {
	t.Helper()
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CrewStartedFor(ctx, crew, "", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	return store.WithCaller(ctx, me)
}

// conversation is the context of the test process in the pane of user's
// conversation with the crew member yardmaster, which has one with ada and
// one with bia.
func conversation(t *testing.T, s store.API, ctx context.Context, user string) context.Context {
	t.Helper()
	serveYardmaster(t, s, ctx, "", map[string]string{"ada": "/tmp/ada.env", "bia": "/tmp/bia.env"})
	pane, shell := paneCtx(t, ctx)
	if err := s.CrewStartingFor(ctx, "yardmaster", user, shell); err != nil {
		t.Fatal(err)
	}
	return pane
}

// A call as a user from a granted crew member reads the user's file and
// its event names as beside by, with neither the credential nor the answer
// in any event. A bare call from the as-only grantee is refused, a caller
// without the as grant is refused with the command that grants it, the
// operator tries any set-up user, and a user the yard does not have is
// refused before anything is recorded.
//
// The crew member's calls come from ada's conversation, and the others' from
// no pane: the owning store, not the socket's client, which has the test
// process, and so that pane, as the caller of every call.
func TestSourceCallAsAUser(t *testing.T) {
	t.Parallel()
	_, s := storetest.NewOwned(t)
	ctx := asYard(t, s)
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "clerk", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	to := store.Grantee{Crew: "yardmaster"}
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, to, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	pane := conversation(t, s, ctx, "ada")

	res, err := s.CallSource(pane, store.SourceCall{Source: "crm", Call: "customer", As: "ada", Actor: "yardmaster", Params: map[string]string{"id": "4711"}})
	if err != nil || string(res.Answer) != `{"id":"4711","name":"Ada","plan":"pro"}` {
		t.Fatalf("a call as ada = %+v, %v", res, err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"by":"crew member yardmaster"`) || !strings.Contains(data, `"as":"ada"`) ||
		!strings.Contains(data, `"crew":"yardmaster"`) || !strings.Contains(data, `"status":200`) {
		t.Fatalf("its event = %s", data)
	}

	// A bare call from the as-only grantee is refused, and names no user.
	_, err = s.CallSource(pane, store.SourceCall{Source: "crm", Call: "customer", Actor: "yardmaster", Params: map[string]string{"id": "1"}})
	if err == nil || !strings.Contains(err.Error(), "crew member yardmaster is not granted it; the operator grants it with: yardr source grant crm customer --crew yardmaster") {
		t.Fatalf("a bare call on an as grant alone = %v", err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":"not_granted"`) || strings.Contains(data, `"as"`) {
		t.Fatalf("its event = %s", data)
	}

	// A caller without the as grant is refused with the command that
	// grants it.
	_, err = s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "customer", As: "ada", Actor: "clerk", Params: map[string]string{"id": "1"}})
	if err == nil || !strings.Contains(err.Error(), "crew member clerk is not granted it as ada; ada grants it with: yardr source grant crm customer --crew clerk --as ada") {
		t.Fatalf("a call as ada without the as grant = %v", err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":"not_granted"`) || !strings.Contains(data, `"as":"ada"`) {
		t.Fatalf("its event = %s", data)
	}

	// The operator tries any set-up user.
	if res, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: "ada", Actor: "jo"}); err != nil || string(res.Answer) != `{"id":"app"}` {
		t.Fatalf("the operator as ada = %+v, %v", res, err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"by":"the operator jo"`) || !strings.Contains(data, `"as":"ada"`) {
		t.Fatalf("its event = %s", data)
	}

	// A user the yard does not have is refused before anything is
	// recorded, like a call the source does not have.
	n := len(calls(t, s))
	_, err = s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: "eve", Actor: "jo"})
	if !errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), "user eve") {
		t.Fatalf("a call as a user the yard does not have = %v", err)
	}
	if got := len(calls(t, s)); got != n {
		t.Fatalf("the refused user left %d events, want %d", got, n)
	}

	// Without --as nothing changes: the plain call reads the source's
	// own file, whose wrong token the service refuses.
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, to, "", "jo"); err != nil {
		t.Fatal(err)
	}
	if res, err := s.CallSource(pane, store.SourceCall{Source: "crm", Call: "ping", Actor: "yardmaster"}); err != nil || res.Status != 401 {
		t.Fatalf("a plain call on the source's wrong token = %+v, %v", res, err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":401`) || strings.Contains(data, `"as"`) {
		t.Fatalf("its event = %s", data)
	}

	all, _ := json.Marshal(calls(t, s))
	if strings.Contains(string(all), crmToken) || strings.Contains(string(all), "tok-wrong") || strings.Contains(string(all), "Ada") {
		t.Fatalf("an event has a credential or the answer in it: %s", all)
	}

	t.Run("conversation scope", testSourceCallAsServesTheConversationsUser)
	t.Run("one-user line session", testSourceCallAsFromTheLineOfAYardOfOne)
}

// A call as a user from the pane of their conversation with the granted crew
// member is the crew member's, whatever actor it names: the pane's crew
// member, naming the operator, calls as ada on its as grant. The owning
// store, not the socket's client, so the pane is the test's own in both
// modes.
func TestSourceCallAsAUserFromACrewPane(t *testing.T) {
	t.Parallel()
	_, s := storetest.NewOwned(t)
	ctx := asYard(t, s)
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, store.Grantee{Crew: "yardmaster"}, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	pane := conversation(t, s, ctx, "ada")

	res, err := s.CallSource(pane, store.SourceCall{Source: "crm", Call: "customer", As: "ada", Actor: "jo", Params: map[string]string{"id": "4711"}})
	if err != nil || string(res.Answer) != `{"id":"4711","name":"Ada","plan":"pro"}` {
		t.Fatalf("a call as ada from her conversation's pane = %+v, %v", res, err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"by":"crew member yardmaster"`) || !strings.Contains(data, `"as":"ada"`) {
		t.Fatalf("its event = %s", data)
	}
}

// A call as a user whose file sets none of the names is refused with the
// file, what it does not set and the card that gives them; a user with no
// file is refused with the names and the card. A session of a granted
// group calls as the user on a bead of theirs.
func TestSourceCallAsWithoutTheNames(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := asYard(t, s)
	other := filepath.Join(t.TempDir(), "bia.env")
	if err := os.WriteFile(other, []byte("OTHER=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetUser(ctx, "bia", map[string]string{store.UserEnvFile: other}, "jo"); err != nil {
		t.Fatal(err)
	}

	_, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: "bia", Actor: "jo"})
	if err == nil || !strings.Contains(err.Error(), "source crm, call ping: env_file "+other+" does not set CRM_TOKEN") ||
		!strings.Contains(err.Error(), `yardr bead ask <bead> - --secret crm --as bia, with the question and where to get it on stdin, asks bia for it`) {
		t.Fatalf("a file without the names = %v", err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":"no_credential"`) || !strings.Contains(data, `"as":"bia"`) {
		t.Fatalf("its event = %s", data)
	}

	// No file at all: the names unprompted, and the card.
	if _, err := s.AddUser(ctx, "cob", "jo"); err != nil {
		t.Fatal(err)
	}
	_, err = s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: "cob", Actor: "jo"})
	if err == nil || !strings.Contains(err.Error(), "CRM_TOKEN is not set for cob: ") || !strings.Contains(err.Error(), "--secret crm --as cob") {
		t.Fatalf("a user with no file = %v", err)
	}

	// A session of a granted group calls as the user, on a bead of theirs.
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, store.Grantee{Group: "builders"}, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	b, sess := sessionFor(t, s, "builders", "ada")
	res, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "customer", As: "ada", Session: sess.ID, Actor: "x", Params: map[string]string{"id": "7"}})
	if err != nil || string(res.Answer) != `{"id":"7","name":"Ada","plan":"pro"}` {
		t.Fatalf("a session's call as ada = %+v, %v", res, err)
	}
	ev, data := lastCall(t, s)
	if !strings.Contains(data, `"session":"`+sess.ID+`"`) || !strings.Contains(data, `"group":"builders"`) || !strings.Contains(data, `"as":"ada"`) {
		t.Fatalf("its event = %s", data)
	}
	if got, _ := s.GetBead(ctx, *ev.Bead); got == nil || got.ID != b.ID {
		t.Fatalf("its event is on %v, want %s", got, b.ID)
	}

	t.Run("bead originator scope", testSourceCallAsServesTheBeadsOriginator)
	t.Run("a conversation's follow-up", testSourceCallAsOnAConversationsFollowUp)
}

// What a caller may call lists each call as its command: a plain call
// where its plain grant covers it, and beside it the call as the user the
// caller serves, where a grant as them covers it. The line session serves
// nobody in a yard of three, and a bead's session its originator alone. The
// operator's list stays plain.
func TestSourceCallAsLists(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := crmYard(t, s)
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "bia"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	// The crew member and the group hold the same three grants.
	for _, to := range []store.Grantee{{Crew: "yardmaster"}, {Group: "builders"}} {
		if _, err := s.GrantSource(ctx, "crm", "customer", to, "", "jo"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GrantSource(ctx, "crm", store.GrantRead, to, "ada", "ada"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GrantSource(ctx, "crm", "customer", to, "bia", "bia"); err != nil {
			t.Fatal(err)
		}
	}
	may, err := s.SourceCalls(ctx, "", "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := callLines(may), "yardr call crm customer id=<string> [note=<string>]"; got != want {
		t.Fatalf("the line session's callables = %q, want %q", got, want)
	}

	// The operator may make any call as any user, and lists each plainly.
	omay, err := s.SourceCalls(ctx, "", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if len(omay.Calls) != 5 {
		t.Fatalf("the operator lists %d calls, want every call plainly", len(omay.Calls))
	}
	for _, c := range omay.Calls {
		if c.As != "" || strings.Contains(c.Line(), "--as") {
			t.Fatalf("the operator lists %+v", c)
		}
	}

	// A session's brief names the reads as its bead's originator beside
	// the plain call, no update among them, and nothing as anyone else.
	_, sess := sessionFor(t, s, "builders", "ada")
	smay, err := s.SessionCalls(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"yardr call crm ping --as ada",
		"yardr call crm customer id=<string> [note=<string>]",
		"yardr call crm customer --as ada id=<string> [note=<string>]",
		"yardr call crm moved --as ada",
		"yardr call crm big --as ada",
	}, "\n")
	if got := callLines(smay); got != want {
		t.Fatalf("the callables of the session on ada's bead = %q, want %q", got, want)
	}
}

// callLines are the calls of may as their commands, one to a line.
func callLines(may *store.Callables) string {
	var lines []string
	for _, c := range may.Calls {
		lines = append(lines, c.Line())
	}
	return strings.Join(lines, "\n")
}

// The hourly limits stay per caller: a session's plain calls and its calls
// as its bead's originator share the one budget.
func TestSourceCallAsSharesTheCallersBudget(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := crmYard(t, s)
	if _, err := s.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.KeyUserCredential(ctx, "ada", "crm", map[string]string{"CRM_TOKEN": crmToken}, "ada"); err != nil {
		t.Fatal(err)
	}
	to := store.Grantee{Group: "builders"}
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, to, "", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, to, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	_, sess := sessionFor(t, s, "builders", "ada")
	if _, err := s.SetSource(ctx, "crm", store.SourceCallsPerHour, "2", "jo"); err != nil {
		t.Fatal(err)
	}
	call := func(as string) error {
		_, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: as, Session: sess.ID, Actor: "x"})
		return err
	}
	if err := call(""); err != nil {
		t.Fatalf("a plain call: %v", err)
	}
	if err := call("ada"); err != nil {
		t.Fatalf("a call as ada: %v", err)
	}
	err := call("ada")
	if err == nil || !strings.Contains(err.Error(), "session "+sess.ID+" of group builders has made the 2 calls of the source it has in 1h0m0s") {
		t.Fatalf("the third call, as ada over a shared budget = %v", err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":"limit"`) || !strings.Contains(data, `"as":"ada"`) {
		t.Fatalf("its event = %s", data)
	}
}

// An update left pending as ada is not taken for the same caller's same
// call with the same parameters as bia: each is sent under its own
// idempotency key. A second try as ada takes ada's key again. One session
// makes them all, its bead given to each user before the calls as them.
func TestSourceUpdateAsAUserHasItsOwnKey(t *testing.T) {
	// Sequential: source.Timeout is package-global; keep it long enough for
	// context cancellation after the stand-in has taken the first update.
	was := source.Timeout
	t.Cleanup(func() { source.Timeout = was })
	source.Timeout = time.Hour
	s := storetest.New(t)
	ctx, crm := updateYard(t, s)
	for _, u := range []string{"ada", "bia"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.KeyUserCredential(ctx, u, "crm", map[string]string{"CRM_UPDATE_TOKEN": crmUpdateToken}, u); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GrantSource(ctx, "crm", "note", store.Grantee{Group: "support"}, u, u); err != nil {
			t.Fatal(err)
		}
	}
	b, sess := sessionFor(t, s, "support", "ada")
	give := func(user string) {
		t.Helper()
		if _, err := s.UpdateBead(ctx, b.ID, store.BeadPatch{Originator: &user}, store.Expect{}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	note := func(ctx context.Context, as, text string) (*store.SourceAnswer, error) {
		return s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "note", As: as, Session: sess.ID, Actor: "x", Params: map[string]string{"id": "7", "text": text}})
	}

	taken := crm.HoldNote() // the service takes the note and holds its answer
	callCtx, cancel := context.WithCancel(ctx)
	type callResult struct {
		answer *store.SourceAnswer
		err    error
	}
	done := make(chan callResult, 1)
	go func() {
		answer, err := note(callCtx, "ada", "called back")
		done <- callResult{answer: answer, err: err}
	}()
	select {
	case <-taken:
	case <-time.After(5 * time.Second):
		cancel()
		<-done
		t.Fatal("the stand-in did not take ada's update")
	}
	cancel()
	first := <-done
	if first.err == nil || !strings.Contains(first.err.Error(), "context canceled") {
		t.Fatalf("the held update as ada = %+v, %v", first.answer, first.err)
	}
	if notes, asked := crm.CustomerNotes(), crm.NotesAsked(); len(notes) != 1 || asked != 1 {
		t.Fatalf("the stand-in has not taken ada's update: %+v, asked %d times", notes, asked)
	}
	give("bia")
	if _, err := note(ctx, "bia", "called back"); err != nil {
		t.Fatalf("the same call as bia = %v", err)
	}
	notes := crm.CustomerNotes()
	if len(notes) != 2 || notes[0].Key == notes[1].Key {
		t.Fatalf("two users' same call: the service has %+v", notes)
	}
	if _, data := lastCall(t, s); strings.Contains(data, `"attempt"`) {
		t.Fatalf("bia's call taken for ada's retry: %s", data)
	}
	// A second try as ada takes ada's key again: the service writes
	// nothing more.
	give("ada")
	res, err := note(ctx, "ada", "called back")
	if err != nil || string(res.Answer) != `{"customer":"7","id":"n1"}` {
		t.Fatalf("the same call as ada again = %+v, %v", res, err)
	}
	// Its event is found by its values, not taken as the newest: over the
	// socket the client returns from the first call as it is cancelled, while
	// the server ends that call once it has seen the client go, so the event
	// of the first call can come after this one's. An event carries an
	// attempt only where an update was sent again, so the one that does is
	// this call's, and no other may.
	var retried []string
	for _, e := range calls(t, s) {
		if raw, _ := json.Marshal(e.Data); strings.Contains(string(raw), `"attempt"`) {
			retried = append(retried, string(raw))
		}
	}
	if len(retried) != 1 || !strings.Contains(retried[0], `"status":201`) || !strings.Contains(retried[0], `"attempt":2`) || !strings.Contains(retried[0], `"as":"ada"`) {
		t.Fatalf("the events of an update sent again = %v, want ada's second try, answered 201", retried)
	}
	if notes, asked := crm.CustomerNotes(), crm.NotesAsked(); len(notes) != 2 || asked != 3 {
		t.Fatalf("after ada's retry the service has %+v, asked %d times", notes, asked)
	}
}

// countedCRM puts the source crm of asYard against a stand-in that counts
// the requests it is sent, and grants the crew member and the group builders
// its reads as ada.
func countedCRM(t *testing.T, s store.API, ctx context.Context) *atomic.Int64 {
	t.Helper()
	hits, api := new(atomic.Int64), crm(t).Config.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	if _, err := s.PutSource(ctx, "crm.yaml", strings.Replace(crmCalls, "BASE", srv.URL, 1), "jo"); err != nil {
		t.Fatal(err)
	}
	for _, to := range []store.Grantee{{Crew: "yardmaster"}, {Group: "builders"}} {
		if _, err := s.GrantSource(ctx, "crm", store.GrantRead, to, "ada", "ada"); err != nil {
			t.Fatal(err)
		}
	}
	return hits
}

// refusedAs holds that call as user is refused as not granted, in words that
// hold each of want and offer no new grant, with nothing sent.
func refusedAs(t *testing.T, s store.API, hits *atomic.Int64, call func(as string) error, user string, want ...string) {
	t.Helper()
	before := hits.Load()
	err := call(user)
	if err == nil {
		t.Fatalf("a call as %s was made", user)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("a call as %s = %v, want %q in it", user, err, w)
		}
	}
	if strings.Contains(err.Error(), "yardr source grant") {
		t.Errorf("the refusal offers a grant that stands: %v", err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":"not_granted"`) || !strings.Contains(data, `"as":"`+user+`"`) {
		t.Errorf("its event = %s", data)
	}
	if n := hits.Load() - before; n != 0 {
		t.Errorf("the refused call sent the service %d requests", n)
	}
}

// A grant as ada to a crew member is usable from ada's conversation with it
// and from nowhere else: not from bia's, and not from the line session of a
// yard with more than one person. It is listed where it is usable. One test
// process is one pane, so each caller has a yard of its own, on the owning
// store.
func testSourceCallAsServesTheConversationsUser(t *testing.T) {
	for _, c := range []struct {
		name    string
		pane    func(t *testing.T, s store.API, ctx context.Context) context.Context
		refused []string // "" words where the call is made
	}{
		{name: "ada's conversation", pane: func(t *testing.T, s store.API, ctx context.Context) context.Context {
			return conversation(t, s, ctx, "ada")
		}},
		{name: "bia's conversation", pane: func(t *testing.T, s store.API, ctx context.Context) context.Context {
			return conversation(t, s, ctx, "bia")
		}, refused: []string{"this is bia's conversation with crew member yardmaster", "ada's own conversation"}},
		{name: "the line session", pane: func(t *testing.T, s store.API, ctx context.Context) context.Context {
			return crewPane(t, s, ctx, "yardmaster")
		}, refused: []string{"the yard has more than one person", "yardr crew set yardmaster env_for_ada=<file>"}},
		{name: "no pane", pane: func(t *testing.T, s store.API, ctx context.Context) context.Context {
			return ctx
		}, refused: []string{"the yard has more than one person", "yardr crew set yardmaster env_for_ada=<file>"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, s := storetest.NewOwned(t)
			ctx := asYard(t, s)
			hits := countedCRM(t, s, ctx)
			pane := c.pane(t, s, ctx)
			call := func(as string) error {
				res, err := s.CallSource(pane, store.SourceCall{Source: "crm", Call: "ping", As: as, Actor: "yardmaster"})
				if err == nil && string(res.Answer) != `{"id":"app"}` {
					t.Errorf("a call as %q = %+v, want the answer to ada's credential", as, res)
				}
				return err
			}
			if err := call(""); err == nil || !strings.Contains(err.Error(), "crew member yardmaster is not granted it; the operator grants it with: ") {
				t.Errorf("a plain call on the as grant alone = %v", err)
			}
			want := ""
			if c.refused != nil {
				refusedAs(t, s, hits, call, "ada", c.refused...)
			} else {
				if err := call("ada"); err != nil || hits.Load() != 1 {
					t.Errorf("a call as ada = %v, with %d requests sent", err, hits.Load())
				}
				want = "yardr call crm ping --as ada\nyardr call crm customer --as ada id=<string> [note=<string>]\nyardr call crm moved --as ada\nyardr call crm big --as ada"
			}
			may, err := s.SourceCalls(pane, "", "yardmaster")
			if err != nil {
				t.Fatal(err)
			}
			if got := callLines(may); got != want {
				t.Errorf("callables = %q, want %q", got, want)
			}
		})
	}
}

// A follow-up that bia's conversation files on ada's bead is bia's, so the
// session that works it makes no call as ada on the grant ada's own beads
// use. The owning store, not the socket's client, so that the claim is not
// the pane's.
func testSourceCallAsOnAConversationsFollowUp(t *testing.T) {
	_, s := storetest.NewOwned(t)
	ctx := asYard(t, s)
	hits := countedCRM(t, s, ctx)
	if _, err := s.GrantSource(ctx, "crm", store.GrantRead, store.Grantee{Group: "builders"}, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	adas, err := s.CreateBead(ctx, store.NewBead{Title: "ada's", Depot: "yard"}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(conversation(t, s, ctx, "bia"), store.NewBead{Title: "more of it", Depot: "yard", Stage: "new", DiscoveredFrom: adas.ID}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Claim(ctx, b.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	refusedAs(t, s, hits, func(as string) error {
		_, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: as, Session: sess.ID, Actor: "x"})
		return err
	}, "ada", "bead "+b.ID+" is for bia")
}

// The line session serves the one person of a yard that has no other, with
// no conversation kept, and nobody once there is a second: the grant stays
// on record and is neither usable nor listed.
func testSourceCallAsFromTheLineOfAYardOfOne(t *testing.T) {
	s := storetest.New(t)
	ctx := crmYard(t, s)
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.KeyUserCredential(ctx, "jo", "crm", map[string]string{"CRM_TOKEN": crmToken}, "jo"); err != nil {
		t.Fatal(err)
	}
	to := store.Grantee{Crew: "yardmaster"}
	if _, err := s.GrantSource(ctx, "crm", "ping", to, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GrantSource(ctx, "crm", "customer", to, "", "jo"); err != nil {
		t.Fatal(err)
	}
	const plain = "yardr call crm customer id=<string> [note=<string>]"
	holds := func(want string) {
		t.Helper()
		may, err := s.SourceCalls(ctx, "", "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		if got := callLines(may); got != want {
			t.Fatalf("callables = %q, want %q", got, want)
		}
		if _, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "customer", Actor: "yardmaster", Params: map[string]string{"id": "1"}}); err != nil {
			t.Fatalf("a plain call = %v", err)
		}
	}
	call := func() error {
		_, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: "jo", Actor: "yardmaster"})
		return err
	}
	if err := call(); err != nil {
		t.Fatalf("a call as the yard's one person = %v", err)
	}
	holds("yardr call crm ping --as jo\n" + plain)

	if _, err := s.AddUser(ctx, "bia", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := call(); err == nil || !strings.Contains(err.Error(), "the yard has more than one person") || !strings.Contains(err.Error(), "env_for_jo=<file>") {
		t.Fatalf("a call as jo in a yard of two = %v", err)
	}
	if _, data := lastCall(t, s); !strings.Contains(data, `"status":"not_granted"`) {
		t.Fatalf("its event = %s", data)
	}
	holds(plain)
	if gs, err := s.SourceGrants(ctx, "crm"); err != nil || len(gs) != 2 {
		t.Fatalf("the grants after a second person came = %+v, %v; want both", gs, err)
	}
}

// A grant as ada to a group is usable by its session on a bead of ada's, and
// not on bia's. A bead that names no originator is the operator's: it serves
// a grant as jo and not ada's.
func testSourceCallAsServesTheBeadsOriginator(t *testing.T) {
	s := storetest.New(t)
	// Filed before the yard has an operator, it names no originator, and
	// what is discovered from it names none either.
	nobodys, err := s.CreateBead(context.Background(), store.NewBead{Title: "before"}, "x")
	if err != nil {
		t.Fatal(err)
	}
	ctx := asYard(t, s)
	hits := countedCRM(t, s, ctx)
	if _, err := s.KeyUserCredential(ctx, "jo", "crm", map[string]string{"CRM_TOKEN": crmToken}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GrantSource(ctx, "crm", "ping", store.Grantee{Group: "builders"}, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	const (
		asAda = "yardr call crm ping --as ada\nyardr call crm customer --as ada id=<string> [note=<string>]\nyardr call crm moved --as ada\nyardr call crm big --as ada"
		asJo  = "yardr call crm ping --as jo"
	)
	for _, c := range []struct {
		bead            store.NewBead
		originator      string
		serves, refuses string
		whose, lists    string
	}{
		{store.NewBead{For: "ada"}, "ada", "ada", "jo", "ada", asAda},
		{store.NewBead{For: "bia"}, "bia", "", "ada", "bia", ""},
		{store.NewBead{DiscoveredFrom: nobodys.ID}, "", "jo", "ada", "jo", asJo},
	} {
		b, sess := sessionOn(t, s, "builders", c.bead)
		if b.Originator != c.originator {
			t.Fatalf("the bead's originator is %q, want %q", b.Originator, c.originator)
		}
		call := func(as string) error {
			_, err := s.CallSource(ctx, store.SourceCall{Source: "crm", Call: "ping", As: as, Session: sess.ID, Actor: "x"})
			return err
		}
		if err := call(""); err == nil || !strings.Contains(err.Error(), "group builders is not granted it; the operator grants it with: ") {
			t.Errorf("a plain call on a bead for %q = %v", c.originator, err)
		}
		if c.serves != "" {
			if err := call(c.serves); err != nil {
				t.Errorf("a call as %s on a bead for %q = %v", c.serves, c.originator, err)
			}
		}
		refusedAs(t, s, hits, call, c.refuses, "bead "+b.ID+" is for "+c.whose, "a session of group builders on a bead for "+c.refuses)
		may, err := s.SessionCalls(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := callLines(may); got != c.lists {
			t.Errorf("the callables on a bead for %q = %q, want %q", c.originator, got, c.lists)
		}
	}
}
