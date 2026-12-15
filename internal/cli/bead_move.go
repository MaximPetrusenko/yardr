package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"io"
	"yardr.dev/yardr/internal/runner"
	"yardr.dev/yardr/internal/store"
)

func (a *app) newBeadAdvanceCmd(rev *string) *cobra.Command {
	var to, advNote string
	advance := &cobra.Command{
		Use:   "advance <id> --to <stage>",
		Short: "Finish the current stage and hand the bead to the next",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if to == "" {
				return fmt.Errorf("--to is required")
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			note, err := moveNote(c, advNote, "yardr bead advance <id> --to <stage> --note -")
			if err != nil {
				return err
			}
			b, err := st.AdvanceNote(c.Context(), args[0], to, note, a.expect(*rev), a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), b, func(w io.Writer) { fmt.Fprintf(w, "%s → %s\n", b.ID, b.Stage) })
		},
	}
	advance.Flags().StringVar(&to, "to", "", "next stage")
	advance.Flags().StringVar(&advNote, "note", "", "attach a note with the move (- reads stdin; use a quoted heredoc so the shell does not expand backticks or $( ) in double-quoted words; one with no words is refused)")
	return advance
}

func (a *app) newBeadDoneCmd(rev *string) *cobra.Command {
	var outcome, doneNote string
	done := &cobra.Command{
		Use:   "done <id> [--outcome <outcome>]",
		Short: "Report how the work in the bead's stage ended; its flow picks the next stage",
		Long: `Reports an outcome for the bead's current stage (done unless --outcome
says otherwise) and moves the bead to the stage its flow names for it, as
advance would. A stage with a single way out offers done for it.
yardr prime --bead lists the stage's outcomes. The session's own done is
refused while a note on the bead names that session and is not acked; the
refusal shows each unread note and how to ack it. It is refused while the
session's worktree has uncommitted changes; the refusal names each
changed file, and committing them, removing them, or attaching them to a
note and removing them clears it. In a git depot it records the commit the
bead's branch is at as metadata tip, or none where there is no such branch or
it cannot be read. The merge-local assembly holds the landing to it: a commit
made after the last done sends the bead back instead.
--outcome done-safe is refused while the bead's diff touches a path its depot
lists in .yardr/security_paths; the refusal names the files, and done goes to
the review that reads them.

--note <text> attaches a note to the move, and --note - reads it from
stdin: write one that quotes code or file names as a heredoc with a quoted
delimiter, since inside a double-quoted argument the shell runs every
backtick span and $( ) and puts what it prints in the note. A --note given
with no words, empty or only white space, is refused. So is --outcome
question with no --note: the note is the question, and the card the person
gets quotes its first lines, whatever notes the session wrote before.`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			note, err := moveNote(c, doneNote, "yardr bead done <id> --note -")
			if err != nil {
				return err
			}
			// The card a person gets quotes the asker's newest plain note as it is
			// put, and this move's own note is written before then. A question given
			// here is the one on the card; one written earlier is quoted only while
			// the session writes nothing after it. The outcome is compared as a
			// literal, since the store's name for it is unexported.
			if outcome == "question" && note == "" {
				return fmt.Errorf("bead %s: a question outcome carries the question: yardr bead done %s --outcome question --note - (the question on stdin, its first lines what the person must decide)", args[0], args[0])
			}
			exp := a.expect(*rev)
			tipWarning, err := recordTip(c.Context(), st, args[0], &exp, a.who())
			if err != nil {
				return err
			}
			b, err := st.Done(c.Context(), args[0], outcome, note, exp, a.who())
			if err != nil {
				return err
			}
			if tipWarning != nil {
				fmt.Fprintf(c.ErrOrStderr(), "yardr: bead %s: the tip of its branch was not recorded: %v\n", b.ID, tipWarning)
			}
			return a.out(c.OutOrStdout(), b, func(w io.Writer) { fmt.Fprintf(w, "%s → %s\n", b.ID, b.Stage) })
		},
	}
	done.Flags().StringVar(&outcome, "outcome", store.DefaultOutcome, "how the work ended, one of the stage's outcomes")
	done.Flags().StringVar(&doneNote, "note", "", "attach a note with the move (- reads stdin; use a quoted heredoc so the shell does not expand backticks or $( ) in double-quoted words; one with no words is refused)")
	return done
}

