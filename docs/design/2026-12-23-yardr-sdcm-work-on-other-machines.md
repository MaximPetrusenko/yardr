# A yard whose work runs on more than one machine

Design yardr-sdcm, proposed 2026-12-23. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

A *yard* is one installation of yardr: one store, one server and one daemon. A *depot* is a repository its work is done in, a *bead* is one piece of work, and a *group* is who works a stage of a bead's life: agents, a script or people. A *session* is one group working one bead in one stage. A *gate* is a depot's test command, here `.yardr/test`. A *landing* is the run of merge-local that tests a bead's commit and puts it on the base branch. A *harness* is an agent program, such as Claude Code or Codex. herdr is the program that runs agents in terminal panes on the yard's machine.

## 1. The question

mckean asked in mail 378155 (18 Dec 2026): "Right now yardr is deployed on a single VM or machine that has to do everything. Could there be an architecture that works in a more distributed way, and what would that look like?" He narrowed it the same day in mail 378175, as the yardmaster's note 42994 on the bead quotes it: "on-demand, serverless — being able to offload work into non-persistent compute". So the design is for capacity, and for jobs that start, do one thing and vanish. The note asks for five answers (sign-ins, the agent's way back to the yard, what replaces a watched pane, cold caches, what cannot go) and proposes an order to check: gates first, then headless agents.

**The answer in short.** Yes, without spreading the yard itself. The store and the daemon stay on one machine, and two kinds of work leave it: first the test run of a landing, then whole agent sessions as throwaway jobs. In both, a script on the yard's machine sends the work out and brings the result back, so no job talks to the yard. Landings go first because that step is small and falls back to today's run, not because they are the largest load: they are about a third of it. Three in four of depot yardr's landings are of beads that had a security review, so the step is worth building only where the test machine works from a private copy of the repository (question 5.3). The measurements do not show that agents fill this machine, so the second step is a trial.

## 2. What exists today

### 2.1 What fills the machine

The machine is a 10-core Mac with 24 GB of memory. Heavy commands queue for *compute tickets* (`yardr compute`, docs/compute.md). The yard's count is the default, a third of the cores, so three; a landing takes two. Three is a ceiling: the queue lowers the count to two at 200% machine load and to one at 300%, or under memory pressure. The table counts the ticket log, `~/.yardr/compute/log`, from its first line on 17 Dec at 17:24 to 22 Dec at 23:59: 126.6 hours and 2,004 finished commands. "Held" is the hours a command held its ticket, rounded. Load by a command that took no ticket is not in it.

| depot | landings | gates of builders and reviewers | other commands | all | share |
|---|---|---|---|---|---|
| yardr | 11.4 h | 15.9 h | 7.5 h | 34.8 h | 48% |
| footplate-ios (Xcode, simulator) | 2.4 h | 7.9 h | 7.1 h | 17.4 h | 24% |
| footplate (Rust, desktop) | 1.5 h | 4.9 h | 3.4 h | 9.7 h | 13% |
| footplate-android (Gradle) | 0.9 h | 3.0 h | 3.8 h | 7.6 h | 11% |
| the rest | 0.4 h | 0.1 h | 2.2 h | 2.6 h | 4% |
| all | 16.6 h | 31.6 h | 24.0 h | 72.1 h | 100% |

A run counts as a landing here when its bead stood in `approved` as it asked for the ticket. The log's own class `landing` is wider: it also holds the landing runs that builders and reviewers start themselves, which are under gates, and the scheduled whole-suite runs (the *quiet runs*), which are under other commands.

