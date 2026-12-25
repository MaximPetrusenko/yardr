package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// This file switches a crew member to another harness, model or effort from
// the operator's own client: the call that plans the change and saves it, what
// the member keeps while its sessions move, and the write that puts the old
// settings back where the first start on the new ones fails. The daemon's half
// (the handoff, the restart, the judging of the start) is
// internal/dispatch/crewswitch.go.

// HandleSwitch is the key of a session's handle that holds the mark of the
// switch its start was made with (CrewSwitch.Mark). A live session without the
// standing switch's mark is still to move. Start times would not tell the two
// apart: a start under way when the switch is saved runs on the old settings
// and is recorded after it.
const HandleSwitch = "switch_at"

// CrewSwitch is a change of a crew member's settings that its sessions have
// not all come up on yet (PutCrewSettings).
type CrewSwitch struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
	// Since is the At of the first of the switches that stand as one: a call
	// made while a switch stands takes a new At and keeps the rest.
	Since time.Time `json:"since,omitzero"`
	// Was holds what the switch replaced, by config key, and Is what it wrote
	// there, null for a key that is not set. A key whose value is not Is any
	// longer was changed since by someone else, and is not put back.
	Was map[string]any `json:"was,omitempty"`
	Is  map[string]any `json:"is,omitempty"`
}

// Mark is the switch as a session's handle names it (HandleSwitch), "" for
// none.
func (sw *CrewSwitch) Mark() string {
	if sw == nil {
		return ""
	}
	return sw.At.UTC().Format(time.RFC3339Nano)
}

// Told is the switch as a reader of the member is told it: when it was made and
// by whom. What it replaced is the operator's configuration, args among it, and
// only the write that puts it back has a use for it.
func (sw *CrewSwitch) Told() *CrewSwitch {
	if sw == nil {
		return nil
	}
	return &CrewSwitch{At: sw.At, By: sw.By}
}

// switchMark is the mark of the switch the session was started with, "" for a
// session no switch started.
func (st CrewSession) switchMark() string {
	mark, _ := st.Handle[HandleSwitch].(string)
	return mark
}

// ToMove reports whether the session still runs, or would start, on what a
// standing switch replaced: its handle does not carry the switch's mark.
func (r CrewMember) ToMove(st CrewSession) bool {
	return r.Switch != nil && st.switchMark() != r.Switch.Mark()
}

// underway reports whether a start of the session is being made, or is about
// to be: one is on record that has not failed, or the session was stopped
// for a restart that no start has answered yet.
func (st CrewSession) underway() bool {
	return !st.Live() && (st.Starting != nil && st.RetryAfter == nil || st.RestartRequested != "")
}

// startAgain clears what keeps a session from being started now: its failed
// starts, the wait after the last of them and a member that was given up.
func (st *CrewSession) startAgain() {
	st.Failures, st.RetryAfter = 0, nil
	if st.State == "failed" {
		st.State = "stopped"
	}
}

// eachSession calls fn with the line session and every conversation session
// of r, and keeps what fn changes: for a member a write has read, whose
// sessions no one else holds.
func (r *CrewMember) eachSession(fn func(st *CrewSession)) {
	fn(&r.CrewSession)
	for user, cs := range r.Conversations {
		fn(&cs)
		r.Conversations[user] = cs
	}
}

// SwitchLived reports whether the standing switch is over: a session runs, none
// the member keeps is being started, and every one that runs carries the
// switch's mark and has lived MinSessionLife at now, by the clock of who asks.
// due is when to ask again where only their age is wanting, the zero time
// otherwise.
func (r CrewMember) SwitchLived(now time.Time) (over bool, due time.Time) {
	if r.Switch == nil {
		return false, time.Time{}
	}
	sessions := []CrewSession{r.CrewSession}
	for user, st := range r.Conversations {
		if st.Live() || r.HasConversation(user) {
			sessions = append(sessions, st)
		}
	}
	live := false
	for _, st := range sessions {
		switch {
		case st.underway() || st.Live() && (r.ToMove(st) || st.StartedAt == nil):
			return false, time.Time{}
		case st.Live():
			live = true
			if at := st.StartedAt.Add(MinSessionLife); now.Before(at) && at.After(due) {
				due = at
			}
		}
	}
	return live && due.IsZero(), due
}

