# No person of a yard needs a terminal

Design yardr-06wz, proposed 2026-12-20. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Words used below:

- A *card* is one question the yard puts to a person; the code calls it an *ask*. It is answered in footplate (the desktop, iPhone and Android app), in the web window, or in a terminal.
- A *run card* carries one yardr command, which the yard runs when the person approves. It has three forms. A *typed card* (`--run`) is a command of the *run list* (`runList`, `internal/store/runask.go`), which the yard has read and explains. A *general card* (`--run-word`) is any other yardr command, shown whole and unchecked. A *shell card* (`--run-shell`) is any line for `/bin/sh`, shown whole and unchecked.
- A *secret card* asks for a value that the person types unseen. The yard writes it to a file and shows it to nobody.
- A card is *weighty* when approving it could cost something outside the one change. Its weight has a class: credential, as-user, outside, code, trust or reads (`internal/store/weight.go:32`). A *strong* card also asks for a fresh sign-in in the hosted web window. A card with no class is *routine*.
- The *yardmaster* is the agent that runs the yard for its *operator*, the person whose yard it is. *Delegation* lets it run a fixed list of the operator's commands on the operator's own mail, told after (`internal/store/delegation.go`).
- A *hosted* yard runs on a machine of the hosting service. A *local* yard runs on the operator's own.

## 1. The question

The operator wrote on 20 December 2026 (mail 384082): "I think we should just establish that there is no shell for the user. I keep hitting this wall ... for hosted users that might pay some day it's catastrophic." The bead asks for a rule, "no person of a yard needs a terminal on the yard's machine"; for every place the yard sends a person to a terminal today, and how each one goes; and for a pick on a card, "Let yardmaster do it", for the times a step reaches someone on their phone and all they can answer is "no terminal" or "u fix". Rules of security that this would loosen are picks for the operator (section 5). This document decides none of them.

## 2. What exists today

Read at yardr a2f7bdeeb. Since then yardr-1kzs has landed (eb02f8929); of the files cited here it changed `caller.go` and `carry_general.go`, and what is said of it below is read at that commit.

### 2.1 What was counted

`git grep -n -i "in a terminal" -- 'internal/**/*.go' ':!*_test.go'` finds **339 lines**. Sorted by a script on the line's shape and file, so the split is approximate:

| lines | what they are |
|---:|---|
| 72 | code comments |
| 3 | "in a terminal stage", another meaning of the word |
| 42 | refusals of a delegated run |
| 103 | other refusals and card sentences of `internal/store` |
| 22 | the server's words when a carried command failed ("Finish it with … in a terminal") |
| 6 | refusals of a pack |
| 20 | the help of `yardr bead ask` |
| 71 | set-up commands, forms, chat and the MCP server |

The table in 2.3 keeps **26 steps**. Each row is one thing a person is sent to do, however many messages send them.

### 2.2 What was tried

A throwaway store test, since deleted, filed 42 commands as a typed card and as a general card, and nine lines as a shell card, with the yardmaster asking the operator. It shows what the yard accepts when a card is *filed*. No card was approved and nothing was carried out. Where the table below sends another command to the general card, that is from reading its never-list (`generalNever`, `runask_general.go`) and was not tried.

- **Many refusals name a terminal that nobody needs.** The typed card refuses `group set <group> dir=…`, `crew set <member> env_command=…`, `depot add --path`, `hook add --secret-file` and `peer identity --rm` as "the operator's to type in a terminal" or "the operator's alone". The general card takes each of them. So it does with `group set <group> log=…`, `route add`, `route rm`, `depot base`, `depot rm`, `source rm`, `user rm`, `user device rm`, `flow rm`, `store prune` and `timer list --all`. The messages are wrong, and they are what teaches the yardmaster to mail a command to type.
- **`env_file` is refused by both** (`runask_alone.go:173`, `runask_general.go:258`), but `group set <group> --unset env_file` rides the general card, and so does `env_command`, which names a program that prints secrets.
- **The shell card takes everything**, as it says it does: `yardr group set reviewers env_file=…`, `yardr settings set operator …`, `yardr upgrade` and `yardr bead answer … --approve` were all accepted.
- **`edge disconnect` and `edge connect` ride the general card.** Their check is in the command (`internal/cli/edge.go:197`, `:448`) and asks only whether the actor is the operator, which a carried command's is. I found no check for a hosted yard there. On one, an approved `edge disconnect` could cut its people off from the only door they have.

Two of the walls named in the bead are not as it states them:

