#!/bin/sh
# Bead 3 as a builder does it the second time, after the review: the README.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

build "$(dirname "$0")/new.2.patch" "Name --top in the README" <<'NOTE'
Named `--top` in the README, as the review asked.

It is in the section on what tally prints, with what it prints and in what
order, and it says that without the flag tally still prints the count. Nothing
else has changed since the last round.
NOTE
