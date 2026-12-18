# Heavy commands take a compute ticket from one shared count

Design yardr-789r, proposed 2026-12-17. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

## 1. The question

On 17 Dec 2026, 32 of the yard's 150 routes carried the condition `machine.load<80` (the urgent priority-0 routes carry no condition), and the machine's load stood between 160 and 700 percent for most of the day, which the bead puts down to yardr's own test runs. Beads that needed little CPU, such as a design, screenshots or a docs change, waited hours for a session to start. mckean answered in mail 371920: "yes to the ticket idea, but make it more general. Instead of test tickets, call it compute (or similar): any heavy work, tests, builds or other CPU-bound commands, takes a ticket before it runs. Per-machine count as a setting, the same load gauge lowers it when busy but never to zero, and sessions start freely. Please send it to design." This document says how that would work: the command, the count and what moves it, the order of the queue, what a waiting session shows, who says what is heavy, what the tickets replace, where the code would live, and how it sits with two other thoughts of the same day. A later question that day, in mail 371985, asks: "Content-addressed caching of test or build results, keyed on the exact files and command, so a re-run with the same inputs returns the stored outcome, shared across builder, reviewer and the merge script. Does that exist today?" Section 2.7 says what exists, and section 4.9 says the rest is a second design and lists what it would have to settle.

## 2. What exists today

Some terms first, for a reader who has not used the yard. A bead is its unit of work. A depot is a repository it works in. A session is one agent working one bead in a worktree of its own. A group is who does the work of a stage, and a route says which group takes a bead at which stage and under what condition. A line is a yard's way of working, written as flows of stages. A landing is the last step of a bead, where its branch is tested again on top of the base and merged. The gate is a depot's test script, which for this depot is `.yardr/test`.

### 2.1 The load condition on routes

A route's condition says when its group may take another bead. The built-in source `machine`, in `internal/limits/machine.go`, reports five windows: `load`, `swap`, `disk`, `mem` and `pressure`. `load` is the one-minute load average times 100 over the number of cores, so 100 means one runnable task per core and the number can go far past it. A route such as `builders@machine.load<80,machine.mem<90,machine.pressure<50 else wait` takes nothing while any term is over its number. `judge` in `internal/store/routequota.go` decides. The dispatcher tells a held bead with a `quota_wait` event whose cause is `machine` (`quotaCause` in `internal/dispatch/quota.go`), and tells it again after 15 minutes as `machine_held`. The syntax is in `docs/groups.md` under "A route with further groups and quota conditions".

The condition holds a session back from starting. It cannot tell a session that will run a ten-second docs check from one that will run the whole suite, and it holds every session of the group when any one thing is busy. On the yard this was asked on, 32 of 150 routes carry `machine.load<80` and no route carries another load number. The routes for urgent beads (priority 0) that I checked carry no condition.

The yard's own log shows what that cost. In the 30 hours to 14:00 UTC on 17 Dec (`2026-12-16T08:00:00Z` to `2026-12-17T14:00:00Z`) there were 54 `quota_wait` events with cause `machine` or `machine_held`, 40 and 14 (counted with `yardr events --kind quota_wait --since 2026-12-16T08:00:00Z --json | jq '[.[] | select(.at <= "2026-12-17T14:00:00Z" and (.data.cause == "machine" or .data.cause == "machine_held"))] | {total: length, machine: map(select(.data.cause == "machine")) | length, machine_held: map(select(.data.cause == "machine_held")) | length}'`). Fifty-three of them named the load window (one `machine_held` named pressure), from 84 to 1818 percent, with a median of 166. Of the 36 waits that ended in a claim, the median wait was 4 minutes, the slowest tenth waited 39 minutes or longer, the longest waited 657 minutes, and together they held beads back for about 20 hours. Each of those waits is a bead waiting for a session to start, so no session existed to age while it lasted. Tickets move that backlog inside the session, which is why question 5.8 asks about the age limit. The log cannot say which commands made the load, because the yard does not record CPU per process. The gate already queues its whole-suite and race runs one at a time, so I read most of that load as the gate's lighter runs, its checks over the whole tree, builds and tests that agents run by hand, and the sessions' own work. That reading is mine and is not measured.

### 2.2 Session counts

The setting `max_sessions` caps the sessions that run something on the machine at once, whatever each group's `limit` allows. `MaxSessions` in `internal/store/settings.go` reads it, `internal/dispatch/dispatch.go` applies it, `yardr status` shows it on its `work` line, and `docs/groups.md` explains it under "How many sessions the machine carries". Unset means no cap, and 0 pauses every start. Lowering it under what runs stops nothing. Exec groups, which run the assembly's landing, count against it. Both it and a group's `limit` count sessions, not commands, and both get used as stand-ins for "one build at a time", which is the job tickets would take over.

### 2.3 The race lock in the gate

`.yardr/test` has a lock for its heaviest steps, shared by every yard of one user on a machine. The function `racelocked` is about 470 lines of perl inside the shell script, perl because macOS has no `flock` binary. The lock is one `flock` on `~/.yardr/race.lock`, so one run holds it at a time, with a queue of ticket files in `~/.yardr/race.queue/` and a record of the holder in `race.holder`. Landings go first (class 0, a run with `YARDR_LANDING` set) and everything else after (class 1), each class in arrival order, and nothing pre-empts the holder. A ticket is live while its process is, judged from the pid and start time, then `ps`, then `kill -0`. The comments carry the lessons the code paid for. A killed `ps` is not a dead pid (yardr-5766). TERM while a ticket is being made left it behind (yardr-m1br). TERM to a queued gate has to run its trap (yardr-k9mv). A stray `sleep` kept the lock held, so the worker now closes the lock's descriptor and runs in a process group of its own (yardr-tsms). And the queue costs less than contention, since race suites run side by side slow each other past Go's per-package timeout while one alone takes a third of the time (yardr-cecb). A waiter prints its place at once and every minute after, as in `test: race lock: 3rd in line, held by yardr-cayh for 6 m`.

The lock is under the OS user's home and not under the yard's own home, as the comment on `quietRaceLock` in `internal/dispatch/quiet.go` says. Two yards run by one user on one machine already share it.

Two steps take the lock. One is the race leg, `go test -race`, which a landing runs. The other is a plain run that covers at least 70 percent of the packages (`wholeplain` and `lockplain`). A leaf run, which selects a few packages, takes nothing, and neither do the checks that run on every run over the whole tree: `go vet`, `go build`, `staticcheck`, `gofmt` and `shellcheck`. `sh .yardr/test --race-queue` prints the queue, and `sh .yardr/test --hold <command>` runs any command under the lock. A run started inside a hold shares it through `YARDR_RACE_HELD`. `gatepar` is a separate matter. It sets the `-p` of the race leg's `go test` from the load, and it stays.

The daemon's own whole-suite run on the base, the quiet run, takes the same `flock` directly (`quietRaceLock`). The lock's tests are 19 tests in `yardtest_test.go`, about 2,700 lines with their helpers. Some run the gate itself over a stand-in `go`. Others run only the lock, through a driver that a probe cuts out of the script (`raceLockDriver`) or through the `--hold` entry. Section 6.4 sorts them by what each is about. `docs/testing.md`, `.yardr/depot.md`, `docs/line.md`, `docs/configuration.md` and the `review` flows describe it.

Scripts outside the gate read its words about the lock. `merge-local`, the assembly's landing script, has six identical copies, in `contrib/assembly`, in the packs `starter`, `design`, `website` and `contributors` under `scripts/`, and in `contrib/demo-line/scripts`. `pr-ci` has two. They read `test: race lock wait started at <epoch>` and `test: waited N s for the race lock`, and give that time back against a landing's deadline, `YARDR_TEST_TIMEOUT`, 1800 seconds by default. They also read `test: go test -p=N (load X on C cores)`. The assembly runs the copy of `merge-local` that `yardr line apply` put under the yard's home, and `.yardr/test` from the depot's own base, so the two can be of different versions. A change to those words has to reach the readers before the writer.

### 2.4 What a waiting session shows today

