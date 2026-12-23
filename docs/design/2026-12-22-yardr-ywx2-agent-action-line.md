# What an agent is doing on a bead: one line, read from its session file when someone looks

Design yardr-ywx2, proposed 2026-12-22. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Some words first, for a reader who has not used the yard. A bead is one piece of work, and a depot is the repository it is worked in. A session is one agent working one bead in one stage of its flow. A harness is the program the agent runs in (Claude Code, Codex and others), and its kind is that program's short name. A session file is the file a harness writes as it goes, one JSON value on each line. A tool call is one action of the agent: a command, an edit, a read. The operator is the person who runs the yard. The yardmaster is the agent that shapes and orders the yard's work for the operator. Herdr is the program whose terminal panes the agents run in.

## 1. The question

mckean asked (mail 345748, 13 Dec 2026; Go on ask 45249, 22 Dec 2026) how a person who looks at a bead sees what the agent is doing, "beyond session, elapsed time and expected range", without asking the agent. The mail lists seven ideas in a rough order: a line saying what the agent does now, its own plan as a checklist, a narration every few minutes, the files it touched, a stuck signal, the latest screenshot, and a live mirror of its terminal. It says to start with the first two, cheaply, from data the harnesses already write.

In short, this design proposes the first idea alone: one line for the operator, read from the session file when a bead is open on a screen, and stored nowhere. It leaves the plan out, because the kinds that do nearly all the work write none.

## 2. What exists today

Read on 22 Dec 2026 at yardr 553c18e52, footplate b15102e, footplate-ios 0e7b454, footplate-android 5709949b and signalbox b528348.

### What the harnesses write

I counted the session files on the yard's machine that changed in the last 14 days, crew sessions and a person's own sessions included.

| Kind | CLI version | Files | Tool calls | Calls per file, median (max) | Where a call stands | Files with a plan |
|---|---|---|---|---|---|---|
| claude | 2.1.319 to 2.1.356 in the files; 2.1.356 installed | 1,220 | 67,380 | 21 (513) | `message.content[]` of type `tool_use`: `name`, `input` | 0 |
| codex | 0.160.1 and 0.177.3 in the files; 0.177.3 installed | 601 | 21,032 | 19 (321) | `payload.type` `custom_tool_call`, name `exec`, `input` a script; 376 `function_call` | 0 |
| copilot | 1.0.124 to 1.0.129 in the files; 1.0.129 installed | 153 | 8,850 | 49 (242) | `type` `tool.execution_start`: `data.toolName`, `data.arguments` | 0 |
| agy | not in the file; 1.6.2 installed | 72 | 5,330 | 63.5 (277) | `tool_calls[]` of a `PLANNER_RESPONSE`: `name`, `args` | 50, by `update_steps` |
| grok | not in the file; 1.0.116 installed | 35 | 7,434 | 169 (872) | `params.update` with `sessionUpdate` `tool_call`: `title`, `rawInput` | 7, by a `plan` update |

These agree with the bead's table in every point the design rests on. The counts differ a little because the 14 days have moved on. For agy the bead's median of 35 counts lines that hold calls, and one line can hold several; this table counts the calls. Each call is counted once: a second count by the call's id found no id twice in the files of the four kinds that write one (agy writes none). The five rows add up to 110,026 calls in 14 days, about 55,000 a week. Claude's largest file has 513 calls here against 821 in the bead, which I cannot explain.

Every kind in the table writes the time on the line of the call. A Claude call is in the file while it is still running: I read my own session's file from inside a command and that command was its last line. I did not check this for the other four, since none was mine to run. It matters: where a kind writes a call only once it has finished, the file's last call is the one before the one that runs, and a line read from it would name the wrong action for as long as a long command takes. Bead 1 therefore checks each kind first, and a kind that fails the check gets no line until it passes (section 3, "A kind must pass a check first").

Kimi, Kiro and OpenCode name no session file in `harnesses/`. Muse and Pi name one, but started no session here in the 14 days, so I know nothing of their calls.

### What the yard does with those files

