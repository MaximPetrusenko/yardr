# contrib/demo-line

A demo for yardr that runs on the yard it is shown on: a small project to work
in, a short flow to work it by, and four pieces of work to put through the flow,
each short enough to watch from the moment it starts to its landing. The design
is `docs/design/2026-12-15-yardr-ymgc-demo-line.md`: it says what the demo
shows, to whom, and how it runs. This directory holds the project, the pieces
of work, the flow, and the script that sets them up in a yard and puts them back.

| Path | What it is |
|---|---|
| `demo-line` | the script: `up`, `reset`, `send`, `go`, `stop` and `status` (below) |
| `pack.yaml`, `roles/`, `flows/`, `scripts/` | the line: the flow `demo`, its groups, the roles of the agents, a text for each stage, and the assembly's script, a copy of `contrib/assembly/merge-local` |
| `seed/` | the project, `tally`: a Go command that counts the words of its input, with its tests and a `test` script |
| `beads/` | the four pieces of work, one Markdown file each |
| `demoline_test.go` | the test of the project, the bead files and the line's files: the project passes its own test command, each bead file has the form below, and none of them names anything of the yard that runs the demo |
| `script_test.go` | the test of the script, in isolated yards |

## Running it

```sh
contrib/demo-line/demo-line up       # once: the repository, the depot, the line's groups and routes
contrib/demo-line/demo-line reset    # four beads in backlog, the repository at its start
contrib/demo-line/demo-line go       # let the agents work
contrib/demo-line/demo-line send     # move the four beads from backlog to new, which starts them
contrib/demo-line/demo-line stop     # pause the agents again
contrib/demo-line/demo-line status   # what stands
```

It runs as the yard's operator, against the yard in `YARDR_HOME` (else
`~/.yardr`), with the `yardr` of that yard on `PATH`, and it needs `git` and
`jq`. The agents of a run need Go, which the project's test command runs.
Besides the yard's own, nothing of the machine is read or changed: the script
works in `<home>/demo/repo` and in the depot called `demo`, and refuses to touch
a depot of that name that is anywhere else.

**`up`** makes the repository at `<home>/demo/repo` from `seed/`, with one
commit tagged `demo-start` and no remote, adds it as the depot `demo` (base
`main`, test command `./test`), applies the line, and adds what the import does
not. That is five groups and seven routes, all of them the demo's own:

- `demo-builders` and `demo-reviewers` run Claude Code on the cheapest model, at
  limit **0**.
- `demo-replay` is the group for runs that a stand-in plays instead of a model,
  at limit **0**. The label `replayed` routes a bead there; nothing here puts
  the label on a bead.
- `demo-assembly` lands what a person approves, with the project's test run
  once more on what lands.
- `demo-decisions` has the operator as its one member, so that the demo's cards
  wait for that person and for no one else.
- The routes: `new` and `review` to the builders and the reviewers, under the
  machine's condition below with `else wait`, so that a demo never starts on a
  loaded machine; the same stages for a bead labelled `replayed` to
  `demo-replay`; `backlog` and `approve` to `demo-decisions`; and `approved` to
  `demo-assembly`. `up` prints them, and stops if a stage of the flow has none.

Every agent group is left paused: a demo takes no slot and no quota from real
work until `go`. `up` can be run again, and puts back what it made: the
limits, the operator in `demo-decisions`, and each route's group and condition.
A route keeps its id through it.

**`reset`** puts the depot back to its start, whatever the last run left in it,
in four steps, and stops at the first that fails:

1. It refuses to run if the depot `demo` is anywhere but `<home>/demo/repo`.
2. It pauses the agent groups, so that no session starts, and closes each open
   bead of the depot with the reason `reset`. It never holds a bead, and it
   reads and writes no bead of another depot.
3. It waits, two minutes at most (`DEMO_LINE_WAIT`), for the agent and script
   sessions of the demo's beads to stop and for their worktrees to be cleaned
   up. The daemon stops an agent when it is idle, and removes the bead's
   worktree. If a session is still there when the time is up, the script prints
   its bead, session and group and how long it has run, and exits with status
   1. It has then removed no branch or worktree, moved no base and made no
   bead, so a reset a little later starts from the same place. A worktree of
   the repository that no bead of the demo made ends it the same way: it is
   not the script's to remove.
4. With no session left, it removes the worktrees of the demo's own beads that
   the daemon kept for changes in them that no one committed (the daemon makes
   one attempt, when the bead closes, and keeps the worktree for good), removes
   the `yard/*` branches of the repository, puts `main` back at `demo-start`,
   cleans what is left in the checkout, and makes the four beads in backlog.

