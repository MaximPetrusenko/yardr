# The lever: what the yardmaster runs without a card, and what a card takes by a time

Design yardr-xdg5, proposed 2026-12-09. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Words used below:

- The *operator* is the person who runs the yard. The *yardmaster* is the crew member (an agent) that keeps the yard for them.
- A *card* is one question the yard puts to a person; the code calls it an *ask*. A *run ask* is a card that proposes one yardr command the operator must approve (`R:` line); approving it runs the command. A card is *weighed* when the yard marks it `trust` (it widens who the yard listens to), `code` (it brings a program the yard will run), `outside` (it changes something outside the yard) or `credential`; a card the yard weighs nothing is *routine*.
- A *delegated run* is the yardmaster running one of a short list of the operator's commands on the operator's own mail, with no card, and telling them after. The switch is the `yardmaster_delegation` setting.
- A *default* is the option a card names for the yard to take if nobody answers it by a time.

## 1. The question

The operator picked "A lever" on ask 38229 and added: "can also be merge, or with a timer, also follow on commands can be a thing too". On one evening he answered six cards, and three of them were follow-ons of a pick he had already made. He asks for four things: a lever, a setting he sets, by which the yardmaster runs some operator commands itself and tells after; merge may be under it; a timer, a card that is carried out at a time unless he answers before; and follow-on commands, one approval that carries a decision and the commands that follow from it. This document says how to build each from the yard's existing pieces, what it would let run, and what it must never let run.

## 2. What exists today

**The delegated run.** `docs/users.md`, "The yardmaster for the operator" and the sections under it.

- The switch is `yardmaster_delegation`, `true` or `false`; unset, it reads as `hosted` does (`internal/store/delegation.go`, `DelegationSetting`, `delegationOn`). This yard has it `true`.
- Turning it on is weighed `trust` (`settingSetWeight`), so its approval takes the fresh sign-in a strong card takes in the hosted web; turning it off narrows. The yardmaster never changes it.
- The one opener is a local mail from an operator to the yardmaster, cited as `--for <user> --mail <seq>`. `delegatedFor` checks it in the write: the caller is the yardmaster's pane, `--for` names an operator, the switch is on, and the cited event is that operator's mail to the yardmaster with no mark of a linked yard, a source, a session or a timer (`from_peer`, `as`, `from_bead`, `timer`).
- `delegable` lets a refused deed through only where its site marks `Object.Delegate`: today `group add`, `group set` and `crew set` of kind, model, dir, worktrees and a preset, `depot test`, `depot base`, `user set notify=`, a safe-shape `hook add`, `peer pair --card` and `line apply` (users.md, "What it runs").
- On a delegated run the operator's cited mail is the approval, so the run skips the card the same command carries: the code card of `group add` and `depot test`, the trust card of a safe-shape `hook add`.
- Each run keeps a record (the command whole, the cited mail, the before-values, how to take it back), puts a line naming the record on the yardmaster's journal, and mails the operator, all in the write that runs it ("Told after, and taken back"). The record is read by `yardr delegation show <id>` and the hosted web's `/delegations/<id>` (`internal/web/server.go`), by an operator alone. There is no list of records: `yardr delegation` has `show` only.
- The change's own event carries nothing more, so the event stream cannot tell a delegated run from the operator's own.

**Ask defaults.** `docs/flows.md`, `## Ask`, the paragraphs on `--default`; `internal/store/askdefault.go`.

- `yardr bead ask --default <n> --by <time>`: unanswered by then, the yard answers the card with option n as `yard`, marked taken by default; the person may change the pick while the bead is open.
- `ask_defaults` (off as shipped, off on this yard) and `ask_default_min` (1h unless set) are the operator's alone, and no run ask may propose them.
- The yard takes a default in the daemon's timer pass (`Store.FireTimers`, `internal/store/timers.go`), from an index by time (`bAskDefaults`).
- A card with a default is told to nobody: no push to a source, a phone or an MCP client (`tellAsk`).
- A default is refused on a run ask, a secret ask and a depot-push ask, and with `--move`, in the words "a default never moves a bead, runs a command or gives a secret" (`askdefault.go`, around line 150).

