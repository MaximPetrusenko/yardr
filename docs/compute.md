# Sharing build capacity with yardr compute

Run a heavy command through `yardr compute` to share the machine with
other builds. Put the command and all its arguments after `--`.

```sh
yardr compute -- go build ./...
yardr compute --weight 2 --class review -- go test -race ./...
yardr compute list
yardr compute list --json
```

Each command asks for one ticket by default. Use `--weight 2` for a job
that needs twice the room. Any positive whole weight works. If the
weight exceeds the count in effect, the command takes that count and
runs alone.

The queue serves priority 0 beads first. Among those beads, and again
among all others, `landing` goes before `review`, then `build`. Ties go
to the first to ask. A lighter job waits behind a heavier one even if
the lighter job would fit. New landings can keep a build waiting.
Running commands keep their tickets until they finish.

Inside a session, `yardr compute` asks the running server for the
[group's class](groups.md#compute-tickets) and the bead's priority.
Without a session or an answering server, it asks as `build` with
ordinary priority. It never starts a server. Use `--class` to choose
the class for one command. The bead's urgency still applies.

While you wait, stderr shows your place, the count in effect and who
holds tickets, immediately and once a minute. Use `yardr status` for
the counts across your yards, even with the server stopped, or
`yardr compute list` to see everyone in order. The minutes beside a holder start at the
grant. Those beside a waiter start when it asked. The JSON answer has
`held` and `waiting` arrays and gives `at`, `asked` and `granted` in
nanoseconds since the Unix epoch.

Time in line is taken off a session's age. For example, a session that
spent three of its first five hours waiting for tickets is two hours old
for [session limits](configuration.md#session-limits-and-outages).
Overlapping waits count once. Each wait ends when the command gets its
ticket or gives up its place. Time running the command counts toward age.

## Choosing the count

```sh
yardr compute tickets
yardr compute tickets 4
yardr compute tickets auto
yardr compute tickets off
```

With no argument, `tickets` shows the count, where it came from and how
many tickets are in effect. Set a positive whole number or use `auto`
to return to the default of one ticket per three CPU cores, rounded down
with a minimum of one.

For both counts, each full 100 points of machine load above 100 costs
one ticket. A count of three falls to two at 200% and one at 300%.
Memory pressure of 50% or more brings the count to one. The count never
falls below one. The queue shares a machine reading for ten seconds.
If the reading fails, the configured or automatic count applies.

Use `off` to run without waiting. Callers already in line run on their
next check, normally within a second. Set a number or use `auto` to turn
the queue back on. If the home directory is unusable, the command runs
without a ticket and says so.

## In depots, roles and script stages

For a depot with no gate of its own, wrap its test command once in the depot
setting ([configuration.md](configuration.md#tests)):

```sh
yardr depot test <depot> 'yardr compute -- <command>'
```

`yardr prime --bead` prints that command as `test:`, so a builder or
reviewer who runs it as printed runs it under a ticket. A depot whose gate
script takes its own ticket keeps the script path bare so it is not wrapped
again. The landing scripts take a ticket for the command themselves, wrapped
or not ([below](#which-runs-take-a-ticket)).

The starter builder and reviewer roles require running any other build,
baseline or burn that runs longer than a few seconds as
`yardr compute -- <command>`, with group build caps kept as the backstop for
commands run outside the queue.

A script stage (`exec` group) wraps a heavy build or test step of its own the
same way, passing `--class` where the script knows its class (`landing`,
`review` or `build`):

```sh
yardr compute --class landing -- make test
```

## Which runs take a ticket

Who starts a run decides whether it takes a ticket, and only the first two
of these three are enforced.

- **A script the yard runs.** `merge-local`, `integrate-train` and `pr-ci`
  start the depot's test command through `yardr compute` themselves,
  whatever the command does. A command that takes no ticket of its own is
  counted all the same, and one that calls `yardr compute` shares the
  script's ticket ([below](#what-the-command-inherits)). `merge-local` asks
  for weight 2 in class `landing` for a landing, and for weight 1 in its
  group's class for the tests of a wagon, a train's child that lands on the
  train's branch. `integrate-train` asks for weight 2 in class `landing`
  for a train. `pr-ci` asks for weight 1 in class `landing`. The wait does
  not count against `YARDR_TEST_TIMEOUT`.
- **A gate that calls `yardr compute`.** A depot's gate that asks for its own
  ticket takes one whenever it runs, whoever runs it: a builder, a reviewer,
  or one of the scripts above, whose ticket it then shares.
- **What an agent runs in its own session**, such as a bare `cargo test`, a
  build, or the gate of a depot whose gate takes no ticket. The yard cannot
  make that run take a ticket. The depot's text and the role ask the session
  to run it under `yardr compute`. The starter's builder and reviewer roles,
  described above, have the words, and a depot's own text copies them. That
  is asked, not enforced, so the count does not cap what sessions run unless
  they do as they are asked.

A group's `limit` keeps only that group's runs apart: a script group with a
limit of 1 runs one session at a time, whichever depots they are for. Script
groups of their own (a `<depot>-pr-ci` for each depot, say) run side by side,
up to the count in effect.

## What the command inherits

The child gets your working directory, terminal and environment.
`YARDR_COMPUTE_HELD` names the live ticket. A nested `yardr compute`
shares it even if it asks for more weight, so put the largest weight
on the outer command. A gate run by `merge-local`, `integrate-train` or
`pr-ci` therefore runs on the weight the script asked for.

The exit status is the child's, or 128 plus the signal number if a
signal ended it. TERM, INT and HUP cancel a wait or go to the running
command's process group. Killing the wrapper with SIGKILL frees the
ticket but can leave the child running.

## What the queue keeps

Every yard using the same `HOME` shares `~/.yardr/compute/`, even with
different `YARDR_HOME` or `--home` values. No yard server is needed.
Only commands run through the queue take tickets.

The queue and its seven-day log show the first few words of each
command. Use `--why 'test suite'` before `--` to show a label instead,
especially if arguments contain secrets. The log also records the bead,
session, weight, class and times, and who changed the count. The next
scan records a caller that died. When reading the log, count each ticket
id once, since a caller can die after writing its line and before
removing its file.