// CrewRuns is everything a session of a crew member runs on, as the operator
// confirms a switch by it. A text that is "" is not known, or not set.
type CrewRuns struct {
	Kind          string `json:"kind"`
	Model         string `json:"model"`
	Effort        string `json:"effort"`
	FallbackModel string `json:"fallback_model"`
	// Args are the flags word for word, and Preset the label of the kind's
	// permission preset whose flags are exactly those.
	Args   []string `json:"args"`
	Preset string   `json:"preset"`
	// Provider is the subscription the sessions burn.
	Provider string `json:"provider"`
	// Logins are the line session's, first and with no user, and one for each
	// user with an env_for_ file.
	Logins []CrewLogin `json:"logins"`
}

// CrewLogin is the login one session of a crew member runs on: how it reaches
// the session and the account it names. It never holds a key or a token.
type CrewLogin struct {
	User string `json:"user"`
	// Way is one of the LoginBy words, "" where the file that would say cannot
	// be read.
	Way string `json:"way"`
	// Account is the address the login names, "" where none can be read.
	Account string `json:"account"`
}

// The ways a login reaches a session (CrewLogin.Way).
const (
	LoginByEnvFile    = "env_file"    // the session's own env file carries it
	LoginByEnvCommand = "env_command" // the member's env_command runs at each start and may print one
	LoginByKey        = "key"         // the yard's key file of the kind
	LoginByProgram    = "program"     // the harness's own login on the machine
)

// CrewChange is what PutCrewSettings answers: what the sessions ran on and
// what they will. Given back as expect, it is what the operator confirmed.
type CrewChange struct {
	Was CrewRuns `json:"was"`
	Is  CrewRuns `json:"is"`
	// Switch is the switch that stands for the change, null for a plan and
	// where no session runs.
	Switch *CrewSwitch `json:"switch"`
}

// CrewReader works out the provider and the logins the sessions of member run
// on, from the yard's sources and the operator as the write read them. It is
// called inside a write, so it reads files alone: a read of the store would
// wait for the write that waits for it.
type CrewReader func(member CrewMember, sources []Source, operator string) (provider string, logins []CrewLogin)

// SetCrewReader tells the store how its owning process works out what a crew
// member's sessions run on. A store no server owns has none, and
// PutCrewSettings of it is refused.
func (s *Store) SetCrewReader(r CrewReader) { s.crewReader = r }

// crewRuns is what the sessions of m run on, as this write reads the yard.
func (w *wtx) crewRuns(m CrewMember) (CrewRuns, error) {
	if w.store == nil || w.store.crewReader == nil {
		return CrewRuns{}, fmt.Errorf("crew member %s: what its sessions run on is worked out by yardr server, and this store has none", m.Name)
	}
	var sources []Source
	if err := each(w.Tx, bSources, "", func(_ []byte, src *Source) error {
		sources = append(sources, *src)
		return nil
	}); err != nil {
		return CrewRuns{}, err
	}
	operator, err := operatorIn(w.Tx)
	if err != nil {
		return CrewRuns{}, err
	}
	cat := w.catalogue()
	out := CrewRuns{Kind: cat.configKind(m.Config), Args: append([]string{}, argWords(asStored(m.Config)["args"])...)}
	out.Model, _ = m.Config["model"].(string)
	out.Effort, _ = m.Config["effort"].(string)
	out.FallbackModel, _ = m.Config["fallback_model"].(string)
	for _, p := range cat.presets(out.Kind) {
		if slices.Equal(p.Args, out.Args) {
			out.Preset = p.Label
			break
		}
	}
	out.Provider, out.Logins = w.store.crewReader(m, sources, operator)
	return out, nil
}

