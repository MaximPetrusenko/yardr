package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/peer"
)

// writesNothing sends a call that repeats an answer, and holds it to no error,
// no note on the bead and no event.
func (y *askYard) writesNothing(t *testing.T, bead string, call func() error) {
	t.Helper()
	count := func() (int, uint64) {
		t.Helper()
		notes, err := y.Notes(y.ctx, bead)
		if err != nil {
			t.Fatal(err)
		}
		return len(notes), y.headNow(t)
	}
	notes, head := count()
	if err := call(); err != nil {
		t.Fatalf("the answer sent again = %v", err)
	}
	if after, afterHead := count(); after != notes || afterHead != head {
		t.Fatalf("the answer sent again added %d notes and %d events", after-notes, afterHead-head)
	}
}

// approvedAgain approves ask once more as actor, holds that to writing nothing,
// and answers what it returns.
func (y *askYard) approvedAgain(t *testing.T, ask uint64, actor string) *AskApproved {
	t.Helper()
	var got *AskApproved
	y.writesNothing(t, y.bead, func() (err error) {
		got, err = y.ApproveAsk(y.ctx, y.bead, ask, actor, false, nil, 0)
		return err
	})
	return got
}

// The same answer sent again is no error and writes nothing, whether the call
// is the same or spells the answer otherwise: with other spacing, the picks in
// another order, one pick as a list, or by another of the answering calls.
func TestAnswerSentAgain(t *testing.T) {
	t.Parallel()
	type send func(y *askYard, seq uint64) error
	answer := func(option int, words string, picks ...int) send {
		return func(y *askYard, seq uint64) error {
			return y.AnswerAsk(y.ctx, y.bead, seq, option, words, "mckean", false, picks, 0)
		}
	}
	add := func(ans Answer) send {
		return func(y *askYard, seq uint64) error {
			ans := ans
			ans.Ask = seq
			return y.AddAnswer(y.ctx, y.bead, ans, "mckean")
		}
	}
	decline := func(words string) send {
		return func(y *askYard, seq uint64) error { return y.DeclineAsk(y.ctx, y.bead, seq, words, "mckean") }
	}
	for _, c := range []struct {
		name         string
		ask          Ask
		first, again send
	}{
		{"words on an ask with no options", wordsAsk("mckean"), answer(0, "warmly"), add(Answer{Words: " warmly\n"})},
		{"one pick with words", linksAsk(), answer(2, "after the release"), add(Answer{Option: 2, Words: "after the release"})},
		{"one pick as a list", linksAsk(), answer(1, ""), answer(0, "", 1)},
		{"several picks in another order", severalAsk(), answer(0, "both", 3, 1), answer(0, "both", 1, 3)},
		{"a decline", linksAsk(), decline("the release owns Friday"), add(Answer{Words: " the release owns Friday ", Decline: true})},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := newAskYard(t)
			seq := y.ask(t, c.ask, "yardmaster")
			if err := c.first(y, seq); err != nil {
				t.Fatal(err)
			}
			y.writesNothing(t, y.bead, func() error { return c.first(y, seq) })
			y.writesNothing(t, y.bead, func() error { return c.again(y, seq) })
			if r := y.asked(t, seq); r.Turn() != 1 {
				t.Fatalf("the ask is %s at turn %d", r.State, r.Turn())
			}
		})
	}
}

