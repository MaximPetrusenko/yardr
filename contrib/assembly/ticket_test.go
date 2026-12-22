package assembly

// The test command that merge-local, integrate-train and pr-ci run takes a
// compute ticket the script takes for it, whatever the depot's command does
// (docs/compute.md, "Which runs take a ticket"). A command that takes none is
// counted all the same, and one that calls yardr compute itself shares the
// script's ticket instead of waiting for a second. The scripts run in the real
// yardr's queue, which is the yard's own here (yard.exec gives each yard a
// HOME), so what a test command sees of it from inside its run is the queue as
// it stood.
//
// What a script asked for is read from a yardr that notes its calls of compute,
// not from the ticket: the queue grants no more than the count in effect, and
// memory pressure alone makes that one, so a weight of two reads as one there.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/compute"
)

// computeRecorder is a yardr that is the real one for every call and notes each
// call of compute but its list in file, as one line of its arguments.
func computeRecorder(t *testing.T, file string) string {
	t.Helper()
	return writeScript(t, t.TempDir(), "yardr", `#!/bin/sh
[ "$1" != compute ] || [ "$2" = list ] || echo "$*" >>`+shellQuote(file)+`
exec `+shellQuote(yardrBin)+` "$@"
`)
}

// computeAsked is what each call of compute noted in file asked, the flags
// before the -- that starts the command: the script's call first, then any
// the command made itself. A recorder that noted nothing leaves no file, which
// reads as no call at all.
func computeAsked(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var asked []string
	for _, call := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if call == "" {
			continue
		}
		flags, _, _ := strings.Cut(call, " -- ")
		asked = append(asked, flags)
	}
	return asked
}

// ticketProbe is a test command that says, from inside its run, what the queue
// held and which ticket the run was under: the queue as yardr compute list
// --json prints it, and YARDR_COMPUTE_HELD, in files of dir.
func ticketProbe(t *testing.T, dir string) string {
	t.Helper()
	probe := writeScript(t, dir, "probe", `#!/bin/sh
"$YARDR_BIN" compute list --json >`+shellQuote(filepath.Join(dir, "queue"))+`
printf '%s' "$YARDR_COMPUTE_HELD" >`+shellQuote(filepath.Join(dir, "held"))+`
`)
	return shellQuote(probe)
}

// ownTicket makes a test command of one that calls yardr compute itself, as a
// depot's gate does: it asks for more weight than the script's ticket has, which
// a nested call shares all the same.
func ownTicket(command string) string {
	return `"$YARDR_BIN" compute --weight 3 -- ` + command
}

// assertOneTicket asserts that the probe in dir saw the script's ticket alone: the
// only one held, the one its run's environment names, made for bead in class with
// the label the script gave it.
func assertOneTicket(t *testing.T, dir, bead, class, label string) {
	t.Helper()
	var queue compute.List
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(dir, "queue"))), &queue); err != nil {
		t.Fatalf("the probe's queue is not the JSON of yardr compute list: %v", err)
	}
	if len(queue.Held) != 1 {
		t.Fatalf("the queue held %d tickets during the run, want the script's alone: %+v", len(queue.Held), queue.Held)
	}
	got := queue.Held[0]
	if held := readFile(t, filepath.Join(dir, "held")); held == "" || held != got.ID {
		t.Errorf("YARDR_COMPUTE_HELD is %q during the run, want the held ticket %q", held, got.ID)
	}
	if got.Bead != bead || got.Class != class || got.Command != label {
		t.Errorf("the ticket is of bead %q in class %q labelled %q, want %q, %q and %q", got.Bead, got.Class, got.Command, bead, class, label)
	}
}

