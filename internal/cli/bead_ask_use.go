package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"yardr.dev/yardr/internal/store"
)

// ownAskFlags checks a mode that writes on an existing ask: it takes only the
// bead, the ask and its words, with no flags of a question. The flags every
// command has, such as --json and --actor, are none of a question.
func ownAskFlags(c *cobra.Command, args []string, flag, words, onStdin string) error {
	var other []string
	c.Flags().Visit(func(f *pflag.Flag) {
		if f.Name != flag && c.InheritedFlags().Lookup(f.Name) == nil {
			other = append(other, "--"+f.Name)
		}
	})
	if len(other) > 0 {
		return fmt.Errorf("--%s takes the bead, the ask and %s, and nothing of a question: not %s", flag, words, strings.Join(other, ", "))
	}
	if len(args) != 3 {
		return fmt.Errorf("--%s takes the bead, the ask and %s: %s --%s <id> <ask> - with %s on stdin (got %d arguments)", flag, words, c.CommandPath(), flag, onStdin, len(args))
	}
	return nil
}

// ownAskArgs reads the three arguments ownAskFlags counted: the bead by its id,
// the ask's seq, and the words, from stdin where they are -, so that ones
// quoting code or file names are written as a heredoc and no shell expands
// them. They are read before the write, so that stdin with no words is refused
// in words that name stdin.
func ownAskArgs(c *cobra.Command, st store.API, args []string) (id string, seq uint64, words string, err error) {
	// A bead@peer ref is the store's to refuse, with whose the question is.
	id = args[0]
	if !strings.Contains(id, "@") {
		b, err := st.GetBead(c.Context(), id)
		if err != nil {
			return "", 0, "", err
		}
		id = b.ID
	}
	seq, err = strconv.ParseUint(args[1], 10, 64)
	if err != nil || seq == 0 {
		return "", 0, "", fmt.Errorf("ask %q: want the ask's seq, as prime, review and chat print it", args[1])
	}
	words, err = stdinWords(c, args[2])
	return id, seq, words, err
}

// useAsk is bead ask --use <id> <ask> <what>: one use of a limited pick,
// recorded before the act by whoever asked, or the operator. Where no further
// use is allowed it writes nothing and fails, so a script can hold itself to
// it.
func (a *app) useAsk(c *cobra.Command, st store.API, args []string) error {
	id, seq, what, err := ownAskArgs(c, st, args)
	if err != nil {
		return err
	}
	if args[2] == "-" && strings.TrimSpace(what) == "" {
		return fmt.Errorf("nothing to write: stdin gave no words, so no use of ask %d on %s is recorded", seq, id)
	}
	if err := st.UseAsk(c.Context(), id, seq, what, a.who()); err != nil {
		return err
	}
	return a.out(c.OutOrStdout(), map[string]any{"bead": id, "ask": seq, "state": askState(c.Context(), st, id, seq)},
		func(w io.Writer) { printAsk(w, c.ErrOrStderr(), c.Context(), st, id, seq) })
}

// saysAsk is bead ask --says <id> <ask> <lines>: lines signed onto an open
// ask, one a line of stdin where they are -, blank lines left out.
func (a *app) saysAsk(c *cobra.Command, st store.API, args []string) error {
	id, seq, words, err := ownAskArgs(c, st, args)
	if err != nil {
		return err
	}
	var lines []string
	for _, line := range strings.Split(words, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if err := st.AnnotateAsk(c.Context(), id, seq, lines, a.who()); err != nil {
		return err
	}
	return a.out(c.OutOrStdout(), map[string]any{"bead": id, "ask": seq, "state": askState(c.Context(), st, id, seq)},
		func(w io.Writer) { printAsk(w, c.ErrOrStderr(), c.Context(), st, id, seq) })
}

// askAddToHelp is --add-to's paragraph of bead ask's help, held here since
// bead_ask.go is near its line ceiling.
const askAddToHelp = `

--add-to <id> <ask> adds options to an open --several ask: an
"O: <label>: <consequence>" line for each on stdin. The yard takes the ask back
and files another in its place in one write, with the old options in their
order, then the new ones, then "You decide", so that an answer to the old number
is refused and names the new one. The question, the person, the context with the
lines signed onto it, the files, the recommendation and the default with its time
are kept, and the yard does not tell the person of it again outside the yard. It
is the asker's to do, and the operator's. It is refused for an ask that takes one
pick, one that is answered (ask the rest as a card of its own), put aside,
declined or taken back, one put to a person of another yard, one that commands
follow (--follows) and a label the card has already. A default whose time is
nearer than ask_default_min is refused too, so that the person has time to see
the new option.`

// addOptionsAsk is bead ask --add-to <id> <ask> <options>: options added to an
// open ask that takes several, an O: line each, on stdin where they are -.
func (a *app) addOptionsAsk(c *cobra.Command, st store.API, args []string) error {
	id, seq, words, err := ownAskArgs(c, st, args)
	if err != nil {
		return err
	}
	var lines []string
	for i, line := range strings.Split(words, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		label, value, ok := askLabel(line)
		if !ok || label != 'O' || value == "" {
			return fmt.Errorf("line %d is no option: each line is O: <label>: <consequence>", i+1)
		}
		lines = append(lines, value)
	}
	options, err := askOptionsOf(lines)
	if err != nil {
		return err
	}
	fresh, err := st.AddAskOptions(c.Context(), id, seq, options, a.who())
	if err != nil {
		return err
	}
	return a.out(c.OutOrStdout(), map[string]any{"bead": id, "ask": fresh, "replaced": seq, "state": askState(c.Context(), st, id, fresh)},
		func(w io.Writer) {
			printAsk(w, c.ErrOrStderr(), c.Context(), st, id, fresh)
			fmt.Fprintf(w, "ask %d on %s is taken back, and asked again as ask %d\n", seq, id, fresh)
		})
}

// askOptionsOf reads each "<label>: <consequence>" of lines as an option.
func askOptionsOf(lines []string) ([]store.AskOption, error) {
	var options []store.AskOption
	for _, o := range lines {
		label, consequence, ok := strings.Cut(o, ": ")
		label = strings.TrimSpace(label)
		consequence = strings.TrimSpace(consequence)
		if !ok || label == "" {
			return nil, fmt.Errorf("option %q: want <label>: <consequence>, a colon and a space after the label", o)
		}
		options = append(options, store.AskOption{Label: label, Consequence: consequence})
	}
	return options, nil
}