**A crew member asked first.** `ask_crew_first` (`docs/groups.md`, "A crew member asked first") puts a stage's card to the group's crew member first, which may answer it as a member. Both that page and the yardmaster's role say never to set it on a group that serves a merge, release or commit stage. No code refuses it.

**One command per card.** A run ask holds one `R:` command, or one general command as `G:` words (`docs/groups.md`, the `cmd` of several words; `yardr bead ask --help`). The other labels (`T:`, `S:`, `M:`, `F:`) belong to that one command. A decision and the commands that follow it are separate cards today.

**What a card weighs.** `docs/users.md`, the stolen-device paragraphs ("A stolen device of the operator can approve run asks", the row-by-row table) and "Strong cards". The weights are computed per command (`internal/store/weight.go` and the `*Weight` functions of `runask_*.go`). Two facts the proposal uses:

- A `group set` or `crew set` that changes prompt, cmd, kind, model, dir or preset weighs `code` (`strongChanged`, `runask_strong.go`). So the delegated list's commands whose card weighs nothing are, as read, only `depot base`, `user set <user> notify=` and a `group set` of `worktrees` alone. Outside the delegated list, a card of `group set <name> effort=<level>` weighs nothing (`groupSetWeight`).
- A stolen device of the operator can already approve every card, and, with delegation on, can mail the yardmaster to run the delegated list.

**Merge today.**

- A bead of the operator's own merges at its flow's `approved` stage with no card: its assembly group lands it after the review stage's done.
- A `pr` bead of depot yardr waits at `approved` for a person, who merges it on GitHub (route 4jgvq81hmb580eqwsw9x, group `decisions`).
- In the contributors line (`~/.yardr/flows/contributors.pr/approved.md`, `contrib/assembly/merge-pr`) the yard merges a pull request as its GitHub App once the bead carries the label `merge-ok` and a maintainer's yes, `merge_head=<sha>`, and the yard's CI passed on that sha.
- `checkMergeOK` (`internal/store/prheads.go`) refuses `merge_head` to a bead's agent on any bead. As read, it does not refuse the yardmaster's pane (`beadAgent` is nil for a crew pane); the yardmaster's role does: "Ask before anything outward-facing or hard to undo: a merge or a close on GitHub is both." I have not tried it.

**A release.** `.yardr/flows/type/release.flow`: a release bead goes from `backlog` to `build` by a person's move, and the `sign` stage's card waits for the operator to sign `checksums.txt` by hand, with a minisign key that is on no runner. A release's go is that move and its signature is that card.

**Line ceilings.** `docs/contracts/core.md`, "Line ceilings", and `sh .yardr/test sizes` at 18710cd3f:

| package | lines / ceiling | room |
|---|---:|---:|
| `internal/store` | 104,024 / 104,024 | 0 |
| `internal/dispatch` | 20,189 / 20,189 | 0 |
| `internal/rpc` | 7,959 / 8,095 | 136 |
| `internal/server` | 5,319 / 5,910 | 591 |

`internal/cli`, `internal/web`, `internal/cards` and `internal/chat` have no package ceiling; the 1000-line file rule holds there. Every part below that touches `internal/store` needs a raise.

## 3. The proposal

The lever is the existing switch with more steps. Follow-ons are a card that carries more than one command, and need no step. A timer is a run ask that may take a default. Each is the mechanism that exists, extended; nothing new opens a run except the timer, and the timer is a card.

### 3.1 The lever: `yardmaster_delegation` takes steps

