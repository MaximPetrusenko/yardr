# The yard marks the bead types it keeps for itself

Design yardr-txd9, proposed 2026-12-23. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Some words first, for a reader who has not used the yard. A bead is one piece of work, and its type is one word (`task`, `bug`, `design`). A depot is the repository a bead is worked in. A flow is the list of stages a bead passes through, and a depot may have a flow for one type of bead. A line is a way of working that a yard imports (the bead calls it a pack, the name the code still uses); it may carry flows for types of its own. The store is the yard's database, and a migration is a rewrite of it that runs once when a newer yardr opens it.

## 1. The question

On 11 December 2026 published pages took the bead type `page`, which yardr.dev's own flow `type/page` already used for its website pages. yardr-chff repaired that one word by storing published pages as `kept-page`. mckean then asked, as the bead reports it, whether types from packs should carry the pack's id, or whether something else should keep them from colliding with the yard's own types. The bead names three answers: mark the yard's types, mark the packs' types, or do both or neither.

## 2. What exists today

Read on 23 December 2026 at yardr eae4e5e56.

### 2.1. The words the yard's code knows

They are of two kinds, and the bead lists only the first.

**Types the yard keeps for itself.** Nobody works a bead of these types.

| word | constant | what the code does with it |
|---|---|---|
| `journal` | `TypeJournal`, `internal/store/beads.go` | a crew member's journal, and the provider journal |
| `memory` | `TypeMemory`, same file | what `yardr remember` keeps |
| `kept-page` | `TypePage`, same file | a published page |
| `question` | `TypeQuestion`, same file | a bead that exists only to carry a question |

The first three are in the map `NotWork`. `resolveFlow` (`internal/store/flows.go`) answers "no flow" for a type in `NotWork` before it looks at any pointer or file. `question` is not in the map, so a flow does govern it: a question asked in a depot starts in the first stage of the flow that governs it there (`AskNew`, `internal/store/asks.go`), and moves along that flow. `ready` (`beads.go`) never lets one be worked, whatever the flow.

**Types the yard gives extra rules, and a depot's flow governs.** `train` and `wagon` (`internal/store/trains.go`) are the types of work that lands together, and `pr` is compared as a bare string in `internal/dispatch` and `internal/runner/herdr`. People point flows at these words on purpose: `docs/flows.md` shows `yardr depot flow yardr --type train yardr.train`, and this depot has `.yardr/flows/type/wagon.flow`. A rule that refused a flow for every word the code knows would break them.

### 2.2. How a type gets a flow

- **A pointer in the store.** `Store.SetFlowPointer` (`internal/store/flows.go`) serves `yardr depot flow`, `yardr depot source` and `yardr line apply`. It does not look at which word the type is. `yardr depot flow web --type memory code` succeeds today, stores the pointer and prints that memories follow `code`. It has no effect on which flow a memory follows, because `resolveFlow` never reads that pointer.
- **A copy of the repository's flows.** `copyRepoFlowsPlan` (`internal/store/flowcopy.go`) writes pointers itself. It copies only flows that already govern.
- **A file in the repository.** `.yardr/flows/type/<word>.flow` governs by being there (`flowFile`, `internal/store/repoflows.go`). No command is run and no pointer is written. **This is how yardr.dev's `page` got its flow**, so a check on pointers alone would not have seen the collision of 11 December.

### 2.3. How a bead gets a type

`Store.CreateBead`, `Store.AskNew` and `Store.UpdateBead` take only a type that `validName` allows (`internal/store/beads.go`): lowercase letters, digits, `.`, `_` and `-`. The check has stood unchanged since v0.1.0, the first release. A bead from another yard may only be a `task`, `bug` or `feature` (`peerBeadTypes`, `internal/store/peerbeads.go`). So **no bead that a person, a line or another yard makes can have a type with any other character in it**.

