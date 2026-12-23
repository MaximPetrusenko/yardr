package web

// The switches of store.Switches in the hosted web (design yardr-dstz 3.6, its
// second door, and yardr-06wz, pick 3): Shell cards and General cards, whether
// the yardmaster may file a card whose line or command the yard runs as typed
// once the operator approves it, and Upgrade notices, whether the yard mails a
// new release. The Config hub shows each to an operator beside the delegation
// switch, with the sentence the app's own row says. Turning one off, or on one
// that is not weighty, takes only the operator check the hub itself makes;
// turning a weighty one on widens, and takes the strong-card gate a strong
// card's approval takes (approve.go): a fresh sign-in by this operator, held in
// a one-use state bound to the switch and spent on the write, which SetSwitch
// takes as the person's gate (weighed). Anywhere but a hosted web with a
// gateway no row has a control, and each says where the switch is changed, as a
// strong card's approval does. The sign-in returns where the delegation
// switch's does (handleDelegationFresh), told apart by the name of its
// challenge.

import (
	"fmt"
	"net/http"
	"time"

	"yardr.dev/yardr/internal/store"
)

// switchChallenge is the card a switch's sign-in is bound to in freshPending,
// followed by the switch's key, as delegationChallenge is for the delegation
// switch's step: no bead's, so no card's sign-in returns to it, and its own
// returns to no card and to no step.
const switchChallenge = "config/switch/"

// switchWords are what the web says of each of store.Switches, by its key: its
// row's name and sentence, and the noun the messages about it use.
var switchWords = map[string]struct{ name, noun, help string }{
	store.ShellCardsSetting: {"Shell cards", "shell cards",
		"The yardmaster may ask you to run a shell command on this yard's machine. You see the whole command before you approve it. The yard cannot check what it does."},
	store.GeneralCardsSetting: {"General cards", "general cards",
		"The yardmaster may ask you to run a yardr command that has no card of its own. You see the whole command before you approve it. The yard cannot check what it does."},
	store.AutoUpgradeSetting: {"Upgrade notices", "upgrade notices",
		"The yard mails you when a new release of yardr is out. It installs nothing."},
}

// SwitchRow is a switch as the Config hub draws it, for an operator alone.
type SwitchRow struct {
	// Key, Name and Help are the setting's key and the row's words, and
	// Weighty whether turning it on takes a fresh sign-in: the page's alone,
	// since the field of Config that holds the row names it in the JSON.
	Key     string `json:"-"`
	Name    string `json:"-"`
	Help    string `json:"-"`
	Weighty bool   `json:"-"`
	// Switch is the switch as it stands, "on" or "off", one that the yard has
	// never set as it reads unset.
	Switch string `json:"switch"`
	// Elsewhere is where the switch is changed, in words, where this window
	// cannot change it, and the page then draws no control: a yard that is
	// not hosted, or a view with no gateway to prove a sign-in. Empty where
	// the page draws its control.
	Elsewhere string `json:"elsewhere,omitempty"`
}

// onOff is a switch's state in words.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// switchTerminal is what a window that cannot change the switch key says of
// where it is changed, as delegationTerminal says for the delegation switch:
// in footplate's settings, or on the yard's machine. on is the state it is
// turned to.
func switchTerminal(key string, on bool) string {
	return fmt.Sprintf("Turn it %s in footplate's settings or on the yard's machine with yardr settings set %s %s", onOff(on), key, store.Switches[key].Values[on])
}

// switchesHere is whether this window can change the switches: the yard is
// hosted, and the view has a gateway to prove the fresh sign-in that turning a
// weighty one on takes. Off a hosted yard the person has footplate and a
// terminal, as for any strong card.
func (s *Server) switchesHere(settings map[string]string) bool {
	return s.jwt != nil && settings[store.HostedSetting] == "true"
}

// switchRow is the switch key as the hub draws it for an operator: as it
// stands, and where it is changed where this window cannot change it.
func (s *Server) switchRow(settings map[string]string, key string) *SwitchRow {
	sw, words := store.Switches[key], switchWords[key]
	on := sw.On(settings[key])
	row := &SwitchRow{Key: key, Name: words.name, Help: words.help, Weighty: sw.Weighty, Switch: onOff(on)}
	if !s.switchesHere(settings) {
		row.Elsewhere = switchTerminal(key, !on)
	}
	return row
}

// handleSwitchPost takes the form of a switch's row on the Config hub: turn
// the switch the route names on or off, as the request's user, who must be an
// operator. On of a weighty switch is raised under a fresh sign-in; anything
// else is written at once. Where this window has no control to draw it writes
// nothing and says where the switch is changed. It is registered only on a
// view that acts, as the other POST routes are.
func (s *Server) handleSwitchPost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes a switch's change only from its own pages: the request's origin is "+quoted(origin)+", not this view's. A page on another site cannot turn a switch on or off as this view's user",
			http.StatusForbidden)
		return
	}
	ctx, key := r.Context(), r.PathValue("key")
	sw, ok := store.Switches[key]
	if !ok {
		s.fail(w, r, fmt.Errorf("switch %q: %w", key, store.ErrNotFound))
		return
	}
	noun := switchWords[key].noun
	if !s.isOperator(ctx) {
		s.configAgain(w, r, noun+" are the operator's to turn on and off")
		return
	}
	var on bool
	switch action := r.PostFormValue("action"); action {
	case "on":
		on = true
	case "off":
	case "":
		s.configAgain(w, r, "on or off: the button names the change")
		return
	default:
		s.configAgain(w, r, fmt.Sprintf("no %s change is named %q", noun, action))
		return
	}
	settings, err := s.st.Settings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch {
	case !s.switchesHere(settings):
		s.configAgain(w, r, switchTerminal(key, on))
	case on && sw.Weighty:
		s.raiseSwitch(w, r, key)
	default:
		s.writeSwitch(w, r, key, on, false)
	}
}

// raiseSwitch turns the weighty switch key on under a fresh sign-in, as
// raiseDelegation raises the delegation: at once where the session's last
// authentication is already a strong re-authentication by this operator
// inside the window, else after the gateway authenticates now, the one-use
// state returning to this switch alone. Nothing is written before then.
func (s *Server) raiseSwitch(w http.ResponseWriter, r *http.Request, key string) {
	ctx := r.Context()
	user := s.acting(ctx)
	if _, since, ok := s.strongAuth(ctx, user); ok && s.freshSession(ctx, since) {
		s.writeSwitch(w, r, key, true, true)
		return
	}
	state := freshState()
	s.putFresh(state, freshChallenge{bead: switchChallenge + key, user: user, at: time.Now()})
	freshRedirect(w, r, "/config/delegation/fresh/"+state)
}

// writeSwitch sets the switch key as the request's user, in one SetSwitch that
// sets nothing else, and lands on the hub. weighed says the person has passed
// the gate, which in the hosted web is the fresh sign-in: only the two callers
// that hold one say it, and SetSwitch refuses a weighty switch's on without it
// before it writes anything.
func (s *Server) writeSwitch(w http.ResponseWriter, r *http.Request, key string, on, weighed bool) {
	ctx := r.Context()
	if _, err := s.st.SetSwitch(ctx, key, on, s.acting(ctx), weighed); err != nil {
		s.configAgain(w, r, err.Error())
		return
	}
	redirect(w, r, "/config")
}
