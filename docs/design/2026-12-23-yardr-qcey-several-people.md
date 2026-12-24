# What a yard does when it has more than one person, and what is still open

Design yardr-qcey, proposed 2026-12-23. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

This is a survey. It builds nothing. It says what a yard does today in every situation where it has more than one person, which of that was decided, and which seven questions are left. Read at yardr c2005e8bc and yardr-hosted 33e583f. Later the same day three fixes landed on main, for H1, H2 and the folding of two people's beads; the rows still say what c2005e8bc did, and name the fix.

Some words first. A yard has *operators*, who approve and administer, and *members*, who do neither. A *bead* is one piece of work, and its *originator* is the person it is for, whose subscription builds it. The *crew* are the yard's standing agents, the yardmaster first. A *conversation session* is a crew member's own session for one person, on that person's login. A *card* is a question put to a person.

There are three doors, and each row names the one it is about:

- **Device**: a paired phone or laptop, or the person's own agent over MCP. The yard knows who calls.
- **Web**: the web view behind a sign-in. The yard knows who calls.
- **Shell**: a terminal on the yard's machine. The caller says who they are, and the yard believes them. That is known and accepted, so nothing here counts it as a hole.

"Tried" means done in a throwaway yard with made-up people. "Read" means read in the code only.

## 1. Holes

Three, all tried. The steps are in notes on the bead.

| | who | door | what they get | state |
|---|---|---|---|---|
| H1 | any member who talks with the crew, or whose bead a group works | through the crew or a bead's agent, so from a device too | calls to an outside service signed in as another person, once that person has granted a source `--as` themselves to that crew member or group | fixed since: yardr-f5sz |
| H2 | a member invited with crew talk "no" | device | their words in front of the crew all the same: a note on a crew member's journal is printed in that crew member's next briefing | fixed since: yardr-38f7 |
| H3 | a person removed with `yardr user rm` | web | the yard as someone else: their address stays in the sign-in table, so when a new person is later added under the same name, the old sign-in acts as the new person | still open: yardr-ecww |

**H1 was the finding to confirm, and it is so.** The check looks up the grant by crew member or group and never asks whom the session serves (`internal/store/sourcecalls.go:722`). Design yardr-m06d proposed the binding in October as its bead B11. That bead was never filed: none of the eight beads that came out of the design carries it, and no title or body in the yard does.

H3 needs an operator to remove someone at the shell and then reuse the name. Removal by the card (`user uninvite`) takes the address out and is not affected.

No other way was found for a member's device or browser to do what only an operator should, or to act as another person.

## 2. The table

Paths without a directory are in `internal/store`. "Open, Q3" points at question 3 in part 3.

### Seeing

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| A member opens someone else's bead and its notes | Shown whole | device, web | `policy.go:346` | tried | mem-0p4w |
| A member opens another person's inbox, conversation or list of questions | Refused. An operator's device is refused too; an operator at the shell may read them | device, shell | `policy.go:884`, `internal/rpc/userself.go:75` | tried | ask 9927, mem-0p4w |
| A member writes to another person of this yard, operator or member | Delivered under their own name, also from a member invited with crew talk "no". Only the two of them can read it, answer it or react to it from a device, and it is in no other device's event stream. An operator's device is refused as well; an operator at the shell may read it | device, shell | `mailreply.go:153`, `mailreply.go:92`, `internal/rpc/userself.go:75`, `policy.go:884` | device tried; an operator's shell read | mem-0p4w, mem-2qf6 |
| A member opens a published page | Only one that is shared, or their own. Any other answers "not found", for a comment or a note on it as well | device, web | `keptpage.go:171` | tried | yardr-bv0w |
| A member reads the crew's journal and memories | Shown whole, what another person said to the crew included | device, web | `policy.go:346` | tried | open, Q4 |
| A member fetches a file that came in by webhook | Allowed for any device that names the delivery | device | `hookfiles.go:109` | read | open, Q4 |
| A member asks for a session's screen, the groups, routes, limits, people or the line | Refused on both doors | device, web | `internal/rpc/api.go:281`, `internal/web/server.go:201` | tried | yardr-nezx |
| A member reads a run card put to an operator | They see that it exists; its command, paths and settings are left out | device, web | `internal/rpc/beadview.go:89` | tried | yardr-16wb |

