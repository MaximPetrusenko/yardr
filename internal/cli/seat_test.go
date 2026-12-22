package cli

import (
	"context"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// seedSeats gives y the seat a seat set changes: the operator's row and the row
// for any.
func seedSeats(t *testing.T, y *cliYard) {
	t.Helper()
	ctx := context.Background()
	for _, name := range []string{"makers", "spare"} {
		if err := y.st.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Config: map[string]any{"kind": "codex"}}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	everyone := store.OriginatorAny
	for _, who := range []*string{nil, &everyone} {
		if _, err := y.st.AddRoute(ctx, store.Route{Role: "makers", Group: "makers", Originator: who}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
}

// seatApp is a yard of operator jo and user hal, with a depot web whose flow
// line names the roles makers and, for eyes, strong, and the people role
// decisions; and a depot old whose flow plain names none.
func seatApp(t *testing.T) *app {
	t.Helper()
	ctx := context.Background()
	a := &app{actor: "jo", st: storetest.New(t)}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"jo", "hal"} {
		_, err := a.st.AddUser(ctx, name, "jo")
		check(err)
	}
	check(a.st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	for _, g := range []store.Group{
		{Name: "opus", Runner: "herdr", Limit: 2, Config: map[string]any{"kind": "claude"}},
		{Name: "spare", Runner: "herdr", Limit: 2, Config: map[string]any{"kind": "codex"}},
		{Name: "hal-opus", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "login_for": "hal"}},
		{Name: "decisions", Runner: "manual", Limit: 50},
	} {
		check(a.st.PutGroup(ctx, g, "jo"))
	}
	for depot, name := range map[string]string{"web": "line", "old": "plain"} {
		check(a.st.PutDepot(ctx, store.Depot{Name: depot, Path: t.TempDir()}, "jo"))
		f, err := store.ParseFlow("new -> decide on done\ndecide -> new | merged\nmerged terminal\n")
		check(err)
		f.Name = name
		if name == "line" {
			f.Roles = map[string]store.StageRole{
				"new":    {Role: "makers", For: []store.ForEntry{{When: "label=eyes", Role: "strong"}}},
				"decide": {Role: "decisions"},
			}
		}
		_, err = a.st.PutFlow(ctx, *f, "jo")
		check(err)
		check(a.st.SetFlowPointer(ctx, depot, "", name, "jo"))
	}
	_, err := a.st.AddRoute(ctx, store.Route{Stage: "new", Group: "spare"}, "jo")
	check(err)
	return a
}

func seatBead(t *testing.T, a *app, depot, originator string, labels ...string) *store.Bead {
	t.Helper()
	b, err := a.st.CreateBead(context.Background(), store.NewBead{Title: "work", Stage: "new", Depot: depot, For: originator, Labels: labels}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// runSeat is what a seat command prints, its warnings first.
func runSeat(t *testing.T, a *app, args ...string) (string, error) {
	t.Helper()
	var errs strings.Builder
	c := a.seatCmd()
	c.SetErr(&errs)
	out, err := run(t, c, args...)
	return errs.String() + out, err
}

func wantSeat(t *testing.T, what, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, out)
		}
	}
}

// The seat commands write, list, change and remove a role's rows, and seat add
// warns of a login that is not the beads' own and of the roles with no row yet.
func TestSeatCommands(t *testing.T) {
	t.Parallel()
	a := seatApp(t)
	const missing = "warning: no seat row yet for: strong: their stages wait unrouted"
	out, err := runSeat(t, a, "add", "makers", "opus@Weekly<target+10", "else", "spare", "else", "wait")
	if err != nil {
		t.Fatal(err)
	}
	wantSeat(t, "seat add", out, "seat makers: opus@Weekly<target+10 else spare else wait", missing)
	if strings.Contains(out, "login") || strings.Contains(out, "subsidy") {
		t.Errorf("a row on the operator's own login warns:\n%s", out)
	}
	if out, err = runSeat(t, a, "add", "makers", "--originator", "hal", "opus"); err != nil {
		t.Fatal(err)
	}
	wantSeat(t, "seat add for hal", out, "warning: seat makers: subsidy: first group opus runs on the operator's account, which hal's beads then burn", missing)
	if out, err = runSeat(t, a, "add", "strong", "hal-opus"); err != nil {
		t.Fatal(err)
	}
	wantSeat(t, "seat add of hal's login", out, "warning: seat strong: first group hal-opus declares login_for=hal, and the seat takes the operator's beads")
	if strings.Contains(out, "no seat row yet") {
		t.Errorf("every role has a row, and seat add says:\n%s", out)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"add", "makers", "spare"}, "seat makers has a row for the operator's beads already"},
		{[]string{"add", "decisions", "decisions"}, "a seat is for agents"},
		{[]string{"add", "makers", "opus spare"}, `"opus spare" names no group`},
		{[]string{"set", "ghosts", "opus"}, "seat ghosts has no row for the operator's beads"},
		{[]string{"rm", "strong", "--originator", "any"}, "seat strong has no row for every originator's beads"},
	} {
		if _, err := runSeat(t, a, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("seat %v = %v, want %q", c.args, err, c.want)
		}
	}
	if out, err = runSeat(t, a, "set", "makers", "spare", "else", "opus"); err != nil || !strings.Contains(out, "seat makers: opus@Weekly<target+10 else spare else wait -> spare else opus") {
		t.Fatalf("seat set = %v\n%s", err, out)
	}
	if out, err = runSeat(t, a, "list", "makers"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(out), " "); got != "ROLE ORIGINATOR GROUPS NOTE makers hal opus makers jo spare else opus" {
		t.Errorf("seat list makers = %q", got)
	}
	// route list lists the stages' routes alone.
	if out, err = run(t, a.routeCmd(), "list"); err != nil || strings.Contains(out, "opus") || !strings.Contains(out, "spare") {
		t.Fatalf("route list = %v\n%s", err, out)
	}
	const last = "that was the yard's last seat row"
	for _, args := range [][]string{{"rm", "makers"}, {"rm", "strong"}, {"rm", "makers", "--originator", "hal"}} {
		if out, err = runSeat(t, a, args...); err != nil {
			t.Fatal(err)
		}
		if got, want := strings.Contains(out, last), len(args) == 4; got != want {
			t.Errorf("seat %v warns of the last row: %v, want %v:\n%s", args, got, want, out)
		}
	}
}