- `depot add` on a card does take `--base`, for a clone (`runask_depotadd.go`: `yardr depot add <name> --clone <url> [--kind git] [--base <branch>]`). It takes none for a plain directory, which has no branches.
- `settings set shell_cards true` is not terminal-only. `SetSwitch` (`runask_shell.go:24`) turns it on from the operator's paired device or the hosted Config page. The refusal at `runask_shell.go:46` still names only the terminal command.

And one was never a wall: `route add` has no operator gate (`Store.AddRoute`, `routing.go:712`), so the yardmaster may run it itself.

### 2.3 The inventory

The last column is the way each step goes under the proposal: **(a)** a card, **(b)** the yardmaster, **(c)** stays the operator's, **(d)** goes away. File names without a directory are in `internal/store`.

| # | step | refused at | the reason the code gives | where | way |
|---:|---|---|---|---|---|
| 1 | `group set <g> env_file=`, `crew set <m> env_file=` | `runask_alone.go:65,173`; `runask_general.go:258`; `runask_groupadd.go:87,440`; `runask_crewadd.go:68`; `runask_crewgrant.go:83` | "that file holds secrets no card can show" | both | **(a)** A secret card for the values (3.3). Weighty: credential and code. Pick 2. |
| 2 | `crew set <m> env_command=` | `runask_crewgrant.go:83,91` | "env_command is the operator's alone" | both | **(a)** Already the general card (strong, code). Fix the words. |
| 3 | `group set <g> log=` | `runask_groupadd.go:89` | "a file path rides no card" | both | **(a)** Already the general card (strong, code). Fix the words. The store itself has no operator gate on `log`: `checkGroupDefine` (`define.go:36`) does not name it. |
| 4 | `group set` of `cmd`, `dir`, `kind`, `args`, `prompt`, `worktrees`, `exit` | `runask_alone.go:166,173`; `runask_groupset.go:129`; `runask_crewplan.go:143` | "defines what the yard runs" | both | **(b)** for `kind`, `dir`, `worktrees`, `args`, on the delegated list. **(a)** The general card for what no typed card carries (strong, code). Fix the words. |
| 5 | `route add`, `route rm` | `runask_parse.go:80` | not of the list; "run directly, or typed by the operator" | both | **(b)** The yardmaster runs it itself. No card. |
| 6 | `depot base` | `runask_parse.go:80`; gate `depots.go:130` | not of the list | both | **(b)** On mail, as today. **(a)** A typed card, routine: the depot, the branch now and then, and that new beads start from it. |
| 7 | `depot add --path`, `depot path`, `depot kind`, `depot rm`, clearing a depot's test command | `runask_depotadd.go:8`; `runask_depot.go:77` | the path is of the yard's machine | both | **(a)** The general card. A hosted person rarely needs a path: `depot add --clone` is their card. |
| 8 | A depot's test command over 4096 bytes, or with a line break | `runask_depot.go:46,48`; `runask_depotadd.go:155,157` | "a card shows it whole" | both | **(d)** The message says to put it in a script in the repository, and name that. |
| 9 | `settings set shell_cards` | `runask_shell.go:46`; `settings.go:525` | a card must not turn on cards | both | **(c)** The operator's switch, on their device or the Config page. Fix the words. |
| 10 | `settings set general_cards` | `runask_general.go:214,323` | "it never rides a card" | both | **(c)** The same switch as row 9. Pick 3. |
| 11 | `ask_defaults`, `ask_default_min`, unset | `runask_more.go:136` | an unset takes an empty value | both | **(d)** The message names the value that means the same: the setting's default, on the card that exists. |
| 12 | `auto_upgrade`, `default_pack`, `backup_dir`, `codesign_identity`, `permissions_preset`, `pre_nudge_gate`, `herdr_session`, `upgrade_from`, `upgrade_restore` | `settings.go:508-527`; `runask_general.go:323` | "the operator's alone" | local | **(c)** They say what the yard installs, signs with or allows. Hosted: the hosting service sets them. Pick 3 asks about `auto_upgrade`. |
| 13 | `operator`, `hosted`, `edge`, `router_addr`, `web_*`, `web_jwt_*`, `hook_addr`, `bdp_addr`, `provider_terms` | the same | who the operator is, and where the yard listens | both | **(c)** A wrong value locks its people out or lets strangers in. Hosted: the hosting service. |
| 14 | `yardr upgrade` | `runask_general.go:292`; `internal/cli/upgrade_flow.go:105` | "upgrading rewrites the yard itself" | local | **(c)** for now. Hosted: the hosting service. Pick 4. |
| 15 | `down`, `uninstall`, `daemon`, `server` | `runask_general.go:295` | "a carried stop kills the server that carries it" | local | **(c)** Nobody needs these to use a yard. Hosted: the hosting service. |
| 16 | `source set <s> env_file=`, `mint_command=`; `source key` | `runask_general.go:332`; `sources.go:490` | "no card can show" them | both | **(a)** Already the source's secret card, for the credential. **(c)** for the mint command and for another file: hosted people use the hosted mint. |
| 17 | `source add` with a program at an absolute path | `runask_source.go:154`; `runask_packinstall.go:207` | the operator's own program | both | yardr-7xx2's question. Not answered here. |
| 18 | `source add`, `flow set`, `flow set-stage`, `crew add`, a pack or a hook table that is too large for a card | `runask_source.go:47,64,67,76`; `runask_flow.go:98`; `runask_flowstage.go:106`; `runask_crewadd.go:223`; `runask_hooktable.go:73`; `runask_pack.go:369,514,517`; `runask_packinstall.go:212,218` | "a card shows it whole and holds at most …" | both | **(d)** The message says what to make smaller, or to put it in a repository the yard reads. The bounds stay. |
| 19 | Applying a line or connector from a folder outside a depot, one whose plan asks, or a first install without its depot named | `runask_alone.go:118`; `runask_pack.go:453,457,526`; `runask_packdir.go:82,157,160,210` | "from files of this machine" | both | **(a)** The card that exists, from a depot's own checkout or a yardr-packs address. The message names both and drops the terminal. |
| 20 | `hook add --secret-file`, replacing a hook whose secret file is unreadable or empty | `internal/cli/hooks.go:121`; `runask_hook.go:370,373`; `runask_hooktable.go:421` | a file of the operator's | both | **(a)** The hook card without the flag, where the yard keeps the secret, and the hook's own secret card. |
| 21 | `peer identity --rm`, `peer set --url ""`, `user set notify=` with other keys, a wider `subscribe` | `runask_list.go:177,226,934,1104,1108`; `runask_peerset.go:43` | each "typed by the operator" | both | **(a)** The general card. Fix the words. A person sets their own notify and subscriptions on their own card. |
| 22 | `user device add` | `runask_alone.go:83`; `internal/cli/bead_ask_runlist.go:215` | "its token has nowhere lawful to rest" | both | **(d)** The pairing card replaces it for a person. |
| 23 | Agent and connector logins | `internal/cli/harnesslogin.go:122`, `connector_login.go:34` | the login prints a code to type back | both | **(a)** Already the login cards (`user login`, `--secret-login`). Fix the words. |
| 24 | "Finish it with … in a terminal" after a carried command failed; a way back "in a terminal" | `internal/server/carry.go:274,281`, `carrysetup.go:118,133,141,204,271`; `runask_flow.go:242`; `runask_flowstage.go:167,186`; `runask_hookrm.go:146-175` | none given | both | **(b)** The failure goes to the asker, who files what is left. The way back names the card that does it. |
| 25 | The sign stage of a release and of a view | `.yardr/flows/type/release/sign.md`; `contrib/release/stage:503-510`; footplate's `.yardr/flows/type/view/sign.md` | the key "is on no runner" | both | Pick 6. |
| 26 | Installing yardr, `init`, `start`, `up`, `doctor` | `internal/cli/init.go:87,299,889`; `start.go:214`; `service.go:94`; `doctor.go:686,771,895,1115` | there is no yard yet | local | **(c)** The one time a local yard's operator uses a terminal: before the yard runs. Hosted: the hosting service has done it. |

