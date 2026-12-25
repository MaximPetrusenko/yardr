package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func reportGroups() map[string]store.Group {
	groups := map[string]store.Group{}
	for name, runner := range map[string]string{"builders": "herdr", "checks": "exec", "backlog": "manual", "judges": "manual"} {
		groups[name] = store.Group{Name: name, Runner: runner}
	}
	return groups
}

// summarizedYard is a report over events written by hand: a window from
// Wednesday 25 November to Friday 25 December 2026, noon to noon.
func summarizedYard() *yardReport {
	day1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	flow := &store.Flow{
		Stages: []string{"backlog", "new", "review", "decide", "merged", "closed"},
		Transitions: map[string][]string{"backlog": {"new"}, "new": {"review"},
			"review": {"merged", "new", "decide"}, "decide": {"new", "closed"}},
		Terminal: []string{"closed", "merged"}, // the landing is not the first named
	}
	y := reportYard{beads: map[string]store.Bead{}, flows: map[string]*store.Flow{}, groups: reportGroups(), people: map[string]store.Group{},
		stays: map[string]store.BeadStay{"old": {StayStart: now.AddDate(0, 0, -100)}}} // its events are pruned
	bead := func(id, stage, group string, change func(*store.Bead)) {
		b := store.Bead{ID: id, Title: "piece " + id, Stage: stage, Status: "open", CreatedAt: day1.AddDate(0, 0, -20)}
		if group != "" {
			b.Group, y.people[id] = &group, y.groups[group]
		}
		if change != nil {
			change(&b)
		}
		y.beads[id], y.flows[id] = b, flow
	}
	closed := func(at time.Time, reason string) func(*store.Bead) {
		return func(b *store.Bead) { b.Status, b.ClosedAt, b.CloseReason = "closed", &at, &reason }
	}
	hour := func(h float64) time.Time { return day1.Add(time.Duration(h * float64(time.Hour))) }
	var evs []store.Event
	ev := func(at time.Time, kind, bead string, data ...any) {
		e := store.Event{Seq: uint64(len(evs) + 1), At: at, Kind: kind, Data: map[string]any{}}
		if bead != "" {
			e.Bead = &bead
		}
		for i := 0; i < len(data); i += 2 {
			e.Data[data[i].(string)] = data[i+1]
		}
		evs = append(evs, e)
	}
	claim := func(at time.Time, bead, group, stage, session string) {
		if group == "builders" {
			ev(at, "claimed", bead, "group", group, "stage", stage, "session", session, "kind", "claude", "model", "opus")
			return
		}
		ev(at, "claimed", bead, "group", group, "stage", stage, "session", session)
	}
	move := func(at time.Time, bead, group, from, to, outcome string) {
		ev(at, "advanced", bead, "group", group, "from", from, "to", to, "outcome", outcome)
	}
	used := func(fresh int) map[string]any { return map[string]any{"fresh_input": fresh, "cache_read": 9000} }

	ev(day1.AddDate(0, -2, 0), "crew_blocked", "yard-journal") // stands, though the log around it is gone
	// a is sent to build by a person, fails once, is sent back once, held for
	// ten hours, and lands.
	ev(hour(0), "created", "a", "stage", "backlog")
	claim(hour(0), "a", "backlog", "backlog", "p1")
	move(hour(24), "a", "backlog", "backlog", "new", "")
	claim(hour(26), "a", "builders", "new", "s1")
	ev(hour(27), "session_failed", "a", "session", "s1")
	ev(hour(27), "session_usage", "a", "session", "s1", "usage", used(100))
	claim(hour(28), "a", "builders", "new", "s2")
	move(hour(30), "a", "builders", "new", "review", "done")
	ev(hour(30), "session_usage", "a", "session", "s2", "usage", used(200))
	claim(hour(31), "a", "checks", "review", "x1")
	move(hour(32), "a", "checks", "review", "new", "changes")
	ev(hour(33), "held", "a")
	ev(hour(43), "unheld", "a")
	claim(hour(44), "a", "builders", "new", "s3")
	move(hour(45), "a", "builders", "new", "review", "done")
	ev(hour(45), "session_usage", "a", "session", "s3", "usage", used(300))
	claim(hour(46), "a", "checks", "review", "x2")
	move(hour(47), "a", "checks", "review", "merged", "done")
	ev(hour(47), "closed", "a", "reason", "merged")
	bead("a", "merged", "", closed(hour(47), "merged"))
	// b is blocked for eight hours, has a start that never came to be, and
	// ends with a person who takes it, thinks, and drops it.
	ev(hour(0), "created", "b", "stage", "new")
	ev(hour(1), "reblocked", "b")
	ev(hour(9), "unblocked", "b")
	claim(hour(9.5), "b", "builders", "new", "s0")
	ev(hour(9.6), "session_aborted", "b", "session", "s0")
	claim(hour(10), "b", "builders", "new", "s4")
	move(hour(13), "b", "builders", "new", "review", "done")
	ev(hour(13), "session_usage", "b", "session", "s4", "usage", map[string]any{"missing": "no file"})
	claim(hour(14), "b", "checks", "review", "x3")
	move(hour(15), "b", "checks", "review", "decide", "question")
	claim(hour(15), "b", "judges", "decide", "m1")
	ev(hour(20), "taken", "b", "group", "judges", "session", "m1")
	move(hour(22), "b", "judges", "decide", "closed", "")
	ev(hour(22), "closed", "b", "reason", "closed")
	bead("b", "closed", "", closed(hour(22), "closed"))
	// c was given back two days ago; its session ran another model than asked.
	ev(now.Add(-72*time.Hour), "created", "c", "stage", "new")
	claim(now.Add(-70*time.Hour), "c", "builders", "new", "s5")
	ev(now.Add(-69*time.Hour), "session_model_mismatch", "c", "session", "s5", "reported", "sonnet")
	ev(now.Add(-48*time.Hour), "released", "c")
	bead("c", "new", "", nil)
	// k has been with people for five days, and none of them has taken it.
	ev(now.Add(-120*time.Hour), "created", "k", "stage", "decide")
	claim(now.Add(-120*time.Hour), "k", "judges", "decide", "m2")
	bead("k", "decide", "judges", nil)
	bead("old", "review", "", nil)
	ev(now.AddDate(0, 0, -20), "created", "shelved", "stage", "backlog")
	bead("shelved", "backlog", "backlog", nil)
	bead("behind", "new", "", func(b *store.Bead) { b.WaitsOn = []string{"c"} })
	bead("hand", "new", "", closed(hour(8*24), "a duplicate"))
	bead("part", "new", "", closed(hour(8*24), "folded into a"))
	bead("train", "merged", "", func(b *store.Bead) { closed(hour(8*24), "merged")(b); b.Type = store.TypeTrain })
	bead("late", "closed", "", closed(hour(8*24), "closed"))              // its events are pruned
	bead("early", "merged", "", closed(day1.AddDate(0, 0, -7), "merged")) // before the window
	bead("flowless", "new", "", closed(day1.AddDate(0, 0, -5), "done"))
	delete(y.flows, "flowless")
	// before was waited for, worked and moved on before the window.
	ev(now.AddDate(0, 0, -40), "created", "before", "stage", "new")
	claim(now.AddDate(0, 0, -39), "before", "builders", "new", "s6")
	move(now.AddDate(0, 0, -38), "before", "builders", "new", "merged", "done")
	ev(now.AddDate(0, 0, -38), "session_usage", "before", "session", "s6", "usage", used(400))
	bead("before", "merged", "", closed(now.AddDate(0, 0, -38), "merged"))
	ev(now.AddDate(0, 0, -40), "crew_usage", "", "member", "yardmaster", "usage", used(7))
	ev(now.Add(-time.Hour), "crew_usage", "", "member", "yardmaster", "usage", used(5000))
	return summarizeYard(evs, y, now.AddDate(0, 0, -30), now)
}