// merge-local runs a landing's tests under a ticket of two in the landing
// class, as the gate asks for a landing run, and shares it with a command that
// takes one of its own.
func TestMergeLocalRunsTheTestsUnderATicket(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	for _, tc := range []struct {
		name string
		wrap func(string) string // the test command made of the probe
		want []string            // what each call of compute asked
	}{
		{"a command that takes none", func(probe string) string { return probe },
			[]string{"compute --weight 2 --class landing --why the tests of r-1"}},
		{"a command that takes its own", ownTicket,
			[]string{"compute --weight 2 --class landing --why the tests of r-1", "compute --weight 3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			y := newYard(t)
			tip := y.commit(y.wt, "b.txt", "bead\n")
			dir, calls := t.TempDir(), filepath.Join(t.TempDir(), "compute")
			y.bin = computeRecorder(t, calls)
			y.tests(tc.wrap(ticketProbe(t, dir)))

			y.assembly()

			if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
				t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
			}
			if main := y.git(y.repo, "rev-parse", "main"); main != tip {
				t.Fatalf("main %s, want the tested commit %s", main, tip)
			}
			assertOneTicket(t, dir, "r-1", "landing", "the tests of r-1")
			if got := computeAsked(t, calls); !equalLines(got, tc.want) {
				t.Errorf("the calls of compute asked %q, want %q", got, tc.want)
			}
		})
	}
}

// integrate-train runs a train's tests as merge-local runs a landing's, under
// a ticket of two in the landing class, and shares it with a command that
// takes one of its own.
func TestIntegrateTrainRunsTheTestsUnderATicket(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	for _, tc := range []struct {
		name string
		wrap func(string) string // the test command made of the probe
		want []string            // what each call of compute asked
	}{
		{"a command that takes none", func(probe string) string { return probe },
			[]string{"compute --weight 2 --class landing --why the tests of r-e"}},
		{"a command that takes its own", ownTicket,
			[]string{"compute --weight 2 --class landing --why the tests of r-e", "compute --weight 3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, calls := t.TempDir(), filepath.Join(t.TempDir(), "compute")
			y := borrowLanded(t, tc.wrap(ticketProbe(t, dir)))
			y.bin = computeRecorder(t, calls)

			y.exec("integrate-train", "yard-integrators", "r-e")

			if e := y.beadOf("r-e"); e.Stage != "review" {
				t.Fatalf("train in %s, want review:\n%s", e.Stage, y.notesOf("r-e"))
			}
			assertOneTicket(t, dir, "r-e", "landing", "the tests of r-e")
			if got := computeAsked(t, calls); !equalLines(got, tc.want) {
				t.Errorf("the calls of compute asked %q, want %q", got, tc.want)
			}
		})
	}
}

// pr-ci runs the pull request's tests under a ticket of one, in the landing
// class (the run is the pull request's landing run), and shares it with a
// command that takes one of its own.
func TestPRCIRunsTheTestsUnderATicket(t *testing.T) {
	t.Parallel() // as its subtests are: see TestMain
	for _, tc := range []struct {
		name string
		wrap func(string) string // the test command made of the probe
		want []string            // what each call of compute asked
	}{
		{"a command that takes none", func(probe string) string { return probe },
			[]string{"compute --weight 1 --class landing --why the tests of r-j"}},
		{"a command that takes its own", ownTicket,
			[]string{"compute --weight 1 --class landing --why the tests of r-j", "compute --weight 3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := borrowCI(t)
			id, num := "r-j", 20
			sha := c.pull(num, map[string]string{"feature.txt": "new\n"})
			c.prBeadIn(id, prURLn(num), "ciwait", false)
			c.reviewed(id, sha)
			dir := t.TempDir()
			c.tests(tc.wrap(ticketProbe(t, dir)))

			c.ci(id, mergeOpts{head: sha}, nil)

			c.has(id, tc.name, "approved", false)
			assertOneTicket(t, dir, id, "landing", "the tests of "+id)
			if got := computeAsked(t, filepath.Join(c.gh, "compute")); !equalLines(got, tc.want) {
				t.Errorf("the calls of compute asked %q, want %q", got, tc.want)
			}
		})
	}
}

// equalLines reports whether a and b are the same lines.
func equalLines(a, b []string) bool { return strings.Join(a, "\n") == strings.Join(b, "\n") }