A card that hands out an env file (row 1) or anything a signature is made with (row 25) is weighed apart from one that adds a route or moves a base (rows 5 and 6). The first two can be turned against the person outside the yard and cannot be taken back by the yard. The last two can be undone with one command.

### 2.4 What other designs settled, and this one does not reopen

- **yardr-dstz**, the shell card: the yard does not check a shell line. The approved answer to its question 7 was (a): a card that shows the command and takes the yes "is the whole safeguard".
- **yardr-xdg5**, delegation: three steps (`off`, `mail`, `timed`) and a list of commands. The last step has nothing behind it: the bead for it, yardr-bf1x, is not to be sent. The operator said on 9 December that a timed run of a listed command is not wanted (its note 38446). Nothing here depends on that bead or revives it.
- **yardr-cbmx**, a vault at the edge: not now.
- **yardr-je70**, one run card with several commands, in backlog. It is the answer to "seven cards for one set-up", and nothing here replaces it. It is not shaped yet, and its body leaves open whether `route add` and `depot base` join the run list. Bead 5 adds the single command for `depot base`, a row that a list could then reuse.
- **footplate-pf8t**, a card that footplate answers by signing on the machine that holds the key. It is at its decide stage. Its open ask 44483 asks the operator where the release key lives.

## 3. The proposal

### 3.1 The rule

