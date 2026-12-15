summary: The finished bead is reviewed against its goal; a change that needs more goes back to the builder.

The finished bead is reviewed here, on its branch `yard/<bead>`, against the
bead: its title, its body and the builder's note. The reviewer reads and runs
the change and does not change the branch.

Before the bead leaves, the project's test command, `./test`, has passed on the
branch as it now is, and one note on the bead says how the review ended and
ends with the test line: `test: ./test @ <commit>: pass`.

Outcomes:

- `done`: the change is right. The bead goes to `approve`, where a person
  decides.
- `changes`: something is missing or wrong. The note says what, concretely,
  and the bead goes back to `new`. The flow takes a bead back twice at most
  (`max 2 then approve`); past that it goes to `approve`, where a person reads
  the note.

A flag the change adds must be named in the project's README. A change that
adds one and leaves the README without it goes back.