The bead says the dispatcher already snoozes a session whose pane runs the test. I could not find that. Two other things happen. The agent can run `yardr session snooze <duration> <why>` (`internal/cli/session_snooze.go`, `SnoozeSession` in `internal/store/routing.go`). It records a `session_snoozed` event with the session as actor and the agent's own words as the reason, for at most 15 minutes (`MaxSnoozeDuration`) and three times in a row (`MaxConsecutiveSnoozes`). And the dispatcher reads the end of a pane for a background job (`HarnessBackground` in `internal/dispatch/harness.go`, with `background:` lines in `harnesses/claude.yaml` and `harnesses/muse.yaml`) and sends no `session_idle` or nudge while a shell the agent started in the background runs.

The header of `internal/dispatch/limits.go` lists the limits that judge a session. `still`, 10 minutes, counts a pane that herdr, the program that runs the agents in panes, calls working but whose tail does not change as idle. `idle`, 30 minutes by default and 5 in some groups, raises `session_idle`. `stall`, 2 minutes, judges a session that has done nothing since its first prompt. `max_age`, 4 hours, raises `session_aged` once. The session is stopped at `max_age` plus the group's `grace` when it sets one, and otherwise when it has run twice as long (`AgeCapFactor`), and the yard ends it as failed, which releases its bead for another attempt. A snooze moves none of this. No group on the yard this was asked on sets `max_age` or `grace`, so a session there stops at 8 hours, and its event log holds four `session_aged` events, on 11, 17 and 22 October and 4 December. A command that prints a line a minute while it waits keeps the tail changing, so `still` has nothing to count.

### 2.5 Build caps

A group's `env_file` can cap what its sessions' builds use. The operator's file for most builder and reviewer groups sets `GOMAXPROCS=3`, `GOFLAGS=-p=3` and `CARGO_BUILD_JOBS=3`, and `nice` runs the group's processes at 10. Four of the builder groups on the yard this was asked on have no `env_file`, and so no caps. The yard cannot see per-process CPU. It sees the machine's load, and `internal/peer` can tell which session a process that calls the yard belongs to, but a `cargo build` run by hand never calls it, so it shows up as load and not as a missing ticket.

### 2.6 The core's line ceilings

The core packages have line ceilings in `docs/contracts/core.md`, and `sh .yardr/test sizes` reports them. At the commit this design was written on, `internal/store` stands at 106,480 of 106,481 lines, `internal/dispatch` at 20,300 of 20,316, `internal/rpc` at 7,161 of 7,180 and `internal/server` at 5,524 of 5,910. A raise is a file under `docs/contracts/raises/`, with an allowance of 1,000 lines a week. `internal/cli` and `internal/limits` have no row. A ticket lives for as long as a command runs and is nothing the yard records, so I read it as outside the core.

### 2.7 What a rerun reuses today

Go's own build and test cache is shared across worktrees. The gate sets `-trimpath` for that, as the opening comments of `.yardr/test` explain (yardr-nam1): from a second worktree, 19 of 28 packages were served from the cache, and the other nine read repository files by path, which Go hashes with the file's path and time, so they miss. The bead's notes report that another depot of this yard copies a warm cargo target into a fresh worktree and skips cargo steps when nothing compiled has changed. Nothing above those tools reuses a result at the yard's level.

Two rules reuse by trust. `docs/testing.md` says a builder or review stage runs the plain suite once per sha. A stage that has committed nothing since a green test line on that sha does not run it again, and its note says `reran` or `names this tip`. The line is a paste in a note, `test: <command> @ <sha>: pass, ...`, printed by the gate and copied by the agent. The store and the daemon read it only to tell a finish note from other notes (`hasPassingTest` in `internal/store/stageasks.go`, `hasTestLine` in `internal/dispatch/limits.go`). The second rule is that `YARDR_BASE=<commit the last test line names>` narrows a run to what changed since that commit, which trusts the commit to have passed. Nothing checks that a stage kept either rule, and the bead's notes read the practice as reviewers running the same tree again. I have not measured it. The landing never reuses anything. Its test command "runs on exactly what will land, every time" (`docs/testing.md`, quoting `contrib/assembly/merge-local`).

The one result the yard keeps itself is the quiet run's. The daemon runs the gate on the base after enough landings and tells `quiet_passed`, `quiet_failed` or `quiet_unjudged`, with the commit it tested (`QuietResult` in `internal/dispatch/quiet.go`). Nothing reads that to skip a later run.

## 3. The proposal

A ticket is a small file in a directory under the user's home, and a heavy command runs under one with `yardr compute -- <command>`. The directory is the lock's successor. It is a queue ordered by urgency, class and arrival, with a count that the operator sets once, for every yard of the user, and that the machine's load lowers. The yard's server is not in the path of a grant, so a wait survives the daily upgrade and a gate in CI is not held up. The gate, the daemon's quiet run and the commands that roles tell agents to run by hand all ask the same way. Sessions start freely, and a route's load condition falls back to a high floor. Where a number or a choice below is open to the operator, the question in section 5 says so.

### 3.1 The command

```
yardr compute [--weight N] [--class landing|review|build] [--why TEXT] -- <command> [args...]
yardr compute list [--json]
yardr compute tickets [N | off | auto]
```

`yardr compute -- go test ./...` asks for a ticket, waits in line, runs the command with the caller's terminal, environment and working directory, and gives the ticket back when the command ends, however it ends. Its exit status is the command's, or 128 plus n for a command ended by signal n. TERM, INT and HUP sent to `yardr compute` go on to the command's process group, which is a group of its own so that what the command starts stops with it. For a caller still in line, they drop its ticket and end it at once.

A ticket ends when `yardr compute` ends. A `yardr compute` killed with SIGKILL frees its ticket and leaves its command running without one. The lock does the same today, on purpose. A stray `sleep` once kept the lock held for as long as it ran (yardr-tsms), and a ticket that any process can hold is worse than a command that can outlive its ticket.

While it holds a ticket, `yardr compute` sets `YARDR_COMPUTE_HELD` to the ticket's id in the command's environment. A `yardr compute` started inside that command runs at once under the holder's ticket, but only while a ticket with that id is still held, so a process that outlives its ticket does not carry it forever. `YARDR_RACE_HELD` works the same way today. It means a holder never waits on a second ticket, which rules out the cycle that would deadlock two holders. The price is that a command nested under a light ticket can do heavier work than it paid for.

Where there is no queue to use, the command runs at once with one line to say so. That is the case where the home has no usable directory, or the count is `off`. The count and the machine's reading come from the pool and from the machine, so a caller needs no yard for them. The command reads the session's group and the bead's priority only if the yard's server answers, and never starts one. Without a server it asks as `build` and not urgent, and a gate in CI, where there is no yard, takes a ticket from an empty pool and runs at once.

What a person sees, with made-up ids:

```
$ yardr compute -- go build ./...
compute: wait started at 1797518452
compute: 2nd in line. 2 of 3 tickets in effect (load 214%). Held: yardr-ab12, weight 2, sh .yardr/test, 6 m.
compute: 1st in line. 2 of 3 tickets in effect (load 230%). Held: yardr-ab12, weight 2, sh .yardr/test, 7 m.
compute: waited 483 s

$ yardr compute list
tickets: 3, 2 in effect (load 214%, one fewer)
held   yardr-ab12  P2  build    weight 2  6 m  sh .yardr/test
1st    yardr-cd34  P0  build    weight 1  2 m  go build ./...
2nd    yardr-ef56  P2  landing  weight 2  1 m  sh .yardr/test

$ yardr compute tickets
tickets: 3 (the default, a third of 10 cores), 2 in effect (load 214%, one fewer)

$ yardr compute tickets 4
tickets: 4 (set)
```

`yardr compute tickets` with no word says what the count is and where it comes from. With a number it sets the count, for every yard of the user (3.3).

### 3.2 The pool