// fields are what c says, one field at a time under the name the call's
// answer has it by, for two of them to be held to each other.
func (c CrewRuns) fields() [][2]string {
	users := make([]string, len(c.Logins))
	for i, l := range c.Logins {
		users[i] = l.User
	}
	out := [][2]string{
		{"kind", c.Kind}, {"model", c.Model}, {"effort", c.Effort}, {"fallback_model", c.FallbackModel},
		{"args", grantSettingText(append([]string{}, c.Args...), true)}, {"preset", c.Preset}, {"provider", c.Provider},
		{"logins", grantSettingText(users, true)},
	}
	for _, l := range c.Logins {
		name := "logins[" + or(l.User, "line session") + "]."
		out = append(out, [2]string{name + "way", l.Way}, [2]string{name + "account", l.Account})
	}
	return out
}

// movedFrom names the first field in which now differs from read, with both
// values, "" where there is none. half is the half of the answer they are. A
// field that was unknown and is known now differs as any other does.
func (now CrewRuns) movedFrom(read CrewRuns, half string) string {
	was := read.fields()
	for i, f := range now.fields() {
		// The users of the logins are compared before the logins are, so the
		// two lists are of one length from there on.
		if f != was[i] {
			return fmt.Sprintf("%s.%s is %s, not the %s it was confirmed as", half, f[0], or(f[1], "(not known)"), or(was[i][1], "(not known)"))
		}
	}
	return ""
}

// crewSwitchSets are the settings PutCrewSettings takes, and crewSwitchKeys
// every config key a change of them can touch.
var (
	crewSwitchSets = []string{"kind", "model", "effort", "provider"}
	crewSwitchKeys = []string{"kind", "model", "effort", "provider", "fallback_model", "args"}
)

// errCrewPlan ends the write of a call that only plans: everything a save
// checks was checked, and nothing of it is kept.
var errCrewPlan = errors.New("a plan saves nothing")