- `harnesses/<kind>.yaml` says where a kind's session file is and which of its lines to read for the model, the context use and the tokens. The types are in `internal/store/harness.go` (`ModelSource`, `ContextSource`, `UsageSource`) and `harness_session.go` (`SessionSource`). `docs/contracts/harness.md` is the contract.
- `Herdr.Context` in `internal/runner/herdr/context.go` finds a session's file and reads its context use. Its one caller is `internal/dispatch/crewcontext.go`, for crew members only, every 30 seconds while they work.
- The session record's handle (the runner's own notes on the session) holds the harness kind and the harness's session id (`kind`, `agent_session`). All four herdr sessions at work when I looked had both, two of claude and two of codex. The id is recorded once and not refreshed.

### What a person is served

- The call `Bead` answers `now`: `BeadNow` in `internal/store/decisions.go`, with the live session (group, kind, model, state, start) and the latest event's kind and time. Its comment states a rule: "No terminal text crosses either". Every user may read `Bead`. No native client reads `now`; the bead's own search is right. The phones build their "Now" from the board's row instead.
- The call `SessionScreen` (`internal/store/sessionpane.go`) answers one snapshot of a session's pane, when asked, and stores nothing. It takes a session id or the agent's name. It is the operator's alone, because a screen can show what an agent printed, a secret among it. Over a network it is held to the same transport rule as an approval (`internal/rpc/userclear.go`). Only footplate's window uses it.
- The iPhone and Android apps draw `workerWords` ("yardr-1a2b-new · 41m") on a bead's card under "Now", and `beadMeta` with the expected range under it. Footplate draws `worker_words` from `src/window/words.rs`. The web view's bead page lists the sessions in a fold that a member (a user who is not an operator) does not get.
- All of these read again when the yard writes an event. The web page does so through `hx-trigger="sse:message"` in `internal/web/templates/shell.html`.
- signalbox's server reads the web view's JSON for a bead and passes on a fixed list of fields (`cardOf` in signalbox's `src/project.ts`): the bead's own, its body, and each note's author, time and text.

### Line ceilings

`sh .yardr/test sizes` gives `internal/store` 107,895 of 107,895 lines, `internal/dispatch` 20,699 of 20,699, `internal/runner` 2,282 of 2,282 and `internal/rpc` 7,177 of 7,180. `internal/runner/herdr`, `internal/agents` and `internal/web` have no package ceiling.

## 3. The proposal

This is the smallest version of the first idea. It needs the line grants that section 5 asks for.

Three choices in it are settled, since the designer and the critic agree on them (decided by yardmaster, 22 Dec 2026, mckean may flip it at the card):

- The line is for the operator alone, as `SessionScreen` is, and the rule on `BeadNow` stays.
- There is no plan checklist.
- None of ideas 3 to 7 is taken up until the line has been in use for two weeks.

### What a person sees

On an open bead, under the worker, one more line for the operator:

```text
Now
● yardr-1a2b-new · 41m
  Editing quota.go
  expected 1h to 2h
```

When the call is more than a minute old, its age follows: `Running go · 6m`. That is the useful part when a test runs for a long time. The line is never hidden for its age, since an old line is the news.

### The words (question 1 of the bead)

The rule takes the first of these that the latest tool call has:

1. **The agent's own few words**, as it wrote them: `description` in the call's input for claude and copilot, `params.update.rawInput.description` for grok, `toolSummary` for agy. Grok's `title` is not it: in the files counted it holds the tool's name, such as `read_file`, while all 1,445 of its calls that run a command carry the description.
2. **A verb and a file's base name** for a tool that reads, writes or edits one file: `Editing quota.go`. Never the directory.
3. **`Running` and the program's base name** for a command without words. Settings before the program (`NAME=value`) are skipped, as they are where a secret would stand, and no argument is shown.
4. **A fixed phrase for the tool**: `Searching`, `Waiting for a command`, `Running a script`.

A call that says nothing of the work, such as an update of the plan or a search for tools, is passed over for the call before it. A tool the file does not name reads `Working`. The text is one line, without control characters, cut at 120 characters. In the calls I ran through the rule the longest was 129; the longest description of any Claude command was 163.

I ran the rule over the real calls: all of them for four kinds, and 250 of the yardr depot's files for claude. The examples are lines it gave, chosen because they name nothing private.

| Kind | How the lines came out | Five lines |
|---|---|---|
| claude | 74% own words, 18% file, 7% program, 1% `Working` | `Read the failure output` · `Review the pack diff` · `Editing quota.go` · `Reading settings.go` · `Running gofmt` |
| codex | 40% program, 31% `Running a script`, 24% other fixed phrases, 5% file | `Running rg` · `Editing flows.go` · `Writing files.go` · `Waiting for a command` · `Running a script` |
| copilot | 40% own words, 30% file, 29% fixed phrase | `Check implementation file line counts` · `Move completed bead to review` · `Reading pairing.go` · `Searching` · `Waiting for a command` |
| agy | 49% file, 43% own words, 6% plan updates passed over, 3% fixed phrase | `Check if logout logs an event` · `Remove previous temp shots directory` · `Verify package ceiling with raise file` · `Inspect test and prior beads` · `Waiting for a command` |
| grok | 51% file, 28% fixed phrase, 19% own words, 2% `Working` | `Editing prime_sections.go` · `Reading caller.go` · `Reading main.go` · `Searching` · `Waiting for a command` |

**Codex gives the poorest line.** Its call is a script, so the rule matches patterns in the script's text: the file named in a patch, the program that starts the command. In 6,363 of 20,656 calls the script names no tool of Codex's at all, and nearly all of those evaluate a script made elsewhere. There the line can only say `Running a script`.

**Copilot's patches name their file.** They come out as the bare word `Editing` in the figures above, because my trial did not read the patch. All 1,022 of them hold a line that names the file, so the same pattern as Codex's gives `Editing <file>`.

**"2 failing" cannot be had while a test runs.** The call's line holds the command and not its output. The output follows in the file as a result, in the words of whichever test program ran, so a count would need a pattern for each of them and would speak of a run that has ended. The age of the line says the more useful thing for nothing.

### A kind must pass a check first

A kind gets a line only when its harness writes a call to the session file before the call has finished. Bead 1 checks this for each kind before it writes that kind's `action`, the key described below: it starts a command that takes a minute and looks for the call in the file while the command runs. Claude has passed. A kind that fails gets no `action`, so it is served and drawn like any kind without a source: no line. It gets one when a later version of its CLI passes the same check. A line that is a call behind is not shown with a warning instead, because its growing age would be read as the age of the wrong action.

The beads for the views wait for bead 1's result, which names the kinds that have a line.

### Who sees it (question 2)

The operator alone, by a call of its own (decided by yardmaster, 22 Dec 2026, mckean may flip it at the card). Two other ways were weighed. Everyone who may read the bead could be shown fixed phrases only (`Editing a file`, `Running a command`): that is safe, but it says little more than that the agent works, and it changes the rule on `BeadNow`. Or both could be built, at the cost of both changes and two sets of words. If other users ask for a line, the fixed phrases can be added later without undoing anything.

An agent's own words are free text. Of 51,580 descriptions of Claude's commands, 3,870 name one of the repositories on this machine, 29 hold a path and 32 a run of 24 or more letters and digits. I did not look at whether any of those is a secret. A yard's user may be allowed to see one bead and not another depot, and `Bead` is served to every user, so these words do not belong in it.

The rule on `BeadNow` therefore stands as written, and `Bead` does not change. Then:

- **A user who is not an operator** sees what they see today: the worker, the elapsed time and the expected range. The apps do not make the call for them, and the yard refuses it if they do.
- **A public depot's page on signalbox** shows what it shows today: that a bead is worked. The line never enters the web view's JSON for a bead, no event carries it, and signalbox passes on only the fields it lists.

### How it reaches the bead (question 3)

A new call `SessionAction` stands beside `SessionScreen` and works the same way. It takes the same argument, belongs to the operator, follows the same transport rule and stores nothing.

```text
POST /call/SessionAction
{"session": "yardr-1a2b-new"}

{"result": {"text": "Editing quota.go", "at": "2026-12-22T20:01:18Z"}}
```

It answers `{}` where there is nothing to say. The parts are:

- **In `harnesses/<kind>.yaml`, a new key `action`.** It says which line holds a call, where the tool's name, input and time stand in it, and the words for each tool. For claude:

  ```yaml
  action:
    type: assistant
    calls: message.content
    name: name
    input: input
    at: timestamp
    words: [description]
    command: [command]
    tools:
      Read: {say: Reading, file: file_path}
      Edit: {say: Editing, file: file_path}
      Write: {say: Writing, file: file_path}
      ToolSearch: {skip: true}
  ```

  For a call whose input is text, as Codex's scripts and Copilot's patches are, a list of patterns stands in place of `tools`, and the first that matches gives the words. Agy writes each value as JSON inside a string, quotes included, so a value that is itself a JSON string is decoded once.
- **In `internal/runner/herdr`, the reader.** It takes the kind and session id from the handle, finds the file by the glob the harness file already has, reads the last 1 MiB of it and walks back from the end to the first line with a call. It asks herdr nothing and remembers nothing.
- **In the store, the call**, which finds the session as `SessionScreen` does and hands its handle to a reader the server registers.

The daemon has no part in it. `internal/dispatch` is unchanged.

**The page asks again on a timer**, since no event says that the line changed: every 10 seconds, only while a bead with a live session is on the screen and visible, and at once when it opens. An event for each call would add about 55,000 events a week (section 2) to the 39,018 the yard's log took in the last 7 days, and so make it about 2.4 times as large.

**The cost is small.** The median distance between two calls in a file is 5 to 19 KB for four of the kinds and 1 KB for agy. A trial in Python read the 15 largest Claude files this way, one after another, in 18 ms altogether, and parsed 21 KB of each at the median. So 15 sessions, each watched by one open page, cost the server about that much every 10 seconds. More than 1 MiB stood between two calls in 48 of 47,311 calls for claude, 38 of 14,715 for codex and 8 of 7,434 for grok. In those rare cases the call answers `{}`, and a view keeps the line it had, with its age.

**One known gap.** If an agent starts a new conversation inside the same pane, the handle still names the old one. The line then stands still and its age grows. Builders do not do this. Crew members do, but they have no bead page.

### What each view draws (question 4)

| View | Where the line stands |
|---|---|
| iPhone, Android | On the bead's card, under `workerWords`, in the same faint type |
| footplate | On the open bead, under `worker_words` |
| Web view | On the bead's page, under the head: a small part of its own that the page loads from `GET /beads/{id}/action`, an operator's page as `/sessions` is |
| signalbox | Nothing |

| Case | What is drawn |
|---|---|
| A kind with no `action` (Kimi, Kiro, OpenCode, Muse, Pi, and any kind that fails bead 1's check), a script or a person's claim | No line, and no words about its absence |
| A session on another yard | No line: the file is on the other machine. The bead says which yard works it, as today |
| A line minutes old | The line with its age |
| No call yet | No line |
| An older yard without the call | No line; the app stops asking until it connects again |

### The plan as a checklist (question 5)

It is left out (decided by yardmaster, 22 Dec 2026, mckean may flip it at the card). It is worth another look if Claude Code or Codex starts to write a plan to its file. The three ways weigh up like this:

- **Show it only where a kind writes one.** 57 of the 2,081 files counted hold a plan, under 3%. A person would see a checklist on a rare bead and wonder what is wrong with the others.
- **Ask builders for one in the role text.** A plan of five steps needs about six updates. The median Claude session makes 21 calls, so six more calls are over a quarter more turns, and each turn reads the whole conversation again from the cache. An agent can join the update to another command and save the turn, but nothing makes it do so. If it were built, a yardr command would be the way to report it (`yardr bead step 3`), because it is the same for every kind and leaves a record, where a tool call differs per kind and three kinds do not make one.
- **Leave it.** This costs nothing, and a person goes without: nothing else in the yard shows how far an agent is through its own steps. The plan note that the builder's role asks for is no substitute. It names the decisions and the files to change, not steps, and nobody updates it as the work goes on.

**The bead's "Done when" lines do not serve as the checklist.** They say what must be true at the end, not the steps to it. Most of them become true together, near the end, when the tests pass. Ticking them is the reviewer's judgement, and a tick by the builder would look like that judgement already made.

### The plan and the expected range (question 6)

The medians stay. The main reason is what a plan covers: one session in one stage, while the expected range (design yardr-hrah) covers the stages and queues still to come. And the kinds that do most of the work write no plan to read.

A small trial supports this but does not settle it. I ran it on the only kind with enough plans, agy: 50 sessions, 218 moments at which part of the plan was done. Guessing the session's length from the share of steps done was off by a factor of 1.28 at the median. Guessing the median length of all agy sessions, or the time already passed where that was longer, was off by 1.36. At the worst tenth the two were alike, 2.21 and 2.25. The comparison is in-sample: the median was taken from the same 50 sessions it was tested on, which favours it, so the plan's true gain may be larger than these figures show. Sessions held out of the median, and more of them, would be needed to say how large.

### Ideas 3 to 7

None of them is taken up until the line has been in use for two weeks (decided by yardmaster, 22 Dec 2026, mckean may flip it at the card). The verdict on each:

**3, narration: no.** In a sample of 300 Claude files, five active minutes add 59 KB of conversation at the median and 315 KB at the ninetieth percentile, roughly 15,000 and 79,000 tokens at four bytes a token. Twelve summaries an hour for 15 sessions would be about 2.7 million tokens read every hour, for beads nobody may be looking at. It would also hand one provider's conversation to another provider's model. The agent's own descriptions are already a narration, written at the time and paid for: 88% of Claude's commands carry one.

**4, files touched: the best of the five, and a possible next step.** The yardmaster's reading is that it overlaps the review's diff. I agree for the diff itself, but the review comes after the work, and this question is about the time before. `git diff --stat` in the bead's worktree works for every kind, costs no quota and needs no session file. A single line such as `7 files, +212 -40` would show progress better than a plan does. Files that git does not track yet need care, and so does the base to compare with. The tap that opens a file's diff should stay with the review.

**5, a stuck signal: not now.** The yard already tells of an agent that never got going (`session_stalled`, after 2 minutes), one that sits idle (`session_idle`, 30 minutes), one whose screen stands still while it claims to work (`still` in `internal/dispatch/limits.go`) and one that runs long (`session_aged`, 4 hours). What none of them catches is an agent that is busy going round in circles, so the overlap is not complete. But repetition is a poor sign of it. In the 300 Claude files, 27 sessions ran the very same command four times or more, and none read the same part of a file four times. About half of the repeated commands were calls of `yardr` itself. I did not check how many of the 27 were stuck. A growing age on the line gives a person part of this signal.

**6, the latest screenshot: no.** Builders shoot the page after their last commit and attach the picture to a note, which every view shows. While the work runs, a site can be watched live (`docs/watch.md`). Only an app in an emulator has neither, and a picture there would need the yard to know which emulator belongs to which bead.

**7, a live mirror of the terminal: no.** Footplate's Screen already shows a pane when the operator asks. Drawing it again every few seconds was part of the small version of footplate-fjwn, which mckean left on 5 Dec 2026 (ask 36143). That version also let a person type, and this one would not, so the answer does not strictly cover it, but nothing has changed since that would reopen it. A watch does not replace it either: that shows a site's files, not the agent. The line answers the same wish for a phone's screen, where a terminal is hard to read.

## 4. Left out

- **The line in lists and on the board.** Every row at work would ask every 10 seconds, on every open board. One bead at a time is enough to learn whether the line is any good.
- **Keeping the line in the daemon or the store.** It would be work for every session, watched or not, and `internal/store` and `internal/dispatch` have no room.
- **Putting the line in `Bead`.** It would break the rule on `BeadNow` and reach every user and the public pages' source.
- **A history of actions.** The session file is that history. The line is a glance.
- **Crew members.** They have no bead, and footplate shows their screen.
- **Changes to a role text**, and typing into a pane.

## 5. Open questions

One question is mckean's.

**May the two full packages grow for it?** `internal/store` needs about 80 lines: about 45 for the `action` type and its field on `Harness`, about 35 for the call. It has no room, and stays full until the week's allowance of Monday 28 Dec (the core packages together get 1,000 lines a week, `docs/contracts/core.md`). `internal/rpc` needs about 10 and has 3.

- a. Grant about 80 in `internal/store` and about 10 in `internal/rpc`. Beads 1 and 2 can then land from Monday 28 Dec, or sooner if the grant is made over the allowance.
- b. Grant nothing, and wait until lines are freed in the store. Costs nothing now, and there is no line until then.
- c. Serve the call from `internal/rpc` alone, as `Limits` is. The store then needs about 50 lines, for the type and a way to look the session up, and `internal/rpc` about 40.

I would take **a**, from Monday's allowance: c moves lines from one full package to another and saves none.

## 6. The beads it would become

In the order they would land. Lines are estimates, comments included, with tests apart.

| # | Depot | Title | `internal/store` | Other product lines | Tests |
|---|---|---|---|---|---|
| 1 | yardr | Read an agent's latest action from its session file | 45 | 160 Go, 90 YAML | 200 |
| 2 | yardr | Serve a session's latest action to the operator | 35 | 10 in `internal/rpc`, 5 in `internal/server`, 40 docs | 90 |
| 3 | yardr | Show the agent's latest action on the web view's bead page | 0 | 60 | 60 |
| 4 | footplate-ios | Show the agent's latest action on a bead's card | 0 | 70 | 60 |
| 5 | footplate-android | Show the agent's latest action on a bead's card | 0 | 70 | 60 |
| 6 | footplate | Show the agent's latest action on an open bead | 0 | 90 | 80 |

Bead 2 depends on 1, and 3 to 6 each depend on 2 and not on each other. Beads 3 to 6 are not started before bead 1's result is known, since it says which kinds have a line to draw. The YAML of bead 1 is for all five kinds, and is less if a kind fails its check.

**1. Read an agent's latest action from its session file.** *Goal:* from a session's handle, the text and time of its latest tool call, by the rule in section 3. *Where to look:* `ContextSource` in `internal/store/harness.go` for the form of a source; the checks in `internal/agents/harness.go`; `sessionFile` and `SessionFile().Pattern` as `Context` uses them in `internal/runner/herdr/context.go`; `harnesses/*.yaml`; `docs/contracts/harness.md`. *Done when:* first, before any `action` is written, a note says for each of claude, codex, copilot, agy and grok, with its CLI version, whether a running call is already in the file; each kind that passes has an `action`, and each that fails has none, with the reason in a comment in its harness file; a table test runs made-up lines of each kind through the rule, with a setting before a program, a path, an unknown tool, a passed-over call, a half-written last line and a file with no call in its last 1 MiB; a pattern that does not compile is refused when the file is loaded; the contract has a rule for `action`. *Needs:* the store grant.

**2. Serve a session's latest action to the operator.** *Goal:* the call `SessionAction`, as section 3 shows it. *Where to look:* everything that names `SessionScreen`: `internal/store/sessionpane.go` and `api.go`, `internal/server/server.go`, `internal/rpc/access.go`, `api.go` and `userclear.go`, `docs/api.md`; AGENTS.md, "New socket call". *Done when:* the operator gets the line on the socket and on a paired device; a user who is not an operator, a bead's agent and a crew member are refused; the transport rule is `SessionScreen`'s, with a test; a session without a source, a file or a call answers `{}`; `Bead` is unchanged. *Needs:* bead 1 and both grants.

**3. Show the agent's latest action on the web view's bead page.** *Goal:* the line under the head of a bead at work. *Where to look:* `internal/web/server.go` (`routes`, `operatorPage`), `internal/web/templates/bead.html`, `docs/web.md`; the yard's design system for the type. *Done when:* the part loads with the page and every 10 seconds while the tab is visible; a member's page neither has it nor asks for it; the JSON of `/beads/{id}` is unchanged, with a test; a picture is on the bead.

**4. and 5. Show the agent's latest action on a bead's card.** *Goal:* the line under `workerWords`. *Where to look:* on iOS `Footplate/UI/BeadCardScreen.swift` (`now`), `Footplate/Model/LineModel.swift` (`workerWords`, `workerSession`), `Footplate/API/YardClient.swift`; on Android `ui/LineScreen.kt` and `api/YardClient.kt`. *Done when:* the card asks on opening and every 10 seconds while it is on the screen, and stops when it closes or the app goes to the background; an answer older than a minute shows its age; `{}` keeps the last line, or draws none; a refusal or an unknown call ends the asking quietly; the demo has a line; a picture is on the bead.

**6. Show the agent's latest action on an open bead.** *Goal:* the same in footplate's window. *Where to look:* `src/window/bead.rs` and `worker_words` in `src/window/words.rs`, `session_screen` in `src/api.rs`. *Done when:* as for 4 and 5, with the asking tied to the open bead and a visible window.