The pool is a directory under the user's home, `~/.yardr/compute/`, in the place the lock is today. The path comes from the process's `HOME` and not from the yard's home, which is chosen yard by yard. Its directory and files are the user's alone, mode 0700 and 0600, as the lock's are. Every yard of one user shares it, as every yard shares the lock, and so do its count and its reading (3.3). It works with the yard's server stopped, which it is for a moment in every daily upgrade, and with no yard at all. A yard started with a `HOME` of its own, as the isolated yard of `contrib/isolated-yard` is, has a pool of its own and queues behind nobody else's.

```
~/.yardr/compute/
  scratch/             a ticket's file while its caller makes it
  waiting/<key>        one file per caller in line, named so that a sorted listing is the queue
  held/<granted>-<id>  one file per ticket in use, named by the time it was granted
  grant.lock           held for the length of one decision
  tickets              the count: a number or `off`; no file means the default
  reading              the last reading of the machine, and when it was taken
  log                  one line per ticket that ended, and one per change of the count
```

A caller's id is its pid and a random word joined by a dot, so that two callers never share a name even when a pid is used again. A key is made of four things in a fixed width: the urgency (`0` for an urgent caller, `1` for any other), the class (`0` for a landing, `1` for a review, `2` for a build), the time the caller asked in nanoseconds since the epoch, and the id. Names that sort that way are the queue (3.5), as the lock's names are today, and a key says when its caller asked without anyone opening the file.

A ticket is a small JSON file holding the caller's pid and start time, bead, session, class, whether it is urgent, weight, the first words of the command, and when it asked. Its owner keeps an exclusive `flock` on it for as long as the ticket lives. The kernel drops an `flock` when the process ends, however it ends, so a dead holder frees its ticket and nobody has to judge a pid from `ps` output (yardr-5766). The file is opened close-on-exec, so the command never inherits the lock (yardr-tsms). Anyone who lists the directory tries each file's lock without waiting. A file it can lock belongs to no live process, and it removes the file. If the file was a ticket, waiting or held, it first appends the ticket's line to the log from what the file says, ending it at the time it found the file, so that a caller killed in line, or a holder killed while its command runs, still has its wait counted (3.6). A caller that ends well appends its own line and then deletes its file. One that dies between the two has its line written a second time by whoever finds the file, so a reader counts a ticket once, by its id. A caller makes its file in `scratch/`, locks it and writes it, then renames it into `waiting/`, so nothing in `waiting/` is a file whose owner has not locked it yet, and a caller killed while making its file leaves only an unlocked scratch file, which a scan removes once it is a few seconds old so that it never takes a file from a caller between creating it and locking it (yardr-m1br).

To get a ticket, a caller takes `grant.lock` for the length of one decision. It lists the live files, drops the dead ones, and renames its own file into `held/` if it is first in `waiting/` and its weight fits in what the count leaves, which is the count less the weights in `held/`. With nothing held, the first in line goes whatever the count says. The file's new name is the time of the grant and the caller's id. The rename is the grant and the stamp in one step, so a ticket that is held shows when its wait ended from the moment it is held, and nothing is written afterwards that a crash could lose. Section 3.6 reads that stamp. A caller that is not granted lets go of `grant.lock` and looks again a second later, as the lock's waiters do. No daemon is needed to hand tickets on. Giving a ticket back is appending its line to the log, deleting the file and then closing it, so that no file of a live owner stands unlocked in `waiting/` or `held/`.

The order is strict. A caller whose weight does not fit holds up the ones behind it, even a lighter one that would fit, because letting light callers pass is how a whole-suite run would wait for ever.

### 3.3 The count

The count is one number per operating-system user on the machine, and the pool keeps it in the file `tickets`. The pool belongs to that user, as the lock does, so every yard that user runs on the machine shares the count. That is the whole machine wherever one user runs the yards, which is how the docs describe a yard, since every agent of it runs as the one user the yard runs as. Question 5.11 asks whether that is the scope that was meant. The file holds a whole number from 1, or `off`. With no file, the count is the number of cores divided by 3, rounded down, and at least 1. The 3 is the build cap most groups carry, three cores a build, so a ticket stands for one capped build. On a machine with 10 cores that is 3 tickets and 9 cores.

`yardr compute tickets 4` writes the file, and `yardr compute tickets auto` removes it. `yardr compute tickets off` writes `off`, which makes every `yardr compute` run its command at once and is the way back if the queue misbehaves. A caller already waiting finds `off` at its next look, a second later, and runs. `off` is not zero tickets. The command refuses `0` and any word that is not a number, since a count of zero would hold every command for ever, and it reads a file that someone edited into nonsense as `auto`, with one line to say so. Each change adds a line to the pool's `log` naming who made it (`YARDR_ACTOR`, else the login name) and when. Any process of the user can write the file, as any can remove the lock's files today, so the count guards nothing, and the log line is what shows a change made from inside a session.

The count is a file of the pool and not a setting in a yard's store because a yard's settings belong to that yard. A yard's home is chosen yard by yard (`--home`, `YARDR_HOME`), and a setting in its store reaches only the callers of that yard, while the pool is shared by every yard of the user. A setting `compute_tickets` would be one number per yard over one pool. Each caller would grant against its own yard's number, so a yard that said 4 could fill four tickets while a yard that said 1 waited, and `off` in one yard would walk past a queue that the other kept. A file in the pool is one number that every caller of every yard reads whenever it decides. It is the count that was asked for, kept with the rest of the pool's shared state, and a caller with no server still reads the operator's number and not a default. Section 4.10 says what else I weighed.

The count in effect is that number, less one for every full 100 points that `machine.load` stands above 100, and 1 while `machine.pressure` is 50 or more, the number routes already use for memory. It is never below 1. For a count of 3:

| `machine.load` | tickets in effect |
|---|---|
| below 200 | 3 |
| 200 to 299 | 2 |
| 300 or more | 1 |
| any, with `machine.pressure` at 50 or more | 1 |

`machine.load` is a one-minute average, so it trails what a new grant adds by about a minute. The count decides only about later grants and stops nothing that runs, as lowering `max_sessions` stops nothing. To keep every waiter from reading the machine each second, whoever needs a reading takes it, writes it to the pool's `reading` file, and the rest use that for 10 seconds. The reading is the one `MachineReport` in `internal/limits` gives, so the count and the routes read the same gauge. `machine.load` and `machine.pressure` are windows of the machine. The home that `MachineReport` takes matters only to its `disk` window, which the count does not use, so the caller passes the pool's directory.

Two yards of one user therefore get the same count in effect. They read one number from one file and one reading of one machine, and the lowering is in the code of the installed `yardr`, which every session of the user runs. The 100 and the 50 are not settings. The operator changes the count, and a change of the rule is a change of the code. Question 5.2 asks about the numbers.

### 3.4 Weights

A ticket has a weight, a whole number from 1, and the default is 1. The gate asks for 2 for a race leg and for a plain run of 70 percent of the packages or more, which are the runs the lock takes today. A caller can ask for any weight with `--weight`. A weight above the count in effect is cut to it, so a heavy run can always run alone, even when the load has taken the count down to 1. A ticket is granted when the weights already held plus its own come to no more than the count in effect, or when nothing is held.

With a count of 3, two weight-2 runs never overlap, which is the lock's rule for the heavy steps, and a weight-1 command runs beside one, which is what a leaf run does today because it takes no lock. One number now does the work of the lock and of the exemption. Question 5.3 asks whether to have weights at all.

### 3.5 Order

The queue is sorted by three things in turn. Urgent comes first, meaning a bead of priority 0. Then comes the class of the caller, `landing` before `review` before `build`. Then arrival. The lock today has the class and the arrival and no first key. Its comment gives the reason for landings first: a landing is what frees the next bead of a chain, and there are only as many as there are approved beads, so landings cannot starve the other runs. The same reasoning puts a review ahead of a build, since a review has a builder's finished work waiting on it and a build has none yet. The comment's last step is weaker than the first two. It bounds the landings in line at one moment and not the ones that arrive, so a strict order can keep a review or a build waiting while landings keep coming (4.3). Question 5.12 asks whether to bound that wait. Urgent goes first because the route for priority 0 beads says they go whatever the quota says, and it carries no load condition.