The yard makes most of its own beads through the same check: memories and questions through `newBead`, the function `CreateBead` and `AskNew` are built on, and the provider journal through `CreateBead` itself (`internal/rpc/providerstep.go`). A published page goes straight to `createBead`, below the check, and **takes the depot of the bead it was published from** (`PublishPage`, `internal/store/keptpage.go`). So the yard can store a type that people cannot, and its bead can stand in a depot that has flows.

A pointer's type and a flow file's name are not checked at all. Someone can write `.yardr/flows/type/yard:page.flow` or point a flow at `yard:page` today, though no bead has such a type.

### 2.4. What a migration can and cannot repair

Migration 38 (`internal/store/migrate_038_kept_page.go`) had to tell a published page from a work bead when both had the type `page`. It could do so only because a published page has a note with a file. A bead's row does not say whether the yard or a person chose its type. A migration also cannot read a depot's repository, since git does not run inside a store transaction (the comment on `migrateFlowPointers` says so).

So once the yard takes a word that a depot already uses, the repair is always to move the yard's word, and that works only if the yard's beads can be recognised some other way.

### 2.5. Room in the core

`sh .yardr/test sizes` gives `internal/store` 107,912 lines of 107,917. `beads.go` and `flows.go` are both exactly at their own ceilings.

## 3. The proposal

**Take option 1: the yard's side carries the mark, and the mark is a character no other type can hold.** From now on every new type the yard keeps for itself begins with `yard:`, as in `yard:page`. The four words it has stay as they are and are listed as exceptions. From option 3 ("neither"), take the one useful part: a test that fails when someone adds a bare word.

The reason for option 1 is where the collision came from. A depot chooses its words in its own repository, where the yard cannot see or refuse them in time. The only side yardr controls completely is its own, and four words in its own code are fewer than every type in every line and depot.

The reason for the colon is that people cannot have used it (section 2.3). A prefix spelled with characters a type may hold, such as `yard.`, may already be in a store. It would need a migration to clear it, and the migration would need a word to rename to, which may be taken too. With the colon there is nothing to clear. Labels already use a colon in the same way (`kind:design`).

### 3.1. What is new

1. **A constant for the prefix**, `yard:`, with a comment that says what it relies on: `validName` must go on refusing a colon.
2. **A new type of the yard's own goes into `NotWork`**, as the first three did. `resolveFlow` then answers "no flow" for it before it looks at any pointer or file, and it is never ready or routed. That code does not change.
3. **`SetFlowPointer` refuses to point a flow at a type in `NotWork`, or at one beginning with `yard:`**, since the pointer would never be read. Clearing one stays allowed.
4. **A line's plan is refused** when it would create a pointer that `SetFlowPointer` refuses, so `yardr line apply` stops before it writes anything.
5. **A test holds the list.** It reads the string constants named `Type…` in `internal/store`. Each must be one of the four old words, or `train` or `wagon`, or else begin with `yard:` and be in `NotWork`. Its failure message names the page in `docs/flows.md` that explains the rule. It cannot see a word compared as a bare string, as `pr` is.

There is no migration. The refusal to give a bead such a type is the one that exists. What a person sees:

```
$ yardr depot flow web --type memory code
yardr: type memory is the yard's own: no flow governs it (docs/flows.md, "Types the yard keeps")

$ yardr bead create "Pricing" --depot web --type yard:page
yardr: bead type "yard:page": use lowercase letters, digits, '.', '_' or '-' (starting with a letter or digit)
```

The first message is new and the second is today's.

### 3.2. Where the checks stand, and where they do not

- **What makes a new type safe is its spelling and `NotWork`, not the refusals on pointers.** Those only tell a person early. They cannot see a flow file in a repository.
- **A flow for `question` stays allowed**, by pointer and by file. It has an effect today (section 2.1), and nothing in this question asks for that to end.
- **The refusal stands in `SetFlowPointer`**, not in `packDepotPointer`, which the flow copy also calls. A copy moves only flows that already govern, so it never meets a type in `NotWork`.
- **Reading a repository's flows refuses nothing.** This settles point 4 of note 39978 on yardr-chff: there is still no guard there. A refusal would stop the depot's other flows too. A file for a `yard:` type is read and governs nothing, as `type/memory.flow` does today.
- **A hook's stage map cannot name a `yard:` type.** Its keys are written `<type>:<stage>` and are read up to the first colon (`MapKey`, `internal/store/hooks.go`). `yard:page` there means stage `page` of a type `yard`, as it does today. The yard's own types have no issue to move, so none needs a key.

