# A card that installs one signed release

Design yardr-z606, proposed 2026-12-22. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Words used below:

- A *card* is one question the yard puts to a person, answered in footplate, in the web window or in a terminal. A *run card* carries one yardr command, which the yard runs when the person approves. A *typed* run card is a command the yard has read and explains.
- The *server* is the process that owns the yard's store and answers every other program. The *daemon* is the process that starts agents. Both run from one file, the *binary*.
- A *carrying record* is the store's note that an approved command is still to be run. The server takes it (*claims* it), runs the command, and marks it done or failed (`internal/store/carry.go`).
- The *installer* is the word used here for a running `yardr upgrade`.
- The *gate* is the installer's check that the yard runs the new build: the server answers on it, the daemon finished a pass on it, and every recorded web view answers. A web view that was started by hand may answer on the old build.

## 1. The question

The bead asks for "a card that installs one signed release of yardr on a yard its operator runs, by version, and nothing else. Today `yardr upgrade` is the one step that rule 3.1 of yardr-06wz leaves in a terminal." The hard part is that the server which carries an approved command is the program being replaced. The bead puts eight questions, answered by number in section 3.

## 2. What exists today

Read at yardr 553c18e52.

### 2.1 What was read

**The installer does nearly all of it already** (`upgradeRun`, `internal/cli/upgrade_flow.go:33`). In order, with no depot named, it:

1. checks that the caller is the operator (`ActInstallRelease`);
2. reads `latest.json` from yardr.dev, verifies the signature over the release's checksums with the key built into the binary, then downloads the archive and checks its SHA-256 (`internal/cli/upgrade_release.go:104`);
3. takes a lock beside the binary, copies every covered yard's store to `backups/yard.db.before-install`, and keeps the old binary as `yardr.prev`;
4. writes `upgrade.gate`, which stops the daemon from starting agents while the installer lives;
5. renames the new binary into place, and signs it on macOS where `codesign_identity` is set;
6. restarts a web view that runs as a login service, and polls the gate for up to 5 minutes (a web view started by hand is left on the old build, and the check names the command that restarts it: `checkViews`, `internal/cli/upgrade.go:393`);
7. where the gate fails, puts the old binary back, stops the daemon and the server, puts the store copy back if the old build refuses the migrated store, and starts the server and the daemon again where they ran before.

The 5 minutes bound the gate alone. The return in step 7 comes after them, one yard at a time. For each yard it waits up to 30 seconds for the daemon to stop, up to 30 for the server, and up to 10 for each to start, and it copies the store back in whatever time that takes. No limit covers the whole. The return also does not restart a web view: one that runs as a login service was moved to the new build in step 6, and nothing in the code moves it back. That is from reading and was not tried. It is filed as yardr-spnt, apart from this design.

A *covered* yard is this one and every yard on the machine whose login service runs the same binary.

**The server replaces itself.** It looks at its binary every 10 seconds, and when a client of another build calls. On a newer build it finishes the calls in hand (15 seconds at most), closes the store and starts the new build under the same process id (`internal/server/server.go`, `run` and `serve`).

**A general card refuses `upgrade`** (`runask_general.go:292`). If it did not, the server would run the command as its child for at most 2 minutes, and the server that starts next would mark the card failed: "the yard stopped while this ran; whether it finished is not known" (`ResumeCarry`, `carry.go:289`).

**Two carried commands already run detached**, in a session of their own, and outlive the server's step: `up` and `user login` (`SpawnDetached`, `internal/server/server.go:721`). Both mark the card done when the program *starts*.

**The daemon's release check** (`internal/dispatch/releasecheck.go`) runs once a day where `auto_upgrade` is `notify`. It reads the version alone, and mails "yardr v1.2.3 is out (you run v1.2.2): yardr upgrade" to the operator and the yardmaster. A build with no release tag is told nothing, since it cannot be compared.

**When the yard is left down**, the installer writes `upgrade.failed` and tells people through their own notify source, read from the store copy (`upgradeHatch`). It skips the user who ran the upgrade, because that person is at the terminal.