The class comes from the caller's group, through a new group key `compute` with the values `landing`, `review` and `build`, `build` being the default. The operator sets it with `yardr group set reviewers compute=review`. A pack's group declaration carries no config keys today (`Group` in `internal/pack/pack.go`), and this design leaves that alone. `yardr compute` reads the session's group and the bead's priority with calls the store already has, `GetGroup` and `GetBead`, when the yard's server answers. A gate that knows it is a landing says so itself with `--class landing`, so the assembly group needs no setting. A person, a script or CI with no session is `build` and not urgent. The class is the caller's word, as `YARDR_LANDING` is today, so the queue is a courtesy among sessions that cooperate and guards nothing. Nothing pre-empts a holder, so an urgent bead's gate waits for the run in front of it to end, as a landing waits for a race leg today. Questions 5.5 and 5.12 ask about the order.

### 3.6 What a waiting session shows

The command prints at once when it has to wait, and every minute after, one line with the place in line, the tickets in effect and why the count is below the number set, and who holds. It prints `compute: wait started at <epoch>` once and `compute: waited N s` when it gets its ticket. A pane that changes every minute is not counted idle by `still`. A wait that an agent runs in the background shows as a background job to `HarnessBackground`, which already withholds `session_idle` and the nudge. An agent that ends its turn to wait still runs `yardr session snooze`, within the same limits.

`yardr compute list` shows the whole queue to a person or an agent, and `yardr status` gets a line beside the one for `max_sessions`, such as `compute: 2 of 3 tickets in effect (load 214%), 1 held, 2 waiting`.

The time a session spends in line is not part of its age. A ticket waits from when it asked until it is granted, or until it ends if it never was. A session's time in line is the waits of its tickets added up, with any stretch that two of them share counted once, so that two commands that queue together make one wait. The wait of a ticket can be read at each point of its life:

| The ticket is | Its wait is | Read from |
|---|---|---|
| in `waiting/` | from when it asked to now | the key of its file for when it asked, and the file for the session |
| in `held/` | from when it asked to when it was granted | the name of its file for the grant, and the file for the rest |
| ended | from when it asked to when it was granted, or to when it ended if it never was | its line in the log |

The middle row is the one that needs care. A command can hold its ticket for an hour. Its wait ended at the grant, and the log is written only when the ticket ends, so a reader of `waiting/` and the log alone would lose that wait for as long as the command runs. The time of the grant is in the name of the held file for that reason (3.2).

When the dispatcher is about to raise `session_aged` for a session, or to stop it for its age, it asks the pool how long that session has queued and takes that off the age. The call is `Queued`, and it lists the pool like any other caller, so it clears the dead first. The dispatcher asks only for a session whose age, uncredited, has already reached the limit, so a pass reads the pool for no young session. Question 5.8 asks whether to do this, and gives the evidence for it.

A wait for a ticket leaves no event in the yard's log, because the server is not in the path (question 5.1). The pool keeps a log of its own instead, with one line for each ticket that ended, however it ended: its id, when it asked, when it was granted (empty if it never was), when it ended, its weight, class, bead, session and the first words of its command. It has one more line for each change of the count. It keeps seven days of lines. A later reader can count waits from it as I counted `quota_wait` events for 2.1, and `Queued` reads the ended tickets of a session from it.

### 3.7 What is heavy, and who says so

Whoever writes a command says whether it is heavy, and there are two writers.

The depot says it for its test command. The gate asks for its own tickets, as 3.8 describes. A depot with another test command says it once in its setting, `yardr depot test web 'yardr compute -- npm test'`, which the brief prints to a builder as the depot's test command, so the agent runs it as written. There is no `yardr compute test` shortcut (4.1).

The line's roles say it for everything else an agent runs by hand. The starter roles already tell a builder to run the depot's test command on the base before changing anything and again before handing on, and a reviewer to run it when the reviewer committed. They would add that any other build, baseline or burn that takes more than a few seconds runs as `yardr compute -- <command>`. Question 5.7 asks whether that is a rule or advice.

Build caps are the backstop for what goes round both. They are uneven (2.5), and the yard cannot see a hand-run build except as load. Load lowers the count, so a hand-run build still makes the ticketed commands give way to it, and that is the gauge doing the job the bead asks of it.

### 3.8 What it replaces

The gate's lock goes. `racelocked`, `--race-queue`, `--hold`, `YARDR_RACE_HELD` and the three `race.*` files under `~/.yardr` become `yardr compute`, `yardr compute list` and `YARDR_COMPUTE_HELD`.

The gate takes one ticket per run, after it has chosen what to run and before the checks over the whole tree. The checks are part of every run. `built` in `.yardr/test` runs `gofmt`, `shellcheck`, `go vet ./...`, `go build ./...`, `staticcheck` and the scans for sleeps, file sizes, ceilings, tell sites, markers and host names. `whole`, the landing's path for the whole suite, runs its own copy of that list inline, with a `go vet` for linux in place of `go build`. The paths that can end with nothing to test make the checks first: `built` runs before the exit that says `no tests to run`. A change to docs alone therefore still builds and vets the whole tree, and a run that selects no package is no light run. So every run asks for a ticket. A race leg, and a plain run of 70 percent of the packages or more, ask for weight 2. Any other run asks for weight 1, a leaf run and a run that finds no package to test alike. A run in plan mode (`YARDR_TEST_PLAN`) prints its selection and asks for nothing.

A landing asks in the class `landing`. That is a change for a landing that changed nothing compiled. Its plain step takes no lock today unless it covers the whole suite, and then queues as class 1. The ticket now covers the whole run and not a step.

The selection, one `go list -test ./...` and some `git`, runs before the ticket because the weight depends on it. The gate then re-enters itself under `yardr compute --weight W --`, with `--class landing` for a landing, and with its selection made, as the lock's worker re-enters it for a leg today (`YARDR_TEST_RACE_LEG`), but for the whole run. The inner run finds `YARDR_COMPUTE_HELD` and asks for no second ticket. Where `yardr` is not on the path, or has no `compute` command, the gate runs without a ticket and says so in one line, which is what CI's runner sees. `gatepar`, the load factor in `sizewaits` and the build caps stay as they are. Question 5.4 asks whether the lighter runs take a ticket at all.

The daemon's quiet run takes the pool directly, as a library call, with all the weight the count allows, and sets `YARDR_COMPUTE_HELD` for the gate it starts. `quietRaceLock` is deleted.

The two wait lines that `merge-local` and `pr-ci` read move to the command, in new words, `compute: wait started at <epoch>` and `compute: waited N s`. The readers learn both spellings first and only then does the gate stop printing the old ones, which is the order of the beads in section 6.

The routes' load condition falls to a floor. A session costs memory whatever it runs, so `machine.mem<90` and `machine.pressure<50` stay. `machine.load<80` becomes a number high enough that the tickets have done their work before it matters. This proposal uses 400, a hundred points past where a count of 3 has already fallen to its floor of 1. Thirty-two routes carry it, each changed with `yardr route set`:

```
yardr route set <route> --group 'builders@machine.load<400,machine.mem<90,machine.pressure<50'
```

Question 5.6 asks about the number and about editing 32 routes. `max_sessions`, the groups' `limit` and the build caps keep their jobs. The tickets take over only the one they were never meant for, standing in for "one build at a time". The text in `.yardr/depot.md` that says every builder route waits on `machine.load<80` changes with it.

### 3.9 Where it lives

A ticket is not something the yard records, so none of it goes into the core.

