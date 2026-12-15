#!/bin/sh
# Bead 1, reviewed: right, and the README names the flag.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

review approve <<'NOTE'
Looks right: `-l` counts lines as `wc -l` does, and the README names it.

I read the change and ran the tests. Without the flag nothing changes, and the
change has tests.
NOTE
