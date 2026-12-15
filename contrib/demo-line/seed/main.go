// Command tally counts the words of its input.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run is main with its streams passed in, so that a test can drive it. It
// returns the exit status: 0 when it counted, 1 when it could not read its
// input and 2 when its arguments are wrong.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tally", flag.ContinueOnError)
	fs.SetOutput(stderr)

	// Parse has already told the user what is wrong with the arguments, so
	// all that is left to decide here is the status.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	text, err := input(fs.Args(), stdin)
	if err != nil {
		fmt.Fprintln(stderr, "tally:", err)
		return 1
	}

	n := countWords(text)

	fmt.Fprintln(stdout, n)
	return 0
}
