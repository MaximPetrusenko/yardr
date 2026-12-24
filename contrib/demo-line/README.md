# contrib/demo-line

A demo for yardr that runs on the yard it is shown on: a small project to work
in, a short flow to work it by, and four pieces of work to put through the flow,
each short enough to watch from the moment it starts to its landing. The design
is `docs/design/2026-12-15-yardr-ymgc-demo-line.md`: it says what the demo
shows, to whom, and how it runs. This directory holds the project, the pieces
of work, the flow, and the script that sets them up in a yard and puts them back,
and it says how the demo is shown to a room (The room and Showing it, below).

| Path | What it is |
|---|---|
| `demo-line` | the script: `up`, `reset`, `send`, `go`, `stop` and `status` (below) |
| `isolation-check` | checks that the demo's Signalbox discloses nothing of another depot or the rest of the yard, in an isolated yard against a signalbox checkout (The room, below) |
| `pack.yaml`, `roles/`, `flows/` | the line: the flow `demo`, its groups, the roles of the agents, and a text for each stage. The assembly's script is `contrib/assembly/merge-local`, which `up` copies to `scripts/`, where git ignores it |
| `seed/` | the project, `tally`: a Go command that counts the words of its input, with its tests and a `test` script |
| `beads/` | the four pieces of work, one Markdown file each |
| `acts/` | what a replayed run plays in place of a builder and a reviewer (The replay, below): the dispatcher `act`, what its scripts share, and for each bead the patches and the scripts of its stages |
| `demoline_test.go` | the test of the project, the bead files and the line's files: the project passes its own test command, each bead file has the form below, and none of them names anything of the yard that runs the demo |
| `acts_test.go` | the test of the acts, with no yard: each is played, and the four beads land in every order |
| `script_test.go`, `replay_test.go` | the test of the script, in isolated yards |
| `replayrun_test.go` | the test of a whole replay, in a yard with herdr and a daemon |
| `herdrstub_test.go` | what the script's tests give a yard that has no herdr server: a stand-in for the herdr program, and the way to Go |

## Running it

```sh
contrib/demo-line/demo-line up       # once: the repository, the depot, the line's groups and routes
contrib/demo-line/demo-line reset    # four beads in backlog, the repository at its start
contrib/demo-line/demo-line reset --replayed   # the same, for the stand-in to play (The replay, below)
contrib/demo-line/demo-line go       # let the agents work
contrib/demo-line/demo-line send     # move the four beads from backlog to new, which starts them
contrib/demo-line/demo-line stop     # pause the agents again
contrib/demo-line/demo-line status   # what stands
```

It runs as the yard's operator, against the yard in `YARDR_HOME` (else
`~/.yardr`), with the `yardr` of that yard on `PATH`, and it needs `git` and
`jq`. `up` needs Go and herdr as well: Go builds the stand-in agent, and the
project's test command runs it, and herdr is where `up` proves that a replay can
be played. Besides the yard's own, nothing of the machine is read or changed:
the script works in `<home>/demo`, which holds the repository and what a
replay is played with, and in the depot called `demo`, and refuses to touch a
depot of that name that is anywhere else.

**`up`** makes the repository at `<home>/demo/repo` from `seed/`, with one
commit tagged `demo-start` and no remote, adds it as the depot `demo` (base
`main`, test command `./test`), applies the line, and adds what the import does
not. That is five groups and seven routes, all of them the demo's own:

- `demo-builders` and `demo-reviewers` run Claude Code on the cheapest model, at
  limit **0**.
- `demo-replay` is the group for runs that a stand-in plays instead of a model,
  at limit **0**. The label `replayed` routes a bead there, and `reset
  --replayed` puts it on each.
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
A route keeps its id through it. What `up` does besides, to set up a replay, is
under The replay below.

