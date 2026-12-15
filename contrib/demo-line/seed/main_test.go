package main

import (
	"bytes"
	"strings"
	"testing"
)

// tally runs the command on stdin with the arguments, and returns what it
// printed on standard output and on standard error, and its exit status.
func tally(t *testing.T, stdin string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = run(args, strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), status
}

func TestRunCountsStandardInput(t *testing.T) {
	stdout, stderr, status := tally(t, "one two three\n")
	if stdout != "3\n" || stderr != "" || status != 0 {
		t.Errorf("got stdout %q, stderr %q, status %d; want \"3\\n\", \"\", 0", stdout, stderr, status)
	}
}

func TestRunPrintsZeroForInputWithNoWords(t *testing.T) {
	stdout, stderr, status := tally(t, "\n")
	if stdout != "0\n" || stderr != "" || status != 0 {
		t.Errorf("got stdout %q, stderr %q, status %d; want \"0\\n\", \"\", 0", stdout, stderr, status)
	}
}

func TestRunRejectsAnUnknownFlag(t *testing.T) {
	stdout, stderr, status := tally(t, "one two\n", "-nope")
	if stdout != "" || !strings.Contains(stderr, "flag provided but not defined: -nope") || status != 2 {
		t.Errorf("got stdout %q, stderr %q, status %d; want nothing counted, the flag named, 2", stdout, stderr, status)
	}
}

func TestRunHelpExitsZero(t *testing.T) {
	stdout, stderr, status := tally(t, "", "-h")
	if stdout != "" || !strings.Contains(stderr, "Usage of tally") || status != 0 {
		t.Errorf("got stdout %q, stderr %q, status %d; want the usage on standard error, 0", stdout, stderr, status)
	}
}