**yardr.dev serves only the newest release.** Its sync script removes the previous one (`scripts/sync-release` in the yardr.dev repository). On 22 December 2026 `checksums.txt` of v0.25.0 answered 200, and those of v0.24.4 and v0.24.3 answered 404. A release that has been replaced can no longer be downloaded from the one host the installer trusts.

**`latest.json` carries no release notes.** They are only on the GitHub release, and no signature covers them.

### 2.2 What was tried

On macOS, on four throwaway yards, each with a running daemon and no agents. The releases were signed with a test key and served from a loopback port. A prototype, since deleted, let the general card carry `upgrade`: the server started the installer detached and left the record claimed, the installer wrote its outcome to a file, and whichever server ran next finished the record from that file.

| what was offered | what happened |
|---|---|
| a good release | The installer outlived the server that started it. The old server began to drain at 28.997 s and the new one was ready at 29.133 s. A probe every 0.2 s never found the socket closed. The gate passed in 6 s. The **new** server marked the card "approved, ran", once. |
| a release whose server does not start | The gate failed at its limit (set to 25 s). The old binary came back and the **old** server marked the card "approved, failed", with the reason. The yard was away for 56 s. |
| a release that migrates the store and then stops | The same, and the store copy was put back. The copy held the claimed record, so the card was marked failed and the upgrade did not run a second time. |
| a good release, with the installer killed after the install | The new server came up. It found the installer gone with no outcome, and ended the card. |
| a release that does not start, with the installer killed | **The yard stayed down.** The daemon tried to start the server each second and then replaced itself with the broken build. Nothing put the old binary back. |

In the two rollbacks about 30 seconds went by between the failed gate and the return. That matches the 30 seconds for which a client retries a dead server (`rpc.ReplaceRetry`), which the installer waits out when it reads the window's events. This cause is from reading and was not measured apart.

The trials also showed that the installer's mails take their sender from the environment and not from `--actor`: they came from the machine's login name, not from the operator who approved.

### 2.3 What was not tried

- Linux, and any yard whose daemon or web view is a login service (launchd or systemd). The service files say that a stop ends the one process and not what it started (`KillMode=process`, `AbandonProcessGroup`), so the installer should live on. A service manager may also start the daemon again in the middle of a rollback, and what follows is unknown.
- Running agents, previews, and a second covered yard.
- `codesign` from a process with no terminal. It may wait on a keychain window, and it is called with no time limit.
- The real release key and the real site.
- A rollback that itself fails.

## 3. The proposal

The person sees this on their device. The figures are examples:

```
Install yardr v0.26.0?
  This yard runs v0.25.0. v0.26.0 is the newest release.
  Signed by yardr's makers: the yard checked the signature with the release
  key it was built with, and the archive against the signed checksums.
  Archive  yardr_0.26.0_darwin_arm64.tar.gz
  SHA-256  41bd6139a74a7041ac99824e17590afc9595897f0dbc4cf75be3b634bbe1daca
  While it runs:
    3 agent sessions go on. No new one starts until it ends.
    The yard stops answering for some seconds.
    The web view restarts.
    The preview "shop" stops, and is started again by hand.
    The yard "lab" on this machine runs the same yardr and moves with it.
  It ends within a minute as a rule. If the new version does not come up, the
  yard goes back to v0.25.0. Expect it to be away for about six minutes then,
  and longer because "lab" moves too. This is an estimate, not a limit. What
  was written to the yard in that time may be lost.
  Release notes
    ...
  Weighs: brings a program the yard will run: yardr v0.26.0

  Approve · Put aside · Decline
```

And afterwards, on the same card:

```
approved, ran: yardr v0.26.0 is installed. Checked in 24 s.
approved, failed: v0.26.0 did not come up, and the yard is back on v0.25.0. <reason>
```

### 3.1 Who installs

**A detached `yardr upgrade`, started by the server from the old binary.** It is the only process that writes the binary, checks the new build and puts the old one back. The server does none of that. It starts the installer in a session of its own and leaves the carrying record claimed.