The repository is made once and kept, and `reset` puts it back to `demo-start`,
which is whatever that was when the repository was made. Where `seed/` has
changed since (a file changed, one added, one taken away), `up` and `status`
say so, in one line with the first path that differs: `demo: <home>/demo/repo
was made from an older seed (<path>); remove it and run demo-line up again`.
Neither changes the repository, since removing a person's repository is
theirs to do. What a binary built in `seed/` adds is left out of the
comparison, as it is of the repository.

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

**`reset --replayed`** is the same, and each of the four beads is made for the
stand-in to play: it carries the label `replayed`, which routes it to
`demo-replay`, and its title starts with `Replayed · `, so that every surface
that shows the bead says it is a replay. It refuses, and changes nothing, where
`up` has not set up a replay. Either `reset` writes `<home>/demo/acts.map`, a
line for each bead it made, its id and the name of the directory of `acts/`
that is its own.

**`send`** moves the open beads that are in backlog to `new`. A person does the
same from the cards, which shows a pick before any agent runs; `send` is for a
terminal. **`go`** lets the groups work that the open beads are for:
`demo-replay` at limit 2 where a bead is replayed, `demo-builders` and
`demo-reviewers` at limit 1 where one is not, or where none is open yet.
**`stop`** sets every agent group of the demo back to 0, and an agent in the
middle of a turn finishes it. **`status`** says where the repository is against
`demo-start`, each group's limit, whether a replay is set up, the address of the
demo's Signalbox where one is recorded (The room, below), the open beads and the
agents at work.

The statuses are 0 for done, 1 for a `reset` that found a session of the demo
still there or a worktree that belongs to no bead of the demo, and 2 for
anything else that stopped it (the words say what).

What the script reads from the environment:

| Variable | Meaning | Default |
|---|---|---|
| `DEMO_LINE_MODEL` | the model of the builders and the reviewers; empty leaves the agent's own default | `claude-haiku-5-5` |
| `DEMO_LINE_MACHINE` | the condition on the machine's windows that the real groups' routes carry; empty for none | `machine.load<80,machine.mem<90,machine.pressure<50` |
| `DEMO_LINE_WAIT` | seconds `reset` waits for the agent and script sessions to stop | `120`, the time the daemon lets an agent finish its turn after its bead is closed |
| `DEMO_LINE_PACE` | seconds an act of a replay waits between its steps; `up` writes it into the replay's environment | `6`, which keeps a bead at work for about a minute |
| `DEMO_LINE_SIGNALBOX_ADDRESS` | the address `status` prints for the demo's Signalbox, in place of the first line of `<home>/demo/signalbox.address` (The room, below) | unset |

## The room

The room is shown a Signalbox of the demo's own: a second server of the
signalbox checkout that serves the `demo` depot and nothing else of the yard.
The public page and Footplate cannot be put on a shared screen as they are. The
public page lists the yard's other depots and sends its whole set of groups,
crew, counts and quota, and Footplate reads every bead of every depot, whoever
it is paired as.

**Setting it up.** These are the operator's steps, taken once on the machine
that runs the yard. They need the signalbox checkout built (`npm run build`
writes `dist/`, the page it serves), `node`, and the yard's web view running.

1. Start the server on a free port, to see what it sends:

   ```sh
   YARDR_WEB=<the web view> node /path/to/signalbox/scripts/serve.mjs \
     --host 127.0.0.1 --port 0 \
     --depot demo --hide notes --only depots \
     --layout <home>/demo/signalbox-layout.json
   ```

   It prints its address, `signalbox: the yard, live, at http://127.0.0.1:<port>/`.
   `<the web view>` is the address `yardr status` prints on its `web view` line
   (`http://127.0.0.1:8791` unless the yard moved it), or, where the yard has JWT
   mode on, the local-read address at the end of that line. `--depot demo`
   serves that depot alone. `--only depots` keeps back all that no served depot
   names: the yard's other groups, its default routes, crew and peers, the
   quota, the counts of the rest of the yard, and its sequence numbers, which the
   server replaces with its own. `--hide notes` sends a note's author and time
   and not its words. `--layout` is the file the page's slots are kept in. Give
   this server a file of its own, in the demo's home, so that it never writes
   over the public page's.