**The yard never tells a person to open a terminal on its machine. Each step that is theirs is a card or a switch on their device; each step that is not is the yardmaster's; the few that are neither are named in 3.6, with who does them.** A terminal goes on working for an operator who likes one.

What carries it is there already. `internal/cli/noterminal.go` puts a "No terminal" section into the yardmaster's instructions on a hosted yard: send a card by its kind, never mail a command to type, and file a bead where no card carries the command. The section is empty where the yard is not hosted. The proposal prints it on every yard (pick 1), and rewords `docs/users.md` "Which door a command takes", which still has a local yard's yardmaster mail a command to type.

### 3.2 Refusals that name the door

A refused command says which card takes it. What the yardmaster reads today and would read:

```
today:  … log is a file the yard appends to, and a file path rides no card: add the group
        without it and set it in a terminal with yardr group set <name> log=<file> …
then:   … log is no part of this card: add the group without it, then file
        yardr group set <name> log=<file> as a general card (G:)
```

Where nothing takes it, the message says whose it is ("the hosting service's on a hosted yard") and stops. A test holds the rule: it lists each message under `internal/` that still sends someone to a terminal, with its reason, and fails on a new one. The list can only get shorter.

### 3.3 An env file, on a secret card

This is the wall the operator hit. The code is right that a card cannot show the file. A card does not need to: a crew member's secret already works this way. `giveCrewSecret` (`secretgive.go`) takes the values from a secret card, writes them to a file the yard made (mode 0600), and sets `env_file` to it where the member had none.

The proposal gives a group the same. The yardmaster names the variables, never a value or a path:

```
yardr bead ask <bead> --secret-group release --secret-env NOTARY_PROFILE,NOTARY_TOKEN "…"
```

The person sees:

```
Give the group release two values
  NOTARY_PROFILE  ••••••
  NOTARY_TOKEN    ••••••
  Every session of release gets these from its next start. An agent or script
  of that group can read them.
  They are kept in a file of the yard's own. No card, note or mail shows them.
  Weighs: gives a credential to the yard; changes what its programs run with
```

It is weighed as both credential and code, since a variable such as `PATH` can change which program runs. A short list of such names (`PATH`, `HOME`, and those starting `LD_`, `DYLD_`, `GIT_` or `YARDR_`) is refused at filing. The list stops the obvious ones and cannot be complete, which is why the card carries the code weight too. If the group already has an env file, the values are added to that one, as for a crew member.

### 3.4 Keeping the yardmaster from going round a refusal

A run card for `env_file` was refused, and the same command then went through as a shell card. Three things let it: the refusal named no other door; the shell card is not checked; and nothing told the yardmaster that a refusal is an answer.

The proposal closes the first and the third outright, by 3.2 and by one sentence in the "No terminal" section: "A command the yard refused is not filed again as a shell line; say what was refused and why."

For the second: **a shell line that has `yardr` as a plain word is refused when it is filed**, whatever the command, and the message names the typed or general card. A yardr command has cards of its own that check it, so a shell card never needs one. The check splits the line on spaces, quotes, `=` and the shell's own separators, and compares the last part of each path, so `/usr/local/bin/yardr`, `sh -c 'yardr …'` and `Y=yardr; $Y …` are caught.

This stops the honest mistake, which is what happened. It does not stop a line built to get past it (`$(echo yar)dr`, a script, an alias), as yardr-dstz found, and the card's words must go on saying that the line can run yardr. Since the operator accepted "no guard" there, it is pick 5.

**What yardr-1kzs means for this.** The store takes a process it cannot trace to an agent's session for the person (`callerIn`, `caller.go:336`). An agent that slipped out of its session could therefore approve its own card. Every card in this document rests on that check: the more a card can do, the more the gap is worth. yardr-1kzs has landed and closes it for a process that lost its trace by accident (`strayCaller`, `caller.go:371`), so no bead here waits for it. One that sets out to escape, by clearing its environment and leaving its session, still passes until agents run as a user of their own (yardr-design-w87q, parked). The mark of pick 5 (c) has the same limit, since a process can leave the marked tree.

### 3.5 "Let yardmaster do it"

**What it is for.** On a run card, "Approve" already means "do it for me", so nothing is added there. The option is for the other cards: those that tell a person to do something and wait for them to say it is done.

**Which cards get it.** Only one whose step is a yardr command that the store can read and run itself. The asker writes the command on the card, with a new line `S:` (`--step`), and says nothing about who may do it. The store reads it when the card is filed, against a closed list of forms:

| form | what it may set | the gate it meets |
|---|---|---|
| `group set <group>` | `kind`, `model`, `dir`, `worktrees`, and `args` as a named preset | `groupDelegates`, `delegation.go:292`; `define.go:42` |
| `crew set <member>`, not the yardmaster's own entry | the same without `worktrees`, and `fallback_model` | `crewDelegates`, `delegation.go:296`; `define.go:61`, `:84` |
| `depot test <depot> <command>` | the depot's test command, not clearing it | `depots.go:125` |
| `depot base <depot> <branch>` | the base branch | `depots.go:130` |
| `user set <user> notify=<source>` | that one key | `usernotify.go:200` |

These are commands the yardmaster may run today on an operator's mail. The other four of that list stay with mail or their own cards: `group add`, `hook add` and `line apply` bring in something new, and `peer pair --card` needs a fresh mail each time.

| the step | what the yard does at filing |
|---|---|
| a form of the list | takes it, and adds the option |
| any other yardr command | refuses, with 3.2's words: the card that takes it, "run it; no card is needed", or whose it is |
| anything else: a file to edit, a command of another program, a sentence | refuses: "a step is one yardr command of this list" |

The list says what is allowed, not what is forbidden, so a key or flag it does not name is refused. That matters: `checkGroupDefine` (`define.go:29`) does not name `log`, so a form that took any key would let `log` through.

The option is one the yard adds, as it adds "You decide" to every card with options (`asks.go:471`). A card with a step and no options of its own gets "Done" and "Let yardmaster do it". A card the yard puts from a stage's file is left as it is in the first version, since its answer moves the bead. The option is added only where the asker is the yardmaster, the person asked is an operator of this yard, and delegation is not `off`.

```
Start new demo beads from the release branch
  Step: yardr depot base demo release
  1. Done
  2. Let yardmaster do it - the yard runs this one command, once, and tells you
  3. You decide - leave it to yardmaster
```

**What the pick allows.** That one command, as written, once. The yard runs the stored words itself, in the write that takes the pick, through the same setter and the same gates a delegated run meets. The yardmaster does not retype it, so it cannot differ. The gates are asked again at the pick: if the yard has changed so that the command is refused now, nothing runs. The record is a delegated run's, opened by the ask and not by a mail.

**What it does not cover.** A file to edit, or a command of another program, gets no option. The store can check a yardr command's words. It cannot check a sentence, or what a program will do, so it could promise the person nothing about such a step. Two ways are there today: the yardmaster does the work itself where it already may, and says so on the bead; or it asks an ordinary question whose options it writes itself ("Edit it for me"). That answer is the person's word, kept on the bead. It opens no gate of the store, and the yard does not vouch for what is done after it. Pick 7 (b) asks whether the operator wants more than that.

**What it never does.** Each of these is refused when the card is filed, because no form of the list names it, and again by its own gate if it were ever reached. Where the gate is not enough alone, the row says so.

| never | rule |
|---|---|
| `env_file`, `env_command` | `define.go:42` and `:84`, not in `groupDelegates` or `crewDelegates`; `runask_alone.go:65`, `runask_groupadd.go:86` |
| a group's `cmd`, `prompt`, `exit` and `effort`, or a change of its runner to or from `exec` | `define.go:42`, `:47` |
| a group's `log`, and any flag a group card refuses | the list of forms alone holds this for `group set`; for a new group, `runask_groupadd.go:88`, `:116` |
| a secret of any kind | `secretask.go`: only the person asked gives it |
| approving a card, a weighty one above all | `mayApprove`, `policy.go:588`; `mayApproveSole`, `:651` |
| a setting that is the operator's alone | `settingAsk`, `settings.go:508` |
| a source's key or mint command | `maySource`, `policy.go:484` |
| free arguments, or a preset that never asks | `presetOnly`, `delegation.go:321` |

These are limits on what the *pick* does. They do not fence in the yardmaster's own session, which has the rights of the user it runs as, with or without this option.

**How it is told.** The pick wakes the yardmaster, as any answer does. The person gets the mail a delegated run sends today, with the record's number and the way back. If the command fails, the card says why, nothing has changed, and it is not tried again without a new card.

**How each view shows it.** As one more option in the card's list. footplate on the desktop, iPhone and Android and the web window all draw a card's options from what the yard sends, so no view needs new code for the first version. I read this in the card model and did not run the four views. The step itself travels in the card's context lines.

### 3.6 What a hosted yard never does from a card

Whatever is picked in section 5, on a hosted yard no typed card, general card, secret card or step of 3.5:

1. shows a secret's value, or names a file on the machine to read one from;
2. says who the operator is, where the yard listens, whether it is hosted, or how people sign in (rows 12 and 13);
3. connects or disconnects the edge, or stops, removes or upgrades the yard;
4. answers or approves another card, or turns on `shell_cards` or `general_cards`;
5. brings a private signing key onto the yard's machine;
6. adds a source whose program is an absolute path (yardr-7xx2 may change this one).

