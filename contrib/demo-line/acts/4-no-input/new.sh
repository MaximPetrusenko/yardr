#!/bin/sh
# Bead 4 as a builder does it: no input is an error, and a test.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

build "$(dirname "$0")/new.patch" "Say no input and exit with status 1 when there is none" <<'NOTE'
tally now says `no input` and exits with status 1 when there is none.

It prints `tally: no input` on standard error, prints no count and ends with
status 1 when there is nothing to read at all. Input that holds only white
space, such as a single newline, is still input and still counts 0.
`noinput_test.go` tests both, and the README's exit status section says so.
NOTE