2. Read what it sends while a run is going (Showing it, below). Both of these
   print 0 for the name of any depot but `demo`, and for a group, bead or crew
   member that is not the demo's:

   ```sh
   curl -s http://127.0.0.1:<port>/api/snapshot | grep -c '<another depot>'
   curl -s -N --max-time 30 'http://127.0.0.1:<port>/api/feed?after=0' | grep -c '<another depot>'
   ```

   The snapshot holds `demo` as its one depot, the demo's five groups, no crew,
   no peers and no `quota`, and the feed's ids run one after another, whatever
   else the yard did between two moves of the demo. The same server without
   `--only depots` names the yard's other groups, its crew and its own sequence
   numbers.

3. Keep it running with a launch agent of its own, beside the public server's.
   Copy the public server's (`contrib/dev.yardr.signalbox-serve.plist` in the
   signalbox checkout) to `~/Library/LaunchAgents/` under another name, and
   change three things in the copy:

   - its `Label`, to one of its own;
   - `ProgramArguments`, to one array item for each word of the command above,
     with the demo's port (8794, say) in place of `--port 0`. A launch agent
     runs no shell. It does not expand `~` or `$HOME`, so the layout file's
     whole path goes in, and `YARDR_WEB=...` in front of the command would be
     read as the program's name;
   - the two log paths, to a file of its own.

   Leave `EnvironmentVariables` as the public agent has it. `YARDR_WEB` goes
   there, which is where a launch agent reads it.

   Load it with `launchctl bootstrap gui/$(id -u) <the copy>`. launchd reads
   the file when it loads the job, so after an edit unload the job and load it
   again: `launchctl bootout gui/$(id -u)/<label>`, then `bootstrap`, which
   sometimes answers error 5 just after a `bootout`. Run it again. Whatever
   updates the signalbox checkout restarts the public job alone, so restart this
   one when the checkout moves (`launchctl kickstart -k gui/$(id -u)/<label>`),
   to keep its code and its page one build. Nothing here touches the public
   server's agent. On Linux, a systemd user service with the same command and
   environment does the same.

4. Give it a hostname, in the tunnel the public server is behind or in any
   proxy with TLS. The server stays on loopback, and the tunnel maps the
   hostname to it (signalbox's INSTALL.md, "The public", shows a Cloudflare
   tunnel):

   ```yaml
   ingress:
     - hostname: demo.example.net
       service: http://127.0.0.1:8794
     - service: http_status:404
   ```

5. Write the address down, so that `status` prints it:

   ```sh
   printf '%s\n' https://demo.example.net > <home>/demo/signalbox.address
   contrib/demo-line/demo-line status      # prints "demo: signalbox https://demo.example.net"
   ```

   The first line of that file is the address. `DEMO_LINE_SIGNALBOX_ADDRESS`
   names another for one invocation and wins over the file. For a trial on a
   free port the address is `http://127.0.0.1:<port>`.

6. To show the demo on the public page too, add `demo` to the `--depot` list in
   the public server's launch agent and reload it as in step 3. Without this
   the public page does not change.

**What each surface shows.**

| Surface | Who sees it | What of the demo | What of the rest of the yard |
|---|---|---|---|
| the demo's Signalbox, `--depot demo --hide notes --only depots` | the room, and anyone with its address | the `demo` depot, its flow and routes; its five groups (name, kind, limit and members, which for `demo-decisions` is the operator's name); each bead's title, stage, labels, group and body; each note's author and time; the moves as events, and a landing as `merged`; the counts of the demo's beads | nothing: no other depot, group, crew member, peer, default route, count, quota or kept slot, no mail, journal, memory or ask, and no sequence number that counts the yard's other events |
| the public page | anyone | the same, if the operator adds `demo` to its depot list (step 6) | what it shows today: the depots on its list, and the whole yard's groups, crew and counts |
| Footplate | the operator, on a personal device | the demo's cards in Decide, where the pick is made | everything that device reads, which is every depot's beads and notes; it is never the window shown |
| the web view | nobody, in the demo | none | it reads the whole yard, so it is not shown |

