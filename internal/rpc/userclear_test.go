package rpc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/cards"
	"yardr.dev/yardr/internal/depotfile"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
)

// A save of a stage file and a save of a depot's flow are held to an
// approval's rule for the operator's device token that goes with them: over
// https or from the yard's own machine, from no request whose proxy says it
// came in plain, and from the router's peer never. Down the link from the
// edge a call is taken where the edge could not misuse the token: on a hosted
// yard, or when the call came sealed. hosted is asked for a call that came down
// the link and is not sealed, once, and for no other: not off the link, and not
// for a sealed call, which any yard takes.
func TestStageWriteInTheClear(t *testing.T) {
	const (
		fromProxyInPlain = "the proxy in front of the yard says this request came to it in plain HTTP"
		fromElsewhere    = "this request reached the yard's listener in plain HTTP from another machine"
		notSealed        = "does not cross the edge in a call that is not sealed: this request came down the link from the edge"
		fixes            = "Send it from a sealed device (pairing the device with the QR makes it one), or "
		crossed          = "yardr user device rm"
	)
	for _, c := range []struct {
		name   string
		remote string
		header string // X-Forwarded-Proto, when there is one
		sealed bool
		hosted bool
		want   string // "" where the call is taken, else what its refusal says
		asked  int    // how many times hosted was asked
	}{
		{"from the yard's own machine", "127.0.0.1:40000", "", false, false, "", 0},
		{"from the yard's own machine, over https", "[::1]:40000", "https", false, false, "", 0},
		{"from the yard's own machine, hosted", "127.0.0.1:40000", "", false, true, "", 0},
		{"from the yard's own machine, behind a proxy that says plain", "127.0.0.1:40000", "http", false, false, fromProxyInPlain, 0},
		{"from the yard's own machine, behind a proxy that says plain and https", "127.0.0.1:40000", "https, http", false, false, fromProxyInPlain, 0},
		{"from another machine", "203.0.113.9:40000", "", false, false, fromElsewhere, 0},
		{"from another machine that says https", "203.0.113.9:40000", "https", false, false, fromElsewhere, 0},
		{"from another machine, hosted", "203.0.113.9:40000", "https", false, true, fromElsewhere, 0},
		{"down the link, plain, on a yard that is not hosted", linkRemoteAddr, "", false, false, notSealed, 1},
		{"down the link, plain, on a hosted yard", linkRemoteAddr, "", false, true, "", 1},
		{"down the link, plain, on a hosted yard behind a proxy that says plain", linkRemoteAddr, "http", false, true, fromProxyInPlain, 1},
		{"down the link, sealed, on a yard that is not hosted", linkRemoteAddr, "", true, false, "", 0},
		{"down the link, sealed, on a hosted yard", linkRemoteAddr, "", true, true, "", 0},
		{"down the link, sealed, behind a proxy that says plain", linkRemoteAddr, "http", true, false, fromProxyInPlain, 0},
	} {
		for _, call := range []struct{ name, here string }{
			{"PutStageFile", "yardr flow set-stage"},
			{"DepotFile", "read it on the yard's machine, or edit and commit the file in its repository there."},
			{"PutDepotFlow", "yardr flow set"},
			{"PutPrompt", "yardr group set <group> prompt=<file>"},
			{"PutGroupSettings", "yardr group set <group> model=<model>"},
			{"PutCrewSettings", "yardr crew set <name> model=<model>"},
			{"PutRoute", "yardr route set <id> --group <group>"},
			{"SetSwitch", "yardr settings set <switch> <value>"},
		} {
			t.Run(c.name+"/"+call.name, func(t *testing.T) {
				r := httptest.NewRequest(http.MethodPost, "/user/call/"+call.name, nil)
				r.RemoteAddr = c.remote
				if c.header != "" {
					r.Header.Set("X-Forwarded-Proto", c.header)
				}
				if c.sealed {
					r = r.WithContext(context.WithValue(r.Context(), e2eSessionKey{}, &e2eSession{}))
				}
				asked := 0
				got := inTheClear(r, call.name, "", func() bool { asked++; return c.hosted }, false)
				if asked != c.asked {
					t.Errorf("hosted was asked %d times, want %d", asked, c.asked)
				}
				if c.want == "" {
					if got != "" {
						t.Errorf("the call is refused: %q", got)
					}
					return
				}
				where := "`" + call.here + "`"
				if call.name == "DepotFile" {
					where = call.here
				}
				for _, want := range []string{c.want, where, crossed} {
					if !strings.Contains(got, want) {
						t.Errorf("the refusal is %q, want it to say %q", got, want)
					}
				}
				if c.want == notSealed {
					for _, want := range []string{fixes, "The edge saw the device's token with it"} {
						if !strings.Contains(got, want) {
							t.Errorf("the refusal is %q, want it to say %q", got, want)
						}
					}
				}
			})
		}
	}
}

// A refusal that gives its fix after "or" reads on from it, so the fix starts
// in lower case: "..., or read it on the yard's machine." The two refusals that
// do are the one for a request from another machine and the one for a request
// behind a proxy that says plain. The refusal down the link has no "or" and
// says the same words as a sentence of its own, where they keep their capital;
// the grant list, the telemetry preview and the telemetry switch's change have
// such a refusal, which makes each of them a constant used both ways.
func TestRefusalsGiveTheFixAfterOrInLowerCase(t *testing.T) {
	const here = "read it on the yard's machine"
	for _, call := range []struct{ name, fix string }{
		{"Teammates", here + "."},
		{"LoginCode", here + "."},
		{"UninviteTeammate", "file it on the yard's machine."},
		{"InviteTeammate", "file it on the yard's machine."},
		{"ProviderStep", "file it on the yard's machine."},
		{"IdentityHeldPayloads", "read them on the yard's machine."},
		{"HookPayload", here + " (`yardr hook show <seq>`)."},
		{"Limits", "read them on the yard's machine (`yardr limits`)."},
		{"SourceGrants", here + " (`yardr source grants`)."},
		{"SessionScreen", here + "."},
		{"SessionAction", here + "."},
		{"Line", here + "."},
		{"ReadyStages", here + "."},
		{"Groups", here + " (`yardr group list`)."},
		{"Routes", here + " (`yardr route list`)."},
		{"Providers", here + "."},
		{"ProviderStatus", here + "."},
		{"SourceStatus", here + "."},
		{"TelemetryShow", here + " (`yardr telemetry show`)."},
		{"TelemetrySet", "change it on the yard's machine (`yardr telemetry on` or `yardr telemetry off`)."},
	} {
		for _, c := range []struct{ name, remote, proto string }{
			{"from another machine", "203.0.113.9:40000", ""},
			{"behind a proxy that says plain", "127.0.0.1:40000", "http"},
		} {
			t.Run(call.name+"/"+c.name, func(t *testing.T) {
				got := inTheClear(clearRequest(c.remote, c.proto), call.name, "", doesNotCross, false)
				if want := ", or " + call.fix; !strings.Contains(got, want) {
					t.Errorf("the refusal is %q, want it to say %q", got, want)
				}
			})
		}
	}
	// The calls that share the teammates' rule give the same fix down the link,
	// where a proxy that says plain is the one refusal that has an "or".
	for _, call := range []struct{ name, fix string }{
		{"LoginCode", here + "."},
		{"UninviteTeammate", "file it on the yard's machine."},
		{"InviteTeammate", "file it on the yard's machine."},
		{"ProviderStep", "file it on the yard's machine."},
		{"IdentityHeldPayloads", "read them on the yard's machine."},
		{"HookPayload", here + " (`yardr hook show <seq>`)."},
		{"Line", here + "."},
		{"ReadyStages", here + "."},
		{"Groups", here + " (`yardr group list`)."},
		{"Routes", here + " (`yardr route list`)."},
		{"Providers", here + "."},
		{"ProviderStatus", here + "."},
		{"SourceStatus", here + "."},
		{"Limits", "read them on the yard's machine (`yardr limits`)."},
	} {
		t.Run(call.name+"/down the link behind a proxy that says plain", func(t *testing.T) {
			got := inTheClear(clearRequest(linkRemoteAddr, "http"), call.name, "", doesNotCross, false)
			if want := ", or " + call.fix; !strings.Contains(got, want) {
				t.Errorf("the refusal is %q, want it to say %q", got, want)
			}
		})
	}
	for _, call := range []struct{ name, sentence string }{
		{"SourceGrants", "Read it on the yard's machine (`yardr source grants`)."},
		{"TelemetryShow", "Read it on the yard's machine (`yardr telemetry show`)."},
		{"TelemetrySet", "Change it on the yard's machine (`yardr telemetry on` or `yardr telemetry off`)."},
	} {
		t.Run(call.name+"/down the link", func(t *testing.T) {
			got := inTheClear(clearRequest(linkRemoteAddr, ""), call.name, "", doesNotCross, false)
			if want := "from the edge. " + call.sentence; !strings.Contains(got, want) {
				t.Errorf("the refusal is %q, want it to say %q", got, want)
			}
		})
	}
}