| Place | What goes there | Ceiling |
|---|---|---|
| `internal/compute`, new | the pool, the count file, the order, the count rule with the machine reading passed in, nesting, signals, and `Queued`, the time a session has spent in line over its waiting, held and ended tickets | a new leaf package imports no internal package and has no row; I expect about 800 lines and as many of tests, an estimate and not a count |
| `internal/cli/compute.go` | `yardr compute`, `yardr compute list`, `yardr compute tickets`, the reading from `limits.MachineReport`, and the line in `yardr status` | `internal/cli` has no row |
| `internal/store` | the `compute` row in the group config keys, with its check, about ten lines | 1 line of room, so a raise file under `docs/contracts/raises/` |
| `internal/dispatch` | `quietRaceLock` becomes a call into the pool, which shortens `quiet.go`; `limits.go` takes a session's queued time off its age, about ten lines | 16 lines of room, enough for the ten without the shortening |
| `internal/rpc`, `internal/server` | nothing: the count is not a setting, and the class and the priority are read with calls that exist | |
| `.yardr/test` | about 525 lines out, the lock and its two entries | its row in the `filesizes` table falls with it |

`internal/compute` goes in the package map of AGENTS.md and in the layers line of `docs/contracts/core.md`, which `TestLayersMatchCode` holds to the code.

The pool could be a script, as the lock is. `.yardr/test` already does `flock` in perl, because macOS has no `flock` binary, and that works. I would write the pool in Go for other reasons. It has more callers than the gate. The daemon's quiet run, `yardr status`, `yardr compute list` and the dispatcher's age credit read it too, and `quietRaceLock` already restates the lock's path, mode and `flock` in Go beside the perl, which is how two copies drift. The lock is about 470 lines of perl for a queue of two classes, one holder and no count, and this queue adds a third key, weights and a count read from the machine. And the lock's tests run the gate, or a driver cut out of it, for every case, about 2,700 lines of them, where a Go package's tests can pass a fake reading and a throwaway home in process and need a child process only for the signal cases.

The words in roles are pack data. The `compute` class of a group is the operator's, set with `yardr group set`. The route edit is a loop of `yardr route set` that the operator runs once.

### 3.10 How it sits with mckean's two other thoughts of the day

The other two are a maximum number of sessions at once as part of a line's stage, counted per depot, and a line that waives the pace rule (notes 42421 and 42428 of the thread `yd-c93v`).

A stage maximum counts sessions per depot. A ticket counts commands in the pool, which is per operating-system user on the machine (3.3). They do not overlap, and a session the stage maximum lets in can still wait for a ticket. Tickets remove the need to use a group's `limit`, `max_sessions` or the load condition to mean "one build at a time", which they do today for lack of anything else. A stage maximum stays the way to say "one of these at a time" for what is scarce and is not CPU, such as the one emulator a depot has or a provider account. The pool is one directory. A second pool for such a thing would be a second directory with a name, which this design does not build.

Pace is a preference about spending a provider's window, so a line can waive it. Load, memory and tickets are facts about the machine, and a usage limit already reached is a fact about the provider. No line waives a fact. Every line's heavy commands take tickets, and the floor on routes binds every line, except the urgent routes that carry no condition today.

## 4. Left out

### 4.1 A `yardr compute test` shortcut

A shortcut that runs the depot's test command under a ticket cannot know the weight. The gate decides that from its selection, and a landing that changed nothing compiled must not queue behind race legs, as a design document once did for 20 to 35 minutes (yardr-57x5). A depot says it once, in its test setting, and the gate asks for its own tickets.

### 4.2 Raising a ticket's weight while holding it

A holder that asks for more while it holds some can deadlock with another holder doing the same. The gate asks once, for the weight its selection needs, and a nested call runs under what its holder has.

### 4.3 Pre-empting, stopping and ageing

Nothing stops a running command when the load rises, and nothing pre-empts a holder for an urgent caller. The count lowers only later grants. The order has no ageing, so a build or a review can wait while landings keep coming. The lock's argument that landings cannot starve the other runs bounds the landings in line at one moment and not the ones that arrive (3.5), and question 5.12 gives the numbers and asks whether to bound the wait. `yardr compute list` and the log show a build that waits under landings.

### 4.4 Watching processes

The yard does not watch per-process CPU and does not end a runaway build. Build caps are the backstop, and a hand-run build shows as load.

### 4.5 Tickets for memory or disk

A ticket counts CPU-bound commands. Memory stays a condition on routes, `machine.mem` and `machine.pressure`, because a session costs memory whatever it runs. Disk stays with `diskkeep` and the gate's floor.

### 4.6 Other users and other machines

The pool is a directory under one user's home, so two operating-system users on one machine each have a pool, as they have a lock today, and two machines have two. A pool shared by the users of one machine would sit in a directory all of them can write, and one shared by machines would need a server of its own. Question 5.11 asks whether the first is wanted.

### 4.7 What the bead leaves out

Changing quotas or pace rules, and the per-stage maximum itself, which is stage 2 of the lines page.

### 4.8 A limit on waiting

The command waits without a limit and says so, as the lock does. A caller with a deadline, as the landing has, takes the wait out of it, which is what `merge-local` does with the wait lines. A session's age is the other deadline that a wait runs against, and question 5.8 asks whether the wait counts toward it.

### 4.9 A record of results

Mail 371985, quoted in section 1, asks for a stored result that a rerun of the same input returns, and 2.7 says what exists. In this design a ticket is not first asked whether the exact input has passed. That is a second design, for four reasons.

The two have different jobs. A ticket decides when a command runs, and a result record decides whether it needs to run. They meet in one place, `yardr compute`, which sees a command start and sees how it ends, and a hit would skip the ticket. A record that the yard owns is a record of the yard, which puts it in the store with a migration, a call on `store.API`, events and a raise of the ceilings, none of which the file pool needs. What a result depends on is known to the author of the command and not to `yardr compute`. The gate chooses its packages from a base, so its pass is a pass of a selection and not of a tree. And what may never be served, and what keeps a flaky pass from standing, are the operator's policy and deserve their own question.

This design leaves room for it. `yardr compute` is the one place that sees a command's exit status, and a ticket's file names the command, the session and the bead, so a record could be written there later. The results could sit in the pool's directory as files, as Go's own cache does, or in the store, which is the first thing the second design would settle.

What that design would start from, so that it can be judged without being done here:

- The key is the git tree of the commit tested, so a rebase that changes nothing still hits, with the depot, the command and the hash of the file it names where that file lies outside the tree, the mode (plain or landing), what the gate selected, which is its base and its packages, and the toolchain as a command the depot names prints it. Whether the build caps are part of the key is question 5.13.
- The code that ran the command writes the record, from what it saw, and not from a note. An agent that wants to forge a record can, so the record saves effort and guards nothing, which is why no landing and no security review reads it.
- It is never served for a landing's run, which has to run on exactly what lands every time. It is never served for the daemon's quiet run, which exists to see what the base does now. It is never served for a tree that is not a clean commit, since a dirty worktree has no key, nor for a failure, which may have been the machine's disk or load. It is never served for a command the depot has not marked as depending on its tree alone, because the yard cannot tell tests that read the clock or the network. And it is never served for a pass that needed a rerun, which is the `test: flaky:` line.
- A stored pass expires after a set number of hours, and serving it does not renew it, so a flaky pass stands for its age at most. One hit in some number, which the operator sets, runs anyway as an audit, and a mismatch marks the key as never served again and files the flaky bead the gate already files.

Question 5.10 asks when to write it.

### 4.10 A count in each yard's settings

I weighed three ways to keep the count where a yard's settings are kept, and took none. The first is a setting `compute_tickets` in each yard's store, which each caller reads from its own yard. 3.3 says why it fails: one number per yard over one pool. The second is the same setting copied into the pool's file by whichever yard wrote last, so that callers read the file. That keeps two sources of truth, and a reader of one yard's `yardr settings` sees a number that another yard has since replaced. The copy also puts the yard's command line or server in the write path, where the file needs one command and nothing else. The third is a rule that reconciles the yards' numbers, such as the smallest among the yards that have a caller in line. It is enforceable, and it makes the capacity change with who happens to be waiting. One file, written by one command, has none of these.

### 4.11 Telling the yard of a wait

A wait shows to whoever looks. The pane prints it, `yardr compute list` lists it, `yardr status` counts it and the pool's log keeps it (3.6). The yard's own event log and its dispatcher are not told. There are three things the yard could do with a wait, and I left all three out until a week of use shows which one is missed.