// noTip is the tip a report keeps when it read no commit. The key then says
// that bead done looked, which an absent key does not, and the assembly takes
// no commit made after it.
const noTip = "none"

// recordTip keeps, as bead id's metadata tip, the commit its branch is at in
// a git depot's checkout as its work is reported: the assembly lands no other
// (contrib/assembly/merge-local), so that what runs on after a verdict, an
// agent finishing its turn or a command it left running, cannot add a commit
// nobody reviewed. A report that finds no branch, or cannot read it, keeps
// noTip, and returns why where the read failed.
//
// It is written before the report, not after: a done releases the session,
// and the store refuses a later write from the session's pane as stale. It
// also leaves no commit between the report and the read, and the key is there
// before the landing the report starts can ask for it. A report that is then
// refused leaves a tip the next one replaces. Where exp names a revision, the
// write mints another and exp takes it. A bead that is not there is the
// report's to refuse.
func recordTip(ctx context.Context, st store.API, id string, exp *store.Expect, actor string) (warning error, err error) {
	b, err := st.GetBead(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("cannot read bead %s to record its branch tip: %w", id, err)
	}
	if b.Depot == nil {
		return nil, nil
	}
	tip := noTip
	depot, err := st.GetDepot(ctx, *b.Depot)
	if err != nil {
		return nil, fmt.Errorf("cannot read depot %s to record bead %s's branch tip: %w", *b.Depot, id, err)
	}
	if depot.IsDir() {
		return nil, nil // a directory has no branches
	}
	if depot.Path != "" { // git -C "" would read the branch of whatever directory this runs in
		tip, warning = branchTip(ctx, depot.Path, runner.Branch(*b))
	}
	if b.Metadata["tip"] == tip {
		return warning, nil
	}
	written, err := st.UpdateBead(ctx, b.ID, store.BeadPatch{Metadata: map[string]any{"tip": tip}}, *exp, actor)
	if err != nil {
		return nil, fmt.Errorf("cannot record the branch tip of bead %s: %w", id, err)
	}
	if exp.Revision != "" {
		exp.Revision = written.Revision
	}
	return warning, nil
}

// branchTip is the commit branch is at in the checkout at dir, or noTip where
// there is no such branch or it cannot be read, with why for the latter.
func branchTip(ctx context.Context, dir, branch string) (string, error) {
	tip, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return tip, nil
	case !errors.As(err, &exit):
		return noTip, err
	case exit.ExitCode() == 1:
		return noTip, nil // no branch
	}
	return noTip, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
}

// moveNote is the note a move carries from its --note flag, "" for a move
// with none: "-" reads it from stdin, trailing newlines trimmed. A note
// that was given and has no words is refused instead of dropped, as the
// store refuses one written on the bead: most often a shell emptied it
// (a backtick span or $( ) in double quotes that printed nothing), and the
// bead would move on without the words its writer meant to leave. fix is
// the command written so that the shell expands nothing.
func moveNote(c *cobra.Command, note, fix string) (string, error) {
	if !c.Flags().Changed("note") {
		return "", nil
	}
	if note == "-" {
		b, err := io.ReadAll(c.InOrStdin())
		if err != nil {
			return "", err
		}
		note = strings.TrimRight(string(b), "\n")
	}
	if strings.TrimSpace(note) == "" {
		return "", fmt.Errorf("--note has no words, and a shell may have emptied it, since it runs the backticks and $( ) in a double-quoted argument and puts their output in the text; give the words on stdin from a quoted heredoc (%s <<'NOTE', the words, then NOTE on a line of its own), or leave --note out to move the bead with no note", fix)
	}
	return note, nil
}

