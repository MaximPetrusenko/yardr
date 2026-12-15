A builder implements the bead here, on branch `yard/<bead>` in the bead's own
worktree.

Before the bead leaves as `done`:

- the work is committed on the branch, and the project's test command, `./test`,
  passes on the last commit, run in the worktree (the brief prints it as
  `test:`);
- one note on the bead says what changed and ends with the test line:
  `test: ./test @ <commit>: pass`.

Outcomes:

- `done`: both hold. The bead goes to review.
- `question`: you are stuck, or the bead itself is unclear. The question goes
  in the outcome's `--note -`, and the bead goes to a person in `approve`.

A bead that comes back from review carries the reviewer's note: it says what
was missing. Fix that on the same branch and report `done` again.