One is an event in the yard's log for a wait that lasts more than a few minutes, which question 5.1 weighs against putting the server in the path. Another is for the dispatcher to read the live tickets by session, so that `session_idle` could say a session is second in line and not that it is idle. The printed line and the dispatcher's read of background jobs already keep a waiting session from being counted idle (3.6), so that would only improve the words. The third is a check in `yardr doctor` that names the builder groups with no build caps, which belongs with question 5.9.

None of the three is a bead of this design. A bead needs a done-when, and these have none that can be written before there is a week of waits to read. Each is filed on its own, from what the log shows, if it turns out to be needed.

## 5. Open questions

Approved by mckean on 17 Dec 2026 (ask 42494 on yardr-789r) with the document's own pick for every question below, including the count per operating-system user (5.11). In addition, the scratch-file cleanup rule in section 3.2 ("a few seconds old") is replaced in yardr-mqrn by creation under the decision lock (`grant.lock`), so a scan cannot remove a live creator's file between creating and locking it.

### 5.1 Where the queue lives

Options. The pool is files under the user's home, with no server in the path, which is the proposal. Or the queue is in `yardr server`, with a streamed call, the class and priority read from the session's own record so a caller cannot state them, and events for waits and holders in the yard's log.

The files cost the events. Waits show on panes, in `yardr compute list` and in the pool's own log, and not in `yardr events`. The server costs more. A server holds one yard's queue, so two yards on one machine would need a way to share one, which the lock gives them today. Every daily upgrade re-executes the server and drops every wait. A gate in CI has no server. The store, `rpc` and `server` have 1, 19 and 386 lines of room under their ceilings, and the first two would need raises.

I would take the files. Events for waits are a later bead if a week of use shows they are missed (4.11), and a ticket's file already names the session and the bead for them.

### 5.2 The numbers

Options. The default of cores divided by 3 with the count lowered by one per 100 points of load over 100 and set to 1 at pressure 50, which is the proposal. Cores divided by 2 with one fewer per 50 points. Or a fixed 2.

A larger count uses more of the machine and makes the lowering do more of the work. A smaller count leaves cores idle on a quiet machine. On a machine of 8 cores or fewer the default is 2 or less, and a weight-2 holder fills the pool (3.4), so each whole-suite run holds up every other command until it ends. The operator raises the count there. The 100-point step has no measurement behind it. All that 2.1 shows is the loads the waits named, with a median of 166 percent.

I would take the proposal and read `yardr compute list` and the pool's log after a week, since the count is one command to change.

### 5.3 Weights

Options. Weights of 1 and 2, which is the proposal, or every ticket worth 1.

A weight is one more number to teach and to get wrong. Without it a whole-suite run takes a ticket like a one-package run, so with a count of 3 three whole suites run together, which is what the lock exists to stop.

I would take weights.

### 5.4 Whether the lighter gate runs take a ticket

Options. Every gate run takes one, weight 1 for a leaf run and for a run that finds no package to test, and weight 2 for a whole or race run, which is the proposal. Or leaf runs and the checks stay without tickets as today, and only the weight-2 runs queue. Or leaf runs take a ticket and go first in their class.

A run that finds nothing to test still does work. The gate makes its checks over the whole tree before it looks at the selection (3.8), so a change to docs alone formats, vets, builds and runs `staticcheck` over every package. A gate run over one docs file, on 17 Dec with a warm cache, took 75 seconds: 16 in the selection and the whole-tree checks, 57 in the root package's tests. A cold cache costs more, and the gate cannot tell which it has. Under the second option that work is load that nobody counts. I suspect it is a large share of the load in 2.1, and I did not measure it.

Under the first, a light run can wait behind a heavy one. With a count of 3 or more, a weight-1 ticket runs beside a weight-2 holder, so nothing changes from today. When the load has taken the count to 2 or 1, a weight-2 holder fills it, and a docs-only landing waits for the holder to end, which can be a whole race leg, as it did before yardr-57x5 stopped racing it. That is a change from today, when light work never waits on the lock. It is what the bead asks of a busy machine, and it is the price of counting the checks.

I would take the first.

### 5.5 The order

Options. Urgent, then landing, review and build, then arrival, which is the proposal. Arrival alone. Class alone, as the lock has it. Or the bead's full priority, 0 to 3, ahead of the class.

Arrival alone lets a landing wait behind builds that have nothing waiting on them. Class alone leaves an urgent bead's gate behind a stream of landings. The full priority treats P1 as urgent, and the note on this yard's priority 0 route says P1 means important there, not urgent.

I would take the proposal.

### 5.6 The floor on routes

On 18 Dec, card 42751 dropped `machine.load` from all 32 routes instead of raising it; a condition cannot exceed 100, so this yard could not hold a floor above that level.
Options. Edit the 32 routes with a script, `machine.load<80` to `machine.load<400`, keeping the memory and pressure terms, which is the proposal. Or one yard-wide floor setting that every route obeys except the urgent ones, which needs changes in the store and the dispatcher where the room is 1 and 16 lines. Or drop the load term and rely on the tickets with memory and pressure.

Editing leaves 32 copies of one number that drift when someone adds a route by hand. One setting is the better shape and costs raises. Dropping the term leaves nothing to hold session starts when something outside the tickets, such as an uncapped hand-run build or a runaway process, drives the load to 1800 percent. The 400 is a guess.

I would take the edit now with 400, and move to one setting if routes keep being added by hand.

### 5.7 Whether the roles require the command

Options. The starter roles and the depot's own say that any build, baseline or burn over a few seconds runs as `yardr compute -- <command>`, which is the proposal. Or they say it may.

A rule adds words to every brief and is only as strong as an agent's obedience. Advice is ignored.

I would take the rule, with the build caps as the backstop.

### 5.8 Whether a wait counts against a session's age

Options. Take the time a session spends in line off its age, which is the proposal (3.6): when the dispatcher is about to tell a session as aged, or to stop it for its age, it asks the pool how long that session has queued and subtracts that. Or leave `max_age` as it is. `idle` and `still` stay as they are either way, since a wait that prints a line a minute is not idle.

What the evidence says, and what it leaves open. A session is told as aged at 4 hours, and stopped at 8 where the group sets no `grace`, which none does here (2.4). Nothing measures a wait for a ticket, since the yard has never had one. The nearest figure is the lock's. Of the 224 test lines in the notes of the 132 depot beads made in the three days to 17 Dec, 10 lines, from 7 distinct runs, report a wait for the race lock, of 1 to 440 seconds. A run that was stopped while it queued writes no line, so those are the waits that ended well. The 657-minute wait of 2.1 is another thing, a bead waiting for a session to start. It still shows what a machine kept busy for eleven hours does to waiting work, and tickets do not make that demand go away. The same busy hours now show as commands waiting inside sessions, which hold their group's slot while they wait and run on toward the stop.

Leaving the age costs a session stopped in the queue, which loses its place and the work in its hand, and a bead that starts again at the back. The measured waits say that is rare and give no bound on it. The credit costs about ten lines in `internal/dispatch/limits.go` and `Queued` in the pool, which reads a ticket's wait wherever the ticket stands (3.6), and it is a bead of its own (6.6). It does not hide a wedged queue. A holder that is a session counts its own run toward its age, so a command that hangs ends with its session at the stop, and its ticket goes with it. A holder that is no session, such as a command in a person's terminal, has no age. `yardr compute list` shows how long it has held its ticket, and `yardr compute tickets off` gets everyone past it.

I would take the credit. This design moves the machine's backlog into the session, and that move is what makes the age limit matter. A credit that is never needed costs ten lines, and a session stopped in the queue costs a place in it.

### 5.9 Caps for the four groups that have none

This is the operator's file and not this design's, but the design leans on it as the backstop. Options. Give the four groups the same `env_file` of build caps as the others. Or leave them and rely on the load lowering the count.

Without caps a builder's `cargo build` takes every core and the count falls to 1 while it runs. That is the gauge working, and it slows the ticketed commands of every other session.

