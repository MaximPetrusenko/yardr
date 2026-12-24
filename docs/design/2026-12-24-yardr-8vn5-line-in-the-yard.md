# The yard keeps a depot's line, and the repository gets it when you say so

Design yardr-8vn5, proposed 2026-12-24. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

This replaces [yardr-bq4t](2026-12-23-yardr-bq4t-apply-to-repository.md), where Save made a commit.

**In short.** You change a stage, a role, a number or a whole flow in footplate and press Save, and it is in force. There is no commit, no card and no landing. The yard keeps what you saved in the store it already has. One line in the window says when the yard and the repository differ, and offers two buttons: apply mine to the repository, or take the repository's. A bead type's flow that only the yard has gets such a line too. What the crew proposes is one card, however much of the line it changes. It takes one new call and one new card, in the place of one call and two cards that go. `internal/store` ends about 200 lines smaller and `internal/rpc` stays the same size.

## 1. The question

The operator, on 24 December: "the lines are rigid, changes are complicated. there are too many cards involved for getting things setup." And on Save as a commit: "i think we should skip the commit. on line change you use internally, optionally you can apply your local change to the repo."

A depot's line is how its beads are worked: the flows (stages and the moves between them), the text a session reads in each stage, and per stage the role that works it, `max` (how many beads at once) and `pace`. So what does the yard keep, what does the window show, and what of today's machinery goes?

## 2. What exists today

Read at yardr main c6a2a097b and footplate main cf479e7.

- **The yard can hold a line already.** A flow in the store, with a pointer from the depot to it, wins over `.yardr/flows` and `.yardr/line.yaml` in the repository. Nine of the sixteen depots here follow their repository and seven follow the store.
- **A device can save only part of it.** The text of a stored flow's stage saves at once (`PutStageFile`). Moves, roles, numbers and which flow a depot follows go by a mail to the yardmaster and a card.
- **A card carries one command.** The crew has a card for a flow (`flow set`) and one for a stage's text (`flow set-stage`). Which flow a depot follows has none of its own: the yardmaster alone can file it, as a general card (any command, shown unchecked).
- **A copy from the repository into the store exists** (`CopyRepoFlows`, and `yardr flow copy-repo` with its card), as a step of its own.
- **Not released yet, so free to change:** `DepotFile`, which commits a flow or stage file to the repository, and the footplate editor that saves with it.

### What I tried

In scratch yards made with `contrib/isolated-yard/isolated-yard`, built from c6a2a097b, on a depot `web` with a four-stage flow in its repository.

**1. Can a crew member replace a flow with no card? Yes.** From a crew member's own pane:

| Command | Result |
|---|---|
| `yardr flow set crewmade -f crew.flow` | done, no card |
| `yardr depot flow web crewmade` | done, no card |
| `yardr flow set-stage crewmade new -f new.md` | refused: only the operator may change a flow's stages |
| `yardr flow copy-repo web` | refused, in the same words |

**2. Copy, edit, go back, edit again: what is left of the first edit? Its texts, and not its moves.** I ran `yardr flow copy-repo web`, added a stage `check` with `yardr flow set web.default`, wrote two stage files with `yardr flow set-stage`, and went back with `yardr depot source web flow depot`. The edited flow still stood in the store, unused, and `yardr depot flow web web.default` would have brought it back. A second `yardr flow copy-repo web` wrote over it. The added stage and its moves were gone and kept nowhere. The stage texts were in `<home>/stage-history`.

**3. How much of a new flow fits on one crew card today? The flow and its pointer, and no text.** As the yardmaster, on a bead of `web`, for a new flow `workshop` with one stage text:

| Asked | Result |
|---|---|
| `flow set workshop`, with its flow | a card |
| `depot flow web --type workshop workshop`, as a general card that follows it (`--follows`) | filed on the same card (I did not approve it) |
| `flow set-stage workshop new`, with its text | refused: the flow is not in the store until its card is approved |
| a second `flow set` with `--follows` | refused: "a card shows none of a follow-on's texts or files" |
| `flow copy-repo web type/workshop`, with the flow | refused: the depot has no flow for that type yet |

The refusal of texts holds for `flow set-stage` too (`askedFollowing` in `internal/store/runask_follows.go`). So a new flow costs one card, and one more for every stage text.

**4. Two faults on the way**, both in what this design builds on:

