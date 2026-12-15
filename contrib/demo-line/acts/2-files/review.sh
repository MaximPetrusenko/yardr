#!/bin/sh
# Bead 2, reviewed: right, and it adds no flag, so the README rule has nothing
# to say.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

review approve <<'NOTE'
Looks right: several files count as one total, and standard input still works.

I read the change and ran the tests. The last word of a file does not run into
the first of the next, and a file that cannot be opened is an error with
status 1. The change has tests. It adds no flag, so there is nothing to add to
the README beyond its usage.
NOTE