Three files in the yard's home carry the rest:

- `upgrade.run`, which the server creates before it starts the installer. It names the card, the version, the digest and the approver. It is created only if it is not there, so a second start is impossible. The installer holds a lock on it for as long as it lives.
- `upgrade.outcome`, which the installer writes last: whether it worked, and the words for the card.
- `upgrade.log`, with what the installer printed.

**The approval is marked done by whichever server is running when the outcome is there**: the new one after a success, the old one after a rollback. It does so in one store write, removes the files, and mails the approver. The upgrade's record is never started again by a later server, as a general card's is not. Until there is an outcome, the server looks every 2 seconds, after any other approved command:

| what the server finds | what it does |
|---|---|
| no `upgrade.run` | creates it and starts the installer |
| the lock is held | waits |
| an outcome | marks the card from it |
| no lock and no outcome, 10 seconds after the start | marks the card by the version that runs: "v0.26.0 runs, but its check did not finish", or "the installer stopped; the yard runs v0.25.0" |

The reason for a file and not a call to the store: at the moment the installer knows the outcome there may be no server, or one whose store was just put back. The file waits for either. An agent on the machine could forge it, but it runs as the same user and could replace the binary itself, so this gives away nothing new.

A new release must go on reading the `upgrade.run` and `upgrade.outcome` of the one before. A test holds the two formats.

### 3.2 What the card shows

What stands in the picture above. The yard writes every line; whoever asks for the card gives only the version.

- **The versions** are the tag of the running build and the one in the verified archive's name.
- **The signature is checked before the card is filed.** The server downloads the checksums, their signature and the archive, checks them in the order the installer uses today, and only then writes the card. If a check fails there is no card, and the yardmaster and the operator get the reason by mail.
- **The release notes** become a signed file. The release build writes `notes.md` beside `install.sh` and names it in `checksums.txt`, so the existing signature covers it, and the site serves it. The card shows up to 8 KiB and marks a cut. A release without the file says "This release carries no notes." `latest.json` is not used for them, since nothing signs it.
- **What stops** is counted when the card is drawn and again when it is approved. A changed count does not make the card stale, since sessions come and go. From reading: agent sessions run in herdr's panes and go on; an app preview is stopped by a server restart, while a kept page and a watch are not.
- **The web view** has one of three lines, by how it runs on this yard. Another covered yard whose view differs gets a line of its own.

  | how it runs | the line on the card |
  |---|---|
  | as a login service | "The web view restarts." |
  | started by hand | "The web view was started by hand. It does not restart, and stays on v0.25.0 until someone restarts it." |
  | none runs | no line |

  The answer on the card repeats the second line after a good upgrade, since a view on the old build fails no check and would otherwise go unnoticed.
- **For how long.** "Within a minute as a rule" rests on the 6 seconds of the trial and the 24 seconds in `docs/upgrade.md`. "About six minutes" is the gate's 5 minutes and roughly one more for the return, which took about 30 seconds in the trials. It is an estimate for one yard, and the card says so: the return has no limit over the whole of it (2.1), and it is longer with every covered yard and with a large store. A true limit would have to stop a rollback halfway, which is worse than a late one.

One more line appears where the operator has no notify source: "If the yard does not come back at all, it has no way to tell you." See 3.4.

### 3.3 What the approval is held to

**The version and the archive's SHA-256, both on the card.** The verified archive, its checksums and their signature are kept in `<home>/releases/<version>/`, about 15 MB, and removed when the card ends. After the approval the installer reads them from there, verifies the signature again, and checks the archive against the digest on the card. It asks the network for nothing. A file changed in between installs nothing.

**When a newer release is out, the approved one is still what is installed.** The card named it, and approving one version must never install another. In practice the case is rare: the daily check that finds the newer release takes the old card back ("v0.27.0 is out; its card follows") and files the new one. An approval before that check installs the older of the two, and the next check offers the newer.