func TestSummarizeYard(t *testing.T) {
	t.Parallel()
	rep := summarizedYard()
	var weeks []string
	for _, w := range rep.Weeks {
		weeks = append(weeks, fmt.Sprintf("%s %t %d %d", w.From.Format("0102"), w.Whole, w.Finished, w.Unfinished))
	}
	if got, want := strings.Join(weeks, " | "), "1125 false 1 0 | 1130 true 1 1 | 1207 true 0 2 | 1214 true 0 0 | 1221 false 0 0"; got != want {
		t.Errorf("weeks:\n%s, want\n%s", got, want)
	}
	// new was waited in for 2h, 1h and 2h by a, 2h by b and 2h by c, and
	// worked for 2h and 1h by a, whose first session failed, and 3h by b.
	want := []string{
		"backlog wait 1d (1) work - now 0 beads 2 back 0 failed 0/0",
		"new wait 2h (5) work 2h (3) now 1 beads 3 back 1 failed 1/5",
		"review wait 1h (3) work 1h (3) now 1 beads 2 back 0 failed 0/0",
		"decide wait 5h (1) work 2h (1) now 1 beads 2 back 0 failed 0/0",
	}
	var got []string
	for _, s := range rep.Stages {
		got = append(got, fmt.Sprintf("%s wait %s work %s now %d beads %d back %d failed %d/%d", s.Stage, s.Wait, s.Work, s.Waiting, s.Beads, s.SentBack, s.Failed, s.Sessions))
	}
	if !slices.Equal(got, want) {
		t.Errorf("stages:\n%s, want\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if rep.Slowest != "new" {
		t.Errorf("slowest %q, want new: backlog is a shelf and decide has one sample", rep.Slowest)
	}
	usage, _ := json.Marshal(rep.Usage)
	if got, want := string(usage), `[{"group":"builders","model":"opus","crew":false,"beads":2,"tokens_per_bead":600,"counted_beads":1,"tokens":600,"partial":false,"sessions":4,"uncounted_sessions":1},`+
		`{"group":"builders","model":"sonnet","crew":false,"beads":1,"tokens_per_bead":null,"counted_beads":0,"tokens":null,"partial":false,"sessions":1,"uncounted_sessions":1},`+
		`{"group":"yardmaster","model":"","crew":true,"beads":0,"tokens_per_bead":null,"counted_beads":0,"tokens":5000,"partial":false,"sessions":1,"uncounted_sessions":0}]`; got != want {
		t.Errorf("usage:\n%s, want\n%s", got, want)
	}
	var waiting []string
	for _, p := range rep.Waiting {
		waiting = append(waiting, fmt.Sprint(p.ID, " ", rep.Until.Sub(p.Since)))
	}
	if got, want := strings.Join(waiting, ", "), "old 2400h0m0s, k 120h0m0s, c 48h0m0s"; got != want {
		t.Errorf("waiting %s, want %s", got, want)
	}
}

// TestReportClocks holds the waits and the work of a bead in new, or with
// people in decide, to what its events say, with each event at its hour.
func TestReportClocks(t *testing.T) {
	t.Parallel()
	type event struct {
		hour          float64
		kind, session string
	}
	for _, c := range []struct {
		name, group, stage string
		evs                []event
		want               string // wait, work and failed sessions
	}{
		{"stopped at work", "builders", "new", []event{{0, "claimed", "s1"}, {0, "started", "s1"}, {8, "session_aborted", "s1"}, {9, "claimed", "s2"}, {10, "advanced", ""}},
			"30m (2) 1h (1) 0/2"},
		{"a start that failed", "builders", "new", []event{{1, "claimed", "s1"}, {1.1, "session_aborted", "s1"}, {2, "claimed", "s2"}, {3, "advanced", ""}},
			"2h (1) 1h (1) 0/1"},
		{"stuck, and still its agent's", "builders", "new", []event{{0, "claimed", "s1"}, {1, "session_blocked", "s1"}, {11, "session_died", "s1"}, {12, "claimed", "s2"}, {13, "advanced", ""}},
			"30m (2) 1h (1) 1/2"},
		{"filed with a blocker", "builders", "new", []event{{48, "unblocked", ""}, {49, "claimed", "s1"}, {50, "advanced", ""}},
			"1h (1) 1h (1) 0/1"},
		{"taken, held, and not taken again", "judges", "decide", []event{{0, "claimed", "p1"}, {1, "taken", "p1"}, {2, "held", ""}, {50, "unheld", ""}, {50, "claimed", "p2"}, {74, "advanced", ""}},
			"12h 30m (2) - 0/0"},
		{"with a group that is gone", "gone", "decide", []event{{0, "claimed", "p1"}, {20, "advanced", ""}}, "- - 0/0"},
		{"with people, in a group of agents by now", "builders", "decide", []event{{0, "claimed", "p1"}, {20, "advanced", ""}}, "- - 0/0"},
		{"moved on without ever being ready", "builders", "new", []event{{0, "held", ""}, {50, "advanced", ""}}, "- - 0/0"},
	} {
		id, start := "a", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		evs := []store.Event{{Seq: 1, Bead: &id, At: start, Kind: "created", Data: map[string]any{"stage": c.stage}}}
		for i, e := range c.evs {
			data := map[string]any{"group": c.group, "stage": c.stage, "session": e.session, "from": c.stage, "to": "merged"}
			if c.group == "builders" && strings.HasPrefix(e.session, "s") {
				data["kind"] = "claude"
			}
			evs = append(evs, store.Event{Seq: uint64(i + 2), Bead: &id, At: start.Add(time.Duration(e.hour * float64(time.Hour))), Kind: e.kind, Data: data})
		}
		y := reportYard{beads: map[string]store.Bead{id: {ID: id, Status: "closed"}}, groups: reportGroups()}
		s := summarizeYard(evs, y, start, start.AddDate(0, 0, 9)).Stages[0]
		if got := fmt.Sprintf("%s %s %d/%d", s.Wait, s.Work, s.Failed, s.Sessions); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestPrintYardReport(t *testing.T) {
	t.Parallel()
	rep := summarizedYard()
	rep.Stages[0].Stage = strings.Repeat("long-stage-", 5)
	rep.Usage[0].Group, rep.Usage[0].Model = strings.Repeat("long-group-", 5), strings.Repeat("long-model-", 5)
	rep.Waiting[0].Title = strings.Repeat("a long title ", 20)
	var out strings.Builder
	printYardReport(&out, rep)
	for _, l := range strings.Split(out.String(), "\n") {
		if n := utf8.RuneCountInString(l); n > 100 {
			t.Errorf("a line of %d columns: %s", n, l)
		}
	}
	// One run of blanks reads as one, so the columns' widths are free.
	got := strings.Join(strings.Fields(out.String()), " ")
	last := -1
	for _, want := range []string{
		"The event log starts on 1 Dec 2026",
		"HOW MUCH GETS DONE", "25 Nov, part of a week 1 0", "30 Nov 1 1", "21 Dec, part of a week 0 0",
		"HOW LONG EACH STAGE TAKES", "new 2h (5) 2h (3) 1 3 1 1 of 5", "review 1h (3) 1h (3) 1 2 0 -",
		"WHAT IT USES", "2 600 (1) ≥600 4 1", "builders sonnet 1 - - 1 1", "yardmaster (crew) - - - 5k 1 0", "A crew session that still runs",
		"WHERE IT IS STUCK", "old review 100d a long title", "k decide 5d piece k", "longest median wait was at new.",
	} {
		at := strings.Index(got, want)
		if at <= last {
			t.Errorf("%q is missing or out of its order in:\n%s", want, out.String())
		}
		last = at
	}
}

// TestReportSeats runs the command on a yard worked by seats alone, which has
// no route that names a stage, with agents, a script and people.
func TestReportSeats(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.AddUser(ctx, "me", "me")
	must(err)
	must(st.SetSetting(ctx, store.OperatorSetting, "me", "me"))
	flow, err := store.ParseFlow("new -> review on done\nreview -> merged on done | new on changes | decide on question\ndecide -> new | merged\nmerged terminal\n")
	must(err)
	flow.Name, flow.Roles = "line", map[string]store.StageRole{"new": {Role: "builders"}, "review": {Role: "checks"}, "decide": {Role: "judges"}}
	_, err = st.PutFlow(ctx, *flow, "me")
	must(err)
	for _, depot := range []string{"yard", "other"} {
		must(st.PutDepot(ctx, store.Depot{Name: depot, Path: t.TempDir()}, "me"))
		must(st.SetFlowPointer(ctx, depot, "", "line", "me"))
	}
	for _, g := range []store.Group{
		{Name: "opus", Runner: "herdr", Limit: 9, Config: map[string]any{"kind": "claude"}},
		{Name: "tests", Runner: "exec", Limit: 9, Config: map[string]any{"cmd": "true"}},
		{Name: "judges", Runner: "manual", Limit: 9},
	} {
		must(st.PutGroup(ctx, g, "me"))
	}
	_, err = st.AddRoute(ctx, store.Route{Role: "builders", Group: "opus"}, "me")
	must(err)
	_, err = st.RecordPack(ctx, store.PackImport{Pack: "line", Depot: "yard", Source: "test",
		Groups: map[string]string{"checks": "tests"}, Objects: []store.PackObject{{Kind: "flow", Name: "line"}}}, false, "me")
	must(err)
	file := func(id, depot string) {
		_, err := st.CreateBead(ctx, store.NewBead{ID: id, Title: "piece " + id, Depot: depot}, "me")
		must(err)
	}
	work := func(id, group, stage, to string) string {
		s, err := st.Claim(ctx, id, group, stage, "yard")
		must(err)
		_, err = st.Advance(ctx, id, to, store.Expect{}, "me")
		must(err)
		return s.ID
	}
	file("yard-1", "yard")
	s := work("yard-1", "opus", "new", "review")
	must(st.RecordUsage(ctx, s, map[string]any{"fresh_input": 1200}))
	work("yard-1", "tests", "review", "decide")
	work("yard-1", "judges", "decide", "merged")
	file("yard-2", "yard")
	file("yard-3", "yard")
	_, err = st.FoldBeads(ctx, []string{"yard-2", "yard-3"}, store.FoldOptions{Title: "both", To: "new"}, "me")
	must(err)
	file("other-1", "other")
	_, err = st.CloseBead(ctx, "other-1", "not wanted", store.Expect{}, "me")
	must(err)
	for from, to := range map[string]string{"opus": "fable", "judges": "deciders"} {
		_, err = st.RenameGroup(ctx, from, to, "me")
		must(err)
	}

	report := func(args ...string) (rep yardReport) {
		t.Helper()
		out, err := run(t, (&app{st: st, actor: "me", json: true}).reportCmd(), args...)
		must(err)
		must(json.Unmarshal([]byte(out), &rep))
		return rep
	}
	rep := report()
	if len(rep.Weeks) != 1 || rep.Weeks[0].Finished != 1 || rep.Weeks[0].Unfinished != 1 {
		t.Errorf("weeks %+v, want one with 1 finished and 1 closed by hand, without the folded", rep.Weeks)
	}
	var stages []string
	for _, s := range rep.Stages {
		stages = append(stages, fmt.Sprintf("%s %d %d %d", s.Stage, s.Wait.Samples, s.Work.Samples, s.Sessions))
	}
	if got, want := strings.Join(stages, ", "), "new 1 1 1, review 1 1 0, decide 1 0 0"; got != want {
		t.Errorf("stages %s, want %s", got, want)
	}
	if len(rep.Usage) != 1 || rep.Usage[0].Group != "fable" || rep.Usage[0].PerBead == nil || *rep.Usage[0].PerBead != 1200 {
		t.Errorf("usage %+v, want 1200 tokens a bead under the name opus has now", rep.Usage)
	}
	if len(rep.Waiting) != 1 || rep.Waiting[0].Title != "both" || rep.Waiting[0].Since.IsZero() {
		t.Errorf("waiting %+v, want the carrier alone", rep.Waiting)
	}
	if rep := report("--depot", "other", "--since", "7d"); len(rep.Stages) != 1 || rep.Weeks[0].Unfinished != 1 || rep.Weeks[0].Finished != 0 {
		t.Errorf("--depot other: %+v, want its one piece, closed by hand", rep)
	}
	for _, bad := range [][]string{{"--depot", "nowhere"}, {"--since", "soon"}} {
		if _, err := run(t, (&app{st: st, actor: "me"}).reportCmd(), bad...); err == nil {
			t.Errorf("report %v is not refused", bad)
		}
	}
}
