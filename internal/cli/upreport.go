package cli

import (
	"fmt"
	"io"

	"yardr.dev/yardr/internal/store"
)

// upReport is the answer of yardr up.
type upReport struct {
	Home string `json:"home"`
	// Up is whether the three a yard works with run now: herdr's server,
	// the yard's server and the daemon.
	Up    bool       `json:"up"`
	Parts []yardPart `json:"parts"`
	// Login are the login services, with --login: what was installed,
	// what was found, what was left.
	Login []loginUnit `json:"login,omitempty"`
	// GivenUp are the crew members the daemon gave up on. up names them
	// and starts none: it runs from login services too, where nobody asked
	// for one.
	GivenUp []string `json:"given_up,omitempty"`
}

func (r *upReport) print(w io.Writer) {
	for _, p := range r.Parts {
		switch {
		case p.Error != "" || p.Started:
			p.line(w, "started")
		case p.Running:
			p.line(w, "running already")
		}
		// A part the yard does not have (no address set) has no line.
	}
	printLogin(w, r.Login)
	yardr := yardrAt(r.Home)
	if len(r.GivenUp) > 0 {
		fmt.Fprintln(w)
	}
	for _, name := range r.GivenUp {
		fmt.Fprintf(w, "%s was given up after %d failed starts: %s crew start %s\n", name, store.MaxStartFails, yardr, name)
	}
	if !r.Up {
		fmt.Fprintf(w, "\nThe yard in %s is not up: see NOT above.\n", r.Home)
		return
	}
	fmt.Fprintf(w, "\nThe yard in %s is up. The daemon starts the crew and dispatches the beads that wait.\n", r.Home)
	fmt.Fprintf(w, "What runs: %s status. Talk to the yardmaster: %s chat. Stop it all: %s down\n", yardr, yardr, yardr)
	switch {
	case loginFailed(r.Login):
		fmt.Fprintln(w, "It does not all start at login: see NOT under \"At login\".")
	case len(r.Login) > 0:
		fmt.Fprintf(w, "It starts at every login from now on. To end that: %s down --login\n", yardr)
	}
}