The copy is kept because the site no longer has it: a replaced release answers 404 (2.1). Without the copy, every approval that came late would fail.

The approval is refused, and nothing runs, when the yard no longer runs the version the card showed, the kept files are gone or changed, or a rule of 3.6 no longer holds.

A release that its makers *withdraw* is taken back only by the next daily check. An approval in between installs it.

### 3.4 When the new one does not start

**Who notices:** the installer, by the gate, as today. It is the old build in memory, so a broken new file does not touch it.

**How the old binary comes back:** as today, from `yardr.prev`. The daemon and the server are stopped, and started again on it. Until yardr-spnt is done, a web view that runs as a login service may stay on the new build after this, so the failed card adds "The web view may still run v0.26.0" where there is one.

**A store that has migrated** is put back from the copy taken just before the install, as today. What was written after that copy is lost, and the card says so before the approval. The approval and its claim are in the copy, so the upgrade does not run again; the trial showed this. A yard with `upgrade_restore=false` gets no card (3.6), because there a migrated store waits for a person's hands.

**How the person learns of it:**

| how it ended | what tells them |
|---|---|
| the old version is back | the card, marked failed with the reason, and a mail |
| the rollback failed and the yard is down | their notify source, from the store copy (`upgradeHatch`) |
| the same, with no notify source | nothing but a yard that does not answer; the card said so beforehand |

`upgradeHatch` skips the person who ran the upgrade. With a card that is the very person to tell, so the installer speaks as the yard when a card started it, and skips nobody.

**What this does not cover:** an installer that dies in the minutes between the install and the gate's end, with a build that does not start. The trial left that yard down for good. It takes two failures at once, for example a power cut during a bad upgrade. It needs a person at the machine: `yardr.prev` and the store copy are both there. Pick 3.

### 3.5 Who files the card

**Both the daemon and the yardmaster, through one path in the store.** Neither supplies a fact beyond the version.

- The daemon, where `auto_upgrade` is `notify`: its daily check finds a newer version and asks the server to offer it. The card replaces both of today's mails, which name a terminal command. The setting keeps its two values and its default, `off`.
- The yardmaster, when a person asks: `yardr bead ask <bead> --run "upgrade v0.26.0"`. Without this, a person whose setting is `off` would have no door but the terminal.

The server fetches and verifies before the store writes, as it does for a pack from the packs repository (`SetPackFetcher`, `internal/store/delegation_repo.go`). One upgrade card stands at a time; a second request for the same version is refused and names the first.

**The coming value `release` is no longer wanted.** It would install with nobody asked. The card makes the same upgrade one tap, and it is the tap that accepts a store migration which cannot be undone later. Pick 1.

### 3.6 What it never does

Each is refused when the card is filed, and again when it is approved.

| never | how it is held |
|---|---|
| a local build or a depot | the card's command is `upgrade <version>` and takes no flag, so `--from` cannot be written |
| a yard with `upgrade_from` set | refused: that yard builds itself from a depot, and two ways to install would undo each other |
| an older or the same version | compared with the running tag; a build with no tag is refused, since it cannot be compared |
| any version but the newest at filing | the site has no other |
| a hosted yard | refused where `hosted` is true: the hosting service upgrades it |
| a yard with `upgrade_restore=false` | refused (3.4) |
| a binary whose directory the yard cannot write | refused, naming the directory, so no card stands that cannot work |

The general card goes on refusing `upgrade`, and its message names this card. A shell card can still run `yardr upgrade`, unless pick 5 (b) of yardr-06wz is built.

### 3.7 Weight and gate

**Class `code`, and so a strong card.** Its line is "brings a program the yard will run", which is exactly what happens. No new class is needed.

**It takes a fresh sign-in where every weighty card does: in the hosted web window.** A paired device approves it after its own gate, and a terminal after the number is typed back, as for any card of that class (`gateRefusal`, `internal/store/weight.go`). The signature check already limits what an approval can install to what yardr's makers signed, so this card can do less harm than a general card of the same class. A stricter gate here would be out of proportion. Delegation never runs it: the approval is the operator's.