// route explain and the lines of a send name the role, the for entry and the
// seat for a depot whose flow has roles, and the route for one whose has none.
func TestSeatIsNamedWhereABeadGoes(t *testing.T) {
	t.Parallel()
	a := seatApp(t)
	ctx := context.Background()
	plain, eyes, hals, old := seatBead(t, a, "web", ""), seatBead(t, a, "web", "", "eyes"), seatBead(t, a, "web", "hal"), seatBead(t, a, "old", "")
	told := func(b *store.Bead, explain []string, now string) string {
		t.Helper()
		out, err := run(t, a.routeCmd(), "explain", b.ID)
		if err != nil {
			t.Fatal(err)
		}
		wantSeat(t, "route explain", out, explain...)
		y, err := waitViewOf(ctx, a.st)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(routeNow(*b, y.seats, y.routes, y.groups, y.def, y.operator, y.active, y.stageReason(b)), "\n")
		if !strings.Contains(got, now) {
			t.Errorf("the send of %s says %q, want %q", b.ID, got, now)
		}
		return got
	}
	// No seat row in the yard: by the routes, and said.
	told(plain, []string{"role makers of flow line, stage new", store.NoSeats, "WINNER"}, store.NoSeats+"\ngoes to spare by route ")
	if _, err := run(t, a.seatCmd(), "add", "makers", "opus", "else", "spare"); err != nil {
		t.Fatal(err)
	}
	told(plain, []string{"role makers of flow line, stage new", "seat makers, originator jo  -> opus else spare"}, "goes to opus by seat makers")
	told(hals, []string{"the bead is unrouted: role makers of flow line, stage new: its seat has no row for originator hal"}, "has no row for originator hal")
	told(eyes, []string{"role strong (for label=eyes) of flow line", "the bead is unrouted"}, "waits: no one works it. role strong (for label=eyes)")
	told(old, []string{"matches in old's effective routes", "WINNER"}, "goes to spare by route ")
	if _, err := run(t, a.seatCmd(), "add", "strong", "spare"); err != nil {
		t.Fatal(err)
	}
	told(eyes, []string{"seat strong, originator jo  -> spare"}, "goes to spare by seat strong (for label=eyes)")
	// A label pins only the builder role, even on the way back from review.
	f, err := store.ParseFlow("new -> review on done\nreview -> new | merged\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "plain"
	f.Roles = map[string]store.StageRole{
		"new":    {Role: "builders", Pace: store.PaceOff, For: []store.ForEntry{{When: "label=eyes label=muse", Role: "strong"}}},
		"review": {Role: "makers"},
	}
	if _, err := a.st.PutFlow(ctx, *f, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := runSeat(t, a, "add", "neon", "opus@Weekly<80", "else", "wait"); err != nil {
		t.Fatal(err)
	}
	depot, label := "old", "eyes"
	if _, err := a.st.AddRoute(ctx, store.Route{Stage: "new", Depot: &depot, Label: &label, Group: "spare"}, "jo"); err != nil {
		t.Fatal(err)
	}
	pinned := seatBead(t, a, "old", "", "eyes", "neon", "strong")
	const send = "goes to opus by seat neon (label neon)"
	told(pinned, []string{"role neon (label neon)", "seat neon, originator jo  -> opus@Weekly<80 else wait"}, send)
	for _, step := range []struct{ stage, want string }{{"review", "goes to opus by seat makers"}, {"new", send}} {
		out, err := run(t, a.beadCmd(), "advance", pinned.ID, "--to", step.stage)
		if err != nil || !strings.Contains(out, step.want) {
			t.Fatalf("send to %s = %q, %v, want %q", step.stage, out, err, step.want)
		}
	}
	muse := seatBead(t, a, "old", "", "muse", "grok", "ordinary")
	want := "goes to spare by seat strong (for label=eyes label=muse)\nlabel grok names no seat"
	if got := told(muse, []string{"role strong (for label=eyes label=muse)"}, want); got != want {
		t.Errorf("send with one unused harness label = %q, want %q", got, want)
	}
	told(seatBead(t, a, "old", "hal", "neon"), []string{"the bead is unrouted: role neon (label neon)"}, "has no row for originator hal")
	// A paused group is passed over, and a seat of paused groups says so.
	pause := func(name string) {
		t.Helper()
		zero := 0
		if _, err := a.st.SetGroup(ctx, name, store.GroupEdit{Limit: &zero}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	pause("opus")
	told(plain, []string{"paused and passed over: opus"}, "goes to spare by seat makers")
	pause("spare")
	told(plain, []string{"paused and passed over: opus, spare"}, "waits: hard. every group of seat makers is paused")
	// A full stage is what holds the bead first, the pause left unsaid.
	y, err := waitViewOf(ctx, a.st)
	if err != nil {
		t.Fatal(err)
	}
	got := routeNow(*plain, y.seats, y.routes, y.groups, y.def, y.operator, y.active, "new is full")
	if len(got) != 2 || got[1] != "waits: stage. new is full" {
		t.Errorf("the send to a full stage says %q", got)
	}
	// A seat can send a bead to another yard without starting a local agent.
	y.groups["at-north"] = store.Group{Name: "at-north", Runner: store.PeerRunner, Limit: 1}
	y.routes = append(y.routes, store.Route{ID: "peer", Role: "north", Group: "at-north"})
	old.Labels = []string{"north"}
	got = routeNow(*old, y.seats, y.routes, y.groups, y.def, y.operator, y.active, "")
	if len(got) != 1 || got[0] != "goes to at-north by seat north (label north)" {
		t.Errorf("the send to a peer seat says %q", got)
	}
}
