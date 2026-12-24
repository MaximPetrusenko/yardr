package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A removed user's name is refused to anyone new, at every way in, with the
// first name that is free: by the yard's entry of it, by the event of a removal
// from before there were entries, and by the entry once the event was pruned.
func TestFormerUsersNameIsNotGivenAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		entry, event bool // what is taken away of the removal
	}{{"entry and event", false, false}, {"the event alone", true, false}, {"the entry alone", false, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := teammateYard(t)
			add := func(name string) {
				t.Helper()
				if _, err := y.AddUser(y.ctx, name, "mckean"); err != nil {
					t.Fatal(err)
				}
			}
			remove := func(name string) {
				t.Helper()
				if err := y.DeleteUser(y.ctx, name, "mckean"); err != nil {
					t.Fatal(err)
				}
				if err := y.ForgetRemoval(name, c.entry, c.event); err != nil {
					t.Fatal(err)
				}
			}
			refused := func(free string) {
				t.Helper()
				head := y.headNow(t)
				want := fmt.Sprintf("user eve: that name was eve's who was removed on %s, and their beads, mail and answers stand under it: choose another, %s say", now().Local().Format("2 Jan 2006"), free)
				_, added := y.AddUser(y.ctx, "eve", "mckean")
				_, addCard := y.AddAsk(y.ctx, y.bead, teammateAsk("user add eve"), "yardmaster")
				_, inviteCard := y.AddAsk(y.ctx, y.bead, teammateAsk("user invite eve --email eve@example.net"), "yardmaster")
				for what, err := range map[string]error{
					"AddUser": added, "the user add card": addCard, "the invite card": inviteCard,
					"settings set operator eve": y.SetSetting(y.ctx, OperatorSetting, "eve", "mckean"),
				} {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("%s = %v, want %q", what, err, want)
					}
				}
				if got := y.headNow(t); got != head {
					t.Errorf("the refusals wrote %d events", got-head)
				}
				if all, err := y.Settings(y.ctx); err != nil || all[OperatorSetting] != "mckean" {
					t.Errorf("the operator after the refusals = %q, %v", all[OperatorSetting], err)
				}
			}
			add("eve")
			remove("eve")
			refused("eve2")
			// A user, a former user and a crew member each have a name.
			add("eve2")
			refused("eve3")
			remove("eve2")
			refused("eve3")
			if _, err := y.PutCrew(y.ctx, CrewMember{Name: "eve3", Runner: "herdr"}, "mckean"); err != nil {
				t.Fatal(err)
			}
			refused("eve4")
		})
	}
}

// What a user leaves is what stands open under their name: not a closed bead,
// nor what is another person's.
func TestLeftBy(t *testing.T) {
	t.Parallel()
	y := answerYard(t)
	if err := y.SetSetting(y.ctx, OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.AddUser(y.ctx, "eve", "mckean"); err != nil {
		t.Fatal(err)
	}
	if left, err := LeftBy(y.ctx, y.Store, "eve", "mckean"); err != nil || !left.Empty() || left.Said("eve") != nil {
		t.Fatalf("eve, with nothing in the yard, leaves %+v, %v", left, err)
	}
	bead := func(who string) string {
		t.Helper()
		b, err := y.CreateBead(y.ctx, NewBead{Title: "a bead of " + who, For: who}, "mckean")
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	open, closed := bead("eve"), bead("eve")
	bead("ada")
	if _, err := y.CloseBead(y.ctx, closed, "done", Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}
	asked := map[string]uint64{}
	for _, to := range []string{"eve", "ada"} {
		ask := linksAsk()
		ask.To = to
		asked[to] = y.ask(t, ask, "yardmaster")
	}
	for name, members := range map[string][]string{"desk": {"ada", "eve"}, "decisions": {"ada"}, "backlog": nil} {
		if err := y.PutGroup(y.ctx, Group{Name: name, Runner: "manual", Members: members}, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	left, err := LeftBy(y.ctx, y.Store, "eve", "mckean")
	want := UserLeft{Beads: []string{open}, Asks: []string{fmt.Sprintf("ask %d on %s", asked["eve"], y.bead)}, Groups: []string{"desk"}}
	if err != nil || !reflect.DeepEqual(left, want) {
		t.Fatalf("eve leaves %+v, %v, want %+v", left, err, want)
	}
	if said := left.Said("eve"); len(said) != 3 || !strings.HasSuffix(said[0], ": "+open+".") || !strings.HasSuffix(said[1], ": "+want.Asks[0]+".") || !strings.HasSuffix(said[2], ": desk.") {
		t.Errorf("what eve leaves is said as %q", said)
	}
	// A line names 20 and counts the rest.
	var many UserLeft
	for n := range 25 {
		many.Beads = append(many.Beads, fmt.Sprintf("yd-%d", n+1))
	}
	if said := many.Said("eve"); len(said) != 1 || !strings.HasSuffix(said[0], ", yd-20, and 5 more.") {
		t.Errorf("25 beads are said as %q", said)
	}
}