The hosting service does 2, 3 and 6 where they are needed. This is a limit on what the yard itself runs on a yes. It is no limit on a shell card, or on what an agent does in its own session after a person has answered in words, which is also all that pick 7 (b) would be. For typed and general cards the code holds the six today with three gaps. The general card takes `edge connect` and `edge disconnect` (2.2), and it takes `hook add --secret-file`, which names a file. And the yard cannot tell a signing key from any other secret typed on a card, so 5 is an instruction to the yardmaster, who does not ask for one, and not something the store enforces. Bead 1 refuses the three commands on a hosted yard. That tightens a rule, so it is no pick. A shell card, where the operator has turned them on, can do any of this: that is what its words warn of, and it is a reason to leave `shell_cards` off on a hosted yard.

## 4. Left out

- Building any of it.
- A source with a program at an absolute path (yardr-7xx2), several commands on one card (yardr-je70), and the phones' "sealed" label (yardr-internal-grz2).
- The signing card's own design, which is footplate-pf8t's.
- A card that shows an env file's path and its variable names. It is pick 2 (b), and not proposed, because an agent on the machine could have written that file.
- Raising a card's size bounds. What is too long to show is too long to be read before a yes.
- "Let yardmaster do it" for a step in free words. It is pick 7 (b), and not proposed, because the store cannot check it.
- A terminal inside footplate (footplate-fjwn). It would move the shell and not remove it.
- `yardr init` and the first start on a local yard, which happen before there is a yard to send a card.

## 5. Open questions

Each is the operator's pick. The one I would take is named last.

1. **Which yards does the rule bind?** It changes a written rule: `docs/users.md` "Which door a command takes" has a local yard's yardmaster mail a command to type.
   - (a) Every yard. A command nothing carries is never mailed; the yardmaster says so and files a bead. Cost: until that bead is built, an operator who would gladly type it must ask for the command.
   - (b) Hosted yards only, as now. Cost: the wall stays where the operator met it.
   - (c) Every yard, but a local operator may turn the old way on with a setting. Cost: a setting, and two behaviours to keep right.

   I would take (a).

2. **May a card set a group's env file?** Loosens `runask_alone.go:65` and `:173`, `runask_groupadd.go:87` and `runask_general.go:258`, which keep it for the terminal.
   - (a) Yes, by values typed unseen into a file the yard makes (3.3). Cost: about 160 store lines, and the values cross from the person's device to the yard, as every secret card's do.
   - (b) As (a), and also a card that points at a file already there, showing its path, its variable names and its hash. Cost: an agent that can write files on the machine can prepare one, and the person sees names only.
   - (c) No. Cost: the wall stays, and on a hosted yard nobody can give a script group a credential.

   I would take (a).

3. **Which settings may the operator change with a switch on their device?** Loosens `runask_shell.go:25`, which lets `SetSwitch` take `shell_cards` alone. A switch is the operator's own act from a paired device; no agent files it.
   - (a) Add `general_cards`. Turning it on is weighty, and turning it off is not. Cost: about 10 store lines and one row in each view. Someone with the operator's unlocked phone could turn it on.
   - (b) (a) and `auto_upgrade`, which only has the yard tell its operator that a release is out. Cost: a second row in each view.
   - (c) Neither. Cost: a hosted operator who wants general cards off cannot do it.

   I would take (b).

4. **May a card upgrade a local yard?** Loosens `runask_general.go:292`. `yardr upgrade` checks the release's signature before it installs.
   - (a) Not now: the terminal stays for this one step, and it is named as the exception.
   - (b) A design bead for a card that installs one signed release, by version, and nothing else. Cost: a design. The hard part is that the server which carries the command is the program being replaced.
   - (c) Let the general card carry `yardr upgrade`. Cost: the same difficulty met without a design, and flags that install a local build on an unchecked card.

   I would take (b).

5. **What closes the way round a refusal by a shell card?** Changes the answer "7 (a)", no guard, given on yardr-dstz. In the code that is `askedShell` (`runask_shell.go:44`), which checks the switch (`:45`) and the line's form (`:48`) and nothing of what the line runs, and the card's words that say so (`shellCardFor`, `:55`). (b) tightens the check; it loosens nothing.
   - (a) Words only: 3.2 and the sentence in the yardmaster's instructions. Cost: nothing in the store refuses a repeat.
   - (b) (a), and a shell line with `yardr` as a plain word is refused at filing (3.4). Cost: about 25 store lines, and a harmless line that mentions yardr (`grep yardr notes.txt`) is refused too.
   - (c) (b), and the store marks the processes a shell card starts and refuses the never-carried commands from them. Cost: about 60 store lines more, by yardr-dstz's estimate, for a mark a process can step out of.

   I would take (b).

