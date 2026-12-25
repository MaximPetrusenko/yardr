package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// switchYard is a yard whose operator is jo, with ada as its other user and a
// crew member porter on claude, and the reading of what a member's sessions run
// on, which the test changes under it as a file on the yard's machine would.
type switchYard struct {
	t *testing.T
	store.API
	own      *store.Store
	ctx      context.Context
	provider string
	logins   []store.CrewLogin
}

func newSwitchYard(t *testing.T) *switchYard {
	t.Helper()
	y := &switchYard{t: t, ctx: context.Background(), provider: "anthropic",
		logins: []store.CrewLogin{{Way: store.LoginByProgram, Account: "jo@example.com"}}}
	y.API, y.own = storetest.NewOwned(t)
	y.own.SetCrewReader(func(m store.CrewMember, _ []store.Source, operator string) (string, []store.CrewLogin) {
		if operator != "jo" {
			t.Errorf("the reader is given operator %q, want jo", operator)
		}
		return y.provider, slices.Clone(y.logins)
	})
	for _, u := range []string{"jo", "ada"} {
		_, err := y.AddUser(y.ctx, u, "jo")
		y.must(err)
	}
	y.must(y.SetSetting(y.ctx, store.OperatorSetting, "jo", "jo"))
	_, err := y.PutCrew(y.ctx, store.CrewMember{Name: "porter", Runner: "herdr", Dir: "/srv", Config: map[string]any{
		"kind": "claude", "model": "opus", "effort": "high", "fallback_model": "sonnet", "provider": "anthropic",
		"args": []string{"--permission-mode", "auto"}, "prompt": "/srv/porter.md"}}, "jo")
	y.must(err)
	return y
}

func (y *switchYard) must(err error) {
	y.t.Helper()
	if err != nil {
		y.t.Fatal(err)
	}
}

func (y *switchYard) refused(what string, err error, says string) {
	y.t.Helper()
	if err == nil || !strings.Contains(err.Error(), says) {
		y.t.Errorf("%s = %v, want it refused saying %q", what, err, says)
	}
}

func (y *switchYard) porter() store.CrewMember {
	y.t.Helper()
	m, err := y.GetCrew(y.ctx, "porter")
	y.must(err)
	return *m
}

// plan plans the change set, unset and preset make, and save makes it as the
// plan answered it. Both ask the store itself: over the socket the call holds a
// kind to the programs of the machine the test runs on (rpc.putCrewSettings).
func (y *switchYard) plan(set map[string]any, unset []string, preset string) (*store.CrewChange, error) {
	return y.own.PutCrewSettings(y.ctx, "porter", set, unset, preset, nil, "jo", false)
}

func (y *switchYard) save(set map[string]any, unset []string, preset string) *store.CrewChange {
	y.t.Helper()
	plan, err := y.plan(set, unset, preset)
	y.must(err)
	ch, err := y.own.PutCrewSettings(y.ctx, "porter", set, unset, preset, plan, "jo", true)
	y.must(err)
	return ch
}

// start records a session of porter as the daemon does once its start returned,
// with the mark of the switch it was made with.
func (y *switchYard) start(user, mark string) {
	y.t.Helper()
	h := map[string]any{"agent": "porter-" + user}
	if mark != "" {
		h[store.HandleSwitch] = mark
	}
	y.must(y.CrewStartingFor(y.ctx, "porter", user, h))
	y.must(y.CrewStartedFor(y.ctx, "porter", user, h))
}