### Another person's bead

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| A member writes a note on it while its agent works | Taken, under their name. The agent is not interrupted; it finds the note when it next reads the bead | device | `graph.go:870` | tried; "not interrupted" read | open, Q1 |
| A member comments on a shared page | Allowed, and the agent whose bead made the page is told | device | `keptpage.go:171` | access tried; telling read | open, Q1 |
| A member rewords or withdraws it | Refused. Only who filed it may | device | `ownwork.go:249`, `ownwork.go:305` | tried | yardr-ewcq |
| A person rewords or withdraws work the crew filed for them | Refused: the crew filed it, so it does not count as theirs | device | `ownwork.go:305` | read | open, Q2 |
| A member moves it on | Only where the stage is worked by a group they are in | device, web | `movebead.go:45`, `policy.go:1078` | tried | ask 9927 |
| A member moves it on from a stage whose group names nobody | Allowed for everyone | device | `policy.go:1080` | tried | open, Q3 |
| A member takes it to work on | Refused unless a card for it was put to them; one holder at a time | device | `take.go:84` | refusal tried; one holder read | mem-2qf6 |
| A member files new work | Allowed in any depot; it is theirs and for themselves | device | `ownwork.go:36` | tried | open, Q1 |

### Questions

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| Who answers a question put to one person | That person or any operator. Anyone else is refused | device, web | `policy.go:914` | tried | ask 9927 |
| An operator answers after the person already did | The operator's answer replaces it. The card says "was 1 until 14:12" | device | `askturn.go:268` | tried | open, Q6 |
| Two operators approve one command | The first runs it; the second is told who approved it already | device | `runask_follows.go:231` | tried | ask 9927 |
| The person asked is away | The question waits. It is not in any operator's own list. The yard answers by itself only if the asker set a default and the yard allows them | device | `decisions.go:195`, `askdefault.go:186` | list tried; default read | open, Q5 |
| Several people could answer a stage's question | Each member of the group gets a card. The first answer moves the bead and takes the others' cards back | device | `stageaskscrew.go:126` | cards tried; taking back read | ask 9927; the rest is Q5 |
| The stage's group names nobody | The card says it is for the operator, and any member may answer it | device | `stageasks.go:571`, `policy.go:1080` | tried | open, Q3 |
| A question about who someone is in Slack, Linear and the like | Only the operator it names | device, web | `policy.go:927` | read | mem-kvgz |
| The asker, or an operator, takes a question back | Allowed, and anyone else is refused, for a plain question. A crew member asked first on a stage may also pass that ask up | device | `stageaskscrew.go:55` to `:71` | refusal tried; pass-up read | ask 9927 |

This answers mckean's words on ask 9927, "asks could still be directed? or would there be a concept of shared asks?" Both exist. A question put with `--to` is directed. A stage's question is shared by its group's members. What does not exist is a plain question put to several people.

### Commands and delegation

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| A member approves a command, or changes a setting, role, grant or device | Refused; their device has no such call, and the web page refuses the click | device, web | `internal/rpc/api.go:281`, `internal/web/approve.go:296` | tried | ask 9927 |
| A member proposes a command | At the shell yes, and an operator approves. From a device only by asking the crew to propose it | shell, device | `policy.go:588` | tried | open, Q1 |
| The yardmaster runs a command on an operator's mail | Any operator's mail opens it, a member's never does. One exception: any person's mail may open the card that pairs with another yard, which an operator then confirms | shell, by mail | `delegation.go:197` | read | yardr-m90n |
| Who hears that it ran | The operator who asked, and no other. Any operator can look it up | mail | `delegation.go:635` | read | open, Q6 |

