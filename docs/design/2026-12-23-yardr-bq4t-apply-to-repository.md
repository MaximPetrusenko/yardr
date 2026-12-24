# Edit a repository's flow and stage files in footplate, as one commit

Design yardr-bq4t, proposed 2026-12-23. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Replaced on 2026-12-24 by [yardr-8vn5](2026-12-24-yardr-8vn5-line-in-the-yard.md): an edit is saved in the yard and works at once, and the commit is a second step.

**In short.** Save in footplate on a flow or stage file of a depot's repository makes one commit on the depot's base and pushes it, as a landing pushes. There is no copy in the yard, so there is nothing to bring back. It takes one new call and two beads. `internal/store` grows by 0 lines and `internal/rpc` by 3. A third bead then removes the copy, about 1,130 lines of `internal/store`.

## 1. The question

The operator asked why a flow in a depot's repository cannot simply be edited as the file it is. So: how does the operator change a depot's flow or stage file in footplate, when the file is in the depot's repository, and have that be the end of it?

## 2. What exists today

Read at yardr main b733dd2be and footplate main 3bf4d4f.

**In footplate.** Edit on a repository's stage file offers two buttons (`src/window/stagefile.rs`):

- "Apply to yard" calls `CopyRepoFlows`, which copies every repository flow of the depot into the store and points the depot at the copies, then `PutStageFile` on the copy. The depot stops following its repository.
- "Propose to repository" files a bead of the depot with the new text (`file_review_bead`). A builder commits it, and it goes through the depot's review and landing.

A repository's `.flow` file has no text editor. Build can propose an added stage, by a mail to the yardmaster.

**In the yard.** `PutStageFile` refuses a repository's flow and names the path to edit (`internal/store/repoflows.go`, `repoStageRefusal`). The yard reads a depot's flows from the tip of its local base branch (`RepoFlows`), so a commit there is in force at once, with nothing to apply.

**What a landing does to commit and push** (`contrib/assembly/merge-local`):

1. It fetches the remote named by `YARDR_PUSH` in the `cmd` of the group `<depot>-assembly`, and brings the base up to it by fast-forward only. A base that has diverged is refused.
2. It moves the base with `git merge --ff-only` in the checkout that has it, and only when that checkout is clean. Where no checkout has the base, it moves the ref alone.
3. It runs `git push <remote> <base>`, never forced. When the push is refused, the landing stays on the local base and somebody is mailed.

**What refuses a push.** The remote does: a branch rule that takes only pull requests, a missing credential, or a commit the remote has and we lack. Git exits 1 in each case and prints the remote's words. Every depot here with `YARDR_PUSH` lands by pushing to its base, so none has such a rule in the way of the yard's own login.

**What exists for such a base.** `open-pr` opens a pull request, but only for a bead in the `pr` stage of the public line, with a GitHub App. The bead that "Propose to repository" files works on every depot. So the bead is the way that exists.

## 3. The proposal

### What a person sees

Edit on a repository's stage file, or on its flow file, opens the text. Review shows the difference. Save asks for the unlock, as every stage file save does. Then:

    Saved: commit 4f2c1ab on main of web, pushed to origin.

The file is in force from then on: a session that starts in the stage reads the new text. There is one button, Save, where there were two.

When the save is refused, the text stays in the editor with the reason under it, and a button "File a bead instead", which does what "Propose to repository" does today:

    Not saved: origin takes no push to main (base takes pull requests only). Nothing was changed.

### The call

`DepotFile` takes `depot`, `path`, `text`, `read_at`, `actor` and `weighed`. It lives in `internal/depotfile`, which already reads files at a depot's base and runs git.

Without `text` it only reads: it answers the file as the base has it, and the commit. The flow file's editor needs this, because the `Line` read carries a flow's stages and not its text, and every one of the 19 flow files in the eight repositories I counted has comments that a file written from the stages would lose.

With `text` it saves:

