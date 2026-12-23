# A design's open questions, answered on decide's card

Design yardr-6ra9, proposed 2026-12-22. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Some words first. A bead is one piece of work, and a flow is the stages it passes through. An ask is a question stored on a bead as data, with options, which a person answers by picking one; every app draws it as a card. The stage's card is the ask the yard itself puts on a bead when it enters a stage that a person moves. In the design flow a design is written in `draft`, argued against by another agent in `critique`, and decided by a person in `decide`.

## 1. The question

A design reaches `decide` with its open questions inside the document, and the card asks only where the design should go next. How does the person answer each question by a pick, with the designer's recommendation on it?

It has gone wrong twice. On footplate-android-hdxb mckean picked `approved` with five questions open and no words, so the yardmaster had to ask whether the five recommendations stood (ask 41190). On footplate-ios-nr46 mckean picked `approved` for eight questions and wrote (ask 42938): "with your picks, ideally the picks would have been mentioned as options on the card. or maybe we can find a way to pick in pages as well".

## 2. What exists today

**The flow.** `packs/design/line.yaml` has the stages and `packs/design/flows/design/*.md` their texts. `draft.md` asks for open questions "each with its options, what each costs, and the one you would take", and for a note with "the open questions first". `decide.md` ends in an `## Ask` section of kind `moves`, which makes the stage's card: `approved`, `draft`, `backlog`. `critique` has two outcomes, `done` (to `decide`) and `changes` (to `draft`). This yard runs its own copy, the store flow `design.design`, which five depots point at; its `decide.md` is older than the pack's and does not describe the takeover below.

**An ask can already carry moves.** `yardr bead ask --move <stage>`, once for each option, says where picking that option sends the bead. When the bead then enters a stage with a `moves` card, the yard makes the question itself the card: the asker's question, context lines, options and recommendation, each option firing its move (`absorb` in `internal/store/askmoves.go`, called by `putStageAsks` in `internal/store/stageasks.go`). Two options may name the same move. The names are checked when the ask is filed, against the stage that the `question` outcome of the bead's current stage leads to (`checkAskMoves`). A stage with no `question` outcome is refused, and `critique` has none.

**What happens to plain asks at `decide`.** I ran each case in a throwaway store test, on a flow of this shape (the test is not committed):

| On the bead when it reaches `decide` | What the person gets |
|---|---|
| no ask | the stage's card, as today |
| one ask, with moves | one card: the ask's own options, each moving the bead |
| one ask, without moves | the stage's card with the question and its options quoted as text; the ask is taken back, so its options cannot be picked |
| two or more asks, open or put aside | those asks and no stage card; when all are answered the bead is still in `decide` |
| one ask, with moves, and another put after the bead arrived | both; the card made of the first still moves the bead |

An ask is in its addressee's queue from the moment it is filed, whatever the bead's stage. An ask still open when its bead closes stays in the queue.

**Who the ask is addressed to does not matter to the takeover.** `putStageAsks` addresses the card to the people of the stage it enters, not to the person the ask named. `askMovesTakeOverForTheOperator` in `internal/store/askmoves_test.go` pins a case of it: an ask to one person becomes the operator's card. `--to` also accepts a name that is no user, and such an ask is in nobody's queue and is pushed to nobody. I ran this too: an ask addressed to the agent that filed it was in no person's queue, became the card of `decide`'s person when the bead arrived, and the pick moved the bead.

**An ask answered before the bead arrives moves nothing.** Filing an ask and moving the bead are two writes. A pick made between them is recorded on the ask, the takeover passes over an answered ask, and `decide` puts its ordinary card. The case "answered early" in the same test file pins the first half.

**Who may take an ask back.** `yardr bead ask --take-back` on an ask someone filed by hand is for the one who asked and for the operator. A crew member may also pass a stage's ask up. I ran it: a critic is refused on an ask the designer filed. The takeover looks at every ask someone filed by hand, whatever it is about and whoever it is for (`handQuestion` and `handAskStands`), so one unrelated ask still open on the design is enough to keep the stage's card away. An unrelated ask that is answered or taken back before the bead arrives does no harm.

**Neighbouring mechanisms.**

- `--several` lets one ask take several picks. It takes no `--move`, and all its options belong to one question.
- `--default` with `--by` lets the yard take an option at a set time. The setting `ask_defaults` is on in this yard. Such an ask is not pushed to a phone, and taking the default does not move the bead.
- `--follows` and `Folded` (`internal/store/runask_follows.go`) put several asks on one card, but a follow-on must be a command to run, never a question.
- `yardr bead ask --says` (yardr-617r, merged) signs up to three lines onto an open card. It adds no option and no pick, so it carries none of this. It remains the way to add a fact to the card after it is put.

