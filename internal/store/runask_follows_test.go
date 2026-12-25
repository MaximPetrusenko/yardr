package store

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// followAsk is a run ask of command for mckean that follows lead, at option.
func followAsk(lead uint64, option int, command string) Ask {
	a := listAsk("mckean", command)
	a.Run.Follows = &AskFollows{Lead: lead, Option: option}
	return a
}

// answeredAs is the state of each of seqs on the bead, in order.
func (y *askYard) answeredAs(t *testing.T, seqs ...uint64) []AskState {
	t.Helper()
	var out []AskState
	for _, s := range seqs {
		out = append(out, y.asked(t, s).State)
	}
	return out
}

// A follow-on of a card no row fits carries its words as general, as the
// run's, so the member's cut holds them as the card's own are held; a
// row's follow-on carries none.
func TestFollowsAskedCarriesGeneralWords(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	words := []string{"bead", "list", "all"}
	gen := y.ask(t, Ask{Question: "May I?", To: "mckean", Context: []string{"it is needed for the work"},
		Run: &AskRun{General: words, Follows: &AskFollows{Lead: lead}}}, "yardmaster")
	row := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	q, err := y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != lead {
		t.Fatalf("the queue = %+v, %v, want the lead alone", q, err)
	}
	byAsk := map[uint64]FollowAsked{}
	for _, f := range q.Open[0].Follows {
		byAsk[f.Ask] = f
	}
	if got := byAsk[gen].General; !slices.Equal(got, words) {
		t.Errorf("the general follow-on's general = %q, want %q", got, words)
	}
	if got := byAsk[row].General; got != nil {
		t.Errorf("the row follow-on's general = %q, want none", got)
	}
}

