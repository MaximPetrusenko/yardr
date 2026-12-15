#!/bin/sh
# Bead 1 as a builder does it: the -l flag, a test, and the flag named in the
# README, which the bead asks for. The first line of the note is what a card
# that shows the bead shows of it.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

build "$(dirname "$0")/new.patch" "Count lines with -l" <<'NOTE'
Added `-l`, which counts lines instead of words.

It counts the newlines, as `wc -l` does, so a last line with no newline at its
end is not counted. Without the flag nothing changes. The README names the
flag, and `lines_test.go` tests the count and the flag.
NOTE
