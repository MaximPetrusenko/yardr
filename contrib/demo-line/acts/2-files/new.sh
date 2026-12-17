#!/bin/sh
# Bead 2 as a builder does it: the files named as arguments, and a test.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

build "$(dirname "$0")/new.patch" "Read the files named on the command line" <<'NOTE'
tally now reads the files named on the command line.

It counts their words as one total, and puts one space between two files when
the first does not end in white space so that the last word of one never runs
into the first word of the next without adding a line. With no file named it
still reads standard input. A file that cannot be opened is reported on
standard error and ends tally with status 1. `files_test.go` tests all three,
and the README's usage says what tally reads.
NOTE