// PutCrewSettings changes the kind, model, effort or provider of the crew
// member crew, as the operator's own client does, at once and with no card. The
// daemon then has each running session write its handoff and starts the next on
// the new settings.
//
// Without expect it is the plan: it makes every check a save makes, answers
// what the sessions run on and what they would, and saves nothing. With
// expect, the plan's answer given back, it saves, and refuses where any field
// of either half reads otherwise now: what the operator confirmed is what
// runs. A save made again after it took is answered and writes nothing. Only an
// effort alone is saved without weighed.
//
// A model, an effort, a fallback model and a provider are of their kind, so a
// change of kind takes away each that set does not name, and preset names the
// new kind's permission preset whose flags its args become.
//
// Every use is the operator's, a plan and a model alone too: crew set lets a
// member change its own model, and this call would restart it on one.
func (s *Store) PutCrewSettings(ctx context.Context, crew string, set map[string]any, unset []string, preset string, expect *CrewChange, actor string, weighed bool) (*CrewChange, error) {
	names := append(slices.Sorted(maps.Keys(set)), unset...)
	for i, k := range names {
		if !slices.Contains(crewSwitchSets, k) {
			return nil, fmt.Errorf("changing crew member %s: %s is not changed from a device: set it on the yard's machine, with yardr crew set %s %s=<value>", crew, k, crew, k)
		}
		if slices.Contains(names[:i], k) {
			return nil, fmt.Errorf("changing crew member %s: %s is named twice: set it or unset it", crew, k)
		}
		if v, sets := set[k]; sets {
			if text, _ := v.(string); text == "" {
				return nil, fmt.Errorf("changing crew member %s: %s is set to no word: name one, or unset it", crew, k)
			}
		}
	}
	routine := preset == "" && slices.Equal(names, []string{"effort"})
	if err := weighedWriteRefusal("changing crew member "+crew, weighed); err != nil && expect != nil && !routine {
		return nil, err
	}
	out := &CrewChange{}
	err := s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		if err := w.may(ctx, actor, ActChangeCrew, Object{Kind: KindCrew, Name: crew, Ask: Alone,
			Does: fmt.Sprintf("change %s on crew member %s", or(strings.Join(names, ", "), "the settings"), crew)}); err != nil {
			return err
		}
		var have CrewMember
		if ok, err := get(w.Tx, bCrew, crew, &have); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("crew member %s: %w", crew, ErrNotFound)
		}
		if out.Was, err = w.crewRuns(have); err != nil {
			return err
		}
		if expect != nil && out.Was.movedFrom(expect.Is, "is") == "" && out.Was.movedFrom(expect.Was, "was") != "" {
			// It stands as was confirmed already: the save took, and the
			// client did not hear so.
			out.Is, out.Switch = out.Was, have.Switch.Told()
			return errCrewPlan
		}
		def := have
		if def.Config, err = switchedConfig(w.catalogue(), have, set, unset, preset); err != nil {
			return err
		}
		changed := false
		r, err := w.putCrew(ctx, def, actor, nil, func(r *CrewMember) {
			changed = r.switchFrom(have.Config, actor)
		})
		if err != nil {
			return err
		}
		if out.Is, err = w.crewRuns(*r); err != nil {
			return err
		}
		if expect == nil {
			return errCrewPlan
		}
		moved := or(out.Was.movedFrom(expect.Was, "was"), out.Is.movedFrom(expect.Is, "is"))
		if moved != "" {
			return fmt.Errorf("crew member %s: %s: it changed since it was read, so read the change again and confirm that", crew, moved)
		}
		out.Switch = r.Switch.Told()
		if !changed {
			return errCrewPlan
		}
		return nil
	})
	if err != nil && !errors.Is(err, errCrewPlan) {
		return nil, err
	}
	return out, nil
}

// switchedConfig is the config of have with the call's edit made in it.
func switchedConfig(cat Catalogue, have CrewMember, set map[string]any, unset []string, preset string) (map[string]any, error) {
	subject := "crew member " + have.Name
	cfg := maps.Clone(have.Config)
	if cfg == nil {
		cfg = map[string]any{}
	}
	if kind, ok := set["kind"].(string); ok {
		if err := checkHarnessKind(cat, subject, kind); err != nil {
			return nil, err
		}
	}
	maps.Copy(cfg, set)
	for _, k := range unset {
		delete(cfg, k)
	}
	kind := cat.configKind(cfg)
	if kind == cat.configKind(have.Config) {
		if preset != "" {
			return nil, fmt.Errorf("%s: a preset goes with a change of kind, and it runs %s already: change its args on the yard's machine, with yardr crew set %s args=<flags>", subject, kind, have.Name)
		}
		return cfg, nil
	}
	for _, k := range []string{"model", "effort", "provider", "fallback_model", "args"} {
		if _, named := set[k]; !named {
			delete(cfg, k)
		}
	}
	if preset == "" {
		if labels := cat.presetLabels(kind); len(labels) > 0 {
			return nil, fmt.Errorf("%s: a change to %s names the permission preset its sessions start with, as preset: one of %s", subject, or(cat.label(kind), kind), strings.Join(labels, ", "))
		}
		return cfg, nil
	}
	p, ok := cat.preset(kind, preset)
	if !ok {
		return nil, noPreset(cat, subject, kind, preset, "one")
	}
	if len(p.Args) > 0 {
		cfg["args"] = asStored(map[string]any{"args": p.Args})["args"]
	}
	return cfg, nil
}