- **Landings are about a third by weight.** Counted by the tickets they hold, landings are 29.7 of 92.5 ticket-hours (32%), and the gates of builders and reviewers about 34 (37%). Depot yardr's 90 landings alone are 21.6 (23%).
- **Most of those landings are security-relevant.** Of yardr's 90 landings, 69 were of beads that came to `approved` from `review-security`; they are 18.6 of the 21.6 ticket-hours. Only 19 came by `done-safe`, the reviewer's word that the change touches nothing security-relevant; they are 3.0. Six of the week's landing-class runs in the depot were of beads with a security label, so the label says little.
- **Others often wait behind a landing.** All commands together waited 14.4 hours for a ticket, and a landing held one during 8.6 of those hours (60%). That is overlap, not proof of cause.
- **The count was often below three.** The log does not record the count in effect. It can be inferred in part: somebody was waiting during 9.8 hours, and for 4.3 of them every waiting command would have fitted under three tickets, so load or memory had lowered the count.
- **The queue is a matter of bursts.** No ticket was held for 73.6 of the 126.6 hours, and three commands ran at once for 2.3. Of the commands, 194 waited over a minute and 65 over five. 22 Dec alone had 9.7 of the 14.4 hours, and 30 of yardr's landings.
- **Beads wait for the machine less than they did.** In the seven days to 23 Dec, 80 beads waited 32.6 hours in total because a route's condition on the machine did not hold (`quota_wait` events, cause `machine` or `machine_held`, to the next claim). The 46 beads of 16 and 17 Dec account for 22.3 hours, and the 34 since for 10.5. Two things changed in between: compute tickets landed on 17 Dec, and on 18 Dec the yard dropped the load condition from its routes (yardr-789r, section 5.6). The events do not say how much each did.
- **Agents hold sessions, not processors.** In the same week herdr sessions ran for about 238 hours, up to six at once. The commands that were neither landings, quiet runs nor pull-request checks, nearly all of them the sessions' own, are about 52 of the 72.1 held hours above. A three-minute sample of processor time on 23 Dec around midnight, with two or three sessions running, gave the harness programs themselves 0.2 cores and gates and builds 0.5. The largest user in it was yardr's own: the server process took 1.2 cores in a 45-second reading, against about 0.03 on average over the three and a half days it had run. I did not look for the cause. In one reading, single harness processes held 70 to 550 MB of memory. The sample is too short and too quiet to rest a decision on.
- **Emulators are not the bulk.** Commands whose text names an emulator, simulator, Xcode or Gradle held 1.2 hours. The iOS gate, which drives the simulator inside a script, is in the footplate-ios row.

The yardmaster's impression, gates and not agents, holds. "Emulators" holds only as the iOS depot's quarter.

`yardr settings get max_sessions` is 4 on this yard. Every session of an agent or script counts against it, whatever its script does (`RunsHere`, `internal/store/routing.go`). That setting and the groups' own limits, not the processor, decide how many agents run.

### 2.2 What the same tests take elsewhere

`.github/workflows/ci.yml` already runs `YARDR_LANDING=1 sh .yardr/test` on every push to main, on GitHub's Linux runners. The last 100 runs of the whole workflow on main took 15.6 minutes at the median and 19.2 at the 90th percentile; 98 passed. The job that runs the gate took 12.6, 16.0 and 19.7 minutes in the three runs I opened. A yardr landing on the Mac held its ticket for 7.3 minutes at the median and 12.8 at the 90th percentile. The two are not the same work: CI runs the whole suite on four cores, and a landing runs the selection for its change on ten.

GitHub's documentation, read on 23 Dec 2026, says: a standard Linux runner has 4 cores and 16 GB for a public repository, and 2 cores and 8 GB for a private one ([runners](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)). Standard runners are free for public repositories, and the free plan runs 20 jobs at once, 5 of them macOS ([limits](https://docs.github.com/en/actions/reference/limits)). A private repository pays $0.006 a minute for the 2-core Linux runner and $0.062 for macOS, beyond what its plan includes ([prices](https://docs.github.com/en/billing/reference/actions-runner-pricing)). Larger Linux runners cost $0.012 a minute with 4 cores, $0.022 with 8 and $0.042 with 16, are billed for public repositories too, and need the Team or Enterprise Cloud plan. The organization that holds these repositories is on the free plan. Of the depots above, yardr, footplate and footplate-ios are public; footplate-android is private.

### 2.3 The mechanisms this can stand on

