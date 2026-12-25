package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"yardr.dev/yardr/internal/config"
)

// notFound is how a start failure says that a program was not found, in Go's
// words for a command it could not run (exec: "herdr": executable file not
// found in $PATH).
var notFound = regexp.MustCompile(`"?([^\s":]+)"?: executable file not found`)

// foundHere is the program a failure says was not found although this run's
// PATH has it, "" for any other failure.
func foundHere(reason string) string {
	m := notFound.FindStringSubmatch(reason)
	if m == nil {
		return ""
	}
	if _, err := lookPath(m[1]); err != nil {
		return ""
	}
	return m[1]
}

// unseenInPane is the path this run finds program at, an agent's own, when the
// pane quoted in reason, a failed start's, shows a shell that has no such
// program; "" otherwise. Only what follows "; pane: " is read, where herdr's
// startFailure joins the pane's lines with "; " and closes them with ")".
// The shells say it as
//
//	sh: claude: command not found      (bash, and sh where it is bash)
//	sh: 1: claude: not found           (dash, the sh of Debian and Ubuntu)
//	zsh: command not found: claude     (zsh)
//
// and the name has to stand whole: claude-x is another program.
func unseenInPane(reason, program string) string {
	_, pane, _ := strings.Cut(reason, "; pane: ")
	name := regexp.QuoteMeta(program)
	said := regexp.MustCompile(`(?:^|[;:] )` + name + `: (?:command )?not found(?:[;)]|$)` +
		`|command not found: ` + name + `(?:[;)]|$)`)
	if !said.MatchString(pane) {
		return ""
	}
	path, err := lookPath(program)
	if err != nil {
		return ""
	}
	return path
}

// shellPATH is how to go on where the shell in the agent's pane does not find
// the program this run finds at path. That shell has a PATH of its own, from
// herdr's server and its own startup files, so a directory added there is
// found by the next pane. Which file it reads depends on the shell and the
// system (herdr's panes are login shells on macOS and not on Linux), so the
// files are named rather than "its profile". No other cure is named:
// restarting herdr's server would end every pane in it, the person's own too.
func shellPATH(path string) string {
	return fmt.Sprintf("the shell in the agent's pane does not find %s, which is here at %s: add %s to PATH "+
		"in that shell's startup file (~/.zshrc; for bash ~/.bashrc on Linux, its profile on macOS), "+
		"and the next start finds it", filepath.Base(path), path, filepath.Dir(path))
}

// olderPATH is how to go on where the daemon did not find program, which this
// PATH has: the daemon keeps the PATH it was started with, and yardr up leaves
// one that runs as it is. A login service's PATH is the one written into its
// file, so down and up would bring back the same.
func olderPATH(cfg *config.Config, yardr, program string) string {
	if serviceInstalled(cfg, svcDaemon) {
		return fmt.Sprintf("the daemon runs with an older PATH, without %s, the one its login service was installed with: "+
			"%s daemon install, run here, gives it this one", program, yardr)
	}
	return fmt.Sprintf("the daemon runs with an older PATH, without %s: %s down, then %s up", program, yardr, yardr)
}