I would give them the caps.

### 5.10 When to design the record of results

Options. After tickets land, as a design of its own. In parallel now, since it needs only the shape of the command. Or not at all, leaving Go's cache and the once-per-sha rule as the whole of it.

Doing it now spends a design on a thing whose home, the pool or the store, depends on what the pool looks like once built. Doing none leaves every depot that is not Go with no reuse but trust in a note.

I would take it after the tickets land, starting from the list in 4.9.

### 5.11 Whether the count is per user or per host

Options. The pool is under the user's home, so the count is one operating-system user's on the machine. That is the proposal, and it is what the lock does today. Or the pool is in a directory that every user of the host can write, so that one count holds for all of them.

The docs say that every agent of a yard runs as the one user the yard runs as (`docs/crew.md`, `docs/chat.md`). Where one user runs the yards of a machine, the first option is the per-machine count that was asked for. A server yard that `contrib/server-yard` sets up runs as the user's own service units, so it is the same case. The two options differ where two users each run a yard on one host. Each user then has a pool and can fill the whole count, so the host can carry up to twice the commands the number says. The load gauge limits that, since both pools read the machine's load and both counts fall with it.

The second option closes the gap and has costs of its own. The pool's files are the user's alone in this design, mode 0700 and 0600, as the lock's are. A directory shared across users needs a mode and a group. A sticky directory keeps one user from removing the file of another's dead holder, which the scan in 3.2 does. The directory's place differs between macOS and Linux. The isolated yard of `contrib/isolated-yard` and every test that sets `HOME` get a pool of their own from that `HOME`, and would need an environment variable to keep that. And the count file would be writable by everyone on the host. I did not draw those choices here.

I would take the user's pool, and say per user where this design would otherwise have said machine-wide. If a host turns up where two users run yards, the shared directory is the place to start.

### 5.12 Whether a lower class can wait for ever

Options. Strict order, as the proposal has it, which is urgent, then class, then arrival (3.5). Or ageing, where a caller that has waited longer than a set time, say 30 minutes, goes ahead of the fresh callers of every class except urgent, and keeps its class and arrival order among the others that have waited as long. Or a share, where one grant in every few goes to the oldest caller whatever its class.

The lock's comment says landings cannot starve the other runs, because there are only as many as there are approved beads (`.yardr/test`, above `racelocked`). That bounds the landings in line at one moment and not the ones that arrive. The log shows how fast they arrive. In the three days to 17 Dec, 176 beads advanced to `merged` across the yard's depots, 74 of them on 15 Dec and 10 in that day's busiest hour. The assembly group of each depot lands one bead at a time, but there are several groups. A landing that changes code runs the race leg, which weighs 2, so when the load has taken the count to 2 or 1 (3.3) it fills the pool, and every build and review that needs a ticket waits until the landings in line have run. The builds that would add to the stock of landings wait in the same queue, so a run of landings ends when the beads built before it have landed. A run like that busiest hour could keep a build waiting for the whole hour.

Strict order costs a wait that nothing bounds except the run of landings. It costs nothing else, since the queue is a sorted listing and a decision takes its head. Ageing bounds a wait at the set time plus the run in front. It costs a number with no measurement behind it, an order that depends on the clock and not on the names alone, and a landing that can wait behind a build that has aged. `merge-local` gives a landing back the time it waited, so the landing is not failed for that. A share costs a counter in the pool and is harder to explain.

I would take the strict order and read the pool's log by class after a week. A build or a review that waited an hour behind landings would show there, and ageing is then a few lines in the order and one test.

### 5.13 Whether the build caps are part of a stored result's key

Options. The caps are part of the key, as mail 371985 named them. A pass is then served only to a run with the same caps as the one that made it, as well as the same tree, command and toolchain. Or the caps are left out, on the ground that a pass is a pass whatever the parallelism.

With the caps in the key, hits split between groups with different caps. On the yard this was asked on, four builder groups have none and the others cap at 3 (2.5), so a pass made by one kind is never served to the other. The split ends if question 5.9 gives the four the caps. With the caps out of the key, a test that passes at three cores and fails at ten has its pass served to a run at ten. That is the kind of test that fails only under load. The expiry and the audit run of 4.9 exist to catch a pass that has stopped being true, and they would be the only guard.

Nothing is built on this until the second design is written (5.10), so the question can wait for that design. I would put the caps in the key. A key with a part too many only loses hits. A key with a part too few serves a pass that may not hold. The part can be dropped when the numbers show that the loss is large and that no wrong pass was served.

## 6. The beads it would become

In landing order. A bead's title is what it would be called. None of them exists yet.

### 6.1 Add `yardr compute`, a command that runs another command under a ticket from a shared count

Goal. The pool of 3.2, with a held ticket named by the time of its grant, the count file and `yardr compute tickets` of 3.3, the count rule of 3.3 with the reading passed in as a function, weights, order, nesting, signals, the wait lines, the pool's log with the session on each line, and `yardr compute list`.

Where to look. `racelocked` and its comments in `.yardr/test`, for the lessons. The `flock` idiom in `internal/config/config.go` (`DaemonLock`) and `internal/dispatch/quiet.go`. `MachineReport` in `internal/limits`. `internal/peer` for process start times. `internal/cli/session_snooze.go` as a small command to copy the shape of.

Done when. The new package `internal/compute` imports no internal package, and its tests, with a fake reading and fake commands in a throwaway home, show that callers are served by urgent, class and arrival; that a head whose weight does not fit holds up the lighter callers behind it; that a weight is cut to the count; that the count falls with load and pressure and never below 1; that a holder killed with SIGKILL frees its ticket; that a queued caller ends at once on TERM and leaves no file; that a nested call runs at once only while its holder's ticket is held; that the exit status and 128 plus n pass through; that the wait lines print at once and every minute; and that `yardr compute list --json` carries what the text list of 3.1 shows. The count is shared and not a yard's: two callers started with different `YARDR_HOME` and one `HOME` read one count and never hold more between them than it allows, and `off` releases a waiting caller of each yard. `tickets 4` and `tickets auto` are accepted, `0` and a word that is no number are refused, a file edited into nonsense reads as the default with one line, each change adds a line to the log that names who made it, and the line of each ticket that ended names its session. A ticket that is held is named by the time of its grant, and `yardr compute list` reads how long it has been held from that name. Each ticket that ends has a line with when it asked, when it was granted (empty if it never was) and when it ended. That holds for a caller that gave up in line or was killed, whose line whoever finds its file writes, and a ticket that two lines name counts once by its id. The package is in AGENTS.md and in the layers line of `docs/contracts/core.md`. A page of user docs says how to use the command. The gate passes.

Depends on. Nothing.

### 6.2 Take a ticket's class and urgency from the yard, and show the pool in `yardr status`

Goal. The group key `compute` of 3.5; the reads of the session's group and the bead's priority that `yardr compute` makes only when the yard's server answers; and the line in `yardr status`. The count is not here. It is a file of the pool and belongs to 6.1.

Where to look. The `nice` row in `internal/store/configkeys.go`, and `checkPeerGroup` for a one-word key whose values its reader checks. The `MaxSessions` line in `internal/cli/status.go`. `docs/groups.md`.

Done when. `yardr group set <group> compute=review` is accepted and `compute=x` refused; `yardr compute` takes its class and urgency from the group and the bead when the server answers, asks as `build` and not urgent when none does, and never starts one; `yardr status` shows the compute line from the pool, with no server needed; and a raise file for `internal/store` lists the lines. The gate passes.

Depends on. 6.1.

### 6.3 Teach merge-local and pr-ci the wait lines of `yardr compute`

Goal. Every copy reads `compute: wait started at <epoch>` and `compute: waited N s` as well as the lines it reads now, and gives the time back against the landing's deadline from either.

Where to look. `contrib/assembly/merge-local` and `contrib/assembly/pr-ci`, the copies in `packs/starter`, `packs/design`, `packs/website`, `packs/contributors` and `contrib/demo-line/scripts`, and `contrib/assembly/signal_test.go`.