### 3.3. What each option costs

The lines are estimates, counted as `internal/store` lines unless another package is named.

| option | core lines | migrations | would it have prevented 11 December? | what people type |
|---|---|---|---|---|
| 1. The yard's types take the prefix `yard:` **(proposed)** | about +25, and about +5 in `internal/pack` | none | yes: the yard would have stored `yard:page` | unchanged |
| 1, spelled `yard.` | about +65 | one, which has to find a free word for each type it renames | yes, on a yard with no such type | unchanged, unless they had such a type |
| 1, and rename the four old words | about +40 more, on top | one, over every memory, journal, question and page | the same | unchanged, but API clients see new type words, and `question` would need an exception to keep its flow |
| 2. A pack's types become `<pack>.<type>` | about +150, **if** a rule is chosen for the records described below | one, plus an answer from the operator where the rule gives none | **no**: `page` came from a repository | `--type design.design` for `--type design` |
| 3a. Both | about +175, with the same condition | one | yes, by option 1's half | as option 2 |
| 3b. Neither, only the test and a list in the docs | 0 | none | no: the test cannot see a depot's words; it only makes the author stop and think | unchanged |

**Option 2's estimate depends on knowing which pack a record came from, and the store does not say.** A bead's row has its type and its depot but no pack, and two packs can bring the same type: `starter` and `dir` both carry a flow for `train`. A migration would have to work it out:

- *From the pointer.* Where the bead's depot has a pointer for the type, the flow it names, checked against the import record (`PackImport`, `internal/store/packs.go`), gives a pack. But it gives the pack that governs the type now. A closed bead may be from a line that was replaced since.
- *With no such pointer, nothing says.* The bead may be from a line since removed, or typed by hand. The choices are to leave it with its bare type, which then matches no pack's flow or route, or to ask the operator.
- *Routes, hook maps and subscriptions may name a type and no depot.* One route for `issue` serves every depot, whichever pack each took its `issue` from. It would have to become one route for each pack. The hook conditions that name a type, such as `type=pr` in `packs/contributors/line.yaml`, are not touched by `renameTypes` at all.

On this yard 318 beads have a type that a pack brings (150 `design`, 87 `pr`, 74 `issue`, 7 `train`). For 310 of them the depot has a pointer for the type today; for 8 it has none (4 `design`, 4 `train`). The +150 counts the pointer rule, with the rest left bare. It counts no way of asking the operator, and no record of the pack on each new bead, which would be needed to avoid the same guess later. The code also compares types with `train`, `wagon` and `pr` in about 30 places outside the migrations, and each would have to recognise `starter.train`.

None of this changes the choice, since option 2 does not cover what happened.

### 3.4. What an upgrade does to a yard that already has a flow for the word

| the yard already has | what the upgrade does |
|---|---|
| a flow for a word such as `page`, and yardr later adds a type for pages | Nothing. The new type is `yard:page`, so the two never meet. |
| beads, a pointer or a flow file for `yard.page`, for `yard-page`, or for both | Nothing. They are ordinary words and stay so. Nothing is renamed, so no two of them can be merged. |
| a flow file `type/yard:page.flow`, or a pointer for `yard:page` | Nothing: no bead has the type, so it governs nothing. If yardr later adds that type, the yard's pages do not follow it either, because the type is in `NotWork`. |
| a pointer or flow file for `journal`, `memory` or `kept-page` | Nothing: it is ignored as before. The pointer can no longer be set, but `yardr depot flow <depot> --type <word> --clear` still removes it. |
| a pointer or flow file for `question` | Nothing. It governs questions as before, and can still be set. |
| a line with a flow for `journal`, `memory` or `kept-page` | `yardr line apply` refuses it from now on, where it used to set a pointer nobody read. No line that ships with yardr has one. |
| a flow for a bare word that yardr takes anyway, against this rule | What happened on 11 December: the depot's beads lose their flow, are no longer offered as work, and may be impossible to file. No migration can be relied on to repair it (section 2.4). The test in section 3.1 exists to stop this before it lands. |

