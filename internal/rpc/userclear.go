package rpc

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"yardr.dev/yardr/internal/cards"
)

// The listener's in-the-clear judgments, moved out of user.go, which
// stands at the file-size ceiling the test gate holds (.yardr/test):
// whether a call that carries a secret, an approval or the operator's
// token is taken from the request that brought it (inTheClear, by the
// table transports), and the address a request down the link from the edge says.

// linkRemoteAddr is the RemoteAddr of a request that came down the link
// from the edge. It is the link's own address said here, not imported:
// the link's tests serve this package's user server, so the import would
// cycle. A test holds the two equal.
const linkRemoteAddr = "edge:0"

// linkRule is what the yard asks of a call that came down the link from the
// edge. Only a device of the operator gets as far as being asked (operatorCall),
// but for a member's own giving and own pairing approval (ownSecret,
// ownPairApproval).
type linkRule int

const (
	// linkNever refuses the call down the link, on any yard.
	linkNever linkRule = iota
	// linkPaired takes it, plain or sealed: a paired device of the operator is
	// the operator, pairing is the grant and `yardr user device rm` the revoke.
	linkPaired
	// linkSealed takes it sealed, since the edge then carries it as ciphertext,
	// and plain on a hosted yard, whose service runs the edge and the machine
	// the yard lives on. Anywhere else a plain call would let an edge that
	// reads the device's token write what the yard's agents are told or run.
	linkSealed
	// linkGiving takes what the call's body earns it, sealed or not
	// (bodyInTheClear): the rule of a secret.
	linkGiving
)

// transport is how one call of OperatorCalls may travel. Every call is taken
// from the yard's own machine, so a row says only what it is taken from beside
// that, and one that says nothing is taken from nowhere else.
type transport struct {
	what string // the call, as a refusal names it
	// here is the fix on the yard's machine. It follows "or " in a refusal, so
	// it starts in lower case.
	here   string
	router bool // taken from the yard's router over https (fromRouter)
	link   linkRule
}

// transports has a row for every call of OperatorCalls the listener serves. A
// call with no row is refused wherever it comes from.
var transports = map[string]transport{
	"GiveSecret": {"a secret", "answer on the yard's machine (ssh -t <host> yardr bead answer <bead> <ask> --secret).", true, linkGiving},
	// An approval holds no secret of its own, but a token read off a network
	// would have the operator's commands run from wherever it was read.
	"ApproveAsk":     {"an approval", "answer on the yard's machine (ssh -t <host> yardr bead answer <bead> <ask> --approve).", false, linkPaired},
	"InviteTeammate": {"filing a teammate's invite", "file it on the yard's machine.", false, linkPaired},

	"LoginCode":            {"a sign-in code", "read it on the yard's machine.", true, linkPaired},
	"SessionScreen":        {"a session's screen", "read it on the yard's machine.", true, linkPaired},
	"SessionAction":        {"a session's screen", "read it on the yard's machine.", true, linkPaired},
	"Line":                 {"a depot's line", "read it on the yard's machine.", true, linkPaired},
	"ReadyStages":          {"the ready stages list", "read it on the yard's machine.", true, linkPaired},
	"Teammates":            {"the teammates list", "read it on the yard's machine.", true, linkPaired},
	"UninviteTeammate":     {"filing a teammate's removal", "file it on the yard's machine.", true, linkPaired},
	"ProviderStep":         {"a provider step", "file it on the yard's machine.", true, linkPaired},
	"IdentityHeldPayloads": {"a mapping card's held messages", "read them on the yard's machine.", true, linkPaired},
	"HookPayload":          {"a webhook delivery's body", "read it on the yard's machine (`yardr hook show <seq>`).", true, linkPaired},
	"Providers":            {"the providers board", "read it on the yard's machine.", true, linkPaired},
	// A failed limits command can include its argv in the report.
	"ProviderStatus": {"the providers' status", "read it on the yard's machine.", true, linkPaired},
	"SourceStatus":   {"the sources' status", "read it on the yard's machine.", true, linkPaired},
	"Limits":         {"the yard's limits", "read them on the yard's machine (`yardr limits`).", true, linkPaired},
	// A group's config can carry a command, a prompt and an env file's path.
	"Groups": {"the groups list", "read it on the yard's machine (`yardr group list`).", true, linkPaired},
	"Routes": {"the routes list", "read it on the yard's machine (`yardr route list`).", true, linkPaired},

	// Whole grants, and the install id that groups the yard's events across
	// time, stay off the link. No request of the edge or the router may turn
	// telemetry on (design yardr-fwhv, section 3.6).
	"SourceGrants":  {"the operator's grant list", "read it on the yard's machine (`yardr source grants`).", true, linkNever},
	"TelemetryShow": {"the telemetry switch", "read it on the yard's machine (`yardr telemetry show`).", true, linkNever},
	"TelemetrySet":  {"the telemetry switch", "change it on the yard's machine (`yardr telemetry on` or `yardr telemetry off`).", false, linkNever},

	// What these write becomes instructions the yard's agents see or run.
	"PutStageFile":     {"saving a stage file", "save it on the yard's machine (`yardr flow set-stage`).", false, linkSealed},
	"DepotFile":        {"reading or saving a file in a depot's repository", "read it on the yard's machine, or edit and commit the file in its repository there.", false, linkSealed},
	"PutDepotFlow":     {"saving a depot's flow", "save it on the yard's machine (`yardr flow set`).", false, linkSealed},
	"PutPrompt":        {"saving a prompt", "set it on the yard's machine (`yardr group set <group> prompt=<file>`).", false, linkSealed},
	"PutGroupSettings": {"changing a group", "change it on the yard's machine (`yardr group set <group> model=<model>`).", false, linkSealed},
	"PutCrewSettings":  {"changing a crew member", "change it on the yard's machine (`yardr crew set <name> model=<model>`).", false, linkSealed},
	"PutRoute":         {"changing a route", "change it on the yard's machine (`yardr route set <id> --group <group>`).", false, linkSealed},
	"SetSwitch":        {"changing a switch", "change it on the yard's machine (`yardr settings set <switch> <value>`).", false, linkSealed},
}