// A card with follow-ons is one card: the person's queue shows the lead with
// its follow-ons and the strongest weight of them all, and leaves the
// follow-ons out. Its approval is held to how many the client showed and to
// that weight, and runs the lead and then each follow-on in order, each in a
// write of its own, until one is refused: that one and the ones after it wait
// as cards of their own.
func TestFollowOnsRunAfterTheirLead(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	grant := y.ask(t, followAsk(lead, 0, "source grant crm note --crew yardmaster"), "yardmaster")
	updates := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	last := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=5"), "yardmaster")

	q, err := y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != lead {
		t.Fatalf("the queue = %+v, %v, want the lead alone", q, err)
	}
	open := q.Open[0]
	if len(open.Follows) != 3 || open.Follows[0].Ask != grant || open.Follows[0].Command != "yardr source grant crm note --crew yardmaster" ||
		open.Follows[1].Ask != updates || open.Follows[2].Ask != last {
		t.Fatalf("the lead's follow-ons = %+v", open.Follows)
	}
	if got := weightClasses(open.Weight); !slices.Equal(got, []string{WeightOutside}) {
		t.Fatalf("the card weighs %v, want the grant's outside", got)
	}
	v, err := y.Bead(y.ctx, y.bead)
	if err != nil || len(v.Asks) != 4 || len(v.Asks[0].Follows) != 3 || len(v.Asks[1].Follows) != 0 {
		t.Fatalf("the bead's asks = %+v, %v", v, err)
	}

	// Shown too few, or weighed not, nothing runs and nothing is written.
	want := "this card carries 2 more commands that were not shown here; approve it where they are shown, or update this client"
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 1); err == nil || err.Error() != want {
		t.Fatalf("approving with one shown = %v, want %q", err, want)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 4); !errors.Is(err, ErrConflict) {
		t.Fatalf("approving with more shown than the card carries = %v, want a conflict", err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", false, nil, 3); err == nil || !strings.Contains(err.Error(), "is weighty (outside): approve it where its weight is shown") {
		t.Fatalf("approving the weighty card without the word = %v", err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, grant, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "follows ask "+itoa(lead)+", which still waits") {
		t.Fatalf("approving a follow-on alone = %v", err)
	}
	if answers := answerNotes(t, y); len(answers) != 0 {
		t.Fatalf("a refused approval left answers %+v", answers)
	}

	// The third follow-on is stale at its turn, since the second changed
	// what it says is there now: the run stops there, and the yard takes its
	// card back and asks again, as a card of its own.
	done, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	f := done.Follows
	if f == nil || len(f.Ran) != 2 || f.Ran[0].Ask != grant || f.Ran[1].Ask != updates || !slices.Equal(f.Wait, []uint64{last}) || f.Refused == "" {
		t.Fatalf("the follow-ons did %+v", f)
	}
	anew := askedAgainSeq(t, errors.New(f.Refused))
	if got := y.answeredAs(t, lead, grant, updates, last, anew); !slices.Equal(got, []AskState{AskAnswered, AskAnswered, AskAnswered, AskTakenBack, AskOpen}) {
		t.Fatalf("the asks are %v after the approval", got)
	}
	if got := y.grants(t); len(got) != 1 {
		t.Fatalf("the grants after the approval = %v", got)
	}
	// Approved again, the card says what the first approval ran, and nothing
	// of it waits: the card asked again is none of its follow-ons.
	again := y.approvedAgain(t, lead, "mckean")
	if a := again.Follows; again.Result != done.Result || a == nil || !reflect.DeepEqual(a.Ran, f.Ran) ||
		len(a.Wait) != 0 || a.Refused != "" {
		t.Fatalf("approving again answers %+v with follow-ons %+v", again, again.Follows)
	}
	q, err = y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != anew || len(q.Open[0].Follows) != 0 {
		t.Fatalf("the queue after the approval = %+v, %v", q.Open, err)
	}

	// Filing cannot change the count between an approval's read and write.
	tracing := listYard(t)
	lead = tracing.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	tracing.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	bead, err := tracing.GetBead(tracing.ctx, tracing.bead)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var gate sync.Once
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	tracing.SetPolicy(storePolicyFunc(func(_ context.Context, _ *bolt.Tx, _ string, act Action, _ Object) error {
		if act == ActSee {
			gate.Do(func() { close(entered); <-release })
		}
		return nil
	}))
	approved := make(chan error, 1)
	go func() {
		_, err := tracing.ApproveAsk(tracing.ctx, tracing.bead, lead, "mckean", true, nil, 1)
		approved <- err
	}()
	<-entered
	filed := make(chan error, 1)
	go func() {
		_, err := tracing.AddAsk(tracing.ctx, tracing.bead, followAsk(lead, 0, "source set crm updates_per_hour=5"), "yardmaster")
		filed <- err
	}()
	key := "follow\x00" + bead.UUID + "\x00" + itoa(lead)
	deadline := time.Now().Add(5 * time.Second)
	locked := false
	for time.Now().Before(deadline) {
		tracing.askLocks.mu.Lock()
		l := tracing.askLocks.locks[key]
		refs := 0
		if l != nil {
			refs = l.refs
		}
		tracing.askLocks.mu.Unlock()
		if refs == 2 {
			locked = true
			break
		}
		runtime.Gosched()
	}
	if !locked {
		t.Fatal("approval and follow-on filing did not contend on the card lock")
	}
	select {
	case err := <-filed:
		t.Fatalf("follow-on filing passed the held approval: %v", err)
	default:
	}
	unblock()
	if err := <-approved; err != nil {
		t.Fatal(err)
	}
	if err := <-filed; err == nil {
		t.Fatal("a follow-on was filed after its lead had been approved")
	}

	// The count is not disclosed before the card's read gate.
	hidden := listYard(t)
	hiddenLead := hidden.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	hidden.ask(t, followAsk(hiddenLead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	hidden.SetPolicy(storePolicyFunc(func(_ context.Context, _ *bolt.Tx, _ string, act Action, _ Object) error {
		if act == ActSee {
			return errors.New("hidden")
		}
		return nil
	}))
	if _, err := hidden.ApproveAsk(hidden.ctx, hidden.bead, hiddenLead, "mckean", false, nil, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approving a card the actor cannot read = %v, want not found", err)
	}
}

// A follow-on is refused where it would follow no card: a lead on another
// bead or answered, a follow-on, another person's card, an option of a
// command or a command of a pick, and a sixth on one lead, which says why.
// One that carries a text or a plan is refused too, since no card would show it,
// and the same command asked alone is a card of its own that does.
func TestFollowOnRefusals(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	if err := y.PutDepot(y.ctx, Depot{Name: "web", Path: "/srv/web", Base: "origin/main", Test: "make test"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	// A line of no source, so all it carries is its plan.
	y.setPack(&fakePack{label: "embedded in yardr test1", kind: "git", depot: "yardr", noSources: true,
		plan: &AskPlan{Objects: []AskPlanObject{{Kind: "file", Name: "roles/a.md", Action: "create",
			FileNewSHA: strings.Repeat("b", 64), Text: "role\n", Diff: "+role\n"}}}})
	lineApply := func() Ask {
		a := packAsk()
		a.Run.Argv = []string{"pack apply starter"}
		return a
	}
	testCommand := listAsk("mckean", "depot test web")
	testCommand.Run.Test = "make check"
	const cmd = "source set crm calls_per_hour=30"
	lead := y.ask(t, listAsk("mckean", cmd), "yardmaster")
	follow := y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	pick := y.ask(t, Ask{Question: "Which?", To: "mckean", Context: []string{"one of two"},
		Options: []AskOption{{Label: "this", Consequence: "this"}, {Label: "that", Consequence: "that"}}}, "yardmaster")
	answered := y.ask(t, listAsk("mckean", cmd), "yardmaster")
	y.answer(t, Answer{Ask: answered, Decline: true, Words: "no"}, "mckean")
	toAda := y.ask(t, listAsk("ada", "subscribe ada yardr --done"), "yardmaster")
	const role = "You are the porter.\n"
	porter := []string{"crew", "add", "porter", "kind=claude"}
	onLead := func(a Ask) Ask {
		a.Run.Follows = &AskFollows{Lead: lead}
		return a
	}
	carries := func(command string) string {
		return "--follows " + itoa(lead) + `: a card shows none of a follow-on's texts or files, and "` + command + `" carries some: ask it alone`
	}
	written := func() int {
		notes, err := y.Notes(y.ctx, y.bead)
		if err != nil {
			t.Fatal(err)
		}
		return len(notes)
	}
	before := written()
	for _, c := range []struct {
		ask  Ask
		want string
	}{
		{followAsk(999, 0, cmd), "has no ask 999: a follow-on follows a card on its own bead"},
		{followAsk(answered, 0, cmd), "is declined: a follow-on follows a card that still waits"},
		{followAsk(follow, 0, cmd), "follows ask " + itoa(lead) + " itself"},
		{followAsk(toAda, 0, cmd), "is for ada, and this one for mckean"},
		{followAsk(lead, 1, cmd), "is a command and has no options"},
		{followAsk(pick, 0, cmd), "proposes no command: name the option"},
		{followAsk(pick, 3, cmd), "has no option 3"},
		{followAsk(pick, 4, cmd), "has no option 4"},
		{onLead(crewAddAsk(role, porter...)), carries("crew add")},
		{onLead(flowSetAsk("code", "in -> work\nwork -> done\ndone terminal\n")), carries("flow set")},
		{onLead(sourceAddAsk(carriedOf(t, phoneDecl, nil))), carries("source add")},
		{onLead(testCommand), carries("depot test")},
		{onLead(lineApply()), carries("line apply")},
	} {
		if _, err := y.AddAsk(y.ctx, y.bead, c.ask, "yardmaster"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("following %+v = %v, want %q", c.ask.Run.Follows, err, c.want)
		}
	}
	// The hook table travels beside argv, like a role or a flow, and the
	// follow-on refusal names the hook command that carries it.
	hookYard := hookTableYard(t)
	hookLead := hookYard.ask(t, listAsk("mckean", cmd), "yardmaster")
	hook := hookTableAsk("hook add atlas --source linear --as yardmaster --map task:new=started",
		[]string{"action=opened event=issues -> done"}, []string{"action=opened event=issues -> task:new"})
	hook.Run.Follows = &AskFollows{Lead: hookLead}
	hookBefore, err := hookYard.Notes(hookYard.ctx, hookYard.bead)
	if err != nil {
		t.Fatal(err)
	}
	hookWant := "--follows " + itoa(hookLead) + `: a card shows none of a follow-on's texts or files, and "hook add" carries some: ask it alone`
	if _, err := hookYard.AddAsk(hookYard.ctx, hookYard.bead, hook, "yardmaster"); err == nil || !strings.Contains(err.Error(), hookWant) {
		t.Errorf("following with a hook table = %v, want %q", err, hookWant)
	}
	if notes, err := hookYard.Notes(hookYard.ctx, hookYard.bead); err != nil || len(notes) != len(hookBefore) {
		t.Errorf("the refused hook table follow-on left %d notes, %v; want %d", len(notes), err, len(hookBefore))
	}
	if n := written() - before; n != 0 {
		t.Errorf("the refused follow-ons wrote %d notes", n)
	}
	for range MaxFollows - 1 {
		y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	}
	_, err = y.AddAsk(y.ctx, y.bead, followAsk(lead, 0, cmd), "yardmaster")
	if err == nil || !strings.Contains(err.Error(), "carries 5 follow-ons already") || !strings.Contains(err.Error(), "read aloud by voice clients") ||
		!strings.Contains(err.Error(), "a plan, which yardr line apply carries") {
		t.Fatalf("a sixth follow-on = %v", err)
	}
	// Each option counts its own five.
	y.ask(t, followAsk(pick, 1, cmd), "yardmaster")

	// Asked alone, the crew add is a card of its own, which draws its role, and
	// the line apply one with its plan.
	alone := y.ask(t, crewAddAsk(role, porter...), "yardmaster")
	apply := y.ask(t, lineApply(), "yardmaster")
	q, err := y.UserAsks(y.ctx, "mckean", "mckean")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(q.Open, func(o OpenAsk) bool { return o.Ask == alone })
	if i < 0 || q.Open[i].Run == nil || !slices.Equal(q.Open[i].Run.Files, []RunFile{{Name: "role", Text: role}}) {
		t.Fatalf("the queue = %+v, want the crew add as a card of its own with its role", q.Open)
	}
	i = slices.IndexFunc(q.Open, func(o OpenAsk) bool { return o.Ask == apply })
	if i < 0 || q.Open[i].Run == nil || q.Open[i].Run.Pack == nil || q.Open[i].Run.Pack.Plan == nil {
		t.Fatalf("the queue = %+v, want the line apply as a card of its own with its plan", q.Open)
	}
}

// Declining the lead declines its follow-ons in the same write; a pick runs
// the follow-ons of the option picked and takes back the others', and is held
// to how many the client showed as an approval is. A picks list of one number
// is that pick.
func TestFollowOnsEndWithTheirLead(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	const cmd = "source set crm calls_per_hour=30"
	lead := y.ask(t, listAsk("mckean", cmd), "yardmaster")
	a := y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	b := y.ask(t, followAsk(lead, 0, cmd), "yardmaster")
	if err := y.DeclineAsk(y.ctx, y.bead, lead, "not now", "mckean"); err != nil {
		t.Fatal(err)
	}
	if got := y.answeredAs(t, lead, a, b); !slices.Equal(got, []AskState{AskDeclined, AskDeclined, AskDeclined}) {
		t.Fatalf("after the lead's decline the asks are %v", got)
	}

	option := func(y *askYard, pick uint64, shown int) error {
		return y.AnswerAsk(y.ctx, y.bead, pick, 1, "", "mckean", false, nil, shown)
	}
	picks := func(y *askYard, pick uint64, shown int) error {
		return y.AnswerAsk(y.ctx, y.bead, pick, 0, "", "mckean", false, []int{1}, shown)
	}
	atTurn := func(y *askYard, pick uint64, shown int) error {
		return y.AnswerAskExpected(y.ctx, y.bead, pick, y.asked(t, pick).Turn(), 0, "", "mckean", false, 0, []int{1}, shown)
	}
	for _, c := range []struct {
		name string
		send func(*askYard, uint64, int) error
	}{{"option", option}, {"picks", picks}, {"picks at a turn", atTurn}} {
		// A yard each, so that the limit at the end is this pick's doing.
		y := listYard(t)
		pick := y.ask(t, Ask{Question: "Which limit?", To: "mckean", Context: []string{"one of two"},
			Options: []AskOption{{Label: "low", Consequence: "set 20"}, {Label: "high", Consequence: "set 40"}}}, "yardmaster")
		low := y.ask(t, followAsk(pick, 1, "source set crm calls_per_hour=20"), "yardmaster")
		high := y.ask(t, followAsk(pick, 2, "source set crm calls_per_hour=40"), "yardmaster")
		if err := c.send(y, pick, 0); err == nil || !strings.Contains(err.Error(), "this card carries 2 more commands that were not shown here") {
			t.Fatalf("%s: a pick that showed none = %v", c.name, err)
		}
		if got := y.answeredAs(t, pick, low, high); !slices.Equal(got, []AskState{AskOpen, AskOpen, AskOpen}) {
			t.Fatalf("%s: a refused pick left the asks %v", c.name, got)
		}
		if err := c.send(y, pick, 2); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := y.answeredAs(t, pick, low, high); !slices.Equal(got, []AskState{AskAnswered, AskAnswered, AskTakenBack}) {
			t.Fatalf("%s: after the pick the asks are %v", c.name, got)
		}
		if got := y.source(t).CallLimit(); got != 20 {
			t.Fatalf("%s: calls_per_hour is %d after the pick, want the picked option's 20", c.name, got)
		}
		// Sent again, in either form, the pick writes nothing.
		y.writesNothing(t, y.bead, func() error { return option(y, pick, 0) })
		y.writesNothing(t, y.bead, func() error { return picks(y, pick, 0) })
	}
}

// shown counts the follow-ons a client showed, so an asker who takes one back
// and files another keeps the count: the card is refused, and nothing runs,
// rather than run a command the person never saw.
func TestFollowOnSwappedAfterItWasShown(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	shown := y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	if err := y.TakeBackAsk(y.ctx, y.bead, shown, "swapped", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	swapped := y.ask(t, followAsk(lead, 0, "source set crm calls_per_hour=20"), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, lead, "mckean", true, nil, 1); err == nil || !strings.Contains(err.Error(), "had a command taken off its card") || RefusedWhy(err) != RefusedStale {
		t.Fatalf("the approval of a card whose follow-on was swapped = %v (%s)", err, RefusedWhy(err))
	}
	if got := y.answeredAs(t, lead, swapped); !slices.Equal(got, []AskState{AskOpen, AskOpen}) {
		t.Fatalf("a refused approval left the asks %v", got)
	}
	if got := y.source(t).CallLimit(); got == 20 || got == 30 {
		t.Fatalf("calls_per_hour is %d: a refused card ran", got)
	}
}