### Whose subscription

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| A member with no login of their own files work | It waits, unless a route takes it on the operator's accounts on purpose | device, shell | `match.go:57` | read | mem-wcn7, yardr-2k0x |
| Work is filed for someone else (`--for`) | Allowed at the shell and to the crew; refused to a bead's agent. A device cannot say it | shell | `beads.go:372`, `beads.go:337` | tried | open, Q2 |
| Work that follows from another person's bead | Billed to that other person, whoever files it | shell | `beads.go:372` | tried | open, Q2 |
| The crew files work and names nobody | Billed to the operator | shell | `beads.go:372` | tried | open, Q2 |
| A review of a member's bead | Goes by the bead's person, like the build | none; the yard routes it | `match.go:57` | read | yardr-2k0x |
| Beads of two people are folded into one | Billed to whoever filed the oldest | shell | `fold.go:214` | tried | fixed since: yardr-9w2v |
| Seats | The person's own row, then the row for anyone, then the operator's row for the operator's beads alone | none; the yard routes it | `seats.go:323` | read | ask 44451 |

### The crew

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| One crew member serves several people | One session for each person with a login there, over one journal and one memory | device, web | `crew.go:339` | tried | ask 4481 |
| A crew member for one person only | `for=` names whom it serves; mail from anyone else is refused | device | `crew.go:281` | tried | ask 4481 |
| A person with no login writes to the crew | The operator's session answers, on the operator's subscription | device | `mailreply.go:149` | read | ask 4481 |
| A member invited with crew talk "no" writes to the crew | Mail is refused; a journal note gets through (H2) | device | `mailreply.go:149`, `graph.go:870` | tried | fixed since: yardr-38f7 |
| What one person told the crew reaches another | Yes: what the session writes in the journal or a memory is in every other session's briefing, and on everyone's phone | device, web | `crew.go:1257` | tried | open, Q4 |
| A member asks the crew to change another person's bead, or a group, route or flow | The yard lets the yardmaster do it and does not ask on whose word. Its role says nothing about it | device, by mail | `policy.go:452` | read | open, Q1 |

### Credentials

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| A person lends their credential to the crew or a group | Only they can grant it; an operator can only take it back | shell | `policy.go:524` | tried | yardr-m06d |
| Who can then use it | Everyone that crew member or group works for (H1) | device, by the crew | `sourcecalls.go:722` | tried | fixed since: yardr-f5sz |
| Two people give the same outside address | Refused: one holder, and operators are no exception | device, shell | `bound.go:64` | read | mem-71hb |
| A member gives their own key or address | From their own sealed device; for their own address also on the hosted web, after signing in again | device, web | `internal/rpc/usersecret.go:26`, `internal/web/approve.go:296` | read | mem-5cz0, mem-kvgz |
| The yard's keys | Only an operator gives one or reads the list of grants | device, web | `secretgive.go:96`, `internal/rpc/api.go:280` | list tried; giving read | ask 9927 |

### Devices and the web

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| A member's device names someone else as the actor | Refused, in every call tried | device | `internal/rpc/userself.go:75` | tried | mem-2qf6 |
| An operator's device | Does what an operator may, as that operator only. It loses those calls the moment the role is taken away | device | `internal/rpc/api.go:281` | tried | mem-15nm |
| Who adds a device | An operator. On a hosted yard a member also pairs their own first one | shell, web | `policy.go:978`, `internal/rpc/usersecret.go:176` | device refusal tried; rest read | mem-kvgz |
| A member opens a hosted yard's web view | They get it, showing what their phone may read. The operator's pages answer 403 | web | `internal/web/telemetry.go:88`; yardr-hosted `router/internal/router/memberdoor.go` | yard's half tried; edge read | ask 43386 |
| A member opens a connected yard's web view | Refused at the edge: it is the owner's alone | web | yardr-hosted `memberdoor.go`, `memberDoor` | read | yardr-hosted-jcns |