### 3.8 Cost and beads

About 265 lines in `internal/store`, in three grants. `sh .yardr/test sizes` reports that package at 107895 of 107895 lines and `internal/dispatch` at 20699 of 20699: no room in either. `internal/server` has 319 lines free. `internal/cli` has no ceiling. The beads are in section 6.

## 4. Left out

- Building it, upgrading a hosted yard, and the edge's own upgrade, as the bead says.
- **The server or the daemon as installer.** Both replace themselves during the upgrade, so neither can judge the new build or undo it.
- **Marking the card done when the installer starts**, as `up` does. It is less code, but the card would read "ran" over a failed upgrade.
- **A choice of versions.** The site serves one.
- **A button that goes back to the previous version** after a good upgrade. A migrated store makes that a loss of data, not a switch.
- **Showing whether a release migrates the store.** Nothing in a release says so in a form the yard can read. The notes say it in words.
- **Restarting a web view that was started by hand.** Every upgrade leaves it alone today. Changing that is a change to `yardr upgrade` itself, for every way it is started, so the card says what happens and does not alter it.
- **Restarting stopped previews.** That is today's behaviour after any server restart.

## 5. Open questions

Each is the operator's pick.

1. **What becomes of the promised value `auto_upgrade=release`?** `internal/store/settings_upgrade.go` and `docs/configuration.md` promise it.
   - (a) Drop the promise. `notify` files a card. Cost: a yard whose operator is away stays on its version.
   - (b) Keep it for later, beside the card. Cost: a second road to build and test, with nobody watching when it fails.

   I would take (a).

2. **May one yard's card move the other yards on the machine?** They share the binary, so the installer moves all of them, as it does today from a terminal.
   - (a) Yes, with each named on the card. Cost: the people of those yards see a restart they did not approve.
   - (b) No card on a machine with more than one covered yard. Cost: those operators keep the terminal.

   I would take (a).

3. **What if the installer itself dies during a bad upgrade?**
   - (a) Accept it, and write in `docs/upgrade.md` how to go back by hand. Cost: a rare case that breaks the rule of yardr-06wz.
   - (b) A second process, started from `yardr.prev`, that watches the installer and finishes the rollback. Cost: about 150 lines outside the store, and one more process to get right. It does not survive a power cut either, unless it is a login service.

   I would take (a).

4. **Is the signed notes file worth a change to the release and to the site?**
   - (a) Yes: `notes.md`, covered by the signature. Cost: beads 1 and 2.
   - (b) A link to the GitHub release on the card. Cost: no release work, but the person leaves the card to learn what they approve, and nothing signs what they read.

   I would take (a). The other beads do not wait for it.

5. **May the upgrade leave files in the yard's home to carry its outcome across the swap?** These are `upgrade.run`, `upgrade.outcome` and `upgrade.log` of 3.1. The bead carries this question as ask 45743.
   - (a) Yes, the three files. Cost: two formats that each release must go on reading from the one before.
   - (b) No new files: the carrying record alone, with the installer reporting through a call to the server when it ends. Cost: a new store call. A server that starts during the gate finds the record claimed and cannot tell an installer that still works from one that died, so it needs some other sign of life. Where the yard stays down there is no server to report to, and the reason does not reach the card.

   I would take (a). With (b), 3.1 and beads 4 and 5 must be drawn again.

## 6. The beads it would become

In the order they would land. Line counts are estimates of non-test Go.

