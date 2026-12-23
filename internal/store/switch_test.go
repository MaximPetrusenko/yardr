package store_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
)

// A paired device of the operator turns each switch on and off, and the
// setting holds the switch's own word for it; each write is the operator's,
// marked with the device, and answers the switch as it was and is, an unset
// general_cards as on. On of shell_cards and general_cards takes the word that
// its person passed its gate (weighed), and off, and auto_upgrade either way,
// takes none. On without weighed, a key that is no switch, a member and a
// bead's agent's pane (whoever it names) are refused, and each setting stands
// as it was.
func TestSetSwitch(t *testing.T) {
	t.Parallel()
	s, b := paneYard(t)
	ctx := context.Background()
	if _, err := s.AddUser(ctx, "sam", "jo"); err != nil {
		t.Fatal(err)
	}
	phone := store.WithVia(ctx, "jo", "phone")
	keys := []string{store.ShellCardsSetting, store.GeneralCardsSetting, store.AutoUpgradeSetting}
	reads := func(key string) string {
		t.Helper()
		settings, err := s.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return settings[key]
	}
	head, err := s.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes := func() []store.Event {
		t.Helper()
		evs, err := s.EventsSince(ctx, head, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var out []store.Event
		for _, e := range evs {
			if e.Kind == "setting_changed" {
				out = append(out, e)
			}
		}
		return out
	}

	for _, c := range []struct {
		name, key, actor string
		on, weighed      bool
		want             string
	}{
		{"on without weighed", store.ShellCardsSetting, "jo", true, false, `turning shell_cards on is weighty (code): a client sends "weighed": true once its person has passed its gate`},
		{"general cards on without weighed", store.GeneralCardsSetting, "jo", true, false, `turning general_cards on is weighty (code): a client sends "weighed": true once its person has passed its gate`},
		{"operator", store.OperatorSetting, "jo", false, true, `no switch "operator"; there is: shell_cards, general_cards, auto_upgrade`},
		{"a member", store.ShellCardsSetting, "sam", true, true, "may change a setting"},
		{"a member turning general cards off", store.GeneralCardsSetting, "sam", false, false, "may change a setting"},
		{"a member turning upgrade notices on", store.AutoUpgradeSetting, "sam", true, true, "may change a setting"},
	} {
		if got, err := s.SetSwitch(phone, c.key, c.on, c.actor, c.weighed); err == nil || !strings.Contains(err.Error(), c.want) || got != nil {
			t.Errorf("SetSwitch %s = %+v, %v, want it refused saying %q", c.name, got, err, c.want)
		}
	}
	// A bead's agent cannot turn one on by naming the operator: from its pane
	// the actor is the pane's before the rule is read.
	sess, err := s.Claim(ctx, b.ID, "builders", "new", "jo")
	if err != nil {
		t.Fatal(err)
	}
	me := os.Getpid()
	handle := map[string]any{"pid": me}
	if ps, err := peer.Describe(me); err == nil {
		handle["start"] = ps.Start
	}
	if err := s.MarkRunning(ctx, sess.ID, handle); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		for _, actor := range []string{"jo", sess.ID} {
			if _, err := s.SetSwitch(store.WithCaller(ctx, me), key, true, actor, true); err == nil || !strings.Contains(err.Error(), "may change a setting") {
				t.Errorf("SetSwitch %s from a session's pane as %s = %v, want it refused", key, actor, err)
			}
		}
		if got := reads(key); got != "" {
			t.Fatalf("%s reads %q after the refusals, want it unset", key, got)
		}
	}
	if evs := changes(); len(evs) != 0 {
		t.Fatalf("the refusals wrote %+v", evs)
	}

	writes := []struct {
		key         string
		on, weighed bool
		was         bool
		reads       string
	}{
		{store.ShellCardsSetting, true, true, false, "true"},
		{store.ShellCardsSetting, true, true, true, "true"},
		{store.ShellCardsSetting, false, false, true, "false"},
		{store.GeneralCardsSetting, false, false, true, "false"},
		{store.GeneralCardsSetting, true, true, false, "true"},
		{store.GeneralCardsSetting, false, false, true, "false"},
		{store.AutoUpgradeSetting, true, false, false, "notify"},
		{store.AutoUpgradeSetting, true, false, true, "notify"},
		{store.AutoUpgradeSetting, false, false, true, "off"},
	}
	for _, c := range writes {
		want := store.SwitchChange{Key: c.key, Was: c.was, Is: c.on}
		got, err := s.SetSwitch(phone, c.key, c.on, "jo", c.weighed)
		if err != nil || *got != want {
			t.Fatalf("SetSwitch %s on=%v weighed=%v = %+v, %v, want %+v", c.key, c.on, c.weighed, got, err, want)
		}
		if got := reads(c.key); got != c.reads {
			t.Errorf("after SetSwitch on=%v %s reads %q, want %q", c.on, c.key, got, c.reads)
		}
	}
	evs := changes()
	if len(evs) != len(writes) {
		t.Fatalf("setting_changed since the refusals = %+v, want the %d writes", evs, len(writes))
	}
	for i, e := range evs {
		if e.Actor != "jo" || store.Via(e) != "phone" || e.Data["key"] != writes[i].key || e.Data["value"] != writes[i].reads {
			t.Errorf("setting_changed %d = %s via %q, %v, want jo via phone, %s %s", e.Seq, e.Actor, store.Via(e), e.Data, writes[i].key, writes[i].reads)
		}
	}
}