- **A copied flow loses its script.** With a `.yardr/line.yaml` whose `approved` stage is worked by a script, `yardr route explain` named the group `web-assembly` before the copy. After it, the answer was "the bead is unrouted". The yard finds the script by the flow's name, and the copy has another name. Landings in that depot would stop.
- **A changed role does not count as a difference.** I set a role and a `max` on the copy, and `yardr depot sources web` did not say "differs from the repository". The comparison reads the stages, the moves and the texts only.

**5. A bead type's flow in the yard, where the repository has no flow for that type.** I pointed the type `workshop` of `web` at a store flow `web.workshop`, with no file for it in the repository.

| Tried | Result |
|---|---|
| The `Line` read | the flow has the source `store`, no file it stands in front of, and no difference: nothing says that the repository lacks it |
| `yardr depot flow web --type workshop --clear`, with a bead in the stage `held` | refused, naming the bead, since `web`'s own flow has no such stage |
| the same for a type with a bead in `new`, a stage both flows have | done; the bead follows `web`'s own flow: the repository's, or the yard's copy where I had made one |
| `yardr depot source web flow depot`, which goes back to the repository | `web`'s own flow goes back; the type stays on the yard's flow |
| `DepotFile` for `type/workshop/new.md`, then for `type/workshop.flow` | the text is refused, since no flow would read it; the flow file is made. The text is then taken, and the `Line` read names the file and says the two are the same |
| `DepotFile` for `type/look.flow`, in a repository with a `line.yaml` | committed, with the warning "the yard reads no flow from this file" |
| an entry with `type: look` in that `line.yaml` | read as the type's flow |
| clearing a type that has a file, with `web`'s own flow in the yard | the type follows the yard's flow, and not its file |

## 3. The proposal

### What you do

Open a stage in Build, or on a bead. Change its text, its role, its `max` or `pace`, add a stage, or give one bead type a flow of its own. Press Save, and unlock, as every stage file save asks today. The next session that starts reads the new line:

    Saved. In force for web now.

It is the same whether the depot followed its repository before or not. If it did, the first Save takes the depot's flows into the yard in the same write. Nobody asks you, and there is nothing to press first. A depot nobody has edited goes on following its repository.

Where several depots share the flow, the window names them over the Save button: "Also changes signalbox-view and yardr-internal." Save changes it for all of them (the question at the end).