- **The landing script.** `runtest` in `contrib/assembly/merge-local` runs the gate as a child process and reads its exit: 0 lands, 2 holds the bead, anything else sends it back with the failing tests. Where the test setting is a file's path, it runs the base's copy, so a branch cannot edit its own judge. It takes the ticket itself, weight 2, around the whole command. A command that only waited for another machine would therefore hold two of three tickets while doing nothing.
- **The record of the security review.** A reviewer reports `done`, which sends the bead to `review-security`, or `done-safe`, which sends it straight to `approved`. The choice is the reviewer's, by the list in `.yardr/flows/default/review.md`, and the store refuses `done-safe` for a diff that touches a path in `.yardr/security_paths` (docs/flows.md, "done-safe and the security paths"). No label is set. What remains is the bead's `advanced` event, with the stage it left and the outcome, which `yardr events --bead <id> --kind advanced --json` prints. In the flow that governs depot yardr, `default` (`yardr flow show yardr`), that event is the move into `approved` itself, `review` to `approved` on `done-safe`: 31 such moves in the eight days to 23 Dec. Over all depots, every one of the 754 `done-safe` reports in the 60 days to 23 Dec was that same move.
- **The public line, which lands another way.** A bead pinned to the flow `yardr.public` goes from `review-post` to `ciwait` on `done-safe`, and from there to `approved` on `done`, so its move into `approved` does not say how it was reviewed. That line has no use for step one: `open-pr` publishes the branch before any review, `pr-ci` runs the tests in `ciwait`, and `merge-pr` lands it, not merge-local (docs/line.md, "The public line"). In those 60 days no bead was on it.
- **The exec runner.** `internal/runner/exec.go` runs a group's `cmd` for a bead, with the depot, base and branch in its environment. The script ends the stage with `yardr bead done`. A script that ends without an outcome counts as a died session, is retried, and holds the bead after three.
- **A run started by hand on a branch.** footplate's `.github/workflows/linux.yml` is started on a bead's branch with `gh workflow run`. That is this proposal's first step, done by hand.
- **A branch that comes back.** `contrib/byhand/take-branch` moves the local `yard/<bead>` to a fetched head, by fast-forward only, after checking it descends from the commit the work started at.
- **One-shot calls of a harness.** `harnesses/claude.yaml` and `harnesses/codex.yaml` name them (`one_shot`: `claude -p`, `codex exec`). Today only setup and doctor use them.
- **No credential for one session.** A device token (`internal/store/devices.go`) is a person's: every call made with it is made as that person (docs/api.md, "Over the network"). Its list of calls has `AddNote` and `MoveBead`, and no `bead done` as the bead's agent. An agent holding one would pass for the person.

### 2.4 One store, one daemon

`store.Open` (`internal/store/store.go`) opens a bbolt file under an exclusive lock and gives up after a second with `ErrLocked`. One server process owns it. The daemon holds a lock of its own (`DaemonLock`, `internal/config/config.go`). A session's handle names things of one machine: a process id and start time for a script, a pane for an agent. `Exec.Alive` looks that process id up in the local process table and answers "gone" when it is not there.

## 3. The proposal

### 3.1 Step one: a landing's tests run elsewhere

merge-local gets one option, set in the group's `cmd` as its others are: `YARDR_TEST_ELSEWHERE=<script>`. Where it is set and the run is a landing on the depot's base, merge-local runs that script before it asks for a ticket, in the bead's worktree, with the commit under test, the base commit and the bead in its environment. The script's exit decides:

| exit | meaning | what merge-local does |
|---|---|---|
| 0 | the gate passed on exactly that commit | lands it, as after a green local run |
| 1 | the gate ran and failed | sends the bead back with the output, as today |
| 75 | no verdict: no runner, no network, a cancelled run | runs the gate here under a ticket, as today |

Any other exit is read as 75. An outage elsewhere therefore costs time and never holds a bead. Without the option nothing changes.

**Which beads may go.** A commit sent to a public place is published before it lands, and a security fix must not be. merge-local therefore asks the review's own record and no label: it runs the script only where the bead's last move to `approved` carries the outcome `done-safe`. Every other bead is tested here: one that passed `review-security`, one moved to `approved` by hand, one in a flow without `done-safe`, and one whose events cannot be read. This covers both halves of the review rule, the listed paths and the reviewer's judgment.

The rule reads one event, the newest move, so a flow that puts a stage between the review and `approved` never satisfies it, whatever the review said. That holds for `yardr.public`, if one of its beads ever reached merge-local, and for the starter pack's flow, where a person's yes (the stage `clear`) stands in between. Those beads are tested here. I would not look further back for the review's outcome: the script would have to know which stages of each flow may stand between, and a mistake there publishes a security fix, while a mistake in the narrow rule costs a local run.

A second option, `YARDR_ELSEWHERE_PRIVATE=1`, says that the place is private and lets every bead go. The script then checks that this is so.

The first such script is `contrib/elsewhere/gate-actions`:

1. It pushes the commit to a branch of its own, `yard-gate/<bead>-<short sha>`, never by force, in the repository that `YARDR_GATE_REPO` names. Where that is a private copy, it brings the copy's base branch up to date first. With `YARDR_ELSEWHERE_PRIVATE=1` it asks GitHub for the repository's visibility before it pushes anything, and exits 75 unless the answer is private.
2. It starts the workflow `landing-gate.yml` with `gh workflow run --ref <base branch>` and passes the commit as an input. The workflow file is then the base's and not the branch's, which keeps today's rule that a branch cannot edit its judge. The workflow checks out the commit and runs the base's copy of the gate with `YARDR_LANDING=1` and `YARDR_BASE` set.
3. It finds its run by a random word in the run's name and waits. If no runner has taken the job in five minutes, it cancels the run and exits 75.
4. It prints the failed step's log, or the gate's own `test:` line, then deletes the branch.

The workflow has read access to the repository and no secret, and it restores build caches without saving any: it runs in the base branch's cache scope, which in the public repository the release build also reads. The token that starts it is in the group's `env_file`, limited to that repository's contents and actions.

What a person types, once:

```text
$ yardr group set yardr-assembly cmd='YARDR_LAND=squash YARDR_PUSH=origin YARDR_TEST_ELSEWHERE=~/.yardr/scripts/gate-actions YARDR_GATE_REPO=example/web-gate YARDR_ELSEWHERE_PRIVATE=1 ~/.yardr/scripts/merge-local'
```

And what the landing's log then says:

```text
== the landing run on yard/web-ab12 at 3f9c2a1: elsewhere, by gate-actions
elsewhere: run 51147402023 on ubuntu-latest, started after 14 s
== landed web-ab12 on main at 3f9c2a1
```

Without the private option, a bead that had the security review says why it stays:

```text
== the landing run on yard/web-cd34 at 81b07de: here, since web-cd34 was not approved by done-safe
```

**What it buys and costs.** With a private copy it frees at most the 21.6 ticket-hours of yardr's landings, 23% of the total. In the public repository, with `done-safe` beads alone, it frees at most 3.0, or 3%. Each landing probably gets slower, by up to about eight minutes if a 4-core runner takes as long as CI's whole suite does. A depot lands one bead at a time, so 30 landings, as on 22 Dec, would fill about 8 hours instead of 4. The race detector would also run on Linux alone. A break that only a Mac shows would then have to be caught by the builder's and reviewer's gates, which stay on the Mac and run without the race detector. Questions 5.2 and 5.3 are about these trades.

### 3.2 Step two: an agent's session as a job

A *job* is a container that exists for one session. It gets a directory in and gives a directory back, and it never calls the yard:

| in | out |
|---|---|
| `brief.md`: the role, the bead as `yardr prime --bead` prints it, and the job's own rules | `note.md`: the note for the bead |
| `start`: the depot's clone address and the commit to start from | `outcome`: one word, an outcome the stage offers |
| `in.bundle`: the bead's branch so far, on a second round | `out.bundle`: the commits made, as a git bundle (commits packed in one file) |

An exec group works the stage. Its script, `contrib/elsewhere/job`, builds the input, starts the job, copies its output to the session's log and waits. It then checks the bundle the way take-branch checks a branch, moves `yard/<bead>`, writes the note and reports the outcome. A job with no valid result ends the script without an outcome, so the existing retry and hold apply. The next stage finds the branch where it expects it: a reviewer's session makes its worktree from `yard/<bead>`, as it does after take-branch.

This differs from the note, which had the job push its branch and call the yard with a session token. A bundle needs no push credential, and GitHub cannot limit a token to one branch. A script that speaks for the job needs no new kind of token, no open port and no change to `internal/rpc`. The job's one secret is its model credential, plus read access where the repository is private. The price is that the job cannot ask a question midway or read a note written meanwhile. It ends with the outcome `question` instead.

Where the job runs is a small program with five verbs, which the script calls: `start <dir>` prints an id, `status <id>` prints `queued`, `running` or `ended`, and `logs`, `fetch` and `stop` take the id. The first backend is Docker on the yard's own machine, which offloads nothing but lets the whole path be tested. The second is remote (question 5.5).

