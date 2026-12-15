summary: A person decides here whether a reviewed bead lands.

A bead waits here for a person: it was built, reviewed and tested, and landing
it is the person's call. No agent works this stage. Read the bead and its
notes; the change is on branch `yard/<bead>` when you want to look at it.

Answer with the card, or move the bead by hand
(`yardr bead done <id> --outcome <outcome>`, with a note):

- `done`: land it. The bead goes to `approved`, where the project's test runs
  once more on what lands and the change is merged onto the base.
- `changes`: it needs the builder. The note says what is wrong and the bead
  goes back to `new`.

## Ask
kind: choice
question: Should this bead land?
context:
- The bead was built, reviewed and tested; landing it is the person's call.
- The change is on the branch named above when you want to look at it.
options:
done: The bead goes to approved, where the test runs once more on what lands and the change is merged onto the base.
changes: The bead goes back to new with your words as the note.
