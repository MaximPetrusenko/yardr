summary: The approved bead is landed on the project's base, one bead at a time.

The approved bead is landed on the project's base from here, one at a time, by
the assembly script. It rebases `yard/<bead>` onto the base if the base moved,
runs the project's test command on exactly what will land, moves the base to
that commit and closes the bead as `merged`.

Outcomes:

- `done`: the commit is on the base, and the bead enters `merged`.
- `failed`: the test is red on what would land, or the branch no longer
  applies on the base. The note carries the end of the output or the
  conflicting files, and the bead goes back to `new`. The flow takes it back
  twice at most; past that it goes to `approve`, where a person reads the note.