## 4. Left out

- **Clearing beads out of the prefix with a migration.** The colon makes it unnecessary. An earlier draft had one (section 7).
- **Renaming the four old words.** They are in released versions (`kept-page` since v0.24.0), and API clients can see them. On this yard a rename would rewrite 1,558 beads (1,163 memories, 367 questions, 21 pages, 7 journals). It would remove a possible collision for a depot that wants its own `question` or `journal`, but no depot here has asked for one.
- **Marking packs' types.** Two lines that both bring a flow for `issue` to one depot do meet, but the plan already shows it: the second line's pointer is reported as different and the first stays (`internal/pack/plan_flows.go`). That is a choice between two lines, not the yard taking a word.
- **A refusal where repository flows are read**, for the reasons in section 3.2.
- **Reserving stage names or labels.** `StagePage` is `page` too, but a stage belongs to a flow, and a published page has none.

## 5. Open questions

1. **How is the prefix spelled?**
   - `yard:`: about +25 store lines and no migration. The type looks unlike every other, and a hook's stage map cannot name it.
   - `yard.`: reads like the flow names `design.design` and `starter.train`, but people can already have such types. It costs about +65 store lines and a migration that must pick a free word for each one it finds, and it cannot see whether a flow file in a repository already uses that word.
   - `yard/`: as safe as the colon, since `validName` refuses a slash too. But a type is used in paths and web addresses, where a slash means something else.
   - I would take `yard:`, and the document uses it throughout.
2. **Should `kept-page` become `yard:page` now, as the first word under the rule?**
   - Leave it: no cost, and four exceptions to explain.
   - Rename it: about 35 store lines and a migration of its own. The migration is safe, since no bead can have the type `yard:page` already. On this yard it rewrites 21 beads. API clients that compare the type must change a second time in one month. It also ends filing a page as a plain bead (`yardr bead create --type kept-page --stage page`), which works today and which five tests do; `yardr page publish` stays the way to make one.
   - I would leave it.
3. **What about a future word that people do type and flows do govern, as `train` and `wagon` are?** The prefix cannot serve it, since nobody could type it. Without one, a depot that already has a flow for the word gets the yard's rules on its beads.
   - Decide each one when it comes: the test fails on the new constant, and whoever adds it to the list writes a breaking-change line for the release. No further cost.
   - Require each to be switched on by the depot: safe for every depot, but a setting for something nobody has asked for yet.
   - I would decide each one when it comes.

## 6. The beads it would become

### 6.1. Reserve the prefix `yard:` for the bead types the yard keeps