1. **Refuse** a caller who is not the operator, a call without `weighed`, a depot that is not a git one, and a path that is neither under `.yardr/flows/` nor `.yardr/line.yaml`. Refuse a path that is a symbolic link, naming its target.
2. **Refuse while a landing of the depot runs**, naming its bead (question 3).
3. **Fetch, and pick the commit to build on**: the remote's tip where it is ahead of the local base, else the local base. A base that has diverged, or whose checkout is not clean, is refused, as a landing refuses it. Nothing moves yet. The remote is the landing's `YARDR_PUSH`. A depot whose landing does not push gets a local commit, as its landings do, and the answer says so.
4. **Refuse a file that changed** since the person opened it: `git diff --quiet <read_at> <that commit> -- <path>`. A change to any other file is no obstacle.
5. **Make the commit** without touching a checkout (a temporary index, then `git commit-tree`), under the depot's own git identity: `chore: Edit .yardr/flows/default/review.md in the yard`.
6. **Check the flows** at that commit with `RepoFlowsAt`, the yard's own reader. A flow that no longer reads, or a stage file that belongs to no stage, is refused with the reader's words. This is the flow check.
7. **Push, then move the local base** by fast-forward, as a landing moves it. The push goes first, the other way round from a landing, so that a refused push leaves nothing to undo.
8. **Log a `flow_set` event**, which wakes the daemon and makes open windows read the line again.

A stage file with `{{operator}}` in it is shown with the operator's name filled in. A line the person did not change is written back as the repository has it.

The whole call ends within 25 seconds, under footplate's 30. If the answer is lost after the push, the remote is ahead of the local base, and the next save or landing brings the base up.

### What this costs the depot

A saved edit passes neither the depot's tests nor its review, also in a depot whose `.yardr/security_paths` lists `.yardr/**`. That is what editing the file means, and the operator alone can do it. In depot yardr some tests read the flow files (`internal/store/asktemplate_test.go`), so an edit can turn the next landing's tests red. `git revert` takes an edit back, like any commit.

### What I tried

With git 2.50.1, in scratch repositories with a local bare remote:

| Tried | Result |
|---|---|
| A commit made with a temporary index, pushed, then the checkout fast-forwarded | The file changed, the checkout stayed clean |
| A remote whose hook refuses the push | Exit 1 with the hook's words; the local base did not move |
| A remote that moved after the fetch | Exit 1, `[rejected] (fetch first)`; built on the fetched tip, the push went through |
| The base moved while a landing was testing its commit | The landing's own `merge --ff-only` failed |
| The check of step 4 | Passed with another file changed, and refused with the same file changed |

Not run: a refusal by GitHub itself, and any of the new code, which is not written.

## 4. Left out

- **A copy in the yard, a record of it, a three-way check, an apply card, a way back.** With the edit made in the repository there is no second version.
- **A crew member's proposal.** It stays a card or a bead of the depot.
- **A new command.** On the yard's machine the file is there to edit and commit.
- **Directory depots.** Their files are edited in their folder. None here has a flow in its folder.
- **Adding a stage in Build** to a repository's flow. It keeps its mail. The flow file's Edit can do the same by hand.
- **Role files.** Their Edit files a bead today and still does.
- **Trying a change without the repository.** `yardr flow set` and `yardr depot flow` still point a depot at a stored flow by hand.

## 5. Open questions

1. **Does Save stand alone, or beside "Propose to repository"?**
   - **a. Alone (recommended).** One button. The bead is offered only when a save is refused.
   - b. Both, side by side. You choose at each save whether the change is reviewed first.
2. **What happens where the base takes only pull requests?**
   - **a. Footplate offers to file a bead with your text (recommended).** This exists. The bead lands as that depot's beads do.
   - b. The yard opens a pull request from the save. This needs new code and a GitHub credential for each such depot, and no depot here needs it.
3. **What happens when you save while the depot is landing a bead?**
   - **a. The save is refused and names the bead; you press Save again when it has landed (recommended).** Your text stays in the editor. A landing of yardr takes some minutes.
   - b. The save goes in at once. The landing then fails at its last step, and its bead goes back to a builder for another round.