| # | depot | title | store lines | other lines | needs |
|---:|---|---|---:|---:|---|
| 1 | yardr | Ship the release notes as a signed file of the release | 0 | about 40 of shell | pick 4 |
| 2 | yardr.dev | Serve a release's signed notes | 0 | about 15 of script | bead 1 |
| 3 | yardr | Move the release fetch and its verification into a package of their own | 0 | about 30 new, 600 moved; `internal/dispatch` falls by about 230 | none |
| 4 | yardr | Let the installer take a kept release and leave its outcome in a file | 0 | cli about 170 | bead 3 |
| 5 | yardr | Carry an approved upgrade in a detached installer and finish it once | about 45 | server about 170 | bead 4, pick 5 |
| 6 | yardr | Add the card that installs one signed release | about 170 | server about 90 | bead 5; its notes show once bead 2 has landed |
| 7 | yardr | File the upgrade card from the daily release check | about 50 | dispatch about 20, from bead 3's room | bead 6, pick 1 |

Beads 5 and 6 together use about 260 of the 319 lines free in `internal/server`.

**Bead 1.** *Goal:* each release holds `notes.md`, named in the signed checksums and in no archive. *Look in:* `contrib/release/build` and `contrib/release/stage`, where `install.sh` is handled the same way; `docs/install.md`. *Done when:* a built release has the file and its line in `checksums.txt`; an installer from before this change still installs that release.

**Bead 2.** *Goal:* `/releases/<version>/notes.md` is served. *Look in:* `scripts/sync-release`, and what it does with `install.sh`. *Done when:* the file is copied only when it matches its line in the checksums, and a release without one still syncs.

**Bead 3.** *Goal:* one package, `internal/release`, holds the fetch from `releasecheck.go` and the proof from `upgrade_release.go`, so that the server can use both. No behaviour changes. *Look in:* those two files; `AGENTS.md` and the Layers of `docs/contracts/core.md`, which list the packages. *Done when:* the existing tests pass from their new place, and the ceiling of `internal/dispatch` is lowered by what left, less the 20 lines bead 7 needs.

**Bead 4.** *Goal:* `yardr upgrade` can be told to install the release that `upgrade.run` names, from the kept files, and to write `upgrade.outcome`. *Look in:* `upgradeRun`; `upgradeHatch`, for whom it skips; `config.ActorWith` in `upgrade_flow.go:132`, which ignores `--actor`; `upgradeCodesign`, which has no time limit. *Done when:* a changed archive, a changed signature and another digest each install nothing; an outcome is written on every way out; signing is given up after a minute and the old binary put back; the approver is told when the yard stays down; a run by hand behaves as before.

**Bead 5.** *Goal:* the table of 3.1. *Look in:* `carryNext` and `carryUserLogin` in `internal/server`; `ClaimCarry`, `ResumeCarry` and `carryHandledHere` in `internal/store/carry.go`, where a teammate's owed report already waits behind other work. *Done when:* tests in an isolated yard repeat the first four rows of 2.2, each ending with one answer on the card; another approved command is carried while the installer runs; the two file formats are held by a test; the same run on Linux, and with the daemon as a login service, is tried and noted on the bead.

**Bead 6.** *Goal:* `upgrade <version>` is a row of the run list, with the card of section 3. *Look in:* `runask_depotadd.go` for a carried row; `SetPackFetcher` for a fetch made before the write; `generalNever`; `upgradeCoveredYards` and `serviceInstalled` in `internal/cli`, which know the other yards and how a web view runs: `internal/server` does not import that package, so it asks the binary, as `internal/server/carry.go` does for `up`. *Done when:* every row of 3.6 is refused at filing and at approval; a failed proof files no card and mails why; the card is weighed `code`; each of the three cases of the web view in 3.2 has its own line, and the time for a failed upgrade reads as an estimate; the kept files go when the card ends; footplate on the desktop, iPhone and Android and the web window each show it, with a picture of each.

**Bead 7.** *Goal:* `auto_upgrade=notify` files the card in place of the mails. *Look in:* `releaseCheck`; `NoteDaemonLost` in `internal/store/daemonlost.go`, a card the yard files itself; `yardTakesBack`. *Done when:* one card is filed for a release, however often the check runs; a newer release, or a withdrawn one, takes the old card back; a yard that 3.6 refuses gets a mail with the version and the reason; the help text and `docs/configuration.md` no longer promise `release`; `docs/upgrade.md` and `docs/users.md` name the card before the command.