**What the views draw.** None of them groups the asks of one bead into one card.

| View | Several asks on one bead |
|---|---|
| footplate-ios, `DecisionsModel.swift` (`decideOrder`) | a card each, one bead's cards next to each other, oldest first; each opens on its own screen with its own Pick |
| footplate-android, `DecisionsModel.kt` (`newestFirst`) | the same |
| footplate, `src/window/asks.rs` (`list_decisions`) | a row each, grouped by topic where a topic has two or more |
| web, `internal/web/waits.go` | one bead's row with a reason for each ask |

All of them take context lines, options, consequences and the recommended option from the same ask fields (`BeadAsk`, `docs/api.md`).

**Room.** `sh .yardr/test sizes internal/store` prints 107895 of 107895 lines. The ceiling counts non-test Go only (`docs/contracts/core.md`, Line ceilings), so every added line of product code needs a grant from mckean and a line in a `_test.go` file needs none.

**How long a card may be.** `docs/api.md` describes `asks[].context` as "two to five lines", and the help of `yardr bead ask` advises the same in four places (`internal/cli/bead_ask.go`). The store sets no upper limit, and the yard's own cards already go past five: the card that quotes a question in `askMovesTakeOverTheQuestion` has nine lines.

## 3. The proposal

**One card for the whole design. It lists every question with the designer's pick, and its first option approves the design with those picks.** The takeover described in section 2 carries it. What is new is one outcome in the design flow, the text of four stage files, and the advice on a card's length in `docs/api.md` and in the help of `yardr bead ask`. No Go code and no store behaviour changes.

### Who does what

1. **The designer** writes two notes on leaving `draft`. One is the summary of ten lines or fewer, as today. The other is the card note: it holds only the card, in the form `yardr bead ask <id> -` reads from stdin, with one `C:` line for each question and its pick, then the options. Its first line starts `Q:`, which is how the critic knows it. A redraft writes a new card note, and the newest one counts. Before leaving, the designer takes back any ask of its own that is still open on the bead: a question for `decide` belongs in the card note.
2. **The critic**, when the design is fit to decide, first looks for another open ask on the bead (see "When another ask is open" below). With none, it files the card note as an ask with its moves, addressed to the critic itself (`--to "$YARDR_ACTOR"`), and in the next command leaves `critique` with a new outcome, `question`, which leads to `decide`. A design with no open question leaves with `done`, as today, and gets today's card.
3. **The yard** makes that ask the stage's card, addressed to the people of `decide`.
4. **The person** picks once. The pick moves the bead.

The critic files it because an ask filed in `draft` would reach the phone before anyone had checked the design, and a redraft would have to take it back. The critic addresses it to itself so that no person has it before the bead is in `decide`: an ask addressed to mckean could be answered in the moment between the two commands, and that pick would not move the bead. The critic copies the designer's lines unchanged. Where the critic disagrees with a pick, it adds one line saying so and, if the alternative is a real contender, one option.

### When another ask is open

The card needs to be the only open ask on the bead when the bead arrives. `yardr bead show <id>` prints each ask with its state, and one that is put aside counts as open. The critic goes through them before it files:

- *The critic's own*, from an earlier round: it takes it back.
- *Someone else's*: it cannot take it back, and it does not wait for an answer. It files the card to the person who decides, not to itself (without `--to` an ask goes to the operator; where `decide` has other people, `--to` names one of them). It adds the line `C: Ask <n> is open on this bead too, so your pick is recorded and the yardmaster moves the bead.` Then it leaves with `question` as usual, says the same in its note, and mails the yardmaster.

In that second case, where the other ask is addressed to the same person, they have two cards, the other ask and the design's, with every question and pick on the latter. Where it is addressed to someone else, the person has the design's card and the other ask is in its own addressee's queue. What is lost is the move: the pick is recorded and the yardmaster moves the bead with `yardr bead advance`. If the other ask is answered or taken back before the bead arrives, the design's card becomes the stage's card after all and moves the bead itself. I ran both.

The critic must not address the card to itself in this case. It would then be in nobody's queue, and the person would see only the other ask.

An ask that someone files after the bead has arrived changes nothing: the design's card stays and its pick moves the bead.

### The options

- **Approve with the picks**, recommended, to `approved`. Its consequence says: every question as listed, except where your words name one.
- **Approve with Q*n* as *x***, to `approved`: at most two of these, for the questions where the choice is close. Ask 41190 had this shape.
- **Back to draft**, to `draft`.
- **Park it**, to `backlog`.