## 6. The beads it would become

Lines are estimates of non-test Go. Today `internal/store` is at its ceiling (107,895 of 107,895) and `internal/rpc` has 3 lines of room (7,177 of 7,180).

| | Bead | `internal/store` | `internal/rpc` | Elsewhere |
|---|---|---:|---:|---|
| 1 | Save a depot's flow or stage file as one commit on its base | 0 | +3 | `internal/depotfile` +150 |
| 2 | Edit a repository's flow and stage files in place | 0 | 0 | footplate: about +120, −430 |
| 3 | Remove the copy of a repository's flows (later) | −1,130 | −4 | `internal/cli` −100 |

None of them waits for yardr-4216. When a depot has moved to a line of its own, its stage files are still under `.yardr/flows/`, and its flows are in `.yardr/line.yaml`, which the call takes.

**1. Save a depot's flow or stage file as one commit on its base** (depot yardr)

- *Goal:* the call `DepotFile` of section 3.
- *Where to look:* `internal/depotfile/git.go`; the comments "Bring the base up" and "Land the tested commit" in `contrib/assembly/merge-local`; `pushOf` in `internal/server/carry_depotpush.go`; `ProviderStep` in `internal/rpc/server.go`, for a call that is not the store's; the `linkSealed` rows of `transports` in `internal/rpc/userclear.go`, whose rule for `PutStageFile` this call takes too.
- *The 3 lines in rpc:* one in `access.go`, one in `OperatorCalls`, and an import and a registration in `server.go`, less one line from the comment above `OperatorCalls`, which has to be reworded anyway. `userclear.go` changes in place.
- *Done when:* tests over a scratch repository with a bare remote cover a save, a read, each refusal of steps 1 to 7, a depot that does not push, and a checkout that is not clean; each refusal leaves both the local base and the remote as they were; `docs/api.md` and `docs/flows.md` say it; the gate passes.

**2. Edit a repository's flow and stage files in place** (depot footplate, after 1)

- *Goal:* Edit on a repository's stage file and on its flow file saves with `DepotFile`. The copy goes from the window: `copy_then_put_in`, the copy's own block and confirmation, and `follow_copy`, about 430 lines of `src/window/stagefile.rs`.
- *Where to look:* `confirm_stage_edit`, `destination_choices` and `file_review_bead` in `src/window/stagefile.rs`; `StageSource::copies_first` in `src/model.rs`; Build's use of `flow copy-repo` in `build_review`.
- *Done when:* a save shows the commit; a refused save keeps the text and offers the bead; a file that moved while it was open is said before Save; nothing in the window calls `CopyRepoFlows`; a yard without `DepotFile` still offers the bead.

**3. Remove the copy of a repository's flows** (depot yardr, after 2 is installed)

- *Goal:* these go:
  - `yardr flow copy-repo`, `CopyRepoFlows` and its card: `internal/store/flowcopy.go` (682 lines, of which about 24 stay), `internal/store/runask_flowcopy.go` (389) and `internal/cli/flowcopy.go` (85).
  - `differs_from_repo` in the `Line` read, and "differs from the repository" in `yardr depot sources`: about 90 lines in the store and 15 in the cli.
  - About 2,100 lines of tests.
- *What stays:* `shadows`. A stored flow can stand in front of a repository's file without any copy, and `shadows` names the command that goes back. `yardr line export` uses the same function.
- *What is lost:* the `flow copy-repo` card, which a crew member can propose today. A crew member's change to a repository's flow is then always a bead of the depot. If that card should stay, so must most of the 1,130 lines.
- *Breaking:* yes, for a script that runs `yardr flow copy-repo`. A copy that already stands keeps working as a stored flow. `yardr depot sources` shows no flow copy on the depots of this yard today.
- *Done when:* no code or user doc names the copy; footplate's fields for `differs_from_repo` are gone or read as absent; the store's ceiling is lowered by what went.