func (a *app) newBeadCloseCmd(rev *string) *cobra.Command {
	var reason string
	closeCmd := &cobra.Command{
		Use:   "close <id>",
		Short: "Close a bead",
		Long: `Closes a bead, with --reason <text> as the reason.

--reason - reads the reason from stdin: write one that quotes code or file
names as a heredoc with a quoted delimiter, since inside a double-quoted
argument the shell runs every backtick span and $( ) and puts what it prints
in the reason. A --reason - with no words on stdin is refused, and the bead
stays open.`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			// Read first, so that a reason with no words closes nothing.
			if reason == "-" {
				b, err := io.ReadAll(c.InOrStdin())
				if err != nil {
					return err
				}
				if reason = strings.TrimRight(string(b), "\n"); strings.TrimSpace(reason) == "" {
					return fmt.Errorf("nothing to write: stdin gave no reason, so bead %s is still open (leave --reason out to close it with none)", args[0])
				}
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			// Who this close could release: the beads this bead blocks.
			// Read before the write, with each target's holding blockers,
			// so the line names only the gates this close opens: a target
			// another blocker still holds stays held, and one this bead
			// never held was already open.
			blocker, err := st.GetBead(c.Context(), args[0])
			if err != nil {
				return err
			}
			deps, err := st.Deps(c.Context(), blocker.ID)
			if err != nil {
				return err
			}
			var targets []string
			seen := map[string]bool{}
			for _, d := range deps {
				if d.Kind != store.DepBlocks || d.From != blocker.ID || seen[d.To] {
					continue
				}
				seen[d.To] = true
				targets = append(targets, d.To)
			}
			before := make(map[string][]string, len(targets))
			for _, t := range targets {
				bs, err := st.OpenBlockers(c.Context(), t)
				if err != nil {
					return err
				}
				before[t] = bs
			}
			b, err := st.CloseBead(c.Context(), args[0], reason, a.expect(*rev), a.who())
			if err != nil {
				return err
			}
			// The close went through; what follows only decides the line.
			// A target read half-way through someone else's write is left
			// out rather than fail a close that happened.
			var releases []string
			for _, t := range targets {
				if !slices.Contains(before[t], blocker.ID) {
					continue
				}
				tb, err := st.GetBead(c.Context(), t)
				if err != nil {
					return fmt.Errorf("%s closed, but could not determine released targets: %w", b.ID, err)
				}
				if tb.Status == "closed" {
					continue
				}
				after, err := st.OpenBlockers(c.Context(), t)
				if err != nil {
					return fmt.Errorf("%s closed, but could not determine released targets: %w", b.ID, err)
				}
				if len(after) != 0 {
					continue
				}
				releases = append(releases, t)
			}
			slices.Sort(releases)
			return a.out(c.OutOrStdout(), struct {
				*store.Bead
				Releases []string `json:"releases,omitempty"`
			}{b, releases}, func(w io.Writer) {
				fmt.Fprintf(w, "%s closed\n", b.ID)
				if len(releases) > 0 {
					fmt.Fprintf(w, "releases %s\n", strings.Join(releases, ", "))
				}
			})
		},
	}
	closeCmd.Flags().StringVar(&reason, "reason", "", "why it is closed (- reads stdin; use a quoted heredoc so the shell does not expand backticks or $( ) in double-quoted words)")
	return closeCmd
}

// beadSimpleCmd is a stage move that takes only a bead: it runs fn and
// prints "<id> <use>".
func (a *app) beadSimpleCmd(use, short string, fn func(c *cobra.Command, st store.API, id string) (*store.Bead, error)) *cobra.Command {
	return &cobra.Command{
		Use: use + " <id>", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			b, err := fn(c, st, args[0])
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), b, func(w io.Writer) { fmt.Fprintf(w, "%s %s\n", b.ID, use) })
		},
	}
}