// inTheClear says why the call name of OperatorCalls is not taken from the
// request r, "" when it is taken, by its row of transports. router is the
// yard's router_addr setting, "" when unset.
//
// yardr does not do TLS: the listener speaks plain HTTP, and what ends TLS
// stands in front of it. The operator's token goes with each of these calls,
// and a secret with some, so they are taken only from a request that reached
// the listener from this machine, which is the proxy or the tunnel that ended
// TLS here, or a client on the machine itself; and not from one whose proxy
// says it came in plain (forwardedPlain). It is what the listener can see of
// the client's rule, "https, or loopback" (docs/api.md), and no more than
// that: a proxy on this machine that takes plain HTTP from outside and does
// not say so is not seen. The one other peer is a hosted yard's router, and
// the link from the edge has the rules of linkRule.
//
// The refusal comes after the request has crossed, so it says that too.
//
// crosses is the yard's word that a call linkSealed or linkGiving does not
// take by itself may come down the link. It is asked only of such a call, so
// no other costs a read of what it asks. member is whether the caller is a
// user who is not the operator.
func inTheClear(r *http.Request, name, router string, crosses func() bool, member bool) string {
	t, ok := transports[name]
	if !ok {
		return name + " is taken from no device: the yard has no rule for how it may travel."
	}
	crossed := " The device's token was sent with it and may have crossed a network in the clear: if it did, remove the device and add it again (yardr user device rm)."
	seen := " The edge saw the device's token with it: remove the device and add it again (yardr user device rm)."
	if t.link == linkGiving {
		crossed = " What was sent may have crossed a network in the clear: if it was a real key, make a new one at the service."
		seen = " The edge saw what was sent with it: if it was a real key, make a new one at the service."
	}
	if r.RemoteAddr == linkRemoteAddr {
		// Only serveInner sets the session, so nothing a client sends claims a
		// call came sealed. The edge read nothing of one that did.
		_, sealed := r.Context().Value(e2eSessionKey{}).(*e2eSession)
		if sealed {
			seen = ""
		}
		switch {
		case t.link == linkNever:
			return t.what + " is not taken over the link: this request came down the link from the edge. " +
				strings.ToUpper(t.here[:1]) + t.here[1:] + seen
		case t.link == linkPaired || t.link == linkSealed && sealed || crosses():
			// Taken, unless the edge says it came in plain, as judged below.
		case member:
			// A member may have no shell on the yard's machine, so this refusal offers no ssh.
			return "a secret from a member's device does not cross the edge, except the code of their own sign-in from a sealed device (pairing the device with the QR makes it one); " +
				"the operator gives any other on the yard's machine, from their own sealed device, or from any paired device of theirs where the yard is hosted." + seen
		default:
			return t.what + " does not cross the edge in a call that is not sealed: this request came down the link from the edge. " +
				"Send it from a sealed device (pairing the device with the QR makes it one), or " + t.here + seen
		}
	} else if ip := net.ParseIP(remote(r)); (ip == nil || !ip.IsLoopback()) && !(t.router && fromRouter(r, router)) {
		return t.what + " is taken over https only, or from the yard's own machine: this request reached the yard's listener in plain HTTP from another machine. " +
			"Put the proxy or tunnel that ends TLS on the yard's machine, or " + t.here + crossed
	}
	if forwardedPlain(r) {
		return t.what + " is taken over https only, or from the yard's own machine: the proxy in front of the yard says this request came to it in plain HTTP. " +
			"Give the device the yard's https:// address, or " + t.here + crossed
	}
	return ""
}