Where the yard and the repository differ, the head of the flow has one quiet line:

    Differs from the repository   [Apply mine to the repository]   [Take the repository's]

That is a normal state. It can stay so for good.

**Apply mine to the repository** lists the files that differ, each with its difference, and commits each one you save with `DepotFile`. The yard's line goes on governing.

- A flow file is written from the yard's stages. All 21 flow files in the depots' repositories have comments, and all of those stand above the first stage, so footplate keeps that block. A comment between the stages would be lost.
- A `.flow` file has no words for a role, `max`, `pace` or `for`. Those can only stand in `.yardr/line.yaml`. For them, and for any change to a `line.yaml`, the button is "File a bead", which exists. A builder writes the file, starting from `yardr line export`.
- A stage text that had `{{operator}}` in it goes back with your name filled in. No flow or stage file in these repositories has it today. The difference shows it before the commit.

**Take the repository's** points the depot back at its repository, for all its flows that have a file there. Your edits stay in the store, unused, until your next edit there writes over them. To take one stage's text and not the rest, paste it into the editor and save. A type whose flow only the yard has keeps it, and the window says so before you press.

### A flow that only the yard has

Where you gave a bead type a flow of its own, the repository has nothing to differ from. The line then says that, and its second button is another:

    Only in the yard   [Apply mine to the repository]   [Follow footplate's own flow]

This is the common case. Of the 50 flows that govern the depots here, 31 are in the store, and not one of them has a file in its depot's repository. So it is a grey line with no mark and no count.

**Apply mine to the repository** makes the files. What they are depends on what the repository has:

- **It has `.flow` files, or no flow at all:** the flow becomes `.yardr/flows/type/<type>.flow`, and each stage text `.yardr/flows/type/<type>/<stage>.md`. The files are named by the type and not by the yard's flow, so `design.design` becomes `type/design.flow`. The flow file is saved first. `DepotFile` does this today, a commit for each file.
- **It has a `.yardr/line.yaml`:** the flow has to be an entry in it, since the yard reads no `.flow` file beside one. The button is "File a bead", as for any change to a `line.yaml`. The bead asks for an entry under `flows` that is called by its type and says `type: <type>`, with its stage texts in `.yardr/flows/<type>/`. `yardr line export` calls the entry by the yard's name for it (`footplate.workshop`), and the builder renames it: applying a line refuses a flow with the name of one in the store.

From then on the flow has a file, and it is compared and shown as every other. Roles and numbers need the `line.yaml`, as above, so a flow that has them goes on differing until one is written.

**Follow footplate's own flow** takes the type's flow out of force. Its beads follow the depot's own flow again, as those of any type with no flow of its own do. That is the repository's where the depot follows its repository, and the yard's where the yard holds it. To be back on the repository for everything, press Take on the depot's own flow too, in either order. The type's flow stays in the store, unused. If an open bead is in a stage that the depot's own flow lacks, nothing changes and the window names the bead.

A depot's own flow with no file in the repository has the line and the first button, which makes `default.flow`. It has nothing to go back to, so no second one. A depot that is a plain folder has no Apply, since `DepotFile` commits to git.

### What the yard keeps

The stored flow, the pointer and the stage files, as today. No new kind of record.

One thing is added, because Save now has no review before it. The yard keeps the flow a save replaced in `<home>/stage-history`, where replaced stage texts already go, and the `flow_set` event names it (`prev_digest`, which a stage text's event already has). `yardr flow set <flow> -f <that file>` brings it back. About 10 lines.

### The call

`PutDepotFlow` takes `depot`, `type`, `flow`, `read`, `files`, `actor` and `weighed`. It takes the place of `CopyRepoFlows` everywhere that is listed, so `internal/rpc` does not grow.

- `flow` is the whole flow: stages, moves, roles and numbers. `files` are the stage texts that changed. A new stage and its text are one save.
- `read` is the digest of the flow the person saw, and each file has its own. If either has moved since, the save is refused and the window keeps what was typed.
- With texts alone, the flow stays as it is. With neither a flow nor texts, the call goes back. With no `type`, it takes the repository's for every flow that has a file there. With a `type`, that type follows the depot's own flow, and it is refused for a type that has a file: beside a depot's own flow in the yard, that type would follow the yard's flow and not its file (trial 5).
- A type that has no flow of its own gets one, named `<depot>.<type>`, with its pointer.
- It is for the operator alone, on the yard's machine or on a paired device of theirs. The same goes for `PutStageFile`, which stays for `yardr flow set-stage`.
- It refuses a flow that lacks the stage of an open bead, as `flow set` does. It also refuses a new role that nobody works, since beads there would wait for nobody.

The `Line` read gains two fields per flow: `digest`, to send back as `read`, and `governs`, the other depots and types that follow the flow. "Only in the yard" needs no field: it is a flow whose `source` is the yard's and that has no `shadows`, the file it stands in front of.

### A crew member's change is one card

`PutFlow` and `SetFlowPointer` will ask what `PutStageFile` asks: is this the operator? That closes trial 1.

A crew member then files one card for the whole change: the flow, the stage texts and the pointer. It carries the same thing as your Save, and approving it makes the same write. The command on it is `yardr depot flow`, which exists and today only points a depot at a flow. It learns to take the flow itself:

    yardr depot flow footplate --type workshop -f workshop.flow --stage new=new.md

You can type that in a terminal, and it is `PutDepotFlow`. A crew member asks for it:

    yardr bead ask <bead> - --run-flow workshop.flow --run-stage new=new.md <<'ASK'
    Q: Give footplate's workshop beads a flow of their own?
    C: Workshops have two stages and no code to land.
    R: depot flow footplate --type workshop
    ASK

- **The card shows all of it**: what changes in the stages and roles, each text whole, the other depots that follow the flow, and, for a depot that follows its repository, which files stop governing. The texts stand in the card's own sentences, as the `flow set-stage` card's does, and clients draw those already.
- **All or nothing.** It is one write. If the flow, a text, the pointer or the repository has moved since the card was written, nothing is written and the card is asked again.
- **Either part can stand alone.** Three texts and no flow are one card. For a role or a `max` the flow file is the flow as JSON (from `yardr flow show <flow> --json`), as for `flow set` today.
- **Each text is at most 32 KiB, and all together 128 KiB.** Both limits exist (`MaxRunFlow`, `MaxRunPackFiles`).

This card is made from the `flow copy-repo` card, which already shows a changed flow for one place of a depot and points the depot at it in one write (yardr-0nm4). It takes the place of that card and of the `flow set` card. The `flow set-stage` card stays, since one text is one card there already. A flow that no depot follows has no card of its own any more: the yardmaster can file `yardr flow set <name> -f <file>` as a general card, which works today.

`line apply` was the other candidate. It carries a whole plan on one card, but it only adds what the yard lacks, and its folder must be in a depot's checkout, which is the commit this design does away with.

Closing trial 1 takes something from the yardmaster, who has run `yardr flow set` and `yardr depot flow` 40 times since 3 October. The last was on 7 December. Whether the yardmaster gets them back without a card is for yardr-6g18.

What a script does, and what command a group runs, is no part of a line edit. They keep the cards `line apply --replace`, `group add` and `group set`.

### The trap

Once the yard holds a depot's line, a bead that lands a change in `.yardr/flows` or `.yardr/line.yaml` changes nothing there. This will happen: in the last 30 days, 26 commits touched those files across seven depots, 11 of them in yardr.

- A person sees it as "Differs from the repository" in Build (for a type's flow that only the yard had, from the moment its file lands), and in `yardr depot sources`. The yard cannot say which side moved.
- A builder sees it in the brief, where the line `flow web.default (store)` gets the words "the repository's .yardr/flows is not read".

### Cards, before and after

The cards you have to approve, for a flow in the store. "You" is a change you make yourself; "crew" is one the crew proposes.

| Change | You, before | You, after | Crew, before | Crew, after |
|---|---:|---:|---:|---:|
| A stage's text | 0 | 0 | 1 | 1 |
| A stage's role or `max` | 1 | 0 | 1 | 1 |
| A new stage with its text | 2 | 0 | 2 | 1 |
| A new flow for one type, with one text | 3 | 0 | 3 (2 at best, trial 3) | 1 |
| A new depot | 4 | 4 | 4 | 4 |

Your own changes had cards before because a device could not save them: you wrote a mail, and the yardmaster filed the cards. For a depot that follows its repository, each of the first four was a bead with its review and landing, or a copy first. After, the table holds for it too.

The real cases:

- **The `workshop` flow on footplate, 22 December: 3 cards** (45332 the flow, 45384 a stage's text, 45386 the pointer). By your own Save it is 0. Proposed by the crew it is 1.
- **The `video` flow on yardr-design, 27 November: 5 cards** (32273 the flow, 32278 to 32280 three texts, 32281 the pointer). By your own Save it is 0. Proposed by the crew it is 1.
- **yardr-team's set-up, 19 December: 4 cards** (43489 the depot, 43498 and 43510 two groups, 43501 the base). None is a line edit, so this design removes none of them. yardr-6g18 is where they can go.
- **One script replaced in the lines, 22 December: 5 cards** (45108 to 45111, 45124). Still 5, for the same reason.

### yardr-4216, the move to lines with roles

- **The move becomes giving the yard's flows their roles.** That is a Save per flow in Build, or one crew card per flow. It needs no commit, and it can go stage by stage, since a stage with no role still goes by its route.
- **A stage that a script works comes last.** Its role is bound by the depot's import record, which only `line apply` writes, so that stage keeps its route until the depot's one apply card.
- **A line file in a repository becomes an export**: a record, and what a second yard starts from. A second yard that clones the repository follows the file until its own first edit.
- **yardr-team-374e should land.** Its line governs yardr-team until somebody edits it in the yard. Nobody should make that first edit before bead 2 below is in, or landings there lose their script (trial 4).
- **The order of the depots and the 13 seat rows still hold.** A shared flow needs care: a role set on `starter.default` is set for three depots. yardr-design, whose builders differ, still needs its own flow first, as yardr-4216 has it.

### What goes

| Where | Goes | Comes |
|---|---:|---:|
| `internal/store` | about 700: the `flow copy-repo` card (`runask_flowcopy.go`, 389), the parts of `flowcopy.go` (682) that only the command used (about 90), and what only the `flow set` card uses in `runask_flow.go` (about 220 of 410) | about 500: the gate 12, the call 200, the one card 290 |
| `internal/rpc` | `CopyRepoFlows`, 0 net | `PutDepotFlow`, 0 net |
| `internal/cli` | about 120: `flowcopy.go` (85) and the card's flags | about 80: the flags of `depot flow` and `bead ask` |
| footplate | at least 310: the choice "Apply to yard" or "Propose to repository" at each edit, the mails that asked for a flow or stage card, and the Compare and Adopt drafts | about 390 |

The store and rpc have 28 lines of room each today. The "goes" of the tables are counted, except where they say about; the "comes" are estimates.

- **What is new to learn:** one call (`PutDepotFlow`), two fields on `Line` (`digest`, `governs`), `-f` and `--stage` on `yardr depot flow`, `--run-stage` on `yardr bead ask`, one field on an ask that holds the stage texts, and in the window the words "Only in the yard" and "Follow footplate's own flow". No new record and no new command.
- **The rest of `flowcopy.go` stays**, as the inside of the first Save.
- **`DepotFile` stays whole** (`internal/depotfile/edit.go`, 523 lines). I looked for parts that only an edit needed. Applying needs the read, the commit, the check and the push all the same.
- **What footplate-mqa3 took out:** the "differs" line comes back, with its two buttons. The choice at each edit and the copy step stay out.
- **yardr-nney**, which was to remove the copy, is closed: the first Save is made of it.

## 4. Left out

- **Merging the two sides.** You pick one, and for applying you pick file by file.
- **Taking back one type's flow that has a file, and not the depot's own.** The yard cannot do that today either: a depot's own flow in the store stands in front of every type's file.
- **A list of a line's versions in the window.** The replaced flow is kept and a command brings it back.
- **Writing `line.yaml` from the window.** The bead does it.
- **Folding the `flow set-stage` card into the new one.** It works, and one text is one card either way.
- **Keeping the yard and the repository in step by themselves.**
- **Which commands the yardmaster runs without a card.** yardr-6g18.

## 5. The beads it would become

In the order they land. Sizes are sessions of a builder.

| | Bead | Depot | Size | After |
|---|---|---|---|---|
| 1 | Ask the operator before anyone else replaces a flow or repoints a depot | yardr | small, 1 | |
| 2 | Save a depot's whole flow in the yard with one call | yardr | large, 2 to 3 | 1 |
| 3 | Propose a depot's flow, its texts and its pointer on one card | yardr | medium, 1 to 2 | 2 |
| 4 | Save every line edit in the yard | footplate | medium, 2 | 2 |
| 5 | Show where the yard and the repository differ, with apply and take | footplate | medium, 1 to 2 | 4 |
| 6 | Reword yardr-4216 and close yardr-nney | yardr, the yardmaster's | no code | 3 |

**1. Ask the operator before anyone else replaces a flow or repoints a depot**

- *Goal:* `PutFlow` and `SetFlowPointer` ask `ActChangeFlow`, and the refusal names the card to file.
- *Where to look:* `PutStageFile` in `internal/store/repoflows.go`; `ActChangeFlow` in `internal/store/policy.go`, which still lets an approved `line apply` through. `flows.go` is at its line ceiling, so something moves out of it. About +12 in the store.
- *Done when:* the four commands of trial 1 are all refused from a crew pane; `line apply` and the approved cards still write; the gate passes. Until bead 3 is in, a pointer is the yardmaster's general card, as it is today.

**2. Save a depot's whole flow in the yard with one call**

- *Goal:* `PutDepotFlow` as in section 3; the replaced flow kept; the script found for a depot's own flow; roles compared in "differs"; the two fields on `Line`; the words in the brief. `CopyRepoFlows`, `flow copy-repo` and its card go. About -280 in the store.
- *Where to look:* `planCopy` and `copyRepoFlowsPlan` in `internal/store/flowcopy.go`, which can already write an edited flow in the copy's write, and `flowCopyPlan` in `runask_flowcopy.go`, which puts the edited flow in the plan; `internal/store/stagehistory.go`; `flowPack` in `line.go` and its uses in `seats.go` and `flowroles.go`, where a depot's own `--max` must not win over what was just saved; `FlowDiffersFromRepo` in `flowdrift.go` and `Flow.Digest`; `flowReach` in `runask_flow.go`; `internal/cli/beads.go`.
- *Done when:* tests cover a first save on a depot with `.flow` files and on one with a `line.yaml` whose stage is a script, which still finds its group; a save over a flow or a text that moved, refused with nothing written; trial 2 again, with the first edit's moves brought back from the history; taking the repository's; a type's first flow, with its pointer, on a depot whose repository has no flow for that type; that type back on the depot's own flow, once with that flow in the repository and once in the yard; the same refused with a bead in a stage the own flow lacks, and for a type that has a file; taking the repository's with such a type beside it, which keeps its flow; a crew member refused; `docs/api.md`, `docs/flows.md` and `docs/users.md` say it. The store's ceiling stays, since bead 3 needs about 70 of the lines.
- *Breaking:* a script that runs `yardr flow copy-repo`, and a program that calls `CopyRepoFlows`.

**3. Propose a depot's flow, its texts and its pointer on one card**

- *Goal:* `yardr depot flow <depot> [--type <type>] -f <file> [--stage <stage>=<file>]` saves through `PutDepotFlow`, and a run ask of the same command carries the flow in `--run-flow` and each text in `--run-stage <stage>=<file>`. Its approval makes the write of `PutDepotFlow`. The `flow set` card goes, and the refusal of one names this command. About +70 in the store: 290 come and 220 go.
- *Where to look:* `runask_flowcopy.go` as it was before bead 2 (`flowCopyCard`, `copySeen`, `flowCopyStale`), which this card is made from; `flowSetStageCard` for how a text is shown; `flowReachWords` and `flowDiffLines` in `runask_flow.go`, which stay; `runFiles` in `runask_proposed.go`; `parseRow` in `runask_parse.go`, where the row answers `errNotRow` for `depot flow <depot> <flow>` and `--clear`, so those stay general cards; `bead_ask_run.go`. `internal/cli/ops.go` is at its line ceiling, so `depot flow` moves to a file of its own.
- *Done when:* tests cover the `workshop` case as one card, with its flow, a text and its pointer in force after one approval; three texts and no flow; a role alone; a depot that follows its repository, whose other flows come along; an approval after the flow, a text, the pointer or the repository moved, refused with nothing written; a crew member who is not the yardmaster filing it; a new flow that lacks the stage of an open bead, refused at the ask. The terminal command and the approved card leave the same yard. `docs/flows.md` and `docs/users.md` say it, and the store's ceiling is lowered to what is left.
- *Breaking:* a `flow set` card is refused, and one that waits when this is installed has to be asked again.

**4. Save every line edit in the yard** (footplate)

- *Goal:* Edit in Build and in the bead's drawer saves with `PutDepotFlow`: text, moves, a new stage, a type's flow, role, `max`, `pace`. The window offers only roles that somebody works, and names the other depots of a shared flow. The choice at each edit and the flow mails go.
- *Where to look:* `destination_choices`, `edit_repo_file` and `compare_source` in `src/window/stagefile.rs`; `build_targets`, `build_review` and `line_flow_mail` in `src/model.rs`; the cards sheet in `src/window/build.rs`, which stays for groups' commands.
- *Done when:* a first edit on a depot that follows its repository is one Save; a refused save keeps what was typed; nothing about a flow is mailed; a yard without the call says so and offers the bead.

**5. Show where the yard and the repository differ, with apply and take** (footplate)

- *Goal:* the line and its two buttons, from `differs_from_repo`, and the "Only in the yard" line with its own two, from a flow with no `shadows`. Whether the repository has a `line.yaml` is a read of that path with `DepotFile`. Apply opens the repository's file with the yard's text in it, in the editor of footplate-haa2, and saves with `DepotFile`. The flow file goes first, since a text for a stage that the repository's flow lacks is refused.
- *Done when:* applying a flow keeps the comments above its first stage; roles and a `line.yaml` offer the bead; after applying, the yard's line still governs; Take shows what changes before it is pressed, and names the types that keep a flow of the yard's; applying a type's flow that has no file and no roles makes `type/<type>.flow` and then its texts, after which the line is gone; in a repository with a `line.yaml` the same button files the bead and commits no `.flow` file; following the depot's own flow shows a refusal with the beads it names; a depot's own flow with no file has no second button, and a plain folder no Apply.

**6. Reword yardr-4216 and close yardr-nney** (the yardmaster's)

- *Goal:* yardr-4216 says what section 3 says of it. No depot gets a new `line.yaml` for the move's sake.

## 6. Open question

1. **When you edit a flow that several depots share, should it change all of them?** `starter.default` is shared by three depots, and `design.design` and `contributors.pr` by five each.
   - **a. Yes, all of them. The window names them before you save (recommended).** This is how it works today, and it costs one line in the window. A depot that should differ gets a flow of its own when you want one.
   - b. No, only the depot you are in. Your Save gives it a copy of its own. Nothing surprises the other depots, but every shared flow falls apart into copies, and a fix then has to be made in each. About 20 lines more in the store.