A design with exactly one open question uses that question's own options instead, each moving to `approved`, followed by the last two.

Lines start `Q1.`, not `1.`, because options are numbered `1.` on the same card, and so that words such as "Q5 a" are unambiguous.

### footplate-ios-nr46, walked through

The designer's card note is this, whole:

```text
Q: Approve the one-header design with these picks?
C: Q1. Does iOS's Crew place become Chat, as on Android? Pick: a, yes.
C: Q2. Where does the yard's name stand? Pick: a, a second line under the title. It breaks yardr-design's one-line header rule.
C: Q3. Where does Pages live? Pick: a, the fourth section of the bottom bar.
C: Q4. What does a member see in the drawer's foot? Pick: b, one line saying the settings are the operator's.
C: Q5. What is the operator's row called? Pick: b, each app's own word: Limits on Android, Providers on iOS.
C: Q6. A help line when only one yard is paired? Pick: a, no.
C: Q7. What does a tap on the current yard open? Pick: a, a menu with Rename and Forget.
C: Q8. Is a conversation opened from a notification Chat, or inside with a back arrow? Pick: a, Chat.
O: Approve with the picks: all eight as listed, except where your words name one
O: Approve with Q2 as b: the yard's name stands only in the drawer, and the header keeps one line; the rest as listed
O: Back to draft: say what is missing
O: Park it: nothing is built
W: the reasons and costs are in section 5 of the document
```

No other ask is open on the bead. The critic did favour Q2 b on that design. It adds `C: The critic would take Q2 b, to keep the one-line rule.` and runs:

```sh
yardr bead ask footplate-ios-nr46 - --to "$YARDR_ACTOR" --recommend 1 \
  --move approved --move approved --move draft --move backlog < card.txt
yardr bead done footplate-ios-nr46 --outcome question --note - < note.txt
```

Between the two commands nothing is on the phone. After the second, Decide shows one card for the design. Opened, it reads from the top: the question with the bead's id and title, a line naming the bead and its branch, the eight questions with their picks, the critic's line, and four options with `recommended` on the first. The yard adds to each consequence where the bead goes, for example "(the bead moves to approved)". mckean taps the first option and Pick. To differ on one question, mckean types "Q5 a" in the words field first.

The bead then moves to `approved` by itself and holds the card and its answer as one block:

```text
ask <n> · answered · to mckean · asked by yard
  Approve the one-header design with these picks? — footplate-ios-nr46: Design one header ...
  Q1. Does iOS's Crew place become Chat, as on Android? Pick: a, yes.
  ... Q2 to Q8, the critic's line and the four options ...
  mckean picked 1 (Approve with the picks): Q5 a
```

The critic's own ask stands above it, marked as taken back by the yard and naming this card. Eight questions took one pick. With today's card the same pick left the reader to infer whether the recommendations were accepted.

### The six points of the bead

1. **Where the questions come from.** The document holds the reasoning. The designer's card note is the fixed form, and it is the input `yardr bead ask` already reads.
2. **How they reach the person.** One card, which is also the card that moves the bead.
3. **What approving does with an unanswered question.** The recommendation is taken, because the option says so in its own words, and the bead records that option as picked. Open question 2 asks mckean to confirm this.
4. **Where the answers land.** In the answer under the card, with every question and pick above it. `yardr prime --bead` and `yardr bead show` print both. `approved.md` will tell whoever shapes the beads to read that block and to write each answer into the bead it affects.
5. **What the views show.** An ordinary card with ten context lines for nr46. Each view draws the lines in a loop with no limit, so none changes. `docs/api.md` and the help of `yardr bead ask` both say "two to five lines" today. Both gain the exception, so that a client expects more lines and the critic is not told to write fewer than the stage asks for.
6. **Picking in the page.** Not now; see section 4 and open question 3.

### What it costs

- An answer that differs from the recommendation is typed, unless the card has an option for it.
- The card is long: eight questions make eight context lines, and the yard and the critic add one each. I would not fold several questions into one line to stay within five, because a person answering "Q5 a" needs to find Q5.
- If the critic leaves with `question` and forgets the ask, the yard's card says "critique asks a question" and recommends going back to `critique`. That is confusing, but the bead is not stuck. `critique.md` must say to file first.
- An operator can answer any ask by its number, so mckean could still answer the critic's ask between the two commands by looking for it on the bead. The pick is then recorded and `decide` puts today's card, so mckean picks once more. No card or push invites this.
- With another ask open on the bead, the pick does not move it and the yardmaster does. Open question 4 asks whether that is worth store lines.
- An ask that someone else files between the critic's look and the bead's arrival, a matter of seconds, leaves the design's card addressed to the critic and seen by nobody. The yardmaster then asks again, as today.
- When `changes` passes its limit of two rounds, the flow sends the bead to `decide` without the critic's ask, and the person gets today's card.

