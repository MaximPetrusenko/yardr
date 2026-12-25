package store

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/peer"
)

// A crew member signs lines onto an open ask: they end the card's context on
// the bead's view and in its text, headed by the writer, a line that starts
// with the weight mark reads as the writer's and never as a weight line, and
// nothing else of the card changes. The card takes 3 annotations of 3 lines
// of 200 characters, and a refusal writes nothing.
func TestAnnotateAsk(t *testing.T) {
	t.Parallel()
	y := reachYard(t)
	bead, seq := y.asked(t, linksAsk())
	card := func() (BeadAsk, string) {
		t.Helper()
		v, err := y.Bead(y.ctx, bead)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range v.Notes {
			if n.Kind == NoteAskSays {
				t.Errorf("the bead's notes list the annotation %d apart from its card", n.Seq)
			}
		}
		a := v.Asks[0]
		ctx := a.Context
		a.Context = nil
		rest, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		return BeadAsk{Context: ctx}, string(rest)
	}
	_, before := card()

	if err := y.AnnotateAsk(y.ctx, bead, seq, []string{WeightMark + "approval: all of it", "the copy is at ~/links.bak"}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	got, after := card()
	if after != before {
		t.Errorf("the card changed beside its context:\n%s\n%s", before, after)
	}
	want := append(linksAsk().Context, "yardmaster says: "+WeightMark+"approval: all of it", "yardmaster says: the copy is at ~/links.bak")
	if strings.Join(got.Context, "\n") != strings.Join(want, "\n") {
		t.Errorf("the card's context = %q, want %q", got.Context, want)
	}
	text := strings.Join(y.state(t, bead, seq).Lines(testCatalogue()), "\n")
	if !strings.Contains(text, "\n  yardmaster says: the copy is at ~/links.bak\n") {
		t.Errorf("the card's text says no annotation:\n%s", text)
	}
	if strings.Contains(text, "\n  "+WeightMark) {
		t.Errorf("an annotation reads as a weight line:\n%s", text)
	}

	for what, lines := range map[string][]string{
		"no line":     nil,
		"four lines":  {"a", "b", "c", "d"},
		"a long line": {strings.Repeat("é", 201)},
		"a blank":     {"  "},
		"a break":     {"one\ntwo"},
	} {
		if err := y.AnnotateAsk(y.ctx, bead, seq, lines, "yardmaster"); err == nil {
			t.Errorf("an annotation of %s was taken", what)
		}
	}
	for range 2 {
		if err := y.AnnotateAsk(y.ctx, bead, seq, []string{strings.Repeat("é", 200)}, "clerk"); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.AnnotateAsk(y.ctx, bead, seq, []string{"one more"}, "jo"); err == nil || !strings.Contains(err.Error(), "has 3 annotations already") {
		t.Errorf("a fourth annotation = %v", err)
	}
	if got, _ := card(); len(got.Context) != len(want)+2 {
		t.Errorf("after the refusals the context is %q", got.Context)
	}

	// A run card's context is its asker's, which a client heads with the
	// asker's name: an annotation stands apart in Says, under its own author,
	// and the text card heads it with that author alone.
	run := Ask{Question: "Add grace?", To: "jo", Context: []string{"grace joins the crew"}, Run: &AskRun{Argv: []string{"user", "add", "grace"}}}
	bead, seq = y.asked(t, run)
	if err := y.AnnotateAsk(y.ctx, bead, seq, []string{"grace asked for it"}, "clerk"); err != nil {
		t.Fatal(err)
	}
	v, err := y.Bead(y.ctx, bead)
	if err != nil {
		t.Fatal(err)
	}
	if a := v.Asks[0]; strings.Join(a.Context, "|") != "grace joins the crew" || strings.Join(a.Says, "|") != "clerk says: grace asked for it" {
		t.Errorf("the run card's context = %q, says = %q", a.Context, a.Says)
	}
	text = strings.Join(y.state(t, bead, seq).Lines(testCatalogue()), "\n")
	if !strings.Contains(text, "\n  yardmaster says: grace joins the crew\n  clerk says: grace asked for it") {
		t.Errorf("the run card's text:\n%s", text)
	}
}

// Only an open card takes an annotation: put aside it still waits for its
// pick, and answered, declined or taken back it takes none, nor does a secret
// ask.
func TestAnnotateAskOnlyAnOpenCard(t *testing.T) {
	t.Parallel()
	y := reachYard(t)
	for _, c := range []struct {
		name  string
		end   func(bead string, seq uint64) error
		state string
	}{
		{"aside", func(b string, s uint64) error { return y.DeferAsk(y.ctx, b, s, "mckean") }, ""},
		{"answered", func(b string, s uint64) error { return y.AnswerAsk(y.ctx, b, s, 1, "", "mckean", false, nil, 0) }, "is answered"},
		{"declined", func(b string, s uint64) error { return y.DeclineAsk(y.ctx, b, s, "no", "mckean") }, "is declined"},
		{"taken back", func(b string, s uint64) error { return y.TakeBackAsk(y.ctx, b, s, "settled", "yardmaster") }, "is taken back"},
	} {
		bead, seq := y.asked(t, linksAsk())
		if err := c.end(bead, seq); err != nil {
			t.Fatal(err)
		}
		err := y.AnnotateAsk(y.ctx, bead, seq, []string{"late words"}, "yardmaster")
		if c.state == "" && err != nil || c.state != "" && (err == nil || !strings.Contains(err.Error(), c.state+": only an open card")) {
			t.Errorf("annotating an ask %s = %v", c.name, err)
		}
	}

	s, _ := secretYard(t)
	seq := s.ask(t, secretAsk("crm"), "yardmaster")
	if err := s.AnnotateAsk(s.ctx, s.bead, seq, []string{"the key is in the vault"}, "yardmaster"); err == nil || !strings.Contains(err.Error(), "asks for a secret") {
		t.Errorf("annotating a secret ask = %v", err)
	}
}

// A bead's agent is refused whatever actor it names; a crew member's pane
// signs as the crew member, whatever actor it names.
func TestAnnotateAskIsTheCrewsAndTheOperators(t *testing.T) {
	t.Parallel()
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	pane := WithCaller(context.Background(), me)

	y := reachYard(t)
	bead, seq := y.asked(t, linksAsk())
	if err := y.PutGroup(y.ctx, Group{Name: "builders", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := y.GetBead(y.ctx, bead)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := y.Claim(y.ctx, bead, "builders", b.Stage, "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.MarkRunning(y.ctx, sess.ID, map[string]any{"agent": bead + "-new", "shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	if err := y.AnnotateAsk(pane, bead, seq, []string{"pick the first"}, "yardmaster"); err == nil || !strings.Contains(err.Error(), "the pane of session "+sess.ID) {
		t.Errorf("annotating from a bead's pane = %v", err)
	}
	if r := y.state(t, bead, seq); len(r.Says) != 0 {
		t.Errorf("a refused annotation wrote %q", r.Says)
	}

	c := reachYard(t)
	bead, seq = c.asked(t, linksAsk())
	if err := c.CrewStartedFor(c.ctx, "clerk", "", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	if err := c.AnnotateAsk(pane, bead, seq, []string{"the copy is kept"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if r := c.state(t, bead, seq); strings.Join(r.Says, "|") != "clerk says: the copy is kept" {
		t.Errorf("the crew pane's annotation = %q", r.Says)
	}
}