The setting keeps its name and its two doors (a run ask, the hosted web's Config page) and takes four values, each opening what the one before opens and more:

| step | what runs without the operator's answer | opener |
|---|---|---|
| `off` (today's `false`) | nothing | none |
| `mail` (today's `true`) | the delegated list, as today | the operator's cited local mail |
| `timed` | also: a routine run ask the yardmaster files with a default, taken at its time unless answered (3.3) | the card, unanswered by its time |
| `standing` | also: the commands Open question 3 names, run by the yardmaster with no mail and no card, told after | the setting itself |

`true` and `false` stay accepted and read as `mail` and `off`, so no setup breaks. Unset still reads as `hosted` does, now `mail` or `off`. Raising the step is weighed `trust`, as turning it on is today: the fresh sign-in in the hosted web, a terminal on a yard you run yourself. Lowering it narrows and drops, in the same write, every default a higher step had armed: each such card stays open as a plain card, as `ask_defaults off` does for picks.

```
$ yardr settings set yardmaster_delegation timed
yardmaster_delegation: mail -> timed
the yardmaster may now also file routine run asks that run at their time unless you answer;
lower it with: yardr settings set yardmaster_delegation mail
```

**What no step opens.** By name, whatever the step:

- a release's go (moving a release bead out of `backlog` or `decide`) and its signature (the `sign` stage's card), which are a person's moves and a stage's own card; a default is already refused with `--move` and on a stage's own `## Ask`;
- every card weighed `trust`, `code`, `outside` or `credential`: a `timed` or `standing` run is refused in the write where the command's card, weighed as it would be if asked now, weighs anything (the one exception being the merge action, where Open question 2 picks b or c);
- what users.md, "What stays with the operator", lists: secrets, `env_file`, `env_command` and mints, roles, users and devices, the Alone settings, and the switch itself;
- merge, unless Open question 2 puts it under the lever.

The `mail` step is today's yardr-m90n design, unchanged: it runs `group add`, `depot test`, a safe-shape `hook add` and `line apply`, whose cards weigh `code` or `trust`, because the operator's own cited mail is their approval. The new steps open none of those.

### 3.2 Follow-ons: one card, several commands

A run ask, or an option of a pick, may carry follow-on run asks. Each follow-on is filed as a run ask is filed today, with its own checks and its own card text, and names the card it follows:

```
yardr bead ask yardr-abcd - --follows 38231 <<'ASK'
Q: Give the yardr-packs line's review stage its reviewers.
C: Follows the line apply you are approving on the same card.
R: group set pr-reviewers model=opus
ASK
```

`--follows <ask>[:<option>]` names the lead card on the same bead, and, for a pick, the option whose pick runs it. The yard refuses a follow-on whose lead is answered, closed or itself a follow-on, one addressed to someone other than the lead's addressee, and a sixth follow-on of one lead.

The person sees one card: the lead, then each follow-on under it whole, numbered, with the strongest weight of them all at the top. Approving the lead (or picking the option) approves its follow-ons in the same call; declining it declines them, and picking another option takes back the follow-ons of the options not picked. The gates are the strongest card's: where any follow-on is weighty, the whole card takes the fresh sign-in or the terminal.

```
yardr-abcd · ask 38231 · WEIGHTY · code
Apply the line yardr-packs to depot yardr-packs? (line apply …, the plan as today)
then, on approval:
  1. group set pr-reviewers model=opus      (code: its model)
  2. source grant github read --group pr-reviewers
[approve all]  [decline]  [put aside]
```

Every surface that can approve a run ask shows the follow-ons, or cannot approve the lead. Today four do, each with its own rendering: the hosted web and the person's page (`internal/web`, over `internal/cards`), `yardr bead answer` and `yardr chat` (`internal/cli`, `internal/chat`), footplate (over `internal/cards`' `GetCard` on the socket or the listener), and a person's MCP client, whose `what_waits_for_me` and the channel's push write each question's text themselves (`questionText`, `internal/mcp/render.go`, read from `UserAsks` in `internal/mcp/tools.go`) and whose `answer` tool approves a run ask with `ApproveAsk`. A surface that renders no follow-ons must not approve a card whose commands it never showed, so the approval carries what the caller showed, as it carries `weighed` today: `ApproveAsk` takes the number of follow-on commands the caller put in front of the person, and the store refuses an approval whose number is not the card's, in the words "this card carries 2 more commands that were not shown here; approve it where they are shown, or update this client". An older footplate, or any client written before follow-ons, sends none and is refused on such a card alone; every other card approves there as today. The number also refuses an approval of a card read before a follow-on was filed under it.

The commands run in order, each through its own approval path as if approved alone, each in its own write. A follow-on refused when its turn comes (stale since it was asked, or refused by its check) stops the run: it and the ones after it stay open as cards of their own, and the operator is told which ran and which wait. A command the yardmaster may run itself (a route, which anyone adds) is no follow-on: a run ask refuses it today, and the yardmaster runs it after the card. A follow-on is checked when it is filed against the yard as it stands then, so a command that needs what the lead makes (a group the line creates) cannot be filed as a follow-on yet; it is a card of its own after the lead runs.

Nothing here runs without the operator's yes: a follow-on is an approval of a command the card showed whole. It needs no step of the lever and is the same whatever the step.

### 3.3 The timer: a routine run ask may take a default

At step `timed` or above, the yardmaster may file a run ask with a default:

```
yardr bead ask yardr-abcd - --default approve --by 8h <<'ASK'
Q: Point depot web's base at release-2?
C: The release branch was cut this morning; the builders still branch from main.
R: depot base web release-2
ASK
```

Unanswered by its time, the yard approves it as `yard`, for the operator it was asked of, marked taken by default, and runs the command as an approval would. It is the ask-default mechanism (`AskDefault`, `FireTimers`) with three changes:

- It is allowed on a run ask whose card weighs nothing, asked by the yardmaster the `yardmaster` setting names, to an operator, while the step is `timed` or above; `--by` keeps the `ask_default_min` floor and the 30-day bound. The weight and the step are read again in the write that takes it: a card that weighs something by then, or a step lowered since, is no longer taken, and stays open as a plain card.
- Unlike a pick's default, it is told: pushed on asking like any card, and its take is mailed to the operator like a delegated run, with the same record (3.4).
- `ask_defaults` does not govern it: that setting accepts picks answered with nobody told, and a timed run is told twice. A timed run follows the lever alone.

A follow-on (3.2) takes no default of its own; a lead with a default takes its follow-ons with it only where every one of them weighs nothing.

### 3.4 Seeing what ran, and taking it back

Every run the lever opens, delegated, standing or timed, writes the record a delegated run writes today, with its opener (`mail 1042`, `standing`, `default of ask 38231`), and mails the operator in the same write, in today's words, with one line added that names the step and how to lower it:

```
yardmaster for ada ran, on the default of ask 38231 (record 14, which yardr delegation show 14 reads):
  yardr depot base web release-2
changed: depot web (base)
taken back by: yardr depot base web main
the lever stands at timed: yardr settings set yardmaster_delegation mail lowers it
```

New: `yardr delegation list` (and an index at `/delegations` in the hosted web) lists the records, newest first, one line each: id, time, opener, command, and whether it was taken back. It is an operator's read, as `show` is. A follow-on approved on a card is an approval, not a lever run: it is in the bead's history as approvals are, not in this list.

Taking a run back is what it is today: the command the record names, sent as a mail to the yardmaster (itself a `mail` run) or typed. A timed run's card, before its time, is declined like any card, and that is the cheapest take-back there is.

### 3.5 Merge

Today the lever touches no merge. What it could add, each Open question 2's to decide:

- **An outside pull request's merge** (contributors line). `merge-pr` merges only a bead that carries the label `merge-ok` (`contrib/assembly/merge-pr`, the `merge-ok` check: "merge-ok is the whole permission"), and, for any pull request but a bot's from a branch of the repository itself, only at the full head sha the bead's `merge_head` names, which it reads as a maintainer's yes (the `else` branch after `yes=`); and the yard's CI must have passed at that head (`ci_head`). The reviewer gives the label to a bot's bump of Go modules and to nothing else (`contributors.pr/review.md`); every other pull request reaches `approved` with neither record, and `merge-pr` holds it there. So the lever's merge is the maintainer's whole yes, one action writing both records, and then lifting the hold: `merge-ok` and `merge_head=<the full head sha>` on the bead, and `bead unhold`, in one write. It is allowed only where the bead is at `approved` in the contributors line, its review's outcome was `done`, and `reviewed_head`, `ci_head` and the sha it writes are one commit; otherwise it is refused and writes nothing. It never relies on a `merge-ok` already given, since for a person's pull request there is none to rely on. It comes in two shapes, by Open question 2: a timed card ("merge #41 at 1a2b3c4… at 18:00 unless you say no"), or, at a standing step, the action run with no card and told after.
- **A held bead's merge**: a bead of the operator's own that the assembly held moved back to its landing by the yardmaster. This document proposes no step for it (section 4).

What a wrong one costs: an outside pull request merged by mistake is on the public repository's base under the yard's App, seen by everyone watching it, and taken back only by a revert commit that itself goes through review and CI; a release tagged in between carries it. A wrong landing of the operator's own bead is on the local base, and on a yard with `upgrade_from` set the yard installs the landed build of that depot on itself (docs/configuration.md, `upgrade_from`), so a wrong landing of yardr runs on the yard within minutes; it too is taken back by a revert bead. Neither is undone by a command the record could name. That is the reason merge is not in any step of this proposal unless the operator picks it.

### 3.6 What goes wrong

- **A lever left high.** A step set for a busy week stays. Each mail of a lever run names the step and how to lower it (3.4), so it is in front of the operator each time it acts. The step does not lapse by itself in this proposal: a lapse is one more clock to explain, and the reminder rides on each run.
- **A yardmaster that is wrong.** On 8 Dec the yardmaster promised a commit the release stage could not cut. The lever does not make the yardmaster right; it decides what its wrong move costs before someone looks. Its promises are words and run nothing; the command it runs still meets every check its card's approval meets, and a refused check runs nothing. A release's go and its signature are never opened, which is where that mistake would have cost most. A wrong run that passes its checks stands until the operator reads the mail, as on the `mail` step today.
- **A default taken while he sleeps.** A timed run is pushed when asked, so it is on the phone before its time, and the floor keeps it at least an hour off. The yard knows no one's sleeping hours; the yardmaster's role should ask it to time defaults inside the operator's working day. What a sleeping operator wakes to is a routine change, recorded and named with its take-back.
- **A talked-into yardmaster.** `mail` needs the operator's word; `timed` needs his silence after a push; `standing` needs nothing but the yardmaster's reading. At `standing`, text that sways the yardmaster (a linked yard's mail, a source's delivery, a bead's brief) can have a command of the standing list run with no word from anyone. That is why the standing list is held to cards that weigh nothing, and why Open question 1 offers the standing step last and Open question 3 offers a list a person read.

### 3.7 What the lever changes in the stolen-device rules

Nothing for follow-ons: a stolen device that approves one card of three commands could approve three cards. Nothing for `timed`: a stolen device need not wait for a default, since it can approve the card at once. What changes is outside the device: at `timed`, a routine command runs on nobody's answer, and at `standing` on nobody's word. The users.md table would gain one row per new opener saying so; the rules themselves stand.

### 3.8 The smallest first version

Open question 1 decides it. The proposal is follow-ons and `yardr delegation list` (beads 1 and 2 below): it ends the evening of three follow-on cards, runs nothing that was not approved, and needs no step. It leaves out the timer, the standing step and merge.

## 4. Left out

- **Follow-ons that need the lead's outcome.** A follow-on is checked when filed, against the yard as it is, so a command naming a group the lead will create is refused then. Checking it only at run time would put on the card a command the yard has not judged; the card would no longer show what will run.
- **Quiet hours for defaults.** The yard holds no person's hours, and a new setting for them is a concept the role's guidance covers for now.
- **A step that lapses.** See 3.6: the reminder in each run's mail carries it.
- **A code refusal of `ask_crew_first` on a merge, release or commit stage.** It is the same power by another door, a crew member picking where a person must. The yard cannot tell from a group which stages are of that kind without a mark that does not exist. If Open question 2 keeps merge a person's, a bead to mark such stages and refuse the key there is worth filing; it is not part of this design.
- **Weighed cards under a timer.** A weighty card's approval asks a fresh sign-in or a terminal, which a default cannot give. Allowing them would remove the one gate the hosted web holds over a strong card. The one exception this design offers is the merge of Open question 2 (b), named there with its cost.
- **A change to the stolen-device rules** beyond the rows 3.7 names.
- **A held bead's merge.** Moving a held bead of the operator's own back to its landing is a move a person makes on reading why it was held; a held landing is held because something about it was wrong, and the hold's reason is the thing a person should read. No step opens it.
- **The yardmaster's pane writing `merge-ok` or `merge_head` today.** As read in section 2, `checkMergeOK` refuses these to a bead's agent but not to a crew pane, and only the yardmaster's role keeps it from saying a maintainer's yes. That is a gap whatever Open question 2 decides; this bead's note names it for the yardmaster to file, and it is not part of this design.

## 5. Open questions

The three questions build on one another: the first picks the lever's steps, the second may add merge on top, and the third is asked only where the answers before it include a standing step. Every combination of answers names its beads (section 6, the table at its end).

**1. Which first version?**

- (A) Follow-ons and `yardr delegation list` (beads 1, 2). Store about +230 lines. Runs nothing new; saves the taps of follow-on cards. The lever keeps its two values.
- (B) A, then the lever's steps `off`, `mail`, `timed` and the timer (beads 1–4). Store about +405. Routine commands run at their time unless declined, told on asking and after.
- (C) B, then the step `standing` (beads 1–5). Store about +515. Some routine commands run with no card at all, told after; which ones is question 3.

I would take A: it answers the evening that led here at the least risk, and the timer and the standing step can be judged after a few weeks of follow-on cards show which commands come up.

**2. Is merge under the lever?** The merge in every option is the action of 3.5: `merge-ok` and the full head sha as `merge_head`, written together with the hold lifted, on a contributors-line pull request at `approved` whose review was done and whose reviewed head and CI head are that sha.

- (a) No: merge stays a person's, at every step. Costs the taps of the merges that come up. Adds no bead, whatever question 1 picks.
- (b) As a timed card only: the yardmaster asks "merge #41 at this head at this time unless you say no" at step `timed` or above. Needs the timer: with question 1 at A, it adds beads 3 and 4 before bead 6. Costs a weighed-card exception: merging is `outside` in substance, so the rule "no weighed card under a timer" gets its first and only exception, named in the code by this one action.
- (c) At `standing`: the yardmaster takes the action itself, told after. Needs the standing step: with question 1 at A or B, it adds beads 3 to 5 that it lacks before bead 6. A wrong merge is public and taken back only by a revert (3.5).

I would take (a).

**3. What does the `standing` step open?** Asked only where question 1 is C or question 2 is (c); otherwise there is no standing step and nothing to decide.

- (a) The delegated list's commands whose card weighs nothing: today `depot base`, `user set … notify=` and `group set … worktrees=` (and the merge action, where question 2 is c). Little to gain, and the list changes only when someone changes it.
- (b) Every run-ask command whose card weighs nothing, `group set … effort=` among them. More to gain; the list grows as cards are added, with nobody choosing it.

I would take (a): a standing list should be one a person read.

## 6. The beads it would become

In order. Each touching `internal/store` needs a raise of its ceiling (room 0), asked before it starts.

**1. List the records of the yardmaster's runs for an operator** (no dependency)
- Goal: `yardr delegation list` and `/delegations` in the hosted web list the delegation records, newest first: id, time, opener, command, taken back or not; an operator's read, as `show` is.
- Where to look: `internal/store/delegation.go` (`Delegation`, the record bucket), `internal/cli` (the `delegation` command), `internal/web/delegation.go`, `docs/users.md` "Told after, and taken back".
- Lines: store +45, rpc +10 (generated client), cli +45, web +50.
- Done when: an operator lists records, a member and a crew member are refused as `show` refuses them, and users.md names the command.

**2. Carry follow-on run asks on one card** (no dependency)
- Goal: `yardr bead ask --follows <ask>[:<option>]` files a run ask that follows a lead card, as 3.2 says; one approval or pick runs the lead and its follow-ons in order, stopping at the first refused; a decline or another pick takes them back. Every surface that approves a run ask shows the follow-ons whole, and an approval that does not say it showed them all is refused.
- Where to look: `internal/store/runask.go` (`askedRun`, `approveAsk`), `internal/store/askdefault.go` (how a field rides `Ask`), `internal/store/api.go` (`ApproveAsk`, which takes the number of follow-ons shown, as it takes `weighed`; then `go generate ./internal/rpc`), `internal/cards` (the card model footplate and the web read), `internal/web`, `internal/chat`, `internal/cli` (`bead answer`'s card), `internal/mcp` (`questionText` in `render.go`, which `what_waits_for_me` in `tools.go` and the channel's push in `push.go` both use, and the `answer` tool's run-ask branch in `tools.go`, whose result names each command run), `docs/flows.md` `## Ask`, `yardr bead ask --help`.
- Lines: store +185, rpc +5, cards +50, web +30, chat +25, cli +25, mcp +40.
- Done when: a card with two follow-ons shows three commands and the strongest weight on the web, in `yardr bead answer`, in `yardr chat` and in `what_waits_for_me` and the channel's push; approval through any of them runs three writes in order; an approval that names fewer follow-ons than the card holds (an older client, or a card read before a follow-on was filed) is refused and runs nothing; a stale second follow-on stops the run and leaves it and the third open; a weighty follow-on puts the whole card behind the hosted web's fresh sign-in and the MCP client's weighed prompt.

**3. Give `yardmaster_delegation` the steps off, mail and timed** (when question 1 is B or C, or question 2 is b or c)
- Goal: the values of 3.1, `true` and `false` read as `mail` and `off`; raising weighed `trust`, lowering drops armed defaults.
- Where to look: `internal/store/delegation.go` (`yardmasterDelegation`, `delegationOn`, `settingSetAsk`, `settingSetWeight`), the hosted web's Config page, `docs/users.md`.
- Lines: store +45, web +25.
- Done when: every existing test of the switch passes on `true` and `false`, and `timed` reads as above `mail`.

**4. Let a routine run ask of the yardmaster's take a default** (after 3; when bead 3 is filed)
- Goal: 3.3: `--default approve --by <time>` on a run ask whose card weighs nothing, at step `timed`, pushed on asking, approved by `yard` at its time, recorded and mailed as a delegated run.
- Where to look: `internal/store/askdefault.go` (the refusal near line 150, `tellAsk`), `internal/store/timers.go` (`FireTimers`), `internal/store/runask.go` (`approveAsk`), `internal/store/delegation.go` (the record).
- Lines: store +130, cli +10.
- Done when: a timed `depot base` runs at its time and leaves a record; a card that weighs something by then, and a step lowered since, are left open as plain cards; a decline before the time runs nothing.

**5. A standing step** (when question 1 is C or question 2 is c; after 3)
- Goal: `standing`, the opener of 3.1's last row: `--for <operator> --standing` in place of `--mail`, the command weighed in the write and refused if it weighs anything, held to the list question 3 picked.
- Where to look: `internal/store/delegation.go` (`delegatedFor`, `delegable`), the `--for` flags in `internal/cli`.
- Lines: store +110, cli +20.
- Done when: at `standing` an unweighed command of the list runs with no mail and is recorded with opener `standing`; at `timed` the same call is refused.

**6. A pull request's merge under the lever** (when question 2 is b or c; after 4 for b, after 5 for c)
- Goal: the merge action of 3.5, in the shape question 2 picked: one write that gives the bead `merge-ok` and `merge_head=<full head sha>` and lifts its hold, refused unless the bead is at `approved` in the contributors line, its review's outcome was `done`, and `reviewed_head`, `ci_head` and the sha are one full sha. For (b) it is a run-ask row of its own, weighed `outside`, the one weighed card a default may take; for (c) it is on the standing list.
- Where to look: `internal/store/prheads.go` (`checkMergeOK`, `metaReviewedHead`), `contrib/assembly/merge-pr` (the `merge-ok` check and the `merge_head` branch, which this action must satisfy unchanged), `~/.yardr/flows/contributors.pr/approved.md` and `review.md`, `internal/store/askdefault.go` (the weighed refusal).
- Lines: store +70, docs.
- Done when: on a stand-in pull request at `approved`, the action leaves a bead that `merge-pr` merges without a hold, at the reviewed and tested head; a bead whose `ci_head` or `reviewed_head` differs, or that is not at `approved`, is refused with nothing written; a pull request pushed to after the action is held by `merge-pr` as today; and the record names the revert that takes it back.

Which beads each set of answers files, in this order:

| question 1 | question 2 | beads |
|---|---|---|
| A | a | 1, 2 |
| A | b | 1, 2, 3, 4, 6 |
| A | c | 1, 2, 3, 5, 6 |
| B | a | 1, 2, 3, 4 |
| B | b | 1, 2, 3, 4, 6 |
| B | c | 1, 2, 3, 4, 5, 6 |
| C | a | 1, 2, 3, 4, 5 |
| C | b | 1, 2, 3, 4, 5, 6 |
| C | c | 1, 2, 3, 4, 5, 6 |

Question 3 changes what bead 5 lets run, not which beads are filed.