// The call follows one member through each rule: the plan saves nothing and says
// what runs, the save is held to all of it, and a change of kind takes along
// nothing of the old one that it does not name.
func TestPutCrewSettings(t *testing.T) {
	t.Parallel()
	y := newSwitchYard(t)
	was := y.porter()
	defined := func() int {
		t.Helper()
		evs, err := y.EventsOfKind(y.ctx, "crew_defined", 100)
		y.must(err)
		return len(evs)
	}
	n := defined()

	// The plan, unweighed: everything a session runs on, before and after.
	toCodex := map[string]any{"kind": "codex", "model": "gpt-5.5"}
	plan, err := y.plan(toCodex, nil, "approve-for-me")
	y.must(err)
	wantWas := store.CrewRuns{Kind: "claude", Model: "opus", Effort: "high", FallbackModel: "sonnet",
		Args: []string{"--permission-mode", "auto"}, Preset: "auto", Provider: "anthropic", Logins: y.logins}
	if !reflect.DeepEqual(plan.Was, wantWas) {
		t.Errorf("the plan says it runs on %+v, want %+v", plan.Was, wantWas)
	}
	if is := plan.Is; is.Kind != "codex" || is.Model != "gpt-5.5" || is.Effort != "" || is.FallbackModel != "" || !slices.Equal(is.Args, []string{"--approve-for-me"}) || is.Preset != "approve for me" || plan.Switch != nil {
		t.Errorf("the plan says it will run on %+v (switch %+v), want codex with the preset's flags and nothing of claude's", is, plan.Switch)
	}
	if now := y.porter(); !reflect.DeepEqual(now, was) || defined() != n {
		t.Errorf("a plan wrote: %+v", now)
	}

	// Weight: a model is not saved without it, an effort alone is.
	_, err = y.own.PutCrewSettings(y.ctx, "porter", toCodex, nil, "approve-for-me", plan, "jo", false)
	y.refused("an unweighed kind", err, "changing crew member porter is weighty (code)")
	model := map[string]any{"model": "sonnet"}
	mplan, err := y.plan(model, nil, "")
	y.must(err)
	_, err = y.own.PutCrewSettings(y.ctx, "porter", model, nil, "", mplan, "jo", false)
	y.refused("an unweighed model", err, "changing crew member porter is weighty (code)")
	effort := map[string]any{"effort": "low"}
	eplan, err := y.plan(effort, nil, "")
	y.must(err)
	ch, err := y.own.PutCrewSettings(y.ctx, "porter", effort, nil, "", eplan, "jo", false)
	y.must(err)
	if ch.Switch != nil || y.porter().Effort != "low" || y.porter().Model != "opus" {
		t.Errorf("an effort alone answered %+v and the member stands %+v, want it saved, with no switch where no session runs", ch, y.porter())
	}
	// The same save again, as of a client that did not hear of the first.
	n = defined()
	if again, err := y.own.PutCrewSettings(y.ctx, "porter", effort, nil, "", eplan, "jo", false); err != nil || !reflect.DeepEqual(again.Is, ch.Is) || defined() != n {
		t.Errorf("the save made again = %+v, %v, want it answered and nothing written", again, err)
	}

	// What was confirmed is what runs: any field that reads otherwise is
	// refused, naming both values, and so is one that was unknown.
	y.provider, y.logins = "", []store.CrewLogin{{Way: store.LoginByProgram}}
	plan, err = y.plan(toCodex, nil, "approve-for-me")
	y.must(err)
	stands := y.porter()
	n = defined()
	hold := func(what, says string) {
		t.Helper()
		_, err := y.own.PutCrewSettings(y.ctx, "porter", toCodex, nil, "approve-for-me", plan, "jo", true)
		y.refused(what, err, says)
		if defined() != n {
			t.Errorf("%s wrote", what)
		}
	}
	y.provider = "openai"
	hold("a provider known now", "crew member porter: was.provider is openai, not the (not known) it was confirmed as")
	y.provider, y.logins[0].Account = "", "ada@example.com"
	hold("an account known now", "was.logins[line session].account is ada@example.com, not the (not known) it was confirmed as")
	y.logins = []store.CrewLogin{{Way: store.LoginByKey}}
	hold("a login that comes another way", "was.logins[line session].way is key, not the program it was confirmed as")
	y.logins = []store.CrewLogin{{Way: store.LoginByProgram}, {User: "ada", Way: store.LoginByEnvFile}}
	hold("a session more", `was.logins is ["","ada"], not the [""] it was confirmed as`)
	y.logins = []store.CrewLogin{{Way: store.LoginByProgram}}
	moved := stands
	moved.Config = map[string]any{"kind": "claude", "model": "opus", "effort": "low", "fallback_model": "sonnet", "provider": "anthropic",
		"args": []string{"--dangerously-skip-permissions"}, "prompt": "/srv/porter.md"}
	moved.Revision = ""
	_, err = y.PutCrew(y.ctx, moved, "jo")
	y.must(err)
	n = defined()
	hold("args that moved", `was.args is ["--dangerously-skip-permissions"], not the ["--permission-mode","auto"] it was confirmed as`)

	// A change of kind names a preset of the new kind, where it has any, and one
	// that is no change of kind names none.
	_, err = y.plan(toCodex, nil, "")
	y.refused("a kind without its preset", err, "names the permission preset its sessions start with, as preset: one of ")
	_, err = y.plan(toCodex, nil, "no-such")
	y.refused("a preset the kind has not", err, `codex has no permission preset "no-such"`)
	_, err = y.plan(map[string]any{"kind": "pi"}, nil, "auto")
	y.refused("a preset of a kind with none", err, `pi has no permission preset "auto" (it has: none)`)
	if plan, err := y.plan(map[string]any{"kind": "pi"}, nil, ""); err != nil || len(plan.Is.Args) != 0 || plan.Is.Model != "" {
		t.Errorf("a kind with no presets = %+v, %v, want it planned with no args", plan, err)
	}
	_, err = y.plan(model, nil, "auto")
	y.refused("a preset with no change of kind", err, "a preset goes with a change of kind")
	_, err = y.plan(map[string]any{"kind": "no-kind"}, nil, "")
	y.refused("a kind the yard does not know", err, `kind "no-kind" is no harness kind the yard knows`)
	_, err = y.plan(map[string]any{"effort": "turbo"}, nil, "")
	y.refused("a level the kind has not", err, `effort "turbo" is no level claude takes`)
	for _, k := range []string{"args", "prompt", "env_file", "fallback_model", "dir"} {
		_, err := y.plan(map[string]any{k: "x"}, nil, "")
		y.refused(k, err, k+" is not changed from a device: set it on the yard's machine, with yardr crew set porter "+k+"=<value>")
		_, err = y.plan(nil, []string{k}, "")
		y.refused(k+" unset", err, k+" is not changed from a device")
	}
	_, err = y.plan(map[string]any{"model": ""}, nil, "")
	y.refused("a model of no word", err, "model is set to no word")
	_, err = y.plan(model, []string{"model"}, "")
	y.refused("a model set and unset", err, "model is named twice")

	// Saved: the four settings of the old kind are gone unless named, the args
	// are the preset's, and what is no kind's stays.
	y.save(toCodex, nil, "approve-for-me")
	now := y.porter()
	for _, k := range []string{"effort", "fallback_model", "provider"} {
		if v, kept := now.Config[k]; kept {
			t.Errorf("%s=%v came along to another kind", k, v)
		}
	}
	if now.Kind != "codex" || now.Model != "gpt-5.5" || now.Dir != "/srv" || now.Config["prompt"] != "/srv/porter.md" || reflect.DeepEqual(now.Config["args"], moved.Config["args"]) {
		t.Errorf("the member stands %+v, want it on codex with its prompt and directory", now)
	}
	y.save(map[string]any{"kind": "claude", "effort": "max", "provider": "anthropic"}, nil, "auto")
	now = y.porter()
	if _, model := now.Config["model"]; model || now.Effort != "max" || now.Config["provider"] != "anthropic" {
		t.Errorf("the member stands %+v, want the named effort and provider and no model", now.Config)
	}
	if _, err := y.own.PutCrewSettings(y.ctx, "nobody", model, nil, "", nil, "jo", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a member that is not there = %v, want it not found", err)
	}
}