### Linked yards

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| The same person on two yards | Two names. An operator can say that mail and answers from the other name count as theirs. It gives no operator's power and opens no inbox | mail | `peertrust.go:94` | read | yardr-65md |
| Mail written to them on one yard | Stays there; only an answer goes back to where the last message came from | mail | `peermail.go:278` | read | ask 2703; the rest is yardr-8pmj |
| A member writes to, or asks, someone at a linked yard | Allowed wherever the link carries it. A crew member needs an operator's leave for the same | device | `policy.go:1011`, `policy.go:990` | read | open, Q1 |
| Someone at another yard is asked a question | Only the person it was put to can answer | mail | `policy.go:936` | read | yardr-65md |

### Coming and going

| situation | today | door | code | how | decided? |
|---|---|---|---|---|---|
| An invite | One card an operator approves. It says what the person can write to and who pays | device, web | `runask_teammate.go:156` | read | yardr-efar |
| A change of role | An operator's alone; nobody changes their own upward, and the yard keeps its last operator | shell | `policy.go:286` | tried | ask 9927 |
| What a removal takes | Their devices, grants, own groups and routes, and their crew session | shell | `users.go:635` | tried | yardr-2k0x |
| What a removal leaves | Their beads, still billed to a name nobody holds; questions put to them, which no operator's list shows; their place in people groups; their login folder; a timer, until it is due; at the shell, their address (H3) | shell | `users.go:635`, `timers.go:458` | tried; the timer's end read | open, Q7 |
| A new person gets an old name | They get the earlier person's beads, their conversation with the crew, their past answers and their place in groups | shell, then device | `users.go:635` | tried | open, Q7 |

**Writes that need no row.** `Mail` and `MailPeer` reach other people and have rows above: to a person under Seeing, to the crew under The crew, to another yard under Linked yards. Every write not in a row touches only the caller's own things, and naming another person is refused (`internal/rpc/userself.go:75`): `AckUserInbox`, `AckUserMail`, `AckUserNotifications`, `RegisterChannelKey` and `DevicePairCloseSelf`. `React` takes only mail the caller sent or received, and `ReplyMail` only mail they received. `PutBlob` and `PutBlobPart` store a file that nobody sees until it is attached to something. `ActCard` is among every device's calls (`internal/rpc/api.go:92`) and runs an action offered on the caller's own card (`internal/cards/act.go:14` to `:24`), so it goes through the calls the table already covers. `DeferAsk`, `DeclineAsk` and the three `…Expected` forms follow the rule for answering.

### Texts that are now wrong

The member's web view is live. yardr v0.25.0 holds the yard's half, the hosted yards were moved to it on 19 December, and the edge was rolled out that evening, in the order picked on ask 43386. No real member's browser has been through it yet; that is step 5 of yardr-hosted-jpvk.

| text | what is wrong |
|---|---|
| `docs/users.md:166` | says an invited person gets no web view; true only for a connected yard |
| the invite card, `internal/store/runask_teammate.go:235`, with its test and its examples in `docs/api.md` | the same |
| mem-h7m7 | the same |
| `docs/users.md:1220` | says no move of a bead is open to a device; `MoveBead` is |
| `docs/flows.md:1337` | says a stage's question is refused from anyone but its members; not where the group names nobody |

`docs/edge.md:353` is right as it stands: it speaks of a connected yard. yardr-cwxk already rewrites the card's sentence and can take the others.

## 3. The open questions

`internal/store` has four lines left under its ceiling, so any option with core lines also needs a raise. Line counts are guesses.

### Q1. What may a member do beyond their own work?

Today they can note any bead, file into any depot and write to any linked yard. They can also ask the yardmaster for anything the yardmaster may do, such as changing a route or another person's bead.