// Neither providers call, nor the sources' status, carries a secret or
// approves anything, so each is refused in words that name it and say nothing
// of a secret or an approval. A device of the operator is served each down the link
// from the edge, as it is a session's screen, since pairing is the grant
// there; the device of a member is told there is no such method, there as
// anywhere.
func TestProvidersCallsAreServedDownTheLinkInTheirOwnWords(t *testing.T) {
	y := newWriteYard(t)
	for _, call := range []struct{ name, what, key string }{
		{"Providers", "the providers board", `"kinds"`},
		{"ProviderStatus", "the providers' status", `"limits"`},
		{"SourceStatus", "the sources' status", `"sources"`},
		{"ProviderStep", "a provider step", `"done":"group grok-workers: limit 0 `},
	} {
		t.Run(call.name, func(t *testing.T) {
			if got := inTheClear(clearRequest(linkRemoteAddr, ""), call.name, "", doesNotCross, false); got != "" {
				t.Errorf("down the link the call is refused %q", got)
			}
			for _, c := range []struct{ name, remote, proto string }{
				{"from another machine", "203.0.113.9:40000", ""},
				{"behind a proxy that says plain", "127.0.0.1:40000", "http"},
				{"down the link behind a proxy that says plain", linkRemoteAddr, "http"},
			} {
				got := inTheClear(clearRequest(c.remote, c.proto), call.name, "", doesNotCross, false)
				if !strings.HasPrefix(got, call.what+" is taken over https only") {
					t.Errorf("%s the refusal is %q, want it to begin by naming %s", c.name, got, call.what)
				}
				for _, word := range []string{"secret", "approval"} {
					if strings.Contains(got, word) {
						t.Errorf("%s the refusal is %q, want it not to say %q", c.name, got, word)
					}
				}
			}
			body := `{}`
			if call.name == "ProviderStep" {
				body = `{"kind":"grok","step":"on"}`
				if err := y.st.PutGroup(context.Background(), store.Group{Name: "grok-workers", Runner: "herdr", Config: map[string]any{"kind": "grok"}}, "jo"); err != nil {
					t.Fatal(err)
				}
				if _, err := y.st.SetGroup(context.Background(), "grok-workers", store.GroupEdit{Limit: new(int)}, "jo"); err != nil {
					t.Fatal(err)
				}
			}
			result, refused := answer(t, y.post(linkRemoteAddr, y.jo, call.name, strings.NewReader(body), ""))
			if refused != "" || !strings.Contains(string(result), call.key) {
				t.Errorf("a device of the operator down the link is answered %s, refused %q, want the call's result", result, refused)
			}
			if call.name == "ProviderStep" {
				// The step is the operator's own write, not a card of the yard's.
				if evs := y.events(t, "group_set"); len(evs) == 0 || evs[len(evs)-1].Actor != "jo" || store.Via(evs[len(evs)-1]) != "phone via edge" {
					t.Errorf("ProviderStep recorded %+v, want a group_set by jo via phone via edge", evs)
				}
			}
			none, _ := json.Marshal(noSuchMethod(call.name))
			if got := strings.TrimSpace(y.post(linkRemoteAddr, y.sam, call.name, unread{t}, "").Body.String()); got != string(none) {
				t.Errorf("a member's device down the link is answered %s, want %s", got, none)
			}
		})
	}
}

// The table has a row for every call of OperatorCalls the listener serves and
// for no other, a call without one is refused even from the yard's own machine,
// and each is taken from the doors written down here and from no other. Every
// served call is taken from the yard's own machine, and none behind a proxy
// that says plain.
func TestTransportsNameEveryServedCallAndItsDoors(t *testing.T) {
	const router = "192.0.2.15"
	sealed := func(proto string) *http.Request {
		r := clearRequest(linkRemoteAddr, proto)
		return r.WithContext(context.WithValue(r.Context(), e2eSessionKey{}, &e2eSession{}))
	}
	rows := 0
	for doors, names := range map[string]string{
		"":              "TelemetrySet",
		"router":        "GiveSecret SourceGrants TelemetryShow",
		"sealed":        "PutStageFile DepotFile PutDepotFlow PutPrompt PutGroupSettings PutCrewSettings PutRoute SetSwitch",
		"sealed, plain": "ApproveAsk InviteTeammate",
		"router, sealed, plain": "LoginCode SessionScreen SessionAction Line ReadyStages Teammates UninviteTeammate ProviderStep " +
			"IdentityHeldPayloads HookPayload Providers ProviderStatus SourceStatus Limits Groups Routes",
	} {
		for _, name := range strings.Fields(names) {
			rows++
			if !isOperatorCall(name) || socketOnly[name] {
				t.Errorf("%s is no call the listener serves the operator", name)
			}
			for _, c := range []struct {
				from  string
				r     *http.Request
				taken bool
			}{
				{"the yard's own machine", clearRequest("127.0.0.1:40000", ""), true},
				{"a proxy there that says plain", clearRequest("127.0.0.1:40000", "http"), false},
				{"another machine that says https", clearRequest("203.0.113.9:40000", "https"), false},
				{"the router over https", clearRequest(router+":40000", "https"), strings.Contains(doors, "router")},
				{"the router in plain", clearRequest(router+":40000", "http"), false},
				{"the link, sealed", sealed(""), strings.Contains(doors, "sealed")},
				{"the link, sealed, said plain", sealed("http"), false},
				{"the link, plain", clearRequest(linkRemoteAddr, ""), strings.Contains(doors, "plain")},
				{"the link, plain, said plain", clearRequest(linkRemoteAddr, "http"), false},
			} {
				if got := inTheClear(c.r, name, router, doesNotCross, false); (got == "") != c.taken {
					t.Errorf("%s from %s is answered %q, want it taken: %v", name, c.from, got, c.taken)
				}
			}
		}
	}
	if served := len(OperatorCalls) - len(socketOnly); rows != served || len(transports) != served {
		t.Errorf("%d calls are written down here and %d have a row, want the %d served", rows, len(transports), served)
	}
	for _, name := range []string{"Prime", "Head", "NoSuchCall"} {
		if got := inTheClear(clearRequest("127.0.0.1:40000", "https"), name, router, func() bool { return true }, false); !strings.Contains(got, "no rule for how it may travel") {
			t.Errorf("%s has no row and is answered %q, want it refused", name, got)
		}
	}
}