6. **Signing: where does the key live?** Today the release key is on a machine of the operator's that is not the yard's, and the sign stage has them paste commands there. On 9 December the operator picked "Leave it by hand" on yardr-ky5f; the new rule contradicts that, so it is asked again. **It is already in front of them as ask 44483 on footplate-pf8t. An answer there answers this one, and no second card should be sent.**

   | where the key is | how a signature is made | what it costs |
   |---|---|---|
   | (a) the operator's own machine, signed by footplate | The card names the file and its SHA-256. footplate on that machine takes the password, signs, and sends back only the signature. Any device can paste a signature made elsewhere. | footplate-pf8t's beads. The password passes through footplate's memory, which the operator accepted on ask 44485. |
   | (b) the operator's own machine, by hand | As now. | Breaks the rule. The terminal is on their own machine, not the yard's, but on a phone there is no way to do it. |
   | (c) the yard's machine, the password on a card and used once | A secret card's value goes to the signing program and is not kept. | No secret card works this way today: each one writes its value to a file. Every agent on that machine runs as the operator's user, so one could copy the key file and catch the password. yardr-ky5f dropped it for that. |
   | (d) the yard's machine, the key held by the system (the macOS Keychain, or a second user) | An approval at that Mac. | yardr-ky5f found that one approval of a changed script gives the key away for good. It needs agents under their own user first, and someone at the Mac's screen. |
   | (e) held elsewhere: whole at the edge, or split between the edge and a device | The operator's yes on a device. | yardr-cbmx: whole is not proposed, because a break-in at the edge would take every key. Split worked in a trial, but needs a library nobody has audited and signing code on the device. |

   I would take (a). It is the only one that keeps the key off the machine the agents run on and still needs no terminal. A check after signing catches a file changed later, but in none of the five does it catch a wrong file put in front of the signer, so the card must show what is signed.

   For a hosted yard's own releases the answer is the same: the key stays on the person's machine and never comes to the yard (3.6, 5).

7. **What may "Let yardmaster do it" carry?** Loosens `delegatedFor` (`delegation.go:197`), where only a mail opens a delegated run: it refuses a run that cites none (`:225`), and one whose mail is not the operator's own (`:239`). A pick on a card would open one too. In one way a pick is narrower than a mail: it opens the one command shown, where a mail opens any command of the list.
   - (a) The five forms of 3.5 and nothing else, run by the store. Cost: about 150 store lines. A general card for some of these commands is strong and takes a fresh sign-in, and this pick does not, as a mail does not today. "A file the operator edits" gets no option.
   - (b) (a), and also a step in free words, which the yardmaster does in its own session. **This is an authority the yard cannot check.** The option would have to say "yardmaster does this itself; the yard does not check it". The "never" table of 3.5 would not hold for such a step: that it leaves `env_file` or a secret alone would be an instruction to the yardmaster and no more. Cost: about 30 store lines more, and an option that looks like (a)'s and promises less.
   - (c) No option. A step that is a yardr command goes on a run card, where "Approve" is already "do it for me", and any other is asked in words. Cost: no store lines; some of the approvals take a fresh sign-in, and the words the operator asked for appear nowhere.

   I would take (a). If the fresh sign-in is no bother, (c) gives nearly the same for nothing, since by my reading a run card, typed or general, can carry each of the five.

## 6. The beads it would become

Smallest first. Store lines are estimates. `sh .yardr/test sizes internal/store` reports 106872 of 106872 lines at eb02f8929 (106820 of 106820 at a2f7bdeeb), **no room**, so each bead with store lines waits for room that is not this document's to propose. Beads 1 and 2 are written so that their store part comes out near nothing.

| # | depot | title | store lines | needs |
|---:|---|---|---:|---|
| 1 | yardr | Tell every yardmaster that its people have no terminal, and keep the edge's commands off a hosted yard's general card | about 10 | pick 1 |
| 2 | yardr | Name the card that takes a refused command, in place of a terminal | about 0 | bead 1 |
| 3 | yardr | Let the operator turn general cards and upgrade notices on and off from a device | about 10 | pick 3 |
| 4 | yardr | Refuse a shell card that names yardr, with the card to file instead | about 25 | pick 5, bead 2 |
| 5 | yardr | Add a typed card for a depot's base, one command to a card | about 75 | none |
| 6 | yardr | Give a group its env file's values on a secret card | about 160 | pick 2 |
| 7 | yardr | Offer "Let yardmaster do it" on a card whose step is a delegated command | about 150 | pick 7 |
| 8 | footplate, footplate-ios, footplate-android | Show switches for general cards and upgrade notices | 0 | bead 3 |
| 9 | yardr | Design: upgrade a local yard to a signed release from a card | 0 | pick 4 |

