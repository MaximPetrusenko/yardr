// Package routereport tests contrib/route-report/route-report, which prints
// what each group's work cost in each stage from the JSON of `yardr events`.
package routereport

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
)

// fuse is against a hang of the script on an idle box; testload.Scale sizes
// it for a loaded one.
const fuse = time.Minute

// report runs the script on log, the JSON it reads on stdin, and returns what
// it printed and its exit status.
func report(t *testing.T, log string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(fuse))
	defer cancel()
	var out, errs strings.Builder
	cmd := exec.CommandContext(ctx, "./route-report", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(log), &out, &errs
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), errs.String(), cmd.ProcessState.ExitCode()
}

// spaces are what sets the columns of the report apart; a single space is
// inside a cell.
var spaces = regexp.MustCompile(` {2,}`)

// rows is the report of log without its first line, each row's cells joined
// by a bar, so that a test does not depend on the widths of the columns.
func rows(t *testing.T, log string) []string {
	t.Helper()
	out, errs, code := report(t, log)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "events since ") {
		t.Fatalf("no first line and header in\n%s", out)
	}
	for i, l := range lines {
		lines[i] = spaces.ReplaceAllString(l, "|")
	}
	return lines[1:]
}

const header = "GROUP|STAGE|BEADS|SENT BACK|FAILED|MEDIAN|TOKENS/BEAD|TOKENS|UNCOUNTED|PENDING"

// eventLog writes an event log as `yardr events --json` prints one, each event
// after its bead, its minute and its kind.
type eventLog struct{ events []store.Event }

func (l *eventLog) add(minute int, bead, kind string, data map[string]any) {
	e := store.Event{Seq: uint64(len(l.events) + 1), Kind: kind, Actor: "yard", Data: data,
		At: time.Date(2026, 10, 1, 9, minute, 0, 123456000, time.UTC)}
	if bead != "" {
		e.Bead = &bead
	}
	l.events = append(l.events, e)
}

func (l *eventLog) claim(minute int, bead, group, stage, session, kind string) {
	d := map[string]any{"group": group, "stage": stage, "session": session}
	if kind != "" {
		d["kind"] = kind
	}
	l.add(minute, bead, "claimed", d)
}

func (l *eventLog) move(minute int, bead, group, from, to string) {
	d := map[string]any{"from": from, "to": to}
	if group != "" {
		d["group"] = group
	}
	l.add(minute, bead, "advanced", d)
}

func (l *eventLog) used(minute int, bead, session string, usage map[string]any) {
	l.add(minute, bead, "session_usage", map[string]any{"session": session, "usage": usage})
}

