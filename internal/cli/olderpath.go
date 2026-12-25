package cli

import (
	"fmt"
	"regexp"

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