// Every use of the call is the operator's, a plan and a model alone as well:
// crew set lets a member change its own model, and this would restart it on one.
// A pane is whose it is, whatever actor it names.
func TestPutCrewSettingsIsTheOperators(t *testing.T) {
	t.Parallel()
	y := newSwitchYard(t)
	model := map[string]any{"model": "sonnet"}
	plan, err := y.plan(model, nil, "")
	y.must(err)
	pane, handle := paneCtx(t, y.ctx)
	calls := func(ctx context.Context, actor, who string) {
		t.Helper()
		for what, expect := range map[string]*store.CrewChange{"a plan": nil, "a save": plan} {
			_, err := y.own.PutCrewSettings(ctx, "porter", model, nil, "", expect, actor, true)
			y.refused(what+" by "+who, err, "only the operator (jo) may change model on crew member porter")
		}
	}
	calls(y.ctx, "ada", "another user")
	calls(y.ctx, "porter", "the member itself")
	y.must(y.own.CrewStartedFor(y.ctx, "porter", "", handle))
	calls(pane, "jo", "the member's pane as the operator")
	y.must(y.own.CrewStoppedFor(y.ctx, "porter", "", "gone"))
	if got := y.porter().Model; got != "opus" {
		t.Errorf("the member runs %s, want the model it had", got)
	}
	// A store with no server behind it says what a session runs on nowhere.
	bare := newSwitchYard(t)
	bare.own.SetCrewReader(nil)
	_, err = bare.plan(model, nil, "")
	y.refused("a store with no reader", err, "what its sessions run on is worked out by yardr server")
}