Done when. The assembly's tests give the lock time back from either spelling, the six copies of `merge-local` are identical, and the operator has applied the line (`yardr line apply`) so that the installed copy reads both.

Depends on. 6.1, for the words. It lands before 6.4.

### 6.4 Run the gate's lock and holds through `yardr compute`

Goal. Delete `racelocked`, `--race-queue`, `--hold`, `YARDR_RACE_HELD` and the `race.*` files. Ask for one ticket per run once selection says what it needs (3.8): weight 2 for a race leg and a whole plain run, and weight 1 for every other run, a run that selects no package included, since `built` makes its checks first. Run without a ticket, with one line, where `yardr` is absent or has no `compute`. Replace `quietRaceLock` with a call that takes all the weight. Sort the lock's tests as below. Update `docs/testing.md`, `.yardr/depot.md` and the flows that name the lock, and lower the `filesizes` row of `.yardr/test`.

Where to look. `racelocked`, `again`, `built`, `pick`, the `--race-queue` and `--hold` entries and `lockplain` in `.yardr/test`; `quietRaceLock` in `internal/dispatch/quiet.go` and, in `internal/dispatch/quiet_test.go`, the row that checks `YARDR_RACE_HELD` and the lock's place under `HOME`; the lock's tests in `yardtest_test.go`; `docs/testing.md`.

The lock's tests. There are 19 in `yardtest_test.go`, about 2,700 lines with their helpers, and they are about two things.

Nine are about the queue itself. Their cases move down into `internal/compute`, or into `internal/cli` where they are about what the command prints, over a throwaway home and with a child process only for the signal cases. They are `TestYardTestRaceLockIsTheYards` (the modes of the pool's files), `TestYardTestRaceLockDiesWithTheRun`, `TestYardTestRaceLockServesWaitersInOrder`, `TestYardTestRaceLockTermDuringTicketCreationLeavesNoQueueFiles`, `TestYardTestRaceQueueView` (which becomes `yardr compute list`), `TestYardTestHoldRunsTheCommandUnderTheLock`, `TestYardTestHoldKeepsTheCommandsStatus`, `TestYardTestHoldInsideAHoldTakesNoTicket` and `TestYardTestHoldTermWhileQueuedStopsItAtOnce`, about 1,100 lines together. The case of `TestYardTestRaceLockServesWaitersInOrder` in which `ps` dies without an answer (yardr-5766) has no successor, since the pool judges no pid from `ps`.

Nine are about what the gate asks for, or how it runs a step. They stay in the root suite, which is where the gate is tested, and run over a stand-in `yardr` on the path that records its arguments and then runs the command after `--`. They are:

- `TestYardTestRaceLegWaitsForTheLock`: a race leg asks for weight 2 in the class `landing`.
- `TestYardTestWholePlainPathsQueue`: go.mod and a stray file ask for weight 2, and the conformance mark reaches the inner run.
- `TestYardTestLeafPlainRunTakesNoTicket`: it turns round, so that a leaf run asks for weight 1, and a new row shows that a run over a docs-only change, which selects no package, asks for weight 1 too.
- `TestYardTestHeldWholePlainRunNeverQueues`: under `YARDR_COMPUTE_HELD` the gate asks for nothing.
- `TestYardTestWholePlainThreshold`: unchanged, since it probes `wholeplain`, which this design leaves alone.
- `TestYardTestBudgetRerunSharesTheRaceHold`: the re-run shares the leg's ticket, and its stand-in `perl` becomes the stand-in `yardr`.
- `TestYardTestRaceLockTermToQueuedGateStopsItAtOnce`: a TERM to a gate queued behind a held ticket ends it within 2 seconds and leaves no ticket.
- The two `TestYardTestRaceLegLockDiesWithOrphan` tests: an orphan that holds the output open keeps neither the run nor its ticket. They pin the gate's `runlogged`, so the builder reads them first and moves only what proves to be the queue's.

One new test in the root suite runs the gate against the built `yardr` with a ticket held by the test, and sees the wait lines and the run after the release, as `TestYardTestRaceLegWaitsForTheLock` does today with a lock. The last of the 19, `TestYardTestWholePlainRunsSerialize`, goes, because its two halves have homes. The pool's tests show that two weight-2 tickets never overlap, and the gate's test of weight 2 shows that a whole plain run asks for one.

Done when. The gate passes, with the tests sorted as above. `yardtest_test.go` is shorter by the nine that move and the one that goes, which is about 1,200 lines, and `.yardr/test` by about 500. A gate run over a docs-only change asks for a ticket of weight 1, and the stand-in's record shows it. In an isolated yard a landing queues behind a held ticket, prints the new wait lines, and `merge-local` gives them back. With the count set to `off` the gate runs as if there were no queue.

Depends on. 6.1, 6.2 and 6.3, with 6.3 applied on the yard.

### 6.5 Tell roles and depots to run heavy commands under `yardr compute`

Goal. The starter roles and the flows say, as question 5.7 is answered, that a build, baseline or burn over a few seconds runs as `yardr compute -- <command>`, and the docs show `yardr depot test <depot> 'yardr compute -- <command>'` for a depot with no gate of its own.

Where to look. `packs/starter/roles/builder.md` and `reviewer.md`, `.yardr/flows/default/review.md`, `docs/line.md`, `docs/configuration.md`.

Done when. The pack's tests pass with the new words, and a reader of the starter line finds the rule in the builder's and the reviewer's roles.

Depends on. 6.1.

### 6.6 Take a session's queued time off its age

Built only if question 5.8 is answered with the credit.

Goal. `Queued` in `internal/compute`, the time a session has spent in line, added up over its waiting, held and ended tickets as the table in 3.6 reads them, with a stretch that two waits share counted once. `limits` in the dispatcher calls it for a session whose age, uncredited, has reached the limit or the cap, and takes the result off the age.

Where to look. `limits` in `internal/dispatch/limits.go`, where `ranFor` is held against `age`, `grace` and the hard cap of twice `age`; the held names and the log of 3.2 and 3.6. `internal/dispatch` has 16 lines of room, and 6.4 gives some back by shortening `quiet.go`.

Done when. A test over a stand-in pool, with a limit of 4 hours and a clock the test moves, shows that a session that has queued 3 of its 5 hours is not told as aged at 4 hours and one that has not is. The same test shows each place a wait can be read. A ticket in `waiting/` counts up to now. A ticket in `held/` counts what it waited and not the time it has held the ticket, and the age is checked while the command still holds it. A ticket that ended counts from its line in the log, one that was given up in line counts to its end, and one cleared as dead counts once even when two lines name it. Two tickets that waited at the same time count once. The hard cap counts the same way. A session that never ran `yardr compute` is judged as it is today. A test in `internal/compute` has the pool grant a real ticket and reads `Queued` at each of the three places, so that the dispatcher's read cannot drift from what the pool writes. A pass reads the pool for no session whose uncredited age is under the limit. `internal/dispatch` stays under its ceiling. The gate passes.

Depends on. 6.1. It lands before 6.7, the step that lets sessions start into a queue.

### 6.7 Raise the routes' load condition to a floor

On 18 Dec, card 42751 removed `machine.load` from the 32 routes and kept `machine.mem<90` and `machine.pressure<50`, because route conditions are capped at 100 and compute tickets pace heavy commands.
Goal. Apply the answer to question 5.6 to the yard's routes, and update the examples in `docs/groups.md` and the sentence in `.yardr/depot.md`.

Where to look. `yardr route list` and `yardr route set`; `judge` in `internal/store/routequota.go` and its tests.

Done when. No route of the yard carries `machine.load<80`; a test that feeds the condition a load of 250 shows the bead starting and one of 450 shows it held; and the docs say the new number.

Depends on. 6.4 having landed on the yard, so that the gate is ticketed before the guard comes down, and 6.6 where question 5.8 is answered with the credit, so that a session that starts into a queue is not aged out of it.

The design of a record of results (question 5.10) is not one of these beads, and neither are the three things that 4.11 leaves until a week of use has shown which is missed.
