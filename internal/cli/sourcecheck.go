package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// logCheck has the yard keep the status the service answered the check call
// of d with, as a source_call event (store.SourceChecked): the status and how
// long it took, as the user it was made as where it was, and nothing of the
// request or the answer. A check that cannot be logged still has its result,
// so the command says so and goes on.
func (a *app) logCheck(c *cobra.Command, st store.API, d *source.Declaration, res *source.Result, as string) {
	if err := st.SourceChecked(c.Context(), d.Name, d.Check, res.Status, res.Took, as, a.who()); err != nil {
		fmt.Fprintf(c.ErrOrStderr(), "%s: the check was not logged: %v\n", d.Name, err)
	}
}

// commandCheck is one command of a declaration as source check finds it:
// its program as the yard runs it, and whether that is there and can be run.
type commandCheck struct {
	Key     string   `json:"key"`
	Argv    []string `json:"argv"`
	Program string   `json:"program"`
	Error   string   `json:"error,omitempty"` // why it cannot be run; "" when it can
}

// checkCommands looks at the program of each command the declaration names:
// there, and runnable. None is run.
func checkCommands(d *source.Declaration, home string) (cmds []commandCheck, ok bool) {
	ok = true
	for _, c := range d.Commands() {
		prog := c.Program(home, d.Name)
		cmd := commandCheck{Key: c.Key, Argv: c.Argv, Program: prog}
		what := "command " + c.Key + " (" + strings.Join(c.Argv, " ") + ")"
		if err := (config.Command{What: what, Argv: []string{prog}}).Missing(); err != nil {
			cmd.Error = err.Error()
			ok = false
		}
		cmds = append(cmds, cmd)
	}
	return cmds, ok
}

// checkField renders one selected field for its line: a string as it is, null as null,
// anything else as its JSON, all through printable, since JSON leaves a C1 or bidi rune literal.
func checkField(raw json.RawMessage) string {
	var s *string
	if json.Unmarshal(raw, &s) == nil && s != nil {
		return printable(*s)
	}
	return printable(string(raw))
}
