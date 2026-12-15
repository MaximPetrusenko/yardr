#!/bin/sh
# Bead 3, reviewed the first time: the change is right, but a flag it adds
# is not in the README, which the reviewer's role asks for, so it goes back.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

review changes <<'NOTE'
Not finished: `--top` is not in the README.

I read the change and ran the tests. `--top` prints the right words in the
right order, and it has tests. But the README lists what tally takes, and
`--top` is not in it. Name the flag there, in the section on what tally
prints, and say what it prints.
NOTE