Signing adds no bead here: footplate-pf8t names its own.

**Bead 1.** *Goal:* the "No terminal" section is printed on every yard, with the sentence of 3.4, and rows 12 to 15 name who does each step. *Look in:* `internal/cli/noterminal.go` (`noTerminalSection`), `docs/users.md` "What stays with the operator" and "Which door a command takes", `generalNever` in `internal/store/runask_general.go`. *Done when:* a local yard's yardmaster reads the section in its prime; the docs mail no command to type; on a hosted yard a general card for `edge connect`, `edge disconnect` or `hook add --secret-file` is refused.

**Bead 2.** *Goal:* no message sends a person to a terminal where a card or the yardmaster can do it. *Look in:* rows 2 to 4, 7 to 11 and 18 to 24; `aloneRefusal` (`runask_alone.go:23`) and `unknownRun` (`runask_parse.go:80`), which most messages come from; `internal/server/carry.go:274`; the help in `internal/cli/bead_ask_runlist.go`. *Done when:* the test of 3.2 is in place with its list, and each command that 2.2 found on the general card is refused elsewhere with words that say so.

**Bead 3.** *Goal:* `SetSwitch` takes `general_cards` and `auto_upgrade`. *Look in:* `runask_shell.go:24`, `internal/web/shellcards.go`, the switch's row in `docs/api.md`. *Done when:* a paired device of the operator and the hosted Config page change both; no card and no member can; turning `general_cards` on is weighty.

**Bead 4.** *Goal:* pick 5 (b). *Look in:* `askedShell`, `runask_shell.go:44`; the shell card's words in `docs/chat.md` and `docs/users.md`. *Done when:* the forms tried in 2.2 (`yardr …`, `/bin/yardr …`, `sh -c 'yardr …'`, `Y=yardr; $Y …`) are refused and `git stash` is taken; a test records that `$(echo yar)dr` still passes; the card still says the line can run yardr.

**Bead 5.** *Goal:* `depot base <depot> <branch>` on the run list, routine. *Look in:* `runask_depot.go`, whose test-command row is the pattern, and `depots.go:130`. *Done when:* the card shows the branch now and then, an approval is refused once the base has moved, and the way back is the same card.

**Bead 6.** *Goal:* pick 2 (a). *Look in:* `giveCrewSecret` and `crewSecretFile` in `secretgive.go`, `secretask.go`, `putGroup`. *Done when:* the values reach the group's next session; no value is in a note, an event, a log or an answer; the refused names of 3.3 are refused; a group with an env file keeps its other lines; the card is weighed credential and code. The apps draw it as they draw a crew member's secret card, which the bead checks in each.

**Bead 7.** *Goal:* pick 7 (a). *Look in:* `asks.go:471` for the option the yard adds, `delegation.go`: `DelegatedCall` (`:154`), which gains the ask as a second opener beside the mail, `delegatedFor` (`:197`) and `recordDelegated` (`:599`). The bead stands alone and takes nothing from yardr-bf1x. *Done when:* each form and each row of 3.5's filing table has a test; each row of its "never" table has a test that such a step is refused at filing, `log` among them; a command the gates refuse by the time of the pick runs nothing; a picked command runs once, from the stored words, and a second pick or a retry runs nothing; the record names who picked and on which ask; a person who is no operator is not offered the option; the four views show it, with a picture of each.

**Bead 8.** *Goal:* one row each beside "Shell cards", one bead per app. *Look in:* footplate's `src/window/shellcards.rs` and the same row in the two phone apps. *Done when:* the row reads and sets the switch, and is absent for a member.

**Bead 9.** A design bead: how a server replaces itself on an approval, what is shown (version, signature, notes), and what happens when the new one does not start.

## 7. What the critique changed

The critique (note 45347 on the bead) asked for three things, and each is answered above.

1. *The limit on "Let yardmaster do it" could not be enforced.* It was right: a step in free words was accepted, and only an instruction kept it off the restricted settings. The option is now bound to five command forms that the store reads, checks and runs (3.5). A step in free words is refused at filing, and is offered only as pick 7 (b), named there as an authority the yard cannot check. The hosted limits (3.6) now say what they bind and what they do not.
2. *yardr-bf1x was described as live work.* It is not to be sent. 2.4 says so, and bead 7 stands alone.
3. *Code locations were missing.* Picks 5 and 7 and the rows that gave only a file name now have path and line.

It also noted that yardr-1kzs has landed, so beads 3, 6 and 9 no longer wait for it, and that yardr-je70 is not shaped, so bead 5 is described as a single command.