```text
$ yardr group add away-builders --runner exec --limit 1 --set timeout=2h \
    --set cmd='YARDR_JOB_ON=~/.yardr/scripts/job-docker YARDR_JOB_KIND=claude ~/.yardr/scripts/job'
$ yardr route add --stage new --depot yardr --label away --originator mckean --group away-builders
```

The `--originator` is needed. A route whose first group is a script takes every person's beads by default, because scripts burn no subscription, and this one does.

### 3.3 The five questions

**Sign-ins.** The premise that a fresh job can only use an API key is wrong for Claude. Claude Code's documentation offers `claude setup-token`, a one-year token for "CI pipelines, scripts, or other environments where interactive browser login isn't available" ([authentication](https://code.claude.com/docs/en/authentication)). The terms page limits it: subscription sign-in is for "ordinary use of Claude Code", and developers may not route requests through plan credentials "on behalf of their users" or "collect, store, or intermediate" them ([legal](https://code.claude.com/docs/en/legal-and-compliance)). I read that as allowing an operator's own token, in their own job, for their own beads, with the unmodified program. A hosted yard is not ruled out: the same page allows running Claude Code "in hosted sandboxes or other agent infrastructure" under the commercial terms, with the program unmodified, provided that "each end user must authenticate with their own" API key, subscription or cloud provider credential. What I read it as ruling out is one person's subscription token working another person's bead. So a job must take the credential of the bead's originator, and the route in 3.2 admits one originator. That is a reading and not legal advice. OpenAI recommends API keys for automation. It allows a stored ChatGPT login on trusted private runners, one copy per serial stream of jobs, and says not to use that for public repositories ([Codex in CI](https://developers.openai.com/codex/auth/ci-cd-auth)). I did not read the other providers' terms.