// operatorInTheClear is inTheClear for every call of OperatorCalls: whether the
// yard is hosted, or has a router, moves no answer of Line, ApproveAsk,
// SessionScreen or any other but the writes of linkSealed, down the link or off
// it, and those are never taken from the router.
func TestOperatorInTheClearChangesNoOtherCall(t *testing.T) {
	ctx := context.Background()
	st, u, _ := userYard(t)
	requests := []func() *http.Request{
		func() *http.Request { return clearRequest("127.0.0.1:40000", "") },
		func() *http.Request { return clearRequest("127.0.0.1:40000", "http") },
		func() *http.Request { return clearRequest("203.0.113.9:40000", "") },
		func() *http.Request { return clearRequest("192.0.2.15:40000", "https") },
		func() *http.Request { return clearRequest(linkRemoteAddr, "") },
		func() *http.Request { return clearRequest(linkRemoteAddr, "http") },
	}
	for _, setting := range []struct{ router, hosted string }{{"", ""}, {"192.0.2.15", "true"}, {"192.0.2.15", "false"}} {
		if err := st.SetSetting(ctx, store.RouterAddrSetting, setting.router, "jo"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSetting(ctx, store.HostedSetting, setting.hosted, "jo"); err != nil {
			t.Fatal(err)
		}
		for name := range OperatorCalls {
			if name == "PutStageFile" || name == "DepotFile" || name == "PutDepotFlow" || name == "PutPrompt" || name == "PutGroupSettings" || name == "PutCrewSettings" || name == "PutRoute" || name == "SetSwitch" {
				continue
			}
			for i, request := range requests {
				want := inTheClear(request(), name, setting.router, doesNotCross, false)
				if got := u.operatorInTheClear(request(), name); got != want {
					t.Errorf("%s, request %d, router %q, hosted %q: operatorInTheClear says %q, inTheClear %q", name, i, setting.router, setting.hosted, got, want)
				}
			}
		}
		// The router is no door for the calls that write what agents are
		// told: its peer is refused as from any other machine, though the
		// grant list is taken from it.
		for _, name := range []string{"PutStageFile", "DepotFile", "PutDepotFlow", "PutPrompt", "PutGroupSettings", "PutCrewSettings", "PutRoute", "SetSwitch"} {
			if got := u.operatorInTheClear(clearRequest("192.0.2.15:40000", "https"), name); !strings.Contains(got, "in plain HTTP from another machine") {
				t.Errorf("%s from the router's peer, router %q: %q, want it refused as from another machine", name, setting.router, got)
			}
		}
	}
}

// The words for a giving tell of a secret that was sent, so of the calls the
// listener judges, which are all but socketOnly, only GiveSecret may be refused
// in them. ReadyStages and Line are taken from a
// device down the link, sealed or not, and from the router, and refused
// elsewhere in words that name them.
func TestOnlyAGivingIsRefusedInAGivingsWords(t *testing.T) {
	_, u, _ := userYard(t)
	for name := range OperatorCalls {
		if socketOnly[name] || name == "GiveSecret" {
			continue
		}
		for _, c := range []struct{ name, remote, proto string }{
			{"down the link", linkRemoteAddr, ""},
			{"down the link behind a proxy that says plain", linkRemoteAddr, "http"},
			{"from another machine", "203.0.113.9:40000", ""},
			{"behind a proxy that says plain", "127.0.0.1:40000", "http"},
		} {
			got := u.operatorInTheClear(clearRequest(c.remote, c.proto), name)
			if strings.Contains(got, "a secret") {
				t.Errorf("%s %s is refused %q, want it not to tell of a secret", name, c.name, got)
			}
		}
	}

	for _, call := range []struct{ name, what string }{
		{"ReadyStages", "the ready stages list"},
		{"Line", "a depot's line"},
	} {
		sealed := clearRequest(linkRemoteAddr, "")
		sealed = sealed.WithContext(context.WithValue(sealed.Context(), e2eSessionKey{}, &e2eSession{}))
		for _, r := range []*http.Request{clearRequest(linkRemoteAddr, ""), sealed, clearRequest("192.0.2.15:40000", "https")} {
			if got := inTheClear(r, call.name, "192.0.2.15", doesNotCross, false); got != "" {
				t.Errorf("%s from %s is refused %q", call.name, r.RemoteAddr, got)
			}
		}
		for _, r := range []*http.Request{clearRequest(linkRemoteAddr, "http"), clearRequest("203.0.113.9:40000", ""), clearRequest("127.0.0.1:40000", "http")} {
			got := inTheClear(r, call.name, "192.0.2.15", doesNotCross, false)
			if want := call.what + " is taken over https only"; !strings.HasPrefix(got, want) {
				t.Errorf("%s from %s is refused %q, want it to begin %q", call.name, r.RemoteAddr, got, want)
			}
		}
	}
}

// judgedAsApproval must recognize every ActCard approve, shown or not, and every
// pick the call can take with shown above 0, while leaving a words answer or a
// different ActCard action alone, and say which of the two it recognized.
func TestJudgedAsApprovalMissesNoApprovalTheCallTakes(t *testing.T) {
	// readOf is the shown the call reads from body, whether it reads an ActCard
	// approve, and whether it takes the body.
	readOf := func(name, body string) (n int, approve, taken bool) {
		args, err := named(name, []byte(body))
		if err != nil {
			return 0, false, false
		}
		if name == "ActCard" {
			var act cards.CardAction
			err = json.Unmarshal(args[0], &act)
			var actor string
			if err != nil || json.Unmarshal(args[1], &actor) != nil {
				return 0, false, false
			}
			return act.Shown, act.Action == "approve", true
		}
		err = json.Unmarshal(args[slices.Index(Calls[name], "shown")], &n)
		return n, false, err == nil
	}
	for _, c := range []struct {
		name, body string
		judged     bool // the body is an ActCard approve, or names a pick with shown above 0
	}{
		{"AnswerAsk", `{"bead":"yd-crm","ask":3,"option":1,"shown":2}`, true},
		{"AnswerAsk", `{"option":1,"shown":0,"shown":1}`, true},
		{"AnswerAsk", " \n{\"option\":1,\"shown\":1}", true},
		{"AnswerAsk", `{"option":1,"words":"yes","shown":1}`, true},
		{"AnswerAskExpected", `{"bead":"yd-crm","ask":3,"turn":1,"option":1,"shown":1,"actor":"jo"}`, true},
		{"ActCard", `{"req":{"id":"ask:yd-crm:3","action":"pick","turn":0,"option":1,"shown":1}}`, true},
		{"ActCard", `{"req":{"action":"pick","option":1,"shown":1},"actor":"jo"}`, true},
		{"ActCard", `{"req":{"action":"pick","shown":0},"req":{"action":"pick","option":1,"shown":1}}`, true},
		{"ActCard", `{"req":{"action":"approve","shown":1}}`, true},
		{"ActCard", `{"req":{"action":"approve","turn":0}}`, true},
		{"ActCard", `{"req":{"action":"words"},"req":{"action":"approve"}}`, true},
		{"AnswerAsk", `{"shown":1,"shown":0}`, false},
		{"AnswerAsk", `{"shown":1,"Shown":0}`, false},
		{"AnswerAsk", `{"SHOWN":1}`, false},
		{"AnswerAsk", `{"shown":1,"words":"just words"}`, false},
		{"AnswerAsk", `{"shown":"1"}`, false},
		{"AnswerAsk", `{"shown":1.5}`, false},
		{"AnswerAsk", `[1]`, false},
		{"AnswerAsk", `{"shown":1`, false},
		{"ActCard", `{"req":{"action":"pick","shown":1,"shown":0}}`, false},
		{"ActCard", `{"req":{"action":"words","shown":1}}`, false},
		{"ActCard", `{"req":{"action":"approve"},"req":{"action":"words"}}`, false},
		{"ActCard", `{"req":{"action":"approve","shown":"1"}}`, false},
		{"ActCard", `{"req":{"action":"approve"},"req":{"turn":0}}`, false},
		{"ActCard", `{"req":{"action":"approve","unknown":1}}`, false},
		{"ActCard", `{"req":{"action":"approve"},"actor":1}`, false},
		{"ActCard", `{"req":{"action":"approve"},"unknown":1}`, false},
		{"ActCard", `{"req":{"action":"pick","Shown":1}}`, false},
		{"ActCard", `{"req":null}`, false},
	} {
		n, approve, taken := readOf(c.name, c.body)
		if c.judged && (!taken || n <= 0 && !approve) {
			t.Fatalf("%s %s: the call reads shown %d, approve %v, taken %v, but the table says it is judged as an approval", c.name, c.body, n, approve, taken)
		}
		gotApprove, gotPick := judgedAsApproval(c.name, []byte(c.body))
		if got := gotApprove || gotPick; got != c.judged {
			t.Errorf("%s %s: judgedAsApproval is %v, want %v", c.name, c.body, got, c.judged)
		}
		// An ActCard approve is the one approval that is no pick, and every
		// other judged body is a pick, never both.
		if c.judged && (gotApprove != approve || gotPick == approve) {
			t.Errorf("%s %s: judgedAsApproval says approve %v and pick %v, want approve %v", c.name, c.body, gotApprove, gotPick, approve)
		}
	}
	for _, c := range []struct{ name, body string }{
		{"AnswerAsk", `{}`}, {"AnswerAsk", `{"shown":0}`}, {"AnswerAsk", `{"shown":null}`}, {"AnswerAsk", `{"shown":-1}`},
		{"ActCard", `{"req":{"action":"pick"}}`}, {"ActCard", `{"req":{"action":"defer","turn":0}}`},
		{"Mail", `{"shown":1}`}, {"ApproveAsk", `{"shown":1}`}, {"AnswerAsk", `{"req":{"action":"approve"}}`},
	} {
		if approve, pick := judgedAsApproval(c.name, []byte(c.body)); approve || pick {
			t.Errorf("%s %s is judged as an approval", c.name, c.body)
		}
	}
}

// doesNotCross is the yard's word for a call whose body earns it nothing.
func doesNotCross() bool { return false }

func clearRequest(remote, proto string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/user/call/Any", nil)
	r.RemoteAddr = remote
	if proto != "" {
		r.Header.Set("X-Forwarded-Proto", proto)
	}
	return r
}

// writeYard is a yard of the doc's two writes: a store flow code with a stage
// work, and a depot web whose repository has a flow of its own, with jo, the
// operator, and sam, a member, each with a device.
type writeYard struct {
	st      *store.Store
	u       *UserServer
	home    string
	jo, sam string
	since   int64 // the newest seq the fixture wrote: what comes after is a call's
}

// stageFlowFixtures puts into st the flow code and the dir depot web.
func stageFlowFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	flow, err := store.ParseFlow("work -> done\ndone terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	flow.Name = "code"
	if _, err := st.PutFlow(ctx, *flow, "jo"); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	for name, text := range map[string]string{
		".yardr/flows/default.flow":     "build -> done\ndone terminal\n",
		".yardr/flows/default/build.md": "Build it from the repository.\n",
	} {
		if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Kind: store.DepotDir, Path: repo}, "jo"); err != nil {
		t.Fatal(err)
	}
}