1. **Leave the doors, and tell the crew whose word counts (recommended).** The yardmaster's role gets a rule: a member's word is enough for their own work; for another person's bead or the yard's setup, it asks that person or an operator. One bead, no core lines. A member notices that some requests are answered "I have asked". It is an instruction and not a check.
2. **Have the yard check it.** A member's conversation session is refused changes to groups, routes and flows, and to beads that are not theirs. Two beads, about 80 core lines. A person with no login shares the operator's session, so the check would miss them.
3. **Leave it as it is.** Nothing to build. The yardmaster judges each case.

Limiting members to some depots needs a permission model, which this survey leaves out. Separate yards do it today.

### Q2. Who may file work for whom?

Filing for someone, or following up on their bead, makes them the one who pays. Since yardr-f5sz it also opens the credentials they lent, so a member could reach those by asking the crew to file "for" the lender. Lent credentials also means the values in a person's `env_file`, their bound addresses (account addresses that a source marks `bound`) among them: no pane is given them, and a session comes to them by a call `--as` that person, for which the yard's server reads the file when the person's grant covers the session's group or crew member and the session serves that person, as a bead's session serves the one its bead is for (`bound.go`, `sourcecalls.go`, `sourcecalls_serves.go`); the file itself is no wall, since every agent runs as one user of the machine and could read it.

1. **A person's crew session files only for that person (recommended).** This covers `--for` and follow-ups. The operator's session and the shell stay as they are, and the role tells the operator's session to file for whoever asked. One bead, about 25 core lines. A follow-up on another's bead is billed to whoever asked for it.
2. **Leave it as it is.** Nothing to build. The crew can spend one person's subscription and credentials on another's word.
3. **Ask the person who would pay.** Work filed for someone else waits for their yes. Two beads, about 90 core lines, and one more card for them each time.

Option 2 is the plainest. It is not recommended because a call made with someone's credential leaves the yard and cannot be taken back.

With option 1, work the crew files for a person could also count as theirs to reword and withdraw, for about 10 lines more.

### Q3. When a people group names nobody, may a member move its beads?

An empty group means "anyone", as `docs/lines.md:452` says. On a yard of one that is handy. After the first invite it lets the new person answer cards such as "merge this?", though the card says it is for the operator.

1. **Keep the rule, and have the invite card say it (recommended).** One line: "eve can move beads out of: backlog, decisions". The operator can name members before approving. One bead, about 15 core lines. It is recommended over option 2, which costs no core lines, because with it the operator learns this before approving the invite, and not after a member has answered.
2. **Leave it as it is**, and correct `docs/flows.md`. No core lines. An operator finds out when a member has answered.
3. **Empty means operators only, once the yard has a second person.** One bead, about 20 core lines. Stages that members or the crew move today would stop until someone names them.

### Q4. Should people be told that what they tell the crew is shared?

Mail between two people stays between them, but the crew's journal, its memories and files that came in by webhook are open to everyone, and the crew reads all of it in every conversation.

1. **Say so (recommended).** A sentence in the invite, in `docs/users.md`, and in the crew's role: do not write down what someone asks you to keep to yourself. One bead, no core lines beyond the card's sentence.
2. **Keep a conversation's journal entries to that person and the operators.** Two beads, about 60 core lines. The sessions know less of each other, and memories still cross.
3. **Leave it as it is.** People find out by reading the journal.

None of these is a wall, because all agents run as one user of the machine. People who must not see each other's work need a yard each.

### Q5. What happens to a question when the person it is for is away, or when several could answer?

Any operator may answer it, but no operator's list shows it.

1. **Leave it as it is (recommended).** The asker can ask someone else, set a default, or put the question on a stage, whose group shares it. Nothing to build.
2. **Show operators the questions that others have left for more than a day.** One bead here with about 30 core lines, and one for each app. Operators notice a second, quieter list.
3. **Let a question be put to a group.** Everyone gets a card and the first answer counts, as on a stage. Two beads, about 70 core lines.

