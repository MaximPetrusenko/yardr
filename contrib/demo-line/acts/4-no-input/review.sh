#!/bin/sh
# Bead 4, reviewed: right, and it adds no flag.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

review approve <<'NOTE'
Looks right: an empty input is an error, and a single newline still counts 0.

I read the change and ran the tests. An empty input ends with status 1 and
prints nothing on standard output. The change has tests. It adds no flag, so
the README needs only its exit status section, which it has.
NOTE