// saveDepotFile has jo's device at remote read a stage file of the repository of
// site, a git depot whose landings push nowhere, and save it, held to the commit
// it read.
func (y *writeYard) saveDepotFile(t *testing.T, remote string) {
	t.Helper()
	site := scripttest.SeedRepo(t)
	for name, text := range map[string]string{
		".yardr/flows/default.flow":     "build -> done\ndone terminal\n",
		".yardr/flows/default/build.md": "Build it from the repository.\n",
	} {
		if err := os.MkdirAll(filepath.Join(site, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(site, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"config", "user.name", "Site"}, {"config", "user.email", "site@example.com"}, {"add", "-A"}, {"commit", "-q", "-m", "flows"}} {
		scripttest.Git(t, site, args...)
	}
	if err := y.st.PutDepot(context.Background(), store.Depot{Name: "site", Kind: store.DepotGit, Path: site, Base: "main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	const file = `{"depot":"site","path":".yardr/flows/default/build.md"}`
	raw, refused := answer(t, y.post(remote, y.jo, "DepotFile", strings.NewReader(file), ""))
	var read depotfile.Read
	if err := json.Unmarshal(raw, &read); refused != "" || err != nil || read.Text != "Build it from the repository.\n" || !read.Found {
		t.Fatalf("DepotFile with no text is answered %s (%q, %v), want the file read", raw, refused, err)
	}
	body := strings.Replace(depotFile, `"read_at":""`, `"read_at":"`+read.Commit+`"`, 1)
	raw, refused = answer(t, y.post(remote, y.jo, "DepotFile", strings.NewReader(body), ""))
	var saved depotfile.Saved
	if err := json.Unmarshal(raw, &saved); refused != "" || err != nil || saved.Commit == "" || saved.Commit == read.Commit || saved.Base != "main" || saved.PushedTo != "" {
		t.Fatalf("DepotFile is answered %s (%q, %v), want the file saved on main", raw, refused, err)
	}
	var logged bool
	for _, e := range y.events(t, "flow_set") {
		logged = logged || e.Data["commit"] == saved.Commit && e.Data["depot"] == "site" && e.Data["flow"] == "default" && e.Data["stage"] == "build"
	}
	if !logged {
		t.Errorf("no flow_set names the save %+v", saved)
	}
}

func newWriteYard(t *testing.T) *writeYard {
	t.Helper()
	ctx := context.Background()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	y := &writeYard{st: st, home: home, u: NewUserServer(st, func(context.Context) string { return "south" }, nil)}
	for _, name := range []string{"jo", "sam"} {
		if _, err := st.AddUser(ctx, name, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	stageFlowFixtures(t, st)
	for user, token := range map[string]*string{"jo": &y.jo, "sam": &y.sam} {
		d, err := st.AddDevice(ctx, user, "phone", "jo")
		if err != nil {
			t.Fatal(err)
		}
		*token = d.Token
	}
	y.since = headOf(t, st)
	return y
}

func headOf(t *testing.T, st *store.Store) int64 {
	t.Helper()
	head, err := st.Head(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return int64(head)
}

// post makes the call as a request from remote with the token, and with the
// header X-Forwarded-Proto when proto is not "". A body that is a *unread*
// fails the test if the handler reads it.
func (y *writeYard) post(remote, token, name string, body io.Reader, proto string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/user/call/"+name, body)
	r.RemoteAddr = remote
	r.Header.Set("Authorization", "Bearer "+token)
	if proto != "" {
		r.Header.Set("X-Forwarded-Proto", proto)
	}
	w := httptest.NewRecorder()
	y.u.Handler().ServeHTTP(w, r)
	return w
}

// answer is what a call answered: its result, or the words it was refused in.
func answer(t *testing.T, w *httptest.ResponseRecorder) (result json.RawMessage, refused string) {
	t.Helper()
	return answerOf(t, w.Body.Bytes())
}

func answerOf(t *testing.T, raw []byte) (result json.RawMessage, refused string) {
	t.Helper()
	var got struct {
		Result json.RawMessage `json:"result"`
		Error  *wireError      `json:"error"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("the answer is %s (%v)", raw, err)
	}
	if got.Error != nil {
		return nil, got.Error.Message
	}
	return got.Result, ""
}

// events are the events of kind that the calls of the test wrote.
func (y *writeYard) events(t *testing.T, kind string) []store.Event {
	t.Helper()
	return eventsOfKindSince(t, y.st, kind, y.since)
}

func eventsOfKindSince(t *testing.T, st *store.Store, kind string, since int64) []store.Event {
	t.Helper()
	evs, err := st.EventsOfKind(context.Background(), kind, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, e := range evs {
		if int64(e.Seq) > since {
			out = append(out, e)
		}
	}
	return out
}

// stageText is the text of the stage file of work in code, "" where there is none.
func (y *writeYard) stageText(t *testing.T) string {
	t.Helper()
	sf, err := store.HomeStageFile(y.home, "code", "work")
	if err != nil {
		t.Fatal(err)
	}
	if sf == nil {
		return ""
	}
	return sf.Text
}

// switched reports whether shell_cards stands set, to anything.
func (y *writeYard) switched(t *testing.T) bool {
	t.Helper()
	settings, err := y.st.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return settings[store.ShellCardsSetting] != ""
}

// asRead is the call depotFlow over the flow of web as it reads now.
func asRead(t *testing.T, st *store.Store) string {
	t.Helper()
	line, err := st.Line(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(depotFlow, "READ", line.Flows[0].Digest, 1)
}

func (y *writeYard) copied(t *testing.T) bool {
	t.Helper()
	_, err := y.st.GetFlow(context.Background(), "web.default")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

const (
	putStage  = `{"flow":"code","stage":"work","text":"Build it.\n","weighed":true}`
	depotFile = `{"depot":"site","path":".yardr/flows/default/build.md","text":"Build the site.\n","read_at":"","weighed":true}`
	// READ is what the Line says the flow reads as (writeYard.saveFlow).
	depotFlow   = `{"depot":"web","flow":{"name":"","stages":["open","done"],"transitions":{"open":["done"]},"terminal":["done"]},"read":"READ","weighed":true}`
	putPrompt   = `{"group":"builders","text":"Build well.\n","weighed":true}`
	putGroup    = `{"group":"builders","set":{"model":"opus"},"expect":{"model":"sonnet"},"weighed":true}`
	putCrew     = `{"crew":"porter","set":{"kind":"codex"},"preset":"approve for me","expect":{"was":{},"is":{}},"weighed":true}`
	putRoute    = `{"op":"rm","id":"no-route","expect":{"group":"builders"},"weighed":true}`
	setSwitch   = `{"key":"shell_cards","on":true,"weighed":true}`
	weightyPut  = "saving a stage file is weighty (code): a client sends \"weighed\": true once its person has passed its gate"
	weightyFlow = "saving a depot's flow is weighty (code): a client sends \"weighed\": true once its person has passed its gate"
)

// A device of the operator saves a stage file and a depot's flow, as
// the card of each is approved: under every bound the call has. It says
// weighed, which its client says once its person has passed its gate, and the
// store holds the write to the operator; its actor is the device's user; it is
// served over https or from the yard's own machine, and down the link from the
// edge on a hosted yard or sealed; and what it writes says which device wrote
// it. A device of anyone else is told there is no such method, whatever the
// call asks, and a pane on the socket still files the card instead
// (TestSocketServesACrewPaneTheYardsRouting).
func TestUserSavesAStageFileAndAFlow(t *testing.T) {
	const phone = "127.0.0.1:40000"
	t.Run("from the yard's own machine", func(t *testing.T) {
		y := newWriteYard(t)
		// weighed is the client's word, and without it nothing is read or written.
		for _, c := range []struct{ name, body, want string }{
			{"PutStageFile", `{"flow":"code","stage":"work","text":"Build it.\n"}`, weightyPut},
			{"PutStageFile", `{"flow":"code","stage":"work","text":"Build it.\n","weighed":false}`, weightyPut},
			{"PutStageFile", `{"flow":"no-flow","stage":"work","text":"Build it.\n"}`, weightyPut},
			{"DepotFile", `{"depot":"no-depot","path":"no-path","text":""}`, "saving a depot's flow or stage file is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"PutDepotFlow", `{"depot":"web"}`, weightyFlow},
			{"PutDepotFlow", `{"depot":"web","weighed":false}`, weightyFlow},
			{"PutDepotFlow", `{"depot":"no-depot"}`, weightyFlow},
			{"PutPrompt", `{"group":"no-group","text":"Build.\n"}`, "saving a prompt is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"PutGroupSettings", `{"group":"no-group","set":{"model":"opus"}}`, "changing group no-group is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"PutCrewSettings", `{"crew":"no-member","set":{"model":"opus"},"expect":{}}`, "changing crew member no-member is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"PutRoute", `{"op":"rm","id":"no-route"}`, "changing a route is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"SetSwitch", `{"key":"shell_cards","on":true}`, "turning shell_cards on is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"SetSwitch", `{"key":"general_cards","on":true}`, "turning general_cards on is weighty (code): a client sends \"weighed\": true once its person has passed its gate"},
			{"SetSwitch", `{"key":"operator","on":true,"weighed":true}`, `no switch "operator"; there is: shell_cards, general_cards, auto_upgrade`},
		} {
			if _, refused := answer(t, y.post(phone, y.jo, c.name, strings.NewReader(c.body), "")); refused != c.want {
				t.Errorf("%s %s is refused %q, want %q", c.name, c.body, refused, c.want)
			}
		}
		if y.stageText(t) != "" || y.copied(t) || y.switched(t) {
			t.Error("a call without weighed wrote")
		}
		// A device of a member is told there is no such method, before its
		// body is read, wherever it calls from.
		for _, name := range []string{"PutStageFile", "DepotFile", "PutDepotFlow", "PutPrompt", "PutGroupSettings", "PutCrewSettings", "PutRoute", "SetSwitch"} {
			none, _ := json.Marshal(noSuchMethod(name))
			for _, remote := range []string{phone, "203.0.113.9:40000", linkRemoteAddr} {
				if got := strings.TrimSpace(y.post(remote, y.sam, name, unread{t}, "").Body.String()); got != string(none) {
					t.Errorf("%s from sam's device at %s is answered %s, want %s", name, remote, got, none)
				}
			}
		}
		// Whom the call is made as is the device's user: another name is
		// refused without being said back, and none is the user.
		for _, name := range []string{"PutStageFile", "DepotFile", "PutDepotFlow", "PutPrompt", "PutGroupSettings", "PutCrewSettings", "PutRoute", "SetSwitch"} {
			body := strings.Replace(map[string]string{"PutStageFile": putStage, "DepotFile": depotFile, "PutDepotFlow": depotFlow, "PutPrompt": putPrompt, "PutGroupSettings": putGroup, "PutCrewSettings": putCrew, "PutRoute": putRoute, "SetSwitch": setSwitch}[name], `"weighed"`, `"actor":"sam","weighed"`, 1)
			if _, refused := answer(t, y.post(phone, y.jo, name, strings.NewReader(body), "")); refused != `this device calls as jo: "actor" is jo or left out` {
				t.Errorf("%s as another actor is refused %q", name, refused)
			}
		}
		if y.stageText(t) != "" || y.copied(t) || y.switched(t) {
			t.Error("a call as another actor wrote")
		}
		// Taken from the yard's own machine, as jo.
		raw, refused := answer(t, y.post(phone, y.jo, "PutStageFile", strings.NewReader(putStage), ""))
		var saved store.LineStageFile
		if err := json.Unmarshal(raw, &saved); refused != "" || err != nil || saved.Text != "Build it.\n" || saved.Digest == "" || saved.PriorText != "" {
			t.Fatalf("PutStageFile from the yard's own machine is answered %s (%q, %v), want the stage file saved", raw, refused, err)
		}
		if y.stageText(t) != "Build it.\n" {
			t.Errorf("the stage file reads %q", y.stageText(t))
		}
		// The save is held to the digest the client read: the same device
		// writes over it with its digest, and the text it replaced comes back.
		next := `{"flow":"code","stage":"work","text":"Build it, then say so.\n","expect_digest":"` + saved.Digest + `","actor":"jo","weighed":true}`
		raw, refused = answer(t, y.post(phone, y.jo, "PutStageFile", strings.NewReader(next), ""))
		var again store.LineStageFile
		if err := json.Unmarshal(raw, &again); refused != "" || err != nil || again.PriorText != "Build it.\n" || again.PriorDigest != saved.Digest {
			t.Fatalf("the save held to its digest is answered %s (%q, %v), want it to replace the text it read", raw, refused, err)
		}
		if _, refused := answer(t, y.post(phone, y.jo, "PutStageFile", strings.NewReader(next), "")); !strings.Contains(refused, "not the "+saved.Digest) {
			t.Errorf("the save held to a digest that moved is refused %q", refused)
		}
		y.saveDepotFile(t, phone)
		raw, refused = answer(t, y.post(phone, y.jo, "PutDepotFlow", strings.NewReader(asRead(t, y.st)), ""))
		var flow store.LineFlow
		if err := json.Unmarshal(raw, &flow); refused != "" || err != nil || flow.Name != "web.default" || flow.Digest == "" || !y.copied(t) {
			t.Fatalf("PutDepotFlow from the yard's own machine is answered %s (%q, %v), want web.default saved", raw, refused, err)
		}
		// A prompt is saved from the device as the card would save it.
		old := filepath.Join(y.home, "roles", "builder.md")
		if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(old, []byte("Build.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := y.st.PutGroup(context.Background(), store.Group{Name: "builders", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "prompt": old}}, "jo"); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte("Build.\n"))
		body := strings.Replace(putPrompt, `"weighed"`, `"expect_digest":"`+hex.EncodeToString(sum[:])+`","weighed"`, 1)
		raw, refused = answer(t, y.post(phone, y.jo, "PutPrompt", strings.NewReader(body), ""))
		var prompt store.LinePrompt
		if err := json.Unmarshal(raw, &prompt); refused != "" || err != nil || prompt.Text != "Build well.\n" || prompt.PriorPath != old {
			t.Fatalf("PutPrompt from the yard's own machine is answered %s (%q, %v), want the prompt saved", raw, refused, err)
		}
		if evs := y.events(t, "group_set"); len(evs) == 0 || store.Via(evs[len(evs)-1]) != "phone" {
			t.Errorf("the prompt's save is recorded as %+v, want a group_set via phone", evs)
		}
		// A group's model is saved as the device read it, and answers the
		// group as it was and as it is.
		if _, err := y.st.SetGroup(context.Background(), "builders", store.GroupEdit{Set: map[string]any{"model": "sonnet"}}, "jo"); err != nil {
			t.Fatal(err)
		}
		raw, refused = answer(t, y.post(phone, y.jo, "PutGroupSettings", strings.NewReader(putGroup), ""))
		var change store.GroupChange
		if err := json.Unmarshal(raw, &change); refused != "" || err != nil || change.Was.Config["model"] != "sonnet" || change.Is.Config["model"] != "opus" {
			t.Fatalf("PutGroupSettings from the yard's own machine is answered %s (%q, %v), want the model saved", raw, refused, err)
		}
		if evs := y.events(t, "group_set"); len(evs) == 0 || store.Via(evs[len(evs)-1]) != "phone" || evs[len(evs)-1].Actor != "jo" {
			t.Errorf("the group's save is recorded as %+v, want a group_set by jo via phone", evs)
		}
		// A save the group has moved from is refused, naming both values.
		moved := strings.Replace(putGroup, `"opus"`, `"haiku"`, 1)
		if _, refused = answer(t, y.post(phone, y.jo, "PutGroupSettings", strings.NewReader(moved), "")); !strings.Contains(refused, "its model is opus, not the sonnet it was read as") {
			t.Errorf("PutGroupSettings held to a model that moved is refused %q", refused)
		}
		// Members are no argument of the call, whose name is not said back as it carries a device's words.
		if _, refused = answer(t, y.post(phone, y.jo, "PutGroupSettings", strings.NewReader(`{"group":"builders","members":["jo"],"weighed":true}`), "")); !strings.Contains(refused, "PutGroupSettings has none of that name (it takes group, set, unset, limit, expect, actor, weighed)") {
			t.Errorf("PutGroupSettings with members is refused %q", refused)
		}
		// A crew member is planned and saved the same way, and what the save is
		// held to is the plan's answer as the device read it. A kind that is not
		// on the machine is refused before the store is asked, which has no such
		// member to refuse it for.
		here := providerInstalled
		t.Cleanup(func() { providerInstalled = here })
		providerInstalled = func(kind string) bool { return kind == "claude" }
		notHere := strings.Replace(putCrew, "porter", "no-member", 1)
		if _, refused = answer(t, y.post(phone, y.jo, "PutCrewSettings", strings.NewReader(notHere), "")); refused != "Codex is not installed on the yard's machine" {
			t.Errorf("a kind that is not installed is refused %q", refused)
		}
		y.st.SetCrewReader(func(store.CrewMember, []store.Source, string) (string, []store.CrewLogin) {
			return "", []store.CrewLogin{{Way: store.LoginByProgram}}
		})
		if _, err := y.st.PutCrew(context.Background(), store.CrewMember{Name: "porter", Runner: "herdr", Config: map[string]any{
			"kind": "claude", "model": "sonnet", "effort": "high", "args": []string{"--permission-mode", "auto"}}}, "jo"); err != nil {
			t.Fatal(err)
		}
		if err := y.st.CrewStartedFor(context.Background(), "porter", "", map[string]any{"pane": "p1"}); err != nil {
			t.Fatal(err)
		}
		plan, refused := answer(t, y.post(phone, y.jo, "PutCrewSettings", strings.NewReader(`{"crew":"porter","set":{"model":"opus"}}`), ""))
		if m, err := y.st.GetCrew(context.Background(), "porter"); refused != "" || err != nil || m.Model != "sonnet" {
			t.Fatalf("the plan is answered %s (%q) and porter runs %+v, %v, want nothing saved", plan, refused, m, err)
		}
		save := `{"crew":"porter","set":{"model":"opus"},"expect":` + string(plan) + `,"weighed":true}`
		raw, refused = answer(t, y.post(phone, y.jo, "PutCrewSettings", strings.NewReader(save), ""))
		var crewChange store.CrewChange
		if err := json.Unmarshal(raw, &crewChange); refused != "" || err != nil || crewChange.Was.Model != "sonnet" || crewChange.Is.Model != "opus" {
			t.Fatalf("PutCrewSettings from the yard's own machine is answered %s (%q, %v), want the model saved", raw, refused, err)
		}
		// While the session has still to move, a device of anyone is told the
		// switch and the effort, and what the switch replaced to none.
		for who, token := range map[string]string{"jo": y.jo, "sam": y.sam} {
			raw, refused := answer(t, y.post(phone, token, "GetCrew", strings.NewReader(`{"name":"porter"}`), ""))
			var told struct {
				Effort string
				Config map[string]any
				Switch map[string]any
			}
			if err := json.Unmarshal(raw, &told); refused != "" || err != nil || told.Effort != "high" || told.Config["effort"] != "high" ||
				len(told.Switch) != 2 || told.Switch["by"] != "jo" || told.Switch["at"] == nil {
				t.Errorf("%s's device is told %s (%q, %v), want the effort, and of the switch when and by whom alone", who, raw, refused, err)
			}
			if _, args := told.Config["args"]; args != (who == "jo") {
				t.Errorf("%s's device is told the config %v", who, told.Config)
			}
		}
		if evs := y.events(t, "crew_defined"); len(evs) == 0 || store.Via(evs[len(evs)-1]) != "phone" || evs[len(evs)-1].Actor != "jo" {
			t.Errorf("the crew member's save is recorded as %+v, want a crew_defined by jo via phone", evs)
		}
		// A yard-default route is set, removed and added as the device read it,
		// each answering the route as it was and as it is, each written as the
		// device's user and marked with the device.
		if err := y.st.PutGroup(context.Background(), store.Group{Name: "spare", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude"}}, "jo"); err != nil {
			t.Fatal(err)
		}
		route, err := y.st.AddRoute(context.Background(), store.Route{Stage: "new", Group: "builders"}, "jo")
		if err != nil {
			t.Fatal(err)
		}
		setRoute := `{"op":"set","id":"` + route.ID + `","edit":{"group":{"name":"spare"},"note":"spare first"},"expect":{"group":"builders"},"weighed":true}`
		raw, refused = answer(t, y.post(phone, y.jo, "PutRoute", strings.NewReader(setRoute), ""))
		var retuned store.RouteChange
		if err := json.Unmarshal(raw, &retuned); refused != "" || err != nil || retuned.Was.Group != "builders" || retuned.Is.Group != "spare" || retuned.Is.Note != "spare first" || retuned.Is.ID != route.ID {
			t.Fatalf("PutRoute set from the yard's own machine is answered %s (%q, %v), want the route's chain set", raw, refused, err)
		}
		if _, refused = answer(t, y.post(phone, y.jo, "PutRoute", strings.NewReader(setRoute), "")); !strings.Contains(refused, "changed since it was read: builders (note \"\") → spare (note \"spare first\")") {
			t.Errorf("PutRoute set held to a route that moved is refused %q", refused)
		}
		rmRoute := `{"op":"rm","id":"` + route.ID + `","expect":{"group":"spare","note":"spare first"},"weighed":true}`
		raw, refused = answer(t, y.post(phone, y.jo, "PutRoute", strings.NewReader(rmRoute), ""))
		var gone store.RouteChange
		if err := json.Unmarshal(raw, &gone); refused != "" || err != nil || gone.Was.ID != route.ID || gone.Is.ID != "" {
			t.Fatalf("PutRoute rm from the yard's own machine is answered %s (%q, %v), want the route removed", raw, refused, err)
		}
		raw, refused = answer(t, y.post(phone, y.jo, "PutRoute", strings.NewReader(`{"op":"add","route":{"stage":"new","group":"builders"},"weighed":true}`), ""))
		var made store.RouteChange
		if err := json.Unmarshal(raw, &made); refused != "" || err != nil || made.Is.ID == "" || made.Is.ID == route.ID || made.Is.Group != "builders" {
			t.Fatalf("PutRoute add from the yard's own machine is answered %s (%q, %v), want the route added", raw, refused, err)
		}
		for _, kind := range []string{"route_set", "route_removed", "route_added"} {
			if evs := y.events(t, kind); len(evs) == 0 || evs[len(evs)-1].Actor != "jo" || store.Via(evs[len(evs)-1]) != "phone" {
				t.Errorf("%s is recorded as %+v, want the last by jo via phone", kind, evs)
			}
		}
		// A weighty switch is turned on with weighed and off without it, and
		// auto_upgrade on without it, each answering the switch as it was and
		// is, as jo via the device.
		for _, c := range []struct {
			body string
			want store.SwitchChange
		}{
			{setSwitch, store.SwitchChange{Key: store.ShellCardsSetting, Is: true}},
			{`{"key":"shell_cards","on":false}`, store.SwitchChange{Key: store.ShellCardsSetting, Was: true}},
			{`{"key":"general_cards","on":false}`, store.SwitchChange{Key: store.GeneralCardsSetting, Was: true}},
			{`{"key":"auto_upgrade","on":true}`, store.SwitchChange{Key: store.AutoUpgradeSetting, Is: true}},
		} {
			raw, refused := answer(t, y.post(phone, y.jo, "SetSwitch", strings.NewReader(c.body), ""))
			var got store.SwitchChange
			if err := json.Unmarshal(raw, &got); refused != "" || err != nil || got != c.want {
				t.Fatalf("SetSwitch %s is answered %s (%q, %v), want %+v", c.body, raw, refused, err, c.want)
			}
		}
		if settings, _ := y.st.Settings(context.Background()); settings[store.ShellCardsSetting] != "false" || settings[store.GeneralCardsSetting] != "false" || settings[store.AutoUpgradeSetting] != "notify" {
			t.Errorf("the switches read %v, want shell_cards and general_cards false and auto_upgrade notify", settings)
		}
		if evs := y.events(t, "setting_changed"); len(evs) != 4 || slices.ContainsFunc(evs, func(e store.Event) bool { return e.Actor != "jo" || store.Via(e) != "phone" }) {
			t.Errorf("the switches' changes are recorded as %+v, want four by jo via phone", evs)
		}
		// Each write is marked with the device and written as its user.
		for _, kind := range []string{"flow_set", "flow_pointer_set"} {
			evs := y.events(t, kind)
			if len(evs) == 0 {
				t.Errorf("no %s event", kind)
			}
			for _, e := range evs {
				if e.Actor != "jo" || store.Via(e) != "phone" {
					t.Errorf("%s %d was written by %s via %q, want jo via phone", kind, e.Seq, e.Actor, store.Via(e))
				}
			}
		}
	})

	t.Run("not from the yard's own machine", func(t *testing.T) {
		y := newWriteYard(t)
		const from = "in plain HTTP from another machine"
		if err := y.st.SetSetting(context.Background(), store.RouterAddrSetting, "192.0.2.15", "jo"); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"PutStageFile", "DepotFile", "PutDepotFlow", "PutPrompt", "PutGroupSettings", "PutCrewSettings", "PutRoute", "SetSwitch"} {
			for _, c := range []struct{ name, remote, proto, want string }{
				{"another machine", "203.0.113.9:40000", "", from},
				{"another machine that says https", "203.0.113.9:40000", "https", from},
				{"the router's peer, over https", "192.0.2.15:40000", "https", from},
				{"a proxy on the machine that says plain", phone, "http", "the proxy in front of the yard says this request came to it in plain HTTP"},
			} {
				// Refused before the body is read, the token named as at risk.
				_, refused := answer(t, y.post(c.remote, y.jo, name, unread{t}, c.proto))
				if !strings.Contains(refused, c.want) || !strings.Contains(refused, "yardr user device rm") {
					t.Errorf("%s from %s is refused %q, want %q and the device's removal", name, c.name, refused, c.want)
				}
			}
		}
		if y.stageText(t) != "" || y.copied(t) || y.switched(t) {
			t.Error("a refused call wrote")
		}
	})

	t.Run("down the link on a yard that is not hosted", func(t *testing.T) {
		y := newWriteYard(t)
		for _, name := range []string{"PutStageFile", "DepotFile", "PutDepotFlow", "PutPrompt", "PutGroupSettings", "PutCrewSettings", "PutRoute", "SetSwitch"} {
			// Plain: the edge read the token with the call, so the call is
			// refused before its body is read, naming the two fixes.
			_, refused := answer(t, y.post(linkRemoteAddr, y.jo, name, unread{t}, ""))
			for _, want := range []string{"does not cross the edge in a call that is not sealed", "a sealed device (pairing the device with the QR makes it one)", "the yard's machine", "yardr user device rm"} {
				if !strings.Contains(refused, want) {
					t.Errorf("%s down the link, plain, is refused %q, want it to say %q", name, refused, want)
				}
			}
		}
		if y.stageText(t) != "" || y.copied(t) || y.switched(t) {
			t.Error("a refused call wrote")
		}
	})

	t.Run("down the link on a hosted yard", func(t *testing.T) {
		y := newWriteYard(t)
		if err := y.st.SetSetting(context.Background(), store.HostedSetting, "true", "jo"); err != nil {
			t.Fatal(err)
		}
		// Plain down the link is taken where the service runs the edge, but
		// not when the proxy in front says it came in plain.
		if _, refused := answer(t, y.post(linkRemoteAddr, y.jo, "PutStageFile", unread{t}, "http")); !strings.Contains(refused, "the proxy in front of the yard says this request came to it in plain HTTP") {
			t.Errorf("PutStageFile down the link, plain, behind a proxy that says plain is refused %q", refused)
		}
		if _, refused := answer(t, y.post(linkRemoteAddr, y.jo, "PutStageFile", strings.NewReader(putStage), "")); refused != "" || y.stageText(t) != "Build it.\n" {
			t.Errorf("PutStageFile down the link of a hosted yard is refused %q, the stage file reads %q", refused, y.stageText(t))
		}
		y.saveDepotFile(t, linkRemoteAddr)
		if _, refused := answer(t, y.post(linkRemoteAddr, y.jo, "PutDepotFlow", strings.NewReader(asRead(t, y.st)), "")); refused != "" || !y.copied(t) {
			t.Errorf("PutDepotFlow down the link of a hosted yard is refused %q", refused)
		}
		if _, refused := answer(t, y.post(linkRemoteAddr, y.jo, "SetSwitch", strings.NewReader(setSwitch), "")); refused != "" || !y.switched(t) {
			t.Errorf("SetSwitch down the link of a hosted yard is refused %q", refused)
		}
		for _, e := range y.events(t, "setting_changed") {
			if e.Data["key"] == store.ShellCardsSetting && (e.Actor != "jo" || store.Via(e) != "phone via edge") {
				t.Errorf("setting_changed %d was written by %s via %q, want jo via phone via edge", e.Seq, e.Actor, store.Via(e))
			}
		}
		for _, kind := range []string{"flow_set", "flow_pointer_set"} {
			for _, e := range y.events(t, kind) {
				if e.Actor != "jo" || store.Via(e) != "phone via edge" {
					t.Errorf("%s %d was written by %s via %q, want jo via phone via edge", kind, e.Seq, e.Actor, store.Via(e))
				}
			}
		}
	})
}

// A sealed device of the operator saves a stage file and a depot's
// flow down the link of a yard that is not hosted, where a plain call is
// refused: the envelope the edge carries is ciphertext, so the edge reads no
// token, and the call is the one a yard that is not hosted takes. Each write is
// marked with the device and the link.
func TestUserSavesAStageFileAndAFlowSealed(t *testing.T) {
	y := newPairYard(t)
	stageFlowFixtures(t, y.st)
	d := newE2EDevice(t, y, "jo", "laptop")
	plain := bindFor("", false)
	since := headOf(t, y.st)
	flow := asRead(t, y.st)
	var path string
	for _, c := range []struct{ method, body string }{
		{"PutStageFile", putStage},
		{"PutDepotFlow", flow},
		{"SetSwitch", setSwitch},
	} {
		outer, _, status, _, raw := d.call(t, http.MethodPost, "/user/call/"+c.method, nil, []byte(c.body), plain, plain)
		if outer != http.StatusOK || status != http.StatusOK {
			t.Fatalf("%s sealed is answered outer %d, inner %d %s", c.method, outer, status, raw)
		}
		result, refused := answerOf(t, raw)
		if refused != "" {
			t.Fatalf("%s sealed is refused %q, want it taken: a sealed call crossed the edge as ciphertext", c.method, refused)
		}
		if c.method == "PutStageFile" {
			var saved store.LineStageFile
			if err := json.Unmarshal(result, &saved); err != nil || saved.Text != "Build it.\n" {
				t.Fatalf("PutStageFile sealed is answered %s (%v)", result, err)
			}
			path = saved.Path
		}
	}
	if text, err := os.ReadFile(path); err != nil || string(text) != "Build it.\n" {
		t.Errorf("the stage file reads %q, %v", text, err)
	}
	if _, err := y.st.GetFlow(context.Background(), "web.default"); err != nil {
		t.Errorf("web.default is not saved: %v", err)
	}
	for _, kind := range []string{"flow_set", "flow_pointer_set", "setting_changed"} {
		evs := eventsOfKindSince(t, y.st, kind, since)
		if len(evs) == 0 {
			t.Errorf("no %s event", kind)
		}
		for _, e := range evs {
			if e.Actor != "jo" || store.Via(e) != "laptop via edge" {
				t.Errorf("%s %d was written by %s via %q, want jo via laptop via edge", kind, e.Seq, e.Actor, store.Via(e))
			}
		}
	}
	// The sealed device is the operator's alone: a member's is told there is no
	// such method, as any other device is, and writes nothing.
	member := newE2EDevice(t, y, "sam", "tablet")
	for _, c := range []struct{ method, body string }{{"PutStageFile", putStage}, {"PutDepotFlow", flow}, {"SetSwitch", setSwitch}} {
		outer, _, status, _, raw := member.call(t, http.MethodPost, "/user/call/"+c.method, nil, []byte(c.body), plain, plain)
		if _, refused := answerOf(t, raw); outer != http.StatusOK || status != http.StatusOK || refused != "no such method "+c.method {
			t.Errorf("%s from a member's sealed device is answered outer %d, inner %d %s, want no such method", c.method, outer, status, raw)
		}
	}
}