On an API key the work is paid by the token. The Claude sessions of the measured week would have cost about $790 to $930 at [list price](https://platform.claude.com/docs/en/about-claude/pricing), depending on which cache-write price applies. A typical build session is about $2.50 on Sonnet and twice that on Opus.

**The way back.** The script on the yard's machine, as above. A token per session over the edge is left out (section 4).

**No watched pane.** The dispatcher's ways to look into a session (`Tailer`, `Nudger`, `DialogReader` and the rest, docs/contracts/runner.md) are herdr's alone. The exec runner has none of them. For a job:

| today, in a pane | in a job |
|---|---|
| stall detection reads the pane | the job's output goes to the session's log; the script stops a job that prints nothing for 15 minutes, and the group's `timeout` bounds it all |
| a nudge types a line | none: the job is stopped and the bead is tried again |
| a dialog becomes a card for a person | none: a one-shot call has nobody to answer, so a refused permission shows in the log and the job ends |
| tokens are read from the transcript | the harness's own final report, written into the note; `yardr route report` does not count it |

**Cold caches.** A container starts with nothing built. The image holds the toolchain and the depot's downloaded modules and is rebuilt when those change. Compiled output comes from the backend's cache where it has one. CI's times above include restoring Go's cache. I have no figure for a cold agent session, and the trial must measure it.

**What cannot go.** iOS builds need macOS, so 24% of the held hours stay. GitHub's macOS runners exist, but the three latest `ci-macos` runs all failed after 15 minutes because no Mac was free ("The job was not acquired by Runner of type hosted"). The Android emulator could go: GitHub documents hardware acceleration for it on Linux runners, and that depot's gate needs no emulator at all. footplate's gate could run on Linux but would test the Linux half of its code, not the Mac half the yard ships from.

### 3.4 Which design owns the runner

This one owns the job: what goes in, what comes out, the five verbs and the script. yardr-f67b (yardr on Kubernetes) keeps what is Kubernetes': a backend of those verbs, an image per stage, node types, preview deploys and a yard from config.

yardr-f67b is still in backlog, and its body asks its design to say "what a k8s runner adds and where it lives (internal/runner beside herdr/exec/peer), including how the worktree goes in and the branch comes out". Drafted as it stands, it would decide the job a second time. Once this design is approved, and before yardr-f67b is drafted, that point should read: "(2) a Kubernetes backend for the job of yardr-sdcm: how `start`, `status`, `logs`, `fetch` and `stop` map to a pod, and what the job's contract lacks for it. What goes in, what comes out and where the script lives are decided in yardr-sdcm." Its point 1, the smallest version on an exec group, then starts from the same script. A note on yardr-f67b says this is proposed; its body is the yardmaster's to change.

If a runner in Go beside herdr, exec and peer is ever needed, it belongs here too. It is not cheap today: docs/contracts/runner.md counts 78 places in the store and the dispatcher that write a runner's name out.

### 3.5 The order

The note's order stands, landings and then agents, if the operator gives landings a private place to run (question 5.3). It stands because step one is small, falls back to today's run and proves the way to GitHub that step two uses. If only `done-safe` beads may go, step one is not worth its script, and step two goes first. Two things change. Builders' and reviewers' gates do not follow landings automatically: they are short (188 seconds at the median for yardr's builds), an agent waits on each, and every one would publish an unreviewed branch. And agents are a trial with one group and a limit of 1, because the numbers do not show that they fill the machine. Moving a builder does also move its gate, and yardr's gates of that kind are 15.9 held hours, so the trial has something to win.

## 4. Left out

- **Linked yards as the answer.** Federation works today: a group with the runner `peer` hands a bead to another yard (docs/groups.md, "Peer groups"), and its sessions do not count against `max_sessions`. But the other yard is a second machine that stays up, with its own store, crew, sign-ins and upgrades. That is the opposite of compute that vanishes. It also lacks a preset without a crew, routing by the other yard's load, and one thread for notes across the link. It remains the right shape for people in several places, or a second Mac for iOS. In the measured week it carried one bead.
- **A compute server.** The ticket pool is a directory under one user's home, and its design says a pool shared by machines "would need a server of its own" (yardr-789r, section 4.6). It never moves a command or a commit. Step one gets the same result for landings, with no server.
- **Agent panes on other hosts.** Every host would need herdr, sign-ins and a copy of the files, and a network break in mid-session would have to be told from a dead agent. A job has no such middle state: it returns a result or it does not.
- **Several daemons on one store: refused.** The store's lock admits one process, so a second machine could not open the file. If daemons shared the store through its server instead, each would judge the other's sessions with its own process table. `Exec.Alive` would answer "gone" for a script running on the other machine, and the daemon would end that session and start the bead a second time. Making it safe means a machine name on every session, leases that expire, and a rule for a machine that comes back. It would also gain nothing here, since no measurement shows the daemon to be the limit.
- **A second machine that takes over when the first fails.** This design does not make the yard more available. Backups of the store are what exists.
- **A token per session, and live notes from a job.** It needs a new credential, a class of calls for it on the listener, and a rule for when it ends. Worth it only if the trial shows jobs often ending in `question`.
- **Splitting a landing's tests over several runners.** It might win back the lost minutes, but it changes the gate itself. It follows step one's figures.

## 5. Open questions

### 5.1 Which pain leads?

- (a) Capacity. This design as it stands.
- (b) One machine failing. None of this helps. The work would be a standby that restores the store's backup, as a design of its own.
- (c) People in several places. Linked yards are the start, and their gaps come first.

Mail 378175 already answers (a), and this document is drafted on that answer. The bead asks for the pick to stand here, so this is a confirmation: only (b) or (c) would change anything, and either would replace this design.

### 5.2 May a landing take longer to free the Mac?

- (a) Yes. Costs up to about eight minutes a landing on a 4-core runner, and the race run on a Mac.
- (b) No. Landings stay, and step two goes first.

I would take (a) for one week and compare.

### 5.3 Where may a commit be tested before it lands?

In a public repository, `yard-gate/…` shows a commit some minutes before it lands, and shows one that then fails for as long as the repair takes.

- (a) In the public repository, for `done-safe` beads alone. Free, and nothing security-relevant is shown early. It moves 19 of the week's 90 landings and 3.0 of their 21.6 ticket-hours.
- (b) In a private copy of the repository, for every bead. It moves all 90. On the free plan the runner has 2 cores, half of what CI's 12.6 to 19.7 minutes were measured on, so a landing could take 25 to 40 minutes; that is an estimate, not a measurement. With 4 cores, at $0.012 a minute, the same 12.6 to 19.7 minutes cost $0.16 to $0.24 a landing, or $14 to $22 for the 90. That needs GitHub's Team plan, whose price I did not read.
- (c) In the public repository, for every bead. Free, and it moves all 90, but a security fix is public before it lands. I would not take this.

I would take (b) with 4 cores. If the plan is not wanted, I would leave step one out and start with step two, since (a) alone frees 3% of the ticket-hours. Whichever is picked, merge-local's own default is (a)'s rule, so a missing setting publishes nothing security-relevant.

### 5.4 Which model credential may a job hold?

- (a) An API key with a spending limit. Clean under both providers' terms, and paid by the token.
- (b) The operator's Claude token from `claude setup-token`. No extra bill, and it draws on the same weekly window. It is a one-year credential to the account, inside a container that runs code an agent wrote.

I would take (a) for the trial. A leaked key with a limit costs a known sum.

### 5.5 Where do jobs run?

- (a) GitHub Actions, in a private repository made for it. A public repository's logs would show every brief. About $0.24 for a 40-minute session on 2 cores. Whether GitHub's terms allow agent jobs there was not read.
- (b) A container service billed by the second. More choice of size, one more account and bill. None was compared.
- (c) Kubernetes, through yardr-f67b. Only where a cluster already exists.

I would take (a) if its terms allow it, since step one already uses it.

## 6. The beads it would become

None is filed. In the order they would land:

1. **Let merge-local ask another machine for a landing's tests.** Goal: the option of 3.1 with its exits, before the ticket is taken; a wagon of a train never uses it, and without `YARDR_ELSEWHERE_PRIVATE=1` neither does a bead whose last move to `approved` was not `done-safe`. Look at `runtest` and its caller in `contrib/assembly/merge-local`, `yardr events --kind advanced`, the packs' copies and `contrib/demo-line`'s, and docs/line.md section 4. Done when tests with a stand-in script show each exit's result, that no ticket is held while the script waits, that a stop of the session stops the script, and that the copies agree. The tests of the guard show that the script is not started for a bead with no label that came from `review-security`, for one moved to `approved` by hand, for one approved by `done-safe`, sent back and then approved through `review-security`, for one that `review-post` sent on by `done-safe` and `ciwait` then approved by `done`, and for one whose events cannot be read; that it is started for a `done-safe` bead; and that the private option starts it for all of them.
2. **Run a landing's gate on GitHub Actions (`contrib/elsewhere/gate-actions`).** Depends on 1. Goal: the script and `landing-gate.yml` of 3.1. Look at `.github/workflows/ci.yml`, `contrib/assembly/pr-ci` for scoped tokens, `contrib/github-standin`, and `upgradeScriptSources` in `internal/cli/upgrade_scripts.go`. Done when tests against a stand-in `gh` cover green, red, no runner, a cancelled run, a stop, and a repository that is said to be private and is not, where nothing is pushed, and one real run on a throwaway commit is linked in the note.
3. **Compare a week of landings elsewhere with the week before.** Depends on 2 and on the operator's setting. Goal: decide whether it stays. Done when a note gives, for both weeks, landing minutes at the median and 90th percentile, ticket-hours held, hours waited, runs that fell back, and red runs that were green on the Mac.
4. **Run a bead's stage as a job in a container (`contrib/elsewhere/job`, `job-docker`).** Independent of 1 to 3. Goal: the job of 3.2, its five verbs and a page for them in `docs/`. Look at `contrib/byhand/take-branch`, docs/groups.md "Runners", and `one_shot` in `harnesses/`. Check how a one-shot Claude session handles permissions inside a container. Done when a stand-in harness in Docker takes a bead from `new` to `review` in an isolated yard, and tests cover a missing outcome, an outcome the stage does not offer, a bundle not built on the start commit, a silent job and a stop. The 15 minutes of silence are a setting of the script in seconds, so the test of a silent job sets one second and waits for the stop, not for the window.
5. **Run jobs on the remote backend picked in 5.5, with an image for depot yardr.** Depends on 4. Done when a real bead goes through it, and the note gives its cold start, minutes and cost.
6. **Try ten beads on `away-builders`.** Depends on 5. `max_sessions` goes from 4 to 5 for the trial, since the waiting script counts as a session. Done when a note compares them with ten local builds of like size: minutes, cost, rounds of review, and how many ended in `question` or died.
7. **Do not count a session that waits for a job against `max_sessions`.** Depends on 6 saying jobs stay. Goal: a group setting that `RunsHere` respects, in place of the raised number. Look at `internal/store/routing.go` and the store's line ceiling (docs/contracts/core.md). Done when a test starts a job at the cap.

Besides these, yardr-f67b's point 2 is reworded as 3.4 says, before that bead is drafted.