## 4. Left out

**One ask for each question, filed by the designer.** This is the version the bead asked to start from. It needs no code and gives a real pick for each question. It lacks:

- *The move.* With two or more asks there is no stage card, and someone moves the bead by hand after the last answer.
- *The single question.* One ask without moves is quoted on the stage's card and cannot be picked.
- *Timing.* The asks reach the phone before the critique, and a redraft must take them back.
- *A whole-design answer.* nr46 would have been eight cards, each opened, chosen and sent, to say "with your picks".
- *Unanswered questions.* Nothing takes the recommendation, and asks left open outlive the bead.

Adding those to `internal/store` would cost roughly the following. These are my estimates, not measurements. For scale, `asksays.go` (yardr-617r) is 75 lines and `askseveral.go` is 324.

| Addition | Lines in `internal/store` |
|---|---|
| Keep the stage's card beside the questions | 25 to 40 |
| Approving answers the open ones with their recommendation, marked as such | 40 to 60 |
| Or: the last answer moves the bead | 30 to 40 |
| Hold the asks back from the person until `decide` | 40 to 60 |

**Filing the ask and moving the bead in one write.** `yardr bead done` could carry the ask, which would close the moment between the two commands for everyone. I estimate 30 to 50 lines in `internal/store`, plus the command and the socket call. Addressing the ask to the critic already keeps it from every queue, so this buys only the case of an operator who goes looking for it.

**Letting the ask with moves be the card although another ask is open.** `handQuestion` gives up when two asks stand. It could instead choose the only one that names a move for every option, and leave the other as it is. That removes the case where the yardmaster moves the bead, for every flow and not only for designs. I estimate 5 to 10 lines in `internal/store`. It is open question 4.

**One card with a pick for each question.** This is the best card to use: eight short rows, each with its recommendation already chosen, and one Pick. It needs an ask that holds several questions and an answer that holds several picks, about 250 to 350 lines in `internal/store`, then the API, and drawing in four views. It is too much to spend before the one-card version has been tried. If mckean often types exceptions, that is the evidence for it.

**Refusing approval while a question is open.** It would block the most common answer, "with your picks", to prevent a case the option's wording already settles.

**Defaults with a time.** `--default` and `--by` would accept recommendations by the clock. The help of `yardr bead ask` keeps defaults for what costs no more to undo than to ask again, and a design's direction costs more.

**Picking in the design's page.** A page cannot send anything: `pagePolicy` and `scriptedPolicy` in `internal/web/beads.go` both set `form-action 'none'` and `connect-src 'none'`. Comments go through a box the web view draws itself (`POST /pages/<id>`). Whether a page may carry a form, who confirms it, and what a submission becomes are the questions of yardr-pyj7 and yardr-212y. This design leaves all of that to them and asks one thing of whichever is built: a pick made in a page must answer the ask on the bead, through the same call as the card, so that there is one record of the decision. Not every design has a page either, while every design has a card.

## 5. Open questions

For mckean.

**Q1. Is one pick for the whole design enough, or do you want to tap an answer for each question?**

- (a) One card, one pick, exceptions in words or as an extra option. Cost: no store lines; a different answer is usually typed.
- (b) A card for each question beside the stage's card. Cost: about 105 to 160 store lines, and as many cards as questions.
- (c) One card with a pick for each question. Cost: about 250 to 350 store lines, the API, and work in four views.
- I would take (a), and look again at (c) after about ten designs.

**Q2. Does "Approve with the picks" settle every question you did not mention?**

- (a) Yes, the recommendation is taken and the option says so. Cost: a question you overlooked is settled the designer's way.
- (b) No, the yardmaster asks about each one you did not mention. Cost: a second round of cards, as on footplate-android-hdxb.
- I would take (a).

**Q3. When should picking in the page come?**

- (a) Later, as a use of whatever yardr-pyj7 and yardr-212y decide. Cost: none now; picks stay on the card.
- (b) Now, as the first form those two designs serve. Cost: this waits for both designs and their builds.
- (c) Never. Cost: a design whose options are pictures is always judged in one place and answered in another.
- I would take (a).