- **Goal.** A new type of the yard's own cannot collide with a type of a depot or a line, and the test says so to whoever adds one.
- **Where to look.** `validName`, `NotWork` and the `Type…` constants in `internal/store/beads.go`, and `TypeTrain` and `TypeWagon` in `trains.go`; `SetFlowPointer` and `resolveFlow` in `internal/store/flows.go`; `PublishPage` in `internal/store/keptpage.go` for how the yard makes a bead below the check on types; the branch of `internal/pack/plan_flows.go` that creates a pointer; `TestDepotFlowTypePageIsWork` in `internal/store/keptpage_test.go`. `beads.go` and `flows.go` are at their ceilings: move the constants and `NotWork` out of `beads.go` into a file of their own, with the new check beside them, and make room in `flows.go` by moving `FlowPointer.change` to `flowdrift.go`.
- **Store lines.** About +25, against 5 free, so it needs a raise in `docs/contracts/raises/`. About +5 in `internal/pack`. No migration.
- **Done when.**
  - `CreateBead`, `AskNew` and `UpdateBead` refuse to give a bead the type `yard:x`, and the test that pins this says the prefix relies on it.
  - `SetFlowPointer` refuses `journal`, `memory`, `kept-page` and `yard:x`; it accepts `question`, `train`, `wagon`, `pr`, `page` and `yard.x`; and it clears a pointer that already stands at any of them.
  - In a depot with a `default.flow` and a `type/kept-page.flow`, a page published from one of the depot's beads follows no flow and is not ready.
  - A depot with beads, pointers and flow files for both `yard.x` and `yard-x` keeps each on its own flow.
  - A question asked in a depot with a pointer for `question` starts in that flow's first stage, and copying a repository's flows with a `type/question.flow` still works.
  - `yardr line apply` of a line with a flow for `memory` writes nothing.
  - The test over the constants fails when a bare `TypeFoo = "foo"` is added, and when a `TypeFoo = "yard:foo"` is added that is not in `NotWork`.
  - `docs/flows.md` has a section "Types the yard keeps" with the four words, the rule, and what someone who adds a type does: make the bead through `createBead`, put the type in `NotWork`, and say whether its type may be changed (`checkPageUpdate` is the model).
- **Depends on** question 1.

### 6.2. Warn in `yardr flow show` about a flow for a type that follows none

- **Goal.** A person whose flow is ignored is told so. Today a `type/memory.flow` file is ignored with no word to anyone. Nothing in 6.1 relies on this, so it can be dropped or done at any time after it.
- **Where to look.** `flowViewsAt` and `attachStrays` in `internal/cli/flows.go` (81 lines of room), which already attach warnings about stage files nobody reads. `DepotFlows` leaves out a flow that `resolveFlow` does not answer with, so read the repository's files and the pointers instead.
- **Store lines.** 0. About +25 in `internal/cli`.
- **Done when.** `yardr flow show <depot>` prints one warning for a `type/memory.flow` file, one for a `type/yard:x.flow` file, and one for an old `memory` pointer with the command that clears it; and a depot with `type/page.flow`, `type/yard.x.flow` or `type/question.flow` gets no warning.
- **Depends on** 6.1, for the check it shares with `SetFlowPointer`.

If question 2 is answered "rename it", that is a third bead after 6.1: about +35 store lines, with `migrate_013_wagons.go` as the model for the migration. If question 1 is answered `yard.`, 6.1 has to be written again, with the migration and the rule for a word that is taken.

## 7. What the critiques changed

### 7.1. The first (note 46183)

1. **The yard's own beads passed the proposed checks.** Correct. `PublishPage` makes a bead in a depot below those checks, so an existing flow file could have governed it. The second draft moved the rule into `resolveFlow` for the whole prefix and added a migration. In this one the type itself goes into `NotWork`, which `resolveFlow` already asks, and the test requires it.
2. **Refusing pointers for `question` would have ended something that works.** Correct, and it was not intended. The refusal covers only types that follow no flow, and `question` is not one.
3. **A pointer for `memory` is stored, though it has no effect.** Section 2.2 now says so.
4. **The count was one memory short.** Section 4 was counted again for this revision.

### 7.2. The second (note 46223)

1. **Renaming `yard.page` to `yard-page` could merge two types and lose a pointer.** Correct. `renameTypes` keeps the record already under the new word and drops the other, and a migration cannot see a flow file that already uses the new word. Any word the migration could pick has the same fault, because people may use every word it may use. So the change is to the prefix and not to the mapping: with `yard:` there is nothing to rename. The migration is gone, and with it the case of an occupied target, for pointers and for repository flows alike. In its place, 6.1 tests that `yard.x` and `yard-x` both keep their own flows. The estimate falls from +55 store lines to +25.
2. **Option 2's estimate assumed that the pack of each bead is known.** Correct. Section 3.3 now says what a migration would have to go by, where that gives no answer, how many beads that is here, and what the +150 leaves out.