### Q6. Should an operator, or the person asked, hear when another operator acts in their place?

An operator can replace an answer someone has given, and can have the yardmaster change the yard without the other operators being told.

1. **Leave it as it is (recommended).** The card and the delegation record say who did what. Nothing to build.
2. **Tell them.** A mail to the person whose answer was replaced, and to every operator when the yardmaster ran a command. One bead, about 25 core lines, and more mail.

### Q7. What becomes of a removed person's work and name?

1. **Refuse a name that was used before, and list what is left (recommended).** The removal prints their open beads, the questions put to them and the groups that name them. Someone then hands those on by hand. One bead, about 40 core lines. A second person called Eve is added as `eve2`.
2. **Hand it all to someone at removal.** The card asks who takes over, and beads, questions and group places move to them. Two or three beads, about 120 core lines.
3. **Leave it as it is.** Nothing to build. A reused name goes on inheriting everything, and questions to the removed person wait unseen.

Taking the address out at `user rm` (H3, yardr-ecww) is a fix and does not wait for this answer. The login folder stays under every option: it holds the person's transcripts, and erasing it cannot be undone.

## 4. Already waiting

| bead | what it is | hangs on |
|---|---|---|
| yardr-f5sz, yardr-9w2v, yardr-38f7, yardr-ecww | the fixes for H1, folds of two people's beads, H2 and H3 | none. The first three have landed; yardr-ecww is still to be built |
| yardr-0v6v | mckean's trial as a second user | none, it only waits for him |
| yardr-xb5b | the web view leads a group's login | none, it waits for yardr-0v6v |
| yardr-hosted-jpvk | the invite proof on a real hosted yard | none, it waits for his answer to ask 44552 |
| yardr-cwxk | what the invite card says | Q3 and Q4 add a sentence each; it also waits for yardr-hosted-jpvk |
| yardr-hosted-geam | take out the old member pairing door | none, it waits for yardr-hosted-jpvk |
| footplate-ios-k4zm, footplate-android-yspx | teammates and invite on the phones | none, they wait for yardr-hosted-jpvk |
| yardr-hosted-vqvf | each yard's view on its own host | none (asks 17683 and 17695). Its first reason, that members are refused, is gone since 19 December, so reread it before it is sent |
| yardr-hosted-795w, yardr-hosted-r24t | a second factor for weighty cards | none, r24t waits for 795w |
| yardr-8qhs | a source says who a caller is | none, it waits for the trial yardr-893a |
| yardr-8pmj | mail to one person on two yards | none here. Ask 2703 was answered; his worry about one mail becoming many needs a design |
| yardr-wca8, yardr-0tjh | linking yards by address, and its trial | none, they wait for yardr-jhwm and each other |
| yardr-azaj, yardr-asqs | notes about how a person works, and a page to correct them | Q4: whether such notes are shared like the rest |
| yardr-g5p8 | one credential for each speaker | none, it only waits |
| yardr-5p52 | only the person who opened an issue may approve it | none, parked until after its trial |
| yardr-ezre | a request from Linear keeps its questions there | none here, it needs shaping |
| yardr-design-w87q | agents run apart from the operator's user | Q4: it is the only real wall between people in one yard |

## Left out

New roles, access by depot and any permission model; the paid roles module of yardr-m06d; limits on what an operator may run on their own machine.

Not tried: anything on the live edge, a link between two yards, and a real login. Those rows say "read".

## Beads it would become

With every recommended answer: five beads and about 80 core lines. They are the crew's role text (Q1, and the sentences of Q4), filing for others (Q2), the invite card (Q3, best joined to yardr-cwxk), and names and removal (Q7), plus the wrong texts above. Q5 and Q6 become none. None is filed until mckean has picked.