**Q4. When another ask is still open on the design, who moves the bead?**

- (a) The yardmaster, after your pick. Cost: no store lines; in that case your pick is recorded and the bead waits for the yardmaster.
- (b) Your pick, always. Cost: 5 to 10 store lines, which need your grant, and a bead of its own before bead 1.
- I would take (a), and ask for the lines if it happens. I have not counted how often a design reaches `decide` with another ask open.

## 6. The beads it would become

These follow (a) on all four questions.

**1. "Put a design's open questions and picks on decide's card"**, depot yardr.

- *Goal.* The design pack asks for the card note, and the critic files it, as section 3 describes.
- *Where to look.* In `packs/design/line.yaml`, add `question: decide` to `critique`'s outcomes. In `packs/design/flows/design/`: `draft.md` (the card note, a second note beside the summary, whose ten-line limit stands; none when nothing is open; the designer takes back its own open asks), `critique.md` (look for another open ask first, with what to do in each case as section 3 has it; file the newest card note with its moves and `--to "$YARDR_ACTOR"`, then at once leave as `question`; leave as `done` when nothing is open; how to add a dissenting line), `decide.md` (what the card is, and that the yardmaster moves the bead when another ask was open), `approved.md` (where the answers are). Also the flow drawing and stage table in `packs/design/README.md`, and `TestDesignPack` in `packs/packs_test.go`, which pins the flow's edges and must gain the new one. The stage summaries are pinned there too and stay as they are. For the length of a card, change what `asks[].context` says in `internal/rpc/api_test.go` from "two to five lines" to "a line each: two to five on most asks, more on a card that lists several questions". Then write `docs/api.md` again with `YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc`; that section is never edited by hand. In `internal/cli/bead_ask.go`, give the same exception where the help states the rule, in the `C:` line of the labelled form and in the paragraph "An ask needs --context". The opening sentence and the `--context` flag keep "two to five" as the usual length, and so do the role files under `packs/`, which speak of ordinary questions. That file has 999 lines and may not pass 1000, so the words go into the lines that are there, with one line to spare.
- *Done when.* `TestDesignPack` holds the new edge, and `TestAPIDoc` passes without the update variable. `yardr bead ask --help` states the exception in both places. Two cases stand in `askMovesTakeOverTheQuestion` in `internal/store/askmoves_test.go`, and one in `TestStageAskMovesYieldToAHandAsk` in `internal/store/stageasks_test.go`:
  - An ask with nine context lines, addressed to the agent that files it, with two options that move to the same stage. Before the bead moves, it is not in the queue of `decide`'s person (`UserAsks`). After, that person has a card with all nine lines, and the pick with words moves the bead.
  - The existing case "answered early" goes on to `decide` and shows that the stage's ordinary card is put, so an early answer never leaves the bead without a card.
  - Beside "asked twice": an ask with moves, addressed to `decide`'s person, arrives while someone else's ask is open. Both are in that person's queue, no stage card is put, and a pick on each is recorded while the bead stays in `decide`. In a second run the other ask is taken back by its asker before the bead arrives, and the ask with moves becomes the card and its pick moves the bead.
- *Lines, estimated.* Product Go +1, help text in `internal/cli`, and none in `internal/store`, so no grant is needed; tests +75, of which about 70 in `internal/store`, where test lines do not count against the ceiling; docs and stage texts +80; `line.yaml` +1.

**2. "Run the design flow with the critic's card in this yard"**, depot yardr, after bead 1 lands. The yardmaster's work, not a builder's.

- *Goal.* The store flow `design.design`, which five depots use, matches the pack. Applying a pack does not overwrite a flow or stage file that exists.
- *Where to look.* `yardr bead ask --help`, under `flow set` and `flow set-stage`: one run card for the flow and one for each of `draft`, `critique`, `decide` and `approved`, for mckean to approve. File the flow's card first, since the new `critique.md` names an outcome the old flow does not have.
- *Done when.* `yardr flow show design.design` prints `decide on question` for `critique`, and the next design with open questions reaches `decide` with its picks on the card.
- *Lines.* None.

No bead is needed in footplate, footplate-ios or footplate-android. If mckean takes Q1 (b) or (c), bead 1 is replaced, and that store work needs its own design of the ask's shape and a grant before anything is filed. If mckean takes Q4 (b), a bead "Make the one ask with moves the stage's card although another ask is open" (depot yardr, `handQuestion` in `internal/store/askmoves.go`, 5 to 10 store lines with a grant, about 40 test lines) lands before bead 1, and bead 1 then leaves out the case of someone else's open ask.