// forwardedPlain reports whether any forwarded-proto value says the
// request arrived over plain HTTP. The header can refuse a call, never
// establish that a request was secure.
func forwardedPlain(r *http.Request) bool {
	for _, proto := range r.Header.Values("X-Forwarded-Proto") {
		for _, p := range strings.Split(proto, ",") {
			if !strings.EqualFold(strings.TrimSpace(p), "https") {
				return true
			}
		}
	}
	return false
}

// operatorInTheClear is inTheClear for a call of OperatorCalls that the
// listener judges before it reads the body, which is every one but a giving
// down the link: that one earns nothing here, hosted or not (bodyInTheClear).
func (u *UserServer) operatorInTheClear(r *http.Request, name string) string {
	return inTheClear(r, name, u.routerAddr(r.Context()), func() bool { return name != "GiveSecret" && u.hosted(r.Context()) }, false)
}

// bodyInTheClear is inTheClear for what is judged once the body is read; a pick that runs commands is judged as an approval is, and refused in its own words.
func (u *UserServer) bodyInTheClear(r *http.Request, c *Caller, name string, body []byte, own, overLink bool) string {
	approve, pick := judgedAsApproval(name, body)
	if approve || pick {
		name, own = "ApproveAsk", c.device && !u.operatorCall(r.Context(), c, "ApproveAsk")
	} else if !own && !overLink {
		return ""
	}
	// On a hosted yard every secret of the operator's crosses the link: a refusal
	// would guard nothing its service does not hold, and leave a person with no
	// shell on that machine unable to give a key. A member's own crosses, hosted
	// or not, only as the code of their own sign-in (memberLoginCode).
	crosses := func() bool {
		return overLink && (u.hosted(r.Context()) || u.crossesConnected(r.Context(), name, body, c.User)) ||
			own && name == "GiveSecret" && u.memberLoginCode(r.Context(), body, c.User)
	}
	why := inTheClear(r, name, u.routerAddr(r.Context()), crosses, own)
	if pick {
		why = strings.NewReplacer("an approval", "a pick that runs commands", "--approve", "<option>").Replace(why)
	}
	return why
}

// judgedAsApproval says which of the two the approval transport rule holds a call as: an ActCard approve, or a pick naming follow-ons.
func judgedAsApproval(name string, body []byte) (approve, pick bool) {
	if name == "ActCard" {
		args, err := named(name, body)
		req, actor := cards.CardAction{}, ""
		if err != nil || json.Unmarshal(args[0], &req) != nil || json.Unmarshal(args[1], &actor) != nil {
			return false, false
		}
		return req.Action == "approve", req.Action == "pick" && req.Shown > 0 && (req.Option != 0 || len(req.Picks) > 0)
	}
	var a struct {
		Option, Shown int
		Picks         []int
	}
	if name != "AnswerAsk" && name != "AnswerAskExpected" || json.Unmarshal(body, &a) != nil {
		return false, false
	}
	return false, a.Shown > 0 && (a.Option != 0 || len(a.Picks) > 0)
}

// fromRouter reports whether the request r reached the listener from the
// yard's router: the peer the router_addr setting names, saying the
// request came to it over https. The header is read for a yes here, as it
// is read for a no from the yard's own machine: the router is the edge,
// and a secret is taken from it only for what came to it over https.
// Anything else — no header, or any word but https — is not from the
// router. The peer is compared as an address, not as words, so the
// setting's form of it does not matter.
func fromRouter(r *http.Request, router string) bool {
	addr := net.ParseIP(router)
	peer := net.ParseIP(remote(r))
	if addr == nil || peer == nil || !peer.Equal(addr) {
		return false
	}
	return len(r.Header.Values("X-Forwarded-Proto")) > 0 && !forwardedPlain(r)
}