func (l *eventLog) json(t *testing.T) string {
	t.Helper()
	raw, err := json.MarshalIndent(l.events, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func want(t *testing.T, got []string, rows ...string) {
	t.Helper()
	if g, w := strings.Join(got, "\n"), strings.Join(append([]string{header}, rows...), "\n"); g != w {
		t.Errorf("got\n%s\nwant\n%s", g, w)
	}
}

func TestTimeRoundsAndTokens(t *testing.T) {
	t.Parallel()
	l := &eventLog{}
	// Built, sent back from review, built again and passed: two builds of 10
	// and 30 minutes, one send-back, and the tokens of both sessions, without
	// the cache reads.
	l.add(0, "b1", "created", map[string]any{"stage": "new"})
	l.claim(0, "b1", "builders", "new", "s1", "claude")
	l.move(10, "b1", "builders", "new", "review")
	l.used(11, "b1", "s1", map[string]any{"fresh_input": 1000, "cache_write": 200, "output": 300, "cache_read": 900000})
	l.claim(12, "b1", "reviewers", "review", "s2", "claude")
	l.move(17, "b1", "reviewers", "review", "new")
	l.used(18, "b1", "s2", map[string]any{"missing": "no file"})
	l.claim(20, "b1", "builders", "new", "s3", "claude")
	l.move(50, "b1", "builders", "new", "review")
	l.used(51, "b1", "s3", map[string]any{"fresh_input": 2500, "partial": true})
	l.claim(52, "b1", "people", "review", "s4", "")
	l.move(175, "b1", "people", "review", "land")
	l.add(176, "b1", "closed", nil)
	// The first session failed, so the time to the move is the second's
	// alone; the second has no count yet, so the bead is in no median.
	l.claim(200, "b2", "builders", "new", "s5", "claude")
	l.add(205, "b2", "session_failed", map[string]any{"session": "s5"})
	l.used(206, "b2", "s5", map[string]any{"output": 1000})
	l.claim(210, "b2", "builders", "new", "s6", "claude")
	l.move(230, "b2", "builders", "new", "land")
	l.add(231, "b2", "closed", nil)
	// An open bead, one opened again, and an event of no bead count nowhere.
	l.claim(240, "b3", "builders", "new", "s7", "claude")
	l.claim(241, "b4", "builders", "new", "s8", "claude")
	l.add(242, "b4", "closed", nil)
	l.add(243, "b4", "reopened", nil)
	l.add(244, "", "crew_usage", map[string]any{"member": "yardmaster", "usage": map[string]any{"output": 5}})
	want(t, rows(t, l.json(t)),
		"builders|new|2|0.5|1|20m|4k|≥5k|0|1",
		"people|review|1|0|0|2h 3m|-|-|0|0",
		"reviewers|review|1|0|0|5m|-|≥0|1|0")
}

// A session that failed has no build, even where its bead moves on under the
// same group, and neither has a claim another group took over.
func TestNoBuildFromAFailedOrLostClaim(t *testing.T) {
	t.Parallel()
	l := &eventLog{}
	l.claim(0, "b1", "builders", "new", "s1", "claude")
	l.add(5, "b1", "session_stalled", map[string]any{"session": "s1"})
	l.add(6, "b1", "session_stalled", map[string]any{"session": "s1"})
	l.move(10, "b1", "builders", "new", "review")
	l.add(11, "b1", "closed", nil)
	l.claim(20, "b2", "light", "new", "s2", "claude")
	l.move(30, "b2", "", "new", "review")
	l.add(31, "b2", "closed", nil)
	want(t, rows(t, l.json(t)),
		"builders|new|1|0|1|-|-|≥0|0|1",
		"light|new|1|0|0|-|-|≥0|0|1")
}

func TestInputThatIsNoLog(t *testing.T) {
	t.Parallel()
	if out, _, code := report(t, "[]"); code != 0 || out != "no events\n" {
		t.Errorf("an empty log: exit %d, %q", code, out)
	}
	for _, in := range []string{"", "{}", "seq kind"} {
		if out, errs, code := report(t, in); code != 1 || out != "" || errs == "" {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", in, code, out, errs)
		}
	}
	if _, errs, code := report(t, "[]", "--stage"); code != 2 || !strings.HasPrefix(errs, "usage: ") {
		t.Errorf("an argument: exit %d, %q", code, errs)
	}
}

// The script reads the keys the store writes: a bead worked in a real store
// has its row, so an event that renames a key fails here.
func TestReadsTheEventsOfAStore(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 1}, "me"))
	b, err := st.CreateBead(ctx, store.NewBead{Title: "a", Stage: "new"}, "me")
	must(err)
	work := func(to string) {
		t.Helper()
		s, err := st.Claim(ctx, b.ID, "builders", "new", "yard")
		must(err)
		_, err = st.Advance(ctx, b.ID, to, store.Expect{}, "me")
		must(err)
		must(st.RecordUsage(ctx, s.ID, map[string]any{"fresh_input": 700, "output": 50, "cache_write": 0, "cache_read": 9}))
	}
	work("review")
	_, err = st.Advance(ctx, b.ID, "new", store.Expect{}, "me")
	must(err)
	work("review")
	_, err = st.CloseBead(ctx, b.ID, "done", store.Expect{}, "me")
	must(err)
	events, err := st.EventsSince(ctx, 0, 1000)
	must(err)
	want(t, rows(t, (&eventLog{events}).json(t)), "builders|new|1|1|0|0m|1.5k|1.5k|0|0")
}