// switchFrom records on r that by changed its config from before, for the
// daemon to move its sessions by, and reports false where no key changed. A
// member none of whose sessions runs or is being started keeps no switch: its
// next start reads the settings as any start does. A session that failed, or
// waits after a failed start, starts at once on the new ones.
//
// A change made while a switch stands is part of it: what the first call
// replaced is what a failed start goes back to. One that gives exactly that
// back, before a session was started on anything else, leaves nothing to move;
// once one was, a failed start goes back to what this call replaced, for what
// the first replaced is then the very settings that failed.
func (r *CrewMember) switchFrom(before map[string]any, by string) bool {
	replaced, wrote := map[string]any{}, map[string]any{}
	for _, k := range crewSwitchKeys {
		if !sameSetting(before[k], r.Config[k]) {
			replaced[k], wrote[k] = before[k], r.Config[k]
		}
	}
	if len(wrote) == 0 {
		return false
	}
	sw := CrewSwitch{At: now(), By: by, Was: maps.Clone(replaced), Is: maps.Clone(wrote)}
	sw.Since = sw.At
	if old := r.Switch; old != nil {
		sw.Since = old.Since
		maps.Copy(sw.Was, old.Was)
		sw.Is = maps.Clone(old.Is)
		maps.Copy(sw.Is, wrote)
		if !sw.At.After(old.At) {
			sw.At = old.At.Add(time.Microsecond) // a mark names one switch
		}
	}
	running, started := false, false
	r.eachSession(func(st *CrewSession) {
		running = running || st.Live() || st.underway()
		mark := ""
		switch {
		case st.Live():
			mark = st.switchMark()
		case st.underway() && st.Starting != nil:
			mark, _ = st.Starting[HandleSwitch].(string)
		case st.underway():
			mark = st.switchMark()
		}
		at, err := time.Parse(time.RFC3339Nano, mark)
		started = started || err == nil && !at.Before(sw.Since)
		if !st.Live() {
			st.startAgain()
		}
	})
	back, alike := r.Switch != nil, r.Switch != nil
	for k, was := range sw.Was {
		same := sameSetting(was, r.Config[k])
		back = back && same
		alike = alike && (same || k == "fallback_model") // no start reads a fallback
	}
	if alike && started {
		sw.Was, sw.Is = replaced, wrote
	}
	if r.Switch = &sw; !running || back && !started {
		r.Switch = nil
	}
	return true
}

// errNoSwitch ends the write of a put-back whose switch does not stand.
var errNoSwitch = errors.New("no such switch stands")

// CrewSwitchBackFor puts back what the switch made at at replaced, once a start
// made with it failed: each key that still holds what the switch wrote gets its
// old value, one changed since keeps its newer, the switch is over, and every
// session that does not run starts at once. It answers the member as it stands
// then, nil where that switch stands no longer: a newer one has its own start to
// be judged by. The daemon's alone (daemonOnly): it judges the starts, and the
// write is no one's change of the settings.
func (s *Store) CrewSwitchBackFor(ctx context.Context, name string, at time.Time) (*CrewMember, error) {
	if err := s.daemonOnly(ctx, "CrewSwitchBackFor"); err != nil {
		return nil, err
	}
	var out *CrewMember
	err := s.changeCrew(name, "yard", func(w *wtx, r *CrewMember) error {
		if r.Switch == nil || !r.Switch.At.Equal(at) {
			return errNoSwitch
		}
		if r.Config == nil {
			r.Config = map[string]any{}
		}
		for k, was := range r.Switch.Was {
			switch {
			case !sameSetting(r.Config[k], r.Switch.Is[k]):
			case was == nil:
				delete(r.Config, k)
			default:
				r.Config[k] = was
			}
		}
		r.Switch = nil
		r.eachSession(func(st *CrewSession) {
			if !st.Live() {
				st.startAgain()
			}
		})
		out = r
		return w.event(r.Journal, "crew_defined", "yard", map[string]any{"crew": r.Name, "runner": r.Runner})
	})
	if errors.Is(err, errNoSwitch) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out.derived()
	return out, nil
}