// Only the standing answer is repeated: another answer meets the refusal it
// always met, and a newer pick or a put-aside sent again writes as before.
func TestAnswerSentAgainMustBeTheSame(t *testing.T) {
	t.Parallel()
	y := newAskYard(t)
	words := y.ask(t, wordsAsk("mckean"), "yardmaster")
	y.answer(t, Answer{Ask: words, Words: "warmly"}, "mckean")
	declined := y.ask(t, linksAsk(), "yardmaster")
	if err := y.DeclineAsk(y.ctx, y.bead, declined, "not now", "mckean"); err != nil {
		t.Fatal(err)
	}
	head := y.headNow(t)
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"other words", y.AnswerAsk(y.ctx, y.bead, words, 0, "coolly", "mckean", false, nil, 0), "is answered already"},
		{"a decline after words", y.DeclineAsk(y.ctx, y.bead, words, "warmly", "mckean"), "is answered already"},
		{"a decline with other words", y.DeclineAsk(y.ctx, y.bead, declined, "never", "mckean"), "was declined"},
		{"a pick after a decline", y.AnswerAsk(y.ctx, y.bead, declined, 1, "not now", "mckean", false, nil, 0), "was declined"},
	} {
		if c.err == nil || !strings.Contains(c.err.Error(), c.want) {
			t.Errorf("%s = %v, want %q", c.name, c.err, c.want)
		}
	}
	if got := y.headNow(t); got != head {
		t.Fatalf("refused answers wrote %d events", got-head)
	}

	pick := y.ask(t, linksAsk(), "yardmaster")
	for _, ans := range []Answer{
		{Option: 2},
		{Option: 2, Words: "but not before Friday"}, // other words are a newer pick
		{Option: 1},
		{Option: 2}, // an earlier pick is not the standing one
	} {
		ans.Ask = pick
		y.answer(t, ans, "mckean")
	}
	if r := y.asked(t, pick); r.Turn() != 4 {
		t.Fatalf("the newer picks took %d turns, want 4", r.Turn())
	}
	aside := y.ask(t, linksAsk(), "yardmaster")
	for range 2 {
		if err := y.DeferAsk(y.ctx, y.bead, aside, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	if r := y.asked(t, aside); r.Turn() != 2 {
		t.Fatalf("the put-asides took %d turns, want 2", r.Turn())
	}
}

// A card takes one approval, and only the person who gave it repeats it, with
// no turn and no values. A device pairing's code is kept nowhere, so its
// second approval is refused too (TestRunAskDevicePair).
func TestApprovalSentAgainMustBeTheSame(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	seq := y.ask(t, runAsk("yardr peer allow --mail-limit 300 airy"), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := y.SetUser(y.ctx, "ada", map[string]string{UserRole: RoleOperator}, "mckean"); err != nil {
		t.Fatal(err)
	}
	head := y.headNow(t)
	const approved = "was approved already, by mckean: a command runs once for one ask"
	for _, c := range []struct {
		name   string
		ctx    context.Context
		actor  string
		values map[string]string
		want   string
	}{
		{"by another operator", y.ctx, "ada", nil, approved},
		{"with values", y.ctx, "mckean", map[string]string{"token": "x"}, approved},
		{"at the turn it has now", ExpectAskTurn(y.ctx, 1), "mckean", nil, approved},
	} {
		if _, err := y.ApproveAsk(c.ctx, y.bead, seq, c.actor, true, c.values, 0); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: ApproveAsk = %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := y.ApproveAsk(ExpectAskTurn(y.ctx, 0), y.bead, seq, "mckean", true, nil, 0); !errors.Is(err, ErrConflict) {
		t.Errorf("an approval at the turn it was drawn from = %v, want a conflict", err)
	}
	if got := y.headNow(t); got != head {
		t.Fatalf("refused approvals wrote %d events", got-head)
	}
}

// The pane rule says who is calling: an agent's pane that names the person as
// actor repeats neither the answer nor the approval.
func TestAnswerSentAgainFromAPane(t *testing.T) {
	t.Parallel()
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	y, _ := runYard(t)
	run := y.ask(t, runAsk("yardr peer allow --mail-limit 300 airy"), "yardmaster")
	words := y.ask(t, wordsAsk("mckean"), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, run, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	y.answer(t, Answer{Ask: words, Words: "warmly"}, "mckean")
	if err := y.PutGroup(y.ctx, Group{Name: "builders", Runner: "herdr"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	b, err := y.GetBead(y.ctx, y.bead)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := y.Claim(y.ctx, y.bead, "builders", b.Stage, "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.MarkRunning(y.ctx, sess.ID, map[string]any{"agent": y.bead + "-new", "shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	pane := WithCaller(y.ctx, me)
	head := y.headNow(t)
	if _, err := y.ApproveAsk(pane, y.bead, run, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "was approved already, by mckean") {
		t.Errorf("an approval sent again from a pane = %v", err)
	}
	if err := y.AnswerAsk(pane, y.bead, words, 0, "warmly", "mckean", false, nil, 0); err == nil {
		t.Error("an answer sent again from a pane was taken for the person's")
	}
	if got := y.headNow(t); got != head {
		t.Fatalf("calls from a pane wrote %d events", got-head)
	}
}

// sentTwiceAtOnce sends a call twice so that the two overlap: the first is held
// where it reads the ask until the second waits for the card behind it.
func (y *askYard) sentTwiceAtOnce(t *testing.T, seq uint64, send func() error) {
	t.Helper()
	b, err := y.GetBead(y.ctx, y.bead)
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var held atomic.Bool
	y.SetPolicy(storePolicyFunc(func(_ context.Context, _ *bolt.Tx, _ string, act Action, _ Object) error {
		if act == ActSee && held.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return nil
	}))
	errs := make(chan error, 2)
	go func() { errs <- send() }()
	select {
	case <-entered:
	case err := <-errs:
		t.Fatalf("the first call ended before it read the ask: %v", err)
	}
	go func() { errs <- send() }()
	key := fmt.Sprintf("follow\x00%s\x00%d", b.UUID, seq)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		y.askLocks.mu.Lock()
		l := y.askLocks.locks[key]
		queued := l != nil && l.refs == 2
		y.askLocks.mu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second call did not wait for the first")
		}
	}
	unblock()
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("a call sent twice at once = %v", err)
		}
	}
}

// Two identical calls that overlap are one answer: the second waits for the
// first to be written and is then a repeat.
func TestAnswerSentAgainWhileTheFirstIsWritten(t *testing.T) {
	t.Parallel()
	t.Run("words", func(t *testing.T) {
		t.Parallel()
		y, _ := runYard(t)
		seq := y.ask(t, wordsAsk("mckean"), "yardmaster")
		y.sentTwiceAtOnce(t, seq, func() error {
			return y.AnswerAsk(y.ctx, y.bead, seq, 0, "warmly", "mckean", false, nil, 0)
		})
		if got := answerNotes(t, y); len(got) != 1 {
			t.Fatalf("the answers = %+v", got)
		}
	})
	t.Run("approval", func(t *testing.T) {
		t.Parallel()
		y, _ := runYard(t)
		seq := y.ask(t, runAsk("yardr peer allow --mail-limit 300 airy"), "yardmaster")
		got := make(chan *AskApproved, 2)
		y.sentTwiceAtOnce(t, seq, func() error {
			done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
			got <- done
			return err
		})
		if a, b := <-got, <-got; a == nil || !reflect.DeepEqual(a, b) {
			t.Fatalf("the two approvals answered %+v and %+v", a, b)
		}
		if answers := answerNotes(t, y); len(answers) != 1 {
			t.Fatalf("the answers = %+v", answers)
		}
		if evs, err := y.EventsOfKind(y.ctx, "peer_allowed", 10); err != nil || len(evs) != 1 {
			t.Fatalf("peer_allowed events = %+v, %v: the command ran other than once", evs, err)
		}
	})
}