func (a *app) newBeadReopenCmd(rev *string) *cobra.Command {
	reopen := a.beadSimpleCmd("reopen", "Reopen a closed bead", func(c *cobra.Command, st store.API, id string) (*store.Bead, error) {
		return st.Reopen(c.Context(), id, a.expect(*rev), a.who())
	})
	return reopen
}

// newBeadRmCmd is bead rm: removing a memory for good, the operator's
// alone. It asks for the word yes typed, or --yes, before the store is
// called at all: anything else (another word, no word, the end of stdin)
// aborts with nothing written, since what it does cannot be undone and a
// close, which keeps everything, is the recoverable word. The question is
// asked on the error stream so --json's answer stays the removal alone.
func (a *app) newBeadRmCmd() *cobra.Command {
	var yes bool
	rm := &cobra.Command{
		Use:   "rm <id>",
		Short: "Remove a memory bead for good (the operator's alone; typed yes or --yes)",
		Long: `Removes a memory bead for good: its row, its handle and its notes go,
and the text of its events is redacted where they stand (their rows,
seqs and indexes stay, so the log's order stands). There is no undo and
no tombstone: the id names nothing afterwards. The files a note carried
are freed by the store's blob prune once nothing names them.

Memories alone can be removed; any other bead is closed instead. It is
the operator's alone. It is refused, naming what holds the bead, while a
dep edge joins it either way, an open ask on another bead cites it, a
session on it is live, or it is a child of a train: clear that first.

Without --yes the word yes must be typed to confirm; anything else
removes nothing.`,
		Example: `  yardr bead rm mem-k3f9
  yardr bead rm mem-k3f9 --yes --json   # what went: the row, its notes, the events redacted`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if !yes {
				fmt.Fprintf(c.ErrOrStderr(), "remove %s for good? this cannot be undone: type yes to remove it: ", args[0])
				line, _ := bufio.NewReader(c.InOrStdin()).ReadString('\n')
				if word := strings.TrimSpace(line); word != "yes" {
					return fmt.Errorf("bead %s was not removed: %q is not \"yes\", and nothing was written; type yes, or give --yes, to remove a memory for good", args[0], word)
				}
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			r, err := st.RemoveBead(c.Context(), args[0], a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), r, func(w io.Writer) {
				fmt.Fprintf(w, "removed %s: its row and handle, %d notes, %d events redacted\n", r.Bead, r.Notes, r.EventsRedacted)
			})
		},
	}
	rm.Flags().BoolVar(&yes, "yes", false, "remove without typing yes to confirm")
	return rm
}

func (a *app) newBeadHoldCmd(rev *string) *cobra.Command {
	hold := a.beadSimpleCmd("hold", "Stop routing a bead and end its session, freeing the slot", func(c *cobra.Command, st store.API, id string) (*store.Bead, error) {
		return st.SetHold(c.Context(), id, true, a.expect(*rev), a.who())
	})
	return hold
}

func (a *app) newBeadUnholdCmd(rev *string) *cobra.Command {
	unhold := a.beadSimpleCmd("unhold", "Resume routing a held bead", func(c *cobra.Command, st store.API, id string) (*store.Bead, error) {
		return st.SetHold(c.Context(), id, false, a.expect(*rev), a.who())
	})
	return unhold
}

func (a *app) newBeadReleaseCmd(rev *string) *cobra.Command {
	var relReason string
	release := a.beadSimpleCmd("release", "Take a bead from its group so it is routed again", func(c *cobra.Command, st store.API, id string) (*store.Bead, error) {
		return st.Release(c.Context(), id, relReason, a.expect(*rev), a.who())
	})
	release.Flags().StringVar(&relReason, "reason", "", "why")
	return release
}
