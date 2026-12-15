package main

import (
	"errors"
	"io"
)

// input returns everything tally has to count. It reads standard input; a
// file named as an argument is refused rather than ignored, so that a
// command line that names one does not sit waiting for a terminal.
func input(args []string, stdin io.Reader) ([]byte, error) {
	if len(args) > 0 {
		return nil, errors.New("reading files is not supported")
	}
	return io.ReadAll(stdin)
}
