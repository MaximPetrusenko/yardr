#!/bin/sh
# Bead 3 as a builder does it the first time: the --top flag and its tests.
# The bead does not ask for the flag to be named in the README, and the
# builder does not think of it, so the review sends the change back.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

build "$(dirname "$0")/new.patch" "Print the most common words with --top" <<'NOTE'
Added `--top N`, which prints the most common words instead of the count.

It prints one word to a line: how many times the word occurs, a space and the
word. The most common word comes first, equally common words come in
alphabetical order, and words are compared as they are written. Without the
flag nothing changes. `top_test.go` tests the order, the cut at N and the flag.
NOTE
