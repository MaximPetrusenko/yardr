#!/bin/sh
# lib.sh: what every act of a replayed run does in the same way. An act is the
# script of one stage of one bead. It plays the builder or the reviewer of
# that stage: it does the stage's work, says in a note what it did, and
# reports how the stage ended, as the stage's role asks (roles/builder.md,
# roles/reviewer.md). The work is real: the change is applied to the bead's
# own branch and committed, and the project's tests run, so what a person
# opens afterwards is a branch like any other. `act` runs one act, and each
# act sources this file.
#
# It reads what the yard gives a session: YARDR_BEAD, YARDR_BIN and YARDR_BASE,
# and the directory it runs in, the bead's worktree. DEMO_LINE_PACE is the
# seconds between two steps, which keeps a bead at work for about a minute, so
# that a viewer sees it move; 0 for none.
#
# Everything an act writes on the bead is public where the demo is shown, so
# its words name nothing of the yard and no model. An act that cannot finish
# its stage ends with a status above 0, and `act` then notes it and holds the
# bead: a replay never stops in the middle of a stage with the session still
# running.

# `bead done` is the command that reports a stage's outcome, and shellcheck
# reads its last word as the end of a loop.
# shellcheck disable=SC1010
set -eu

y=${YARDR_BIN:-yardr}
bead=${YARDR_BEAD:?}
pace=${DEMO_LINE_PACE:-8}
log=$(mktemp)
trap 'rm -f "$log"' 0

# pause waits between two steps.
pause() {
  [ "$pace" -gt 0 ] || return 0
  sleep "$pace"
}

# commit commits what is staged, as an author of the demo's own and not the
# person's whose machine this runs on (the variables, which a configuration
# of the machine does not outrank), and unsigned, since no key is at hand.
commit() {
  GIT_AUTHOR_NAME=demo GIT_AUTHOR_EMAIL=demo@example.invalid \
    GIT_COMMITTER_NAME=demo GIT_COMMITTER_EMAIL=demo@example.invalid \
    git -c commit.gpgsign=false commit -q -m "$1"
}

# tests_pass runs the project's test command and returns its status, leaving
# the first line it printed in $first for a note that has to say why it failed.
tests_pass() {
  status=0
  sh ./test >"$log" 2>&1 || status=$?
  first=$(sed -n '1p' "$log" | cut -c1-200)
  return "$status"
}

# with_test_line is what is on standard input followed by the line the roles
# ask every note to end with, naming the commit the branch is at.
with_test_line() {
  cat
  printf '\ntest: ./test @ %s: pass\n' "$(git rev-parse --short HEAD)"
}

# build is a builder's round: the change, the tests, a commit, a note and the
# report. $1 is the patch and $2 the commit's subject; what the builder says of
# the change comes on standard input. A change whose tests fail is a builder
# who is stuck, which the stage's question outcome takes to a person.
build() {
  patch=$1 subject=$2
  words=$(cat)
  pause
  git apply --3way "$patch"
  pause
  if ! tests_pass; then
    "$y" bead done "$bead" --outcome question --note - <<EOF
I could not finish this: the project's test command, ./test, did not pass after the change (${first:-no output}).
EOF
    exit 0
  fi
  pause
  commit "$subject"
  pause
  printf '%s\n' "$words" | with_test_line | "$y" bead note "$bead" -
  pause
  "$y" bead done "$bead"
}

# review is a reviewer's round: the change read, the tests run, and the report.
# $1 is how the review ended, approve or changes; what the reviewer found comes
# on standard input. A review that sends the change back puts its words in the
# move's note, which is the one the builder reads on the next round, and one
# that does not leaves them in a note. The reviewer changes nothing on the
# branch.
review() {
  outcome=$1
  words=$(cat)
  pause
  if ! tests_pass; then
    echo "review: ./test did not pass: ${first:-no output}" >&2
    return 1
  fi
  pause
  if [ "$outcome" = changes ]; then
    printf '%s\n' "$words" | with_test_line | "$y" bead done "$bead" --outcome changes --note -
    return 0
  fi
  printf '%s\n' "$words" | with_test_line | "$y" bead note "$bead" -
  pause
  "$y" bead done "$bead"
}