**Footplate stays off the shared screen.** A footplate reads every bead and note
of every depot, whoever it is paired as. Only its Decide place is narrowed, by
the groups a person belongs to. A footplate paired as a user of its own would
show the demo's cards in Decide and still open every other place, each with the
whole yard in it. Limiting a user to some depots would fix that, and it is a
change to yardr that the demo does not make. The operator makes the picks on a
personal device, where the demo's cards wait in Decide because `demo-decisions`
lists the operator alone, or in a terminal (Showing it, below). The room sees
each pick as the bead's move on the demo's Signalbox.

**Checking the isolation.** Run `isolation-check` after any change to the demo
room's flags, `demo-line`, yardr's web-view JSON or stream, or Signalbox's
filters:

```sh
contrib/demo-line/isolation-check /path/to/signalbox
```

It needs `node`, `herdr` and a built signalbox checkout (`npm run build`), so
it is not part of yardr's test gate. In an isolated yard, it sets up the demo
line (`up` and `reset --replayed`, without starting any agents) beside a second
depot with its own group, routes, beads and note, starts both the demo's
Signalbox and an unfiltered control against the yard, and checks `/api/snapshot`,
`/api/feed?after=0`, `/api/status` and `/api/bead/<id>` for leaks before
stopping the servers and removing the yard. It prints one line per check and
exits 0 only when the demo leaks nothing and the control sees every marker.

## Showing it

A run is replayed or real, as `reset` makes it. With `--replayed` the stand-in
agent plays each stage: it costs nothing, takes about the same minutes every
time and cannot stall. Without it a cheap model builds and reviews, which can be
slow and can fail. A replay needs a pane whose shell keeps the `PATH` it is
given, and `up` proves that in a pane (The replay, Where it can be played).
Where it does not (the login shell of a Mac does not keep it), the yard's own
runs are real ones, and a replay is played from an isolated yard (below).

**In front of people.** Open the demo's Signalbox on the shared screen (its
address is on a line of `demo-line status`), then:

```sh
contrib/demo-line/demo-line reset --replayed   # four beads in backlog, each titled "Replayed · ..."
contrib/demo-line/demo-line go                 # lets the replay's group work
contrib/demo-line/demo-line send               # the first pick: each bead leaves backlog for new, and starts
yardr bead done <id>                           # the second pick, for each bead once it parks in approve
contrib/demo-line/demo-line stop               # when the last has landed
```

A bead takes a few minutes to reach `approve`. In a replay the third goes back
to `new` once on the way, and in a real run it usually does. The room sees each
pick as a move, backlog to `new` and `approve` to `approved`, and each landing
as the bead closing `merged`. For a real run leave out `--replayed`; the rest is
the same. The picks are a person's, on a device or in a terminal as above. In
Decide the first is a bead's card in backlog and the second its card in
`approve`, where `done` lands it and `changes` sends it back to `new`.

**Unattended.** `demo-line reset --replayed && demo-line go`, run from a timer,
leaves the demo ready for anyone who opens its address, and starts nothing. The
four beads wait in backlog until someone runs `demo-line send`, and after that
each parks in `approve` until a person picks. Nothing approves for the person: a
run left alone waits in backlog, and once sent on it waits in `approve`, each
time for a person. `demo-line stop` pauses the agents again.

