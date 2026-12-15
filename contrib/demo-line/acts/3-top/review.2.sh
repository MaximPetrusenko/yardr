#!/bin/sh
# Bead 3, reviewed the second time: the README names the flag now.
# shellcheck source=/dev/null
. "$(dirname "$0")/../lib.sh"

review approve <<'NOTE'
Looks right: the README names `--top` now.

I read the change again and ran the tests. The README says what `--top`
prints, which was all the last review found missing. Nothing else has changed
since then.
NOTE