// The switch that stands for a change: made where a session runs, taken further
// by a second change, gone when the first is taken back in time, ended by the
// daemon's word, and put back as far as nobody else changed the settings since.
func TestCrewSwitchStands(t *testing.T) {
	t.Parallel()
	y := newSwitchYard(t)
	mark := func(ch *store.CrewChange) string {
		t.Helper()
		sw := y.porter().Switch
		if ch.Switch == nil || sw == nil || !sw.At.Equal(ch.Switch.At) || sw.By != "jo" {
			t.Fatalf("the save answers switch %+v and the member has %+v, want one by jo", ch.Switch, sw)
		}
		if sw.Was != nil || sw.Is != nil {
			t.Errorf("a reader is told what the switch replaced: %+v", sw)
		}
		return sw.Mark()
	}
	stood := y.porter()
	stood.Revision = ""
	y.start("", "")

	// Taken back before a session started on it: nothing is left to move.
	y.save(map[string]any{"model": "haiku"}, nil, "")
	if y.porter().Switch == nil {
		t.Fatal("no switch stands for a change under a running session")
	}
	if ch := y.save(map[string]any{"model": "opus"}, nil, ""); ch.Switch != nil || y.porter().Switch != nil {
		t.Errorf("the change taken back leaves %+v", y.porter().Switch)
	}

	// A second change is part of the first: it takes a new mark, and what is
	// put back is what stood before both. Taken back once a session runs on it,
	// the switch stands, for that session to move again.
	first := mark(y.save(map[string]any{"kind": "codex"}, nil, "approve-for-me"))
	y.start("", first)
	back := mark(y.save(map[string]any{"kind": "claude", "model": "opus", "effort": "high", "provider": "anthropic"}, nil, "auto"))
	if back == first {
		t.Error("the second change has the first one's mark")
	}
	// That start failing goes back to codex, which ran, and not to the claude
	// that failed, though claude is what stood before both.
	y.must(y.CrewStoppedFor(y.ctx, "porter", "", "gone"))
	got, err := y.CrewSwitchBackFor(y.ctx, "porter", y.porter().Switch.At)
	y.must(err)
	if got.Kind != "codex" || y.porter().Kind != "codex" || y.porter().Switch != nil {
		t.Errorf("put back, the member stands %+v, want what ran before the start that failed", y.porter())
	}
	_, err = y.PutCrew(y.ctx, stood, "jo")
	y.must(err)
	y.start("", "")
	mark(y.save(map[string]any{"kind": "codex"}, nil, "approve-for-me"))
	second := mark(y.save(map[string]any{"kind": "codex", "model": "gpt-5.5"}, nil, ""))
	at := y.porter().Switch.At
	if m, err := y.CrewSwitchBackFor(y.ctx, "porter", at.Add(-time.Second)); m != nil || err != nil || y.porter().Switch == nil {
		t.Errorf("a put-back for a switch that stands no longer = %+v, %v, want nothing done", m, err)
	}
	// Changed at a terminal meanwhile, the model keeps its newer value.
	m := y.porter()
	m.Revision = ""
	m.Config["model"] = "gpt-5.5-mini"
	_, err = y.PutCrew(y.ctx, m, "jo")
	y.must(err)
	if y.porter().Switch.Mark() != second {
		t.Error("crew set took the switch away")
	}
	y.must(y.CrewStoppedFor(y.ctx, "porter", "", "gone"))
	y.must(y.CrewStartFailedFor(y.ctx, "porter", "", "no such model", time.Hour))
	got, err = y.CrewSwitchBackFor(y.ctx, "porter", at)
	y.must(err)
	want := map[string]any{"kind": "claude", "model": "gpt-5.5-mini", "effort": "high", "fallback_model": "sonnet", "provider": "anthropic",
		"args": []any{"--permission-mode", "auto"}, "prompt": "/srv/porter.md"}
	if stands := y.porter(); !reflect.DeepEqual(stands.Config, want) || !reflect.DeepEqual(got.Config, want) || stands.Switch != nil ||
		stands.Failures != 0 || stands.RetryAfter != nil {
		t.Errorf("put back, the member stands %+v, want %v with no switch and no wait", stands, want)
	}

	// A member given up starts at once on what it is switched to.
	for range store.MaxStartFails {
		y.must(y.CrewStartFailedFor(y.ctx, "porter", "", "no such model", time.Hour))
	}
	if y.porter().State != "failed" {
		t.Fatalf("the member is %s, want it given up", y.porter().State)
	}
	if ch := y.save(map[string]any{"model": "opus"}, nil, ""); ch.Switch != nil {
		t.Errorf("a switch stands where no session runs: %+v", ch.Switch)
	}
	if m := y.porter(); m.State != "stopped" || m.Failures != 0 || m.RetryAfter != nil {
		t.Errorf("the member is %s after %d failures, retry %v, want it to start at once", m.State, m.Failures, m.RetryAfter)
	}

	// Over: every session that runs carries the mark and has lived, and the
	// daemon says so. A start that is under way as the change is saved counts as
	// a session that runs.
	y.must(y.CrewStartingFor(y.ctx, "porter", "", map[string]any{"agent": "porter-1"}))
	last := mark(y.save(map[string]any{"model": "haiku"}, nil, ""))
	m = y.porter()
	if over, _ := m.SwitchLived(time.Now().Add(time.Hour)); over {
		t.Error("the switch is over while a start is under way")
	}
	y.start("", "")
	m = y.porter()
	if over, _ := m.SwitchLived(time.Now().Add(time.Hour)); over || !m.ToMove(m.CrewSession) {
		t.Error("a start made before the change came up on it")
	}
	y.start("", last)
	m = y.porter()
	if over, due := m.SwitchLived(*m.StartedAt); over || !due.Equal(m.StartedAt.Add(store.MinSessionLife)) || m.ToMove(m.CrewSession) {
		t.Errorf("a session just started: over %v, asked again at %v", over, due)
	}
	if over, _ := m.SwitchLived(m.StartedAt.Add(store.MinSessionLife)); !over {
		t.Error("the switch is not over once its session has lived")
	}
	old := m.Switch.At.Add(-time.Second)
	y.must(y.CrewSettledFor(y.ctx, "porter", "", &old))
	y.must(y.CrewSettledFor(y.ctx, "porter", "", nil))
	if y.porter().Switch == nil {
		t.Error("the switch ended on another's word")
	}
	y.must(y.CrewSettledFor(y.ctx, "porter", "", &m.Switch.At))
	if sw := y.porter().Switch; sw != nil {
		t.Errorf("the switch stands: %+v", sw)
	}
	// A switch after it is none of its own: taken back, it leaves nothing,
	// though the session still carries the mark of the one that is over.
	y.save(map[string]any{"model": "opus"}, nil, "")
	if y.save(map[string]any{"model": "haiku"}, nil, ""); y.porter().Switch != nil {
		t.Error("a change taken back stands because of an older switch")
	}
	raw, err := json.Marshal(y.porter())
	y.must(err)
	if strings.Contains(string(raw), `"switch":`) {
		t.Errorf("a member with no switch says one: %s", raw)
	}
}