**`send`** moves the open beads that are in backlog to `new`. A person does the
same from the cards, which shows a pick before any agent runs; `send` is for a
terminal. **`go`** sets `demo-builders` and `demo-reviewers` to limit 1.
**`stop`** sets every agent group of the demo back to 0, and an agent in the
middle of a turn finishes it. **`status`** says where the repository is against
`demo-start`, each group's limit, the open beads and the agents at work.

The statuses are 0 for done, 1 for a `reset` that found a session of the demo
still there or a worktree that belongs to no bead of the demo, and 2 for
anything else that stopped it (the words say what).

What the script reads from the environment:

| Variable | Meaning | Default |
|---|---|---|
| `DEMO_LINE_MODEL` | the model of the builders and the reviewers; empty leaves the agent's own default | `claude-haiku-5-5` |
| `DEMO_LINE_MACHINE` | the condition on the machine's windows that the real groups' routes carry; empty for none | `machine.load<80,machine.mem<90,machine.pressure<50` |
| `DEMO_LINE_WAIT` | seconds `reset` waits for the agent and script sessions to stop | `120`, the time the daemon lets an agent finish its turn after its bead is closed |

## What stays local and what is public

The toy repository stays local. It is made from `seed/`, on the machine that
runs the demo, with no remote, and nothing in it is pushed anywhere.

The demo's beads are another matter. Their titles, bodies and moves are public
on signalbox, yardr's public view of a yard. Whether it shows notes and a
reviewer's words depends on how it is run, so they are written as public too,
and so are the line's roles and stage files, which a viewer reads. A demo bead
and the line therefore name nothing of the yard that runs them: no person,
depot, bead or memory of that yard, and no customer. The test here holds
`beads/`, `seed/`, `pack.yaml`, `roles/` and `flows/` to that.

## The project

`seed/` is `tally` as the demo starts it. Its test command is `./test`: it
fails when `gofmt -l` lists a file or when `go test ./...` fails, and it needs
Go and nothing else (the project has no dependency, so it needs no network). It
takes a second or two once Go has built the standard library on the machine,
and longer on a machine whose build cache is empty, which compiles it first.
Where it finds no `go` or `gofmt` on `PATH` it exits 2 and says so: 2 is how a
test command says it could not run at all, and the landing holds the work for
it instead of sending it back as it does for the 1 of a failing test. An
isolated yard is one such place unless Go is installed in a system directory,
since its `PATH` is only its own `bin` and the system's. To run it by hand in a
copy:

```sh
dir=$(mktemp -d)
cp -R contrib/demo-line/seed/. "$dir"
"$dir"/test
```

The project is laid out in steps that each have a place: `main.go` reads the
arguments and prints, `input.go` says where the input comes from, and
`count.go` says what is counted. Its README is divided along the same lines.
The four beads are each about one step, so that their changes touch different
files or lines and can land in any order without a rebase conflict.

`./test` does not read the project's README. A rule that a new flag is named
there is for whoever reviews, not for the test command (see bead 3).

## The beads

A file holds one bead: its title on the first line, a blank line, then its body
in Markdown. That is the form `yardr bead create - -b -` reads from standard
input. Each says what to change and how to see it work, in a few lines that a
small model finishes in two or three minutes:

1. `1-lines.md`: count lines with `-l`. Its body asks for the flag to be named
   in the README.
2. `2-files.md`: read the files named as arguments, not only standard input.
3. `3-top.md`: print the N most common words with `--top N`. Its body does not
   ask for the flag to be named in the README. A reviewer whose rule is that a
   new flag is named there sends the first attempt back for it, and the
   reviewer's role here has that rule.
4. `4-no-input.md`: say `no input` and exit with status 1 on an empty input.

## The tests

`go test ./contrib/demo-line` runs the tests of the files and of the script. The
script's tests make an isolated yard each (`contrib/isolated-yard`), build
`yardr` from the tree into it and run the script there, never in the yard of
whoever runs them. They check that `up` makes the depot, the groups and the
routes with every agent group at limit 0 and runs again to the same result;
that two resets in a row leave four open beads and the repository at
`demo-start`; that a reset reads and writes nothing of another depot, one whose
bead ids begin as the demo's do included; that `yardr bead show` names the
demo's own route for a bead in `new`; and that a reset which finds an agent
still there names it and changes nothing, and removes a worktree that the
daemon kept.

The last needs a daemon and an agent, which a bare yard has not, so a yard with
herdr runs `TestResetWaitsForAgentsInTheirTurn`: the stand-in agent is kept in
its turn (the file `busy` of the yard) for two beads, and the reset names both
sessions and leaves the branches, the worktrees and the base as they were; when
the agents are idle it goes through. The test skips unless the quiet run's mark
is set (`docs/testing.md`, R6). It also checks that a later reset names a
still-active script session from a closed bead with no worktree. By hand, where
herdr is installed:

```sh
YARDR_QUIET_RUN=1 go test -run TestResetWaitsForAgentsInTheirTurn ./contrib/demo-line
```