**A replay from an isolated yard.** `D` is the directory that `isolated-yard up`
prints, and every command of the yard goes through its wrapper (the isolated
yard's README says why). The wrapper's `PATH` has no Go, so the demo's own
commands are given one:

```sh
contrib/isolated-yard/isolated-yard up        # builds the yard, prints D
D/e env YARDR_ACTOR=<name> yardr init --harness claude --operator <name> --no-chat
D/e env YARDR_ACTOR=<name> yardr crew stop yardmaster
D/e env YARDR_ACTOR=<name> yardr daemon start
D/e env YARDR_ACTOR=<name> PATH=D/bin:<Go's directory>:/usr/bin:/bin:/usr/sbin:/sbin \
  contrib/demo-line/demo-line up              # reset, go, send and stop are run the same way
D/e env YARDR_ACTOR=<name> yardr web serve --as <name> --addr 127.0.0.1:0 \
  --pages-addr 127.0.0.1:0 > D/web.log 2>&1 &   # its log names the address for step 1's YARDR_WEB
```

Nothing of the operator's own yard is in it, so nothing of it can show.
`isolated-yard down D` takes it away.

## What stays local and what is public

The toy repository stays local. It is made from `seed/`, on the machine that
runs the demo, with no remote, and nothing in it is pushed anywhere.

The demo's beads are another matter. Their titles, bodies and moves are public
on signalbox, yardr's public view of a yard. Whether it shows notes and a
reviewer's words depends on how it is run, so they are written as public too,
and so are the line's roles and stage files, which a viewer reads. A demo bead
and the line therefore name nothing of the yard that runs them: no person,
depot, bead or memory of that yard, and no customer, and the acts, whose notes
are written on the beads, name no model either. The test here holds `beads/`,
`seed/`, `pack.yaml`, `roles/`, `flows/` and `acts/` to that, and the notes the
acts write as well.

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

## The replay

A replayed run plays the four beads with the stand-in agent of the isolated
yard (`contrib/isolated-yard/fake`, built as `claude`) in place of a model. It
costs nothing, takes about the same minutes every time and cannot stall, since
each stage is an act prepared for it: what a builder or a reviewer does with a
real change, done on the bead's own branch.

**What `up` makes for it**, besides the real line, in `<home>/demo`:

| Path | What it is |
|---|---|
| `stand-in/bin/claude` | the stand-in agent, which `up` builds from this checkout with the `go` it found |
| `stand-in/env` | the `env_file` of `demo-replay`, private (0600): a `PATH` of the stand-in's bin, Go's directory, `/usr/bin` and `/bin`; a `ZDOTDIR` that is an empty directory (`stand-in/zdot`), so that a pane's zsh reads none of the person's startup files and puts nothing ahead of the stand-in; and the pace |
| `stand-in/run` | one line, `sh '<home>/demo/acts/act'`, which the stand-in runs when it takes its first prompt. It is made last, and only where the proof below passes |
| `acts/` | a copy of `acts/`, so that a checkout that moves to another branch, or goes, takes no replay with it |
| `assembly.env` | the `env_file` of `demo-assembly`, private: a `PATH` of Go's directory and the system's. The landing runs the project's test command, which needs Go, and the daemon's `PATH` may hold none (an isolated yard's does not) |

Go is found with `command -v go` each time `up` runs, and its directory is
written down from that and never from a guess, so a Go that moved is put right
by running `up` again. Where there is none, or the one it finds cannot build the
stand-in agent, `up` stops before it changes anything: it builds the stand-in
into a directory of its own first, among its checks, and moves it into place
only once the depot and the line are made.

**The proof.** `up` ends by making a pane in the yard's own herdr (the session
its `herdr_session` setting names), with the environment that `demo-replay` is
given, and asking what its shell finds: `command -v claude`, and from a `sh`
started in it, as an act runs, `command -v go` and `command -v gofmt`. `claude`
has to be the stand-in and the other two those of the directory `up` found. If
one is not, `up` ends with status 2 and says what the shell read; it leaves the
real line set up, leaves no file `run`, and so `reset --replayed` and a `go`
for replayed beads refuse, and it has changed no setting of any group for it.

**Where it can be played.** Only where the pane's shell keeps the `PATH` it is
given. Herdr starts a pane's shell as a login shell unless it is told not to,
and a login zsh on a Mac runs `path_helper`, which puts the system's
directories, and with them the directory of a machine's real `claude`, ahead of
the stand-in's. `up` stops there, and says so. An isolated yard keeps it: its
herdr starts `/bin/sh` without a login, so the replay is played in an isolated
yard. A herdr that is set to start its shells without a login (`shell_mode =
"non_login"` in the `[terminal]` section of its configuration) passes the proof
on a Mac too, since the empty `ZDOTDIR` keeps zsh from the person's own startup
files. That setting is for every pane of the yard and so the person's to make,
and not this script's.

**What an act does.** `acts/act` is what `run` starts. It finds the bead's
directory of `acts/` in the map `reset` wrote, the stage in `YARDR_STAGE`, and
the round from the commits the branch holds, and runs `<stage>.sh` of the
directory, or `<stage>.2.sh` on a second round. A builder's act applies the
prepared patch to the branch (`new.patch`, made against the project at
`demo-start`), runs `./test`, commits as `demo`, writes the note a builder would
write, which ends with the test line the roles ask for, and reports the stage
done with `yardr bead done`. A reviewer's act runs `./test`, writes its note,
and reports done. The third bead's first review reports `changes` instead, with
the README line the builder left out as the note, and its builder's second
round applies `new.2.patch`, which names `--top` there. The first line of every
note is one sentence, since a card that shows the bead shows that. Each act
waits `DEMO_LINE_PACE` seconds between its steps. An act that cannot play its
stage (a bead the map does not name, a stage with no act, a patch that no longer
applies) puts a note on the bead and holds it, and never leaves a session
sitting that does nothing, which the yard would take for an agent that stalled.
The commits name no model.

The four patches are made so that they apply to the project at `demo-start` and
so that the four beads land in any order, as the beads are written to (The
project): `acts_test.go` plays every act and lands the four branches in all 24
orders.

**The landing.** With the `env_file` that `up` gave `demo-assembly`, the landing
finds `go` and the project's test command passes. Without it, in a yard whose
daemon has no Go, the command exits 2 and says `go is not on PATH`, which the
landing takes for a test command that could not run, and holds the bead with
that in its note. Put the file back (`yardr group set demo-assembly
env_file=<home>/demo/assembly.env`, or run `up` again) and `yardr bead unhold`
each bead, and it lands.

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

The replay has tests of its own. A bare yard has no herdr server, so its tests
have a stand-in for the herdr program (`herdrstub_test.go`) that answers what
`up`'s proof asks, and they are given the way to Go that a person's shell has
and an isolated yard's `PATH` lacks. `TestUpSetsUpAReplay` checks what `up`
makes for a replay. `TestUpProvesAReplay` checks the proof: `up` ends where go
is not on `PATH` (the yard's own, with no go in any of its directories, which a
runner that keeps one in `/usr/bin` would otherwise hold), where another
`claude`, `go` or `gofmt` is first in the pane, and where none is found, each
time with what the shell read and no file `run`.
`TestResetReplayed` checks the beads that `reset --replayed` makes and the map,
and `TestGoLetsTheReplayWork` what `go` lets work and what `status` says of the
demo's Signalbox address. `TestUpAndStatusNameAnOlderSeed`
makes the repository as an earlier `up` did, with the old test command, with a
file gone and with one added, and checks the line above and that the repository
is left as it was; a repository made from the seed as it is gets none. `TestActsPlayTheFourBeads`
and the tests beside it in `acts_test.go` need no yard: they play each act in a
worktree of a repository made from `seed/`, with a `yardr` that records what it
is asked.

Two tests run a whole replay in a yard with herdr and a daemon, and in the quiet
run only, like the one above. `TestReplayedRunLandsAllFour` plays the four beads
to `approve` (the third sent back once), picks them and reads the four commits
that land, then does it again with an `env_file` for the landing whose `PATH`
has no go, which holds all four with a note that says go is not on `PATH` until
the file `up` made is back.
`TestUpStopsWhereTheRealShellDoesNotKeepThePath` gives the yard's herdr a shell
that puts another `claude` first, which is what a login shell does, and checks
that `up` stops with what the shell read. By hand:

```sh
YARDR_QUIET_RUN=1 go test -run 'TestReplayedRunLandsAllFour|TestUpStopsWhere' ./contrib/demo-line
```
