# Type on the Screen, straight into the agent's pane

Design yardr-jyh7, proposed 2026-12-26. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

**In short.** Every key can go straight to the pane, and that is what I propose. You press Type on the Screen, unlock once, and the keyboard belongs to the agent until you take it back. The window sends keys in small calls, one call out at a time. The yard checks before each thing it types: the program has read what came before, the same program still runs, and a question on the screen is the one you were looking at. Enter, Tab, Esc and every key with Ctrl or Alt go in a form that agents read and shells do not. It takes one new call, one new kind of event, and no change to herdr or the relay.

**What is safe and what is not.** No check can stop a key from reaching the shell when the agent ends at that very moment. So the design makes sure that such a key does nothing there: with bash, zsh and dash as they come, no key I tried in the new form ran a typed line. One exception is known, bash set to vi keys, and section 3 says what it takes. A key that answers a question is less safe. If the question is replaced in the few milliseconds before your key is read, the key answers the new one, and nothing the yard can do rules that out. Question 1 in section 5 asks whether you accept that.

**The cost to weigh first.** Whoever can type into an agent's pane can run commands on the yard's machine. Today a paired device cannot do that directly: the yard refuses a device's approval of a card that runs code or widens trust, so that a stolen device cannot (yardr-2nb1). This feature goes around that refusal. Question 2 in section 5 asks from where it may be used.

## 1. The question

The terminal view is the Screen, footplate's live view of a session's pane. Its head says "Watching live. Keys go nowhere". So when an agent stops at a prompt, or needs a word from you, you can see it there and do nothing about it: you have to open the terminal on the yard's machine. Can the Screen take your keys?

There are two ways. One is a line to type in, sent as a whole. The other is every keystroke, caught as you press it and passed to the terminal. This design weighs every keystroke first, and keeps the line as the fallback.

Some words used below:

- A *pane* is the terminal an agent runs in. *herdr* is the program that holds the panes.
- The *relay* is the hosted router that a device uses when it cannot reach the yard directly.
- A call is *sealed* when the device encrypts it for the yard, so that the relay cannot read it.
- A *harness* is the agent program itself, such as Claude Code or Codex.
- A *nudge* is a line the yard types into an agent's pane by itself, for example to say that there is mail.

## 2. What exists today

Read at yardr d1269cadf, footplate 288b2e7, yardr-hosted 00d9fd9 and herdr's source at b431a063.

- **The screen comes out as a stream.** `/user/screen` sends each change of the pane to the window. The yard checks the device and the operator role again before every line.
- **Nothing goes in as a stream.** The relay reads a device's whole call before it passes it on, and so does the yard's code that opens a sealed one. A stream in would mean changing the relay, the link and the yard.
- **One key already goes in.** `InterruptSession` presses Escape, for the operator, from the yard's own machine only. Before it does, `ownsPane` checks that the pane still has the shell that yardr recorded.
- **A sentence already goes in.** `Nudge` types a line and submits it, and refuses when a dialog is open. It is the daemon's own path inside `internal/runner/herdr`, and no call reaches it.
- **herdr can already guard part of a send.** Its `agent.send_keys` looks at which program has the pane in front and queues the key in the same step, and refuses if that is not the agent. yardr does not use it yet. herdr has no send that also looks at what is on the screen.
- **The yard can already keep its own hands off a pane.** While `nudge_stalled_at` stands on a session, the yard types nothing there. The daemon lifts it when the input is empty again, when a dialog shows, when the text has not changed for ten minutes, or when the input could not be read for five.
- **A crew member's numbered prompt already becomes a card**, and the answer is pressed only if the same question still stands (`dialogStands` in `internal/dispatch/crewdialog.go`). It looks and then presses, so it has the same gap of a few milliseconds that this design has.

### What I tried

I built the call as a throwaway patch and ran it in a throwaway yard. A second patch, made after the first critique, holds the first part of trial 4 and trial 7. A third, made after the second critique, holds the rest of trial 4. All three are on the bead. The agents there were a stand-in and the real Claude Code 2.1.358 and Codex 0.177.3. The real ones had no login and talked to a made-up model on the same machine.

**1. Which keys arrive?** All that I tried. herdr takes most of them by name and encodes them for the program that is running: letters, Enter, Esc, Tab, Shift+Tab, Backspace, the arrows, Ctrl and Alt with a letter, F1 and F5. It refuses Home, End, Page Up, Page Down, Insert and Delete by name, and those arrive when the yard sends their usual bytes instead. Accents and emoji arrive unchanged. Two pasted lines arrive as one paste where the program asked for that, and as two lines where it did not.

**2. Do real prompts stand still?** Not quite. Claude Code's trust question did not change in 8 seconds. Its permission question had 17 screen changes in 10 seconds, all of them one bullet blinking above the question. A rule that refuses a key after any change would have refused 37 of 120 presses there. A rule that compares only the rows of the question refused none.

**3. What does a late key do?** I drew two permission questions, made from a recorded one, in turn every 1.2 seconds and pressed Enter, with the delay of a relay added.

| Rule | Presses | Result |
|---|---|---|
| none | 30 | 10 answered the question that was not on the window |
| the question's rows must match | 30 | 21 taken, 9 refused, none wrong |
| the rows must match those shown 0.4 s before the press; the question had stood for less | 60 | all refused |
| the same rule; the question had stood for longer | 125 | 100 taken, 25 refused, and 1 of the 100 answered a question that had just replaced the right one |

The 25 were refused mostly because the question changed while the key was on its way.

A second run, without the 0.4 s rule and with a question that changed every 0.7 s, took 1,036 presses, and 10 of them answered the wrong question. From the yard's look to the program's reading of the key took 2 ms in the middle of the runs, and 30 to 100 ms for the slowest in a hundred, on a machine under heavy load. That stretch is the gap.

**4. What if the program ends while you type?**

*First, by chance.* herdr says which process has the pane in front. When the program ends, that is the shell. The first rule I tried checked that once and then typed a line and its Enter together. That is not enough: a key the program never read is read by the shell after it. The second rule types one thing at a time, and before each it also asks the pane's terminal whether anything is still unread. The stand-in was the worst case: it kept its unread keys for the shell, and I typed the name of a command and Enter without a pause until it ended.

| Rule | Endings | Lines typed | Commands run in the shell |
|---|---|---|---|
| look at the program once, then type the line and Enter | 44 | 3,355 | **130** |
| one thing at a time, and only when nothing is unread | 46 | 1,118 | 0 |
| the same, with named keys sent by herdr's `agent.send_keys` | 78 | 5,040 | 0 |

Text without its Enter was left on the shell's line in 48 of those 124 endings. It does nothing there until somebody at the pane presses Enter. In 9 endings herdr's own check refused a key that the yard's check had just let through.

*Then, by force.* Those zeros only say that it did not happen. The second critique followed a key through herdr's source: herdr looks at the program, puts the key in a queue and answers, and a writer hands it to the terminal later. The program can end in between. The same reading shows two ways for the look at unread bytes to be wrong:

- It can come before herdr's writer has written the text, and then finds nothing.
- A program that is about to end normally puts its terminal back in *line mode*, in which the system counts a line without its Enter as nothing unread.

So I ended the program on purpose, after the yard's checks and before the Enter, 25 times for each row:

| The program | Checks | Enter let through | Commands run in the shell |
|---|---|---|---|
| had read the text | those of the second rule | 25 | 0, as only the Enter reached the shell |
| was in line mode, with the text unread | those of the second rule | 25 | **25** |
| was in line mode, with the text unread | the same, and a refusal of line mode | 0 | 0 |

*Then without any luck at all.* Terminals have a second way to write a key, known as CSI u: Enter is `ESC [ 13 u` in place of the usual single byte. I typed the name of a command and an Enter straight into a shell, which is the worst case, since everything reaches it.

| Enter sent as | Lines typed into bash, zsh, dash and sh on macOS | Commands run |
|---|---|---|
| the usual byte | 280 | **280** |
| CSI u | 280 | 0 |

Then I looked for any other key that makes a shell run what is on its line, with bash 3.2 and 5.3, zsh 5.9, and dash, on macOS and in a Linux container, without anybody's own shell settings. Each key had one try in each shell, and Enter, Tab, Ctrl+J, Ctrl+O and Ctrl+D ten:

- **Enter is not the only one.** In zsh, Tab runs a `$(...)` on the line, and Esc followed by the letter `a` runs the whole line. So do Ctrl+J, and Ctrl+O in some shells.
- **As CSI u, none of them ran anything**: Enter, Tab, Esc, and every letter with Ctrl or Alt. Nor did the arrows, Home, End, the page keys, F1 to F12, Shift+Tab and Backspace in their usual form.
- **One pair did.** In bash set to vi keys, CSI u Enter or Esc and then a plain `v` opens an editor on the line, and bash runs it when the editor closes. I tried every plain character after those two keys, and no longer row of keys.
- **fish 4 reads CSI u itself**: there Enter ran the line 10 times of 10.

The real agents read CSI u. Claude Code took Enter for its trust question, for 10 sentences and for 6 permission questions; Codex took it for 8 sentences and 4 permission questions. Esc cancelled a question 4 of 4 and 3 of 3 times. Ctrl+C, Ctrl+D, Ctrl+J and Alt+B worked in both, and Tab and Ctrl+O in Claude Code, where I tried them.

**5. What if the yard types at the same moment?** Without the hold, the yard's nudge landed behind a half-typed line and submitted both, 3 times of 3. With the hold, 8 times of 8 it waited, in 5 of them with the first key sent at the nudge's own moment. After one line was finished, the nudge came 14 seconds later.

**6. What does a key cost?** The check and the send together took about 1 ms, and 2 to 3 ms on a busy machine. The earlier spike (yardr-109y) measured a key through the relay's real code: 73 ms from press to screen, in the middle of its runs, against 6 ms directly.

**7. What does a record cost?** Writing one event to a store on disk took 12 ms in the middle of 300 writes and 24 ms for the slowest in a hundred, on the busy machine.

**Not tried:** CSI u in any harness but Claude Code and Codex, shells with a person's own settings, the look at the pane's terminal on Linux and with the real Claude Code, what the daemon does while events come in at typing speed, footplate's own drawing against herdr's reading of the same screen, the permission questions of any harness but Claude Code, and anything in footplate. Where the design leans on those, it says so.

## 3. The proposal

### What you do

1. Open a session's Screen. You are watching, as today, and the head has a new button, **Type**.
2. Press it, or Cmd+Shift+K (Ctrl+Shift+K on Linux and Windows). The system asks for your fingerprint or password, once. Where the system has no such prompt, as on Windows, you type the bead's id or the crew member's name instead.
3. The Screen gets a coloured ring, its cursor turns solid, and the head says **"Your keys go to the pane"** with the shortcut that takes them back.
4. Type. What you see is what the agent draws; the window adds no letters of its own.
5. Press the shortcut or the button again to go back to watching.

Typing also ends when the Screen shuts, the window is hidden, the live stream breaks, the program ends, or ten minutes pass without a key. The next time asks for the unlock again.

### Whose key is it

| Key | While you type into the pane |
|---|---|
| letters, Enter, Esc, Tab, arrows, Ctrl and Alt with a key | the pane's |
| Cmd with a key, on a Mac | footplate's, so Cmd+K still searches |
| Ctrl+K and other plain Ctrl keys, on Linux and Windows | the pane's, as in any terminal |
| Ctrl+Shift+C and Ctrl+Shift+V there, Cmd+C and Cmd+V on a Mac | copy, and paste into the pane |
| Cmd+Shift+K or Ctrl+Shift+K | footplate's, always: it gives the keys back |

Esc no longer shuts the Screen while you type, because the agent needs it. Text from an input method, such as Japanese, goes in when it is finished and not while it is being composed. gpui, footplate's window toolkit, lets a view see a key before footplate's shortcuts do, which I read and did not try.

### How the keys travel

One new call, `TypeSession`, carries the keys pressed since the last call, as a list of things to type. Each is either a run of text or one named key, such as Enter. The call also says its kind, `key` or `sentence`, for the record. The window has one call out at a time and starts at most ten a second. Keys pressed meanwhile wait and go together in the next one.

- **Order holds**, because no two calls are under way together. A call for each key gives no such promise. I did not see one break the order at a small delay, but nothing prevents it.
- **Delay stays small.** A key waits at most for the call before it, so through the relay I expect twice the 73 ms at worst.
- **A sentence is the same thing.** It is one run of text and then Enter, as `[{"text": "please stop"}, {"key": "enter"}]`, in a call of the kind `sentence`. The yard types the text, waits until the program has read it, checks again, and presses Enter. It does not go through `Nudge`: herdr types a nudge's text, waits 300 ms and presses Enter without looking again, which is the first rule of trial 4 with a pause in it, and its Enter is one that a shell runs.
- **The kind is said and not guessed.** Keys pressed one by one are `key`, however many of them wait and go together. Text sent as a whole is `sentence`: a paste, which goes in a call of its own, or the line of the fallback. The yard refuses a call that names neither. The kind is the window's word, so no check rests on it: at a crew member's own input, for one, the yard looks at what is in the call.
- **No key is sent twice.** The window never repeats a call that got no answer; it stops typing and says so. The yard already refuses a sealed call that is played back.

### What the yard checks

Once for each call:

1. **Who.** The operator. Anyone else is answered as if the call did not exist.
2. **The record.** The event is written before anything is typed, so no key goes in without one. It comes before the checks below, so that its 12 ms do not widen the gap between check and key.

**One call at a time for a pane.** After the record, the call waits for its turn at the pane. It keeps the turn until its last thing is typed or refused, with all the checks below inside it, so nothing from another call can come between a sentence's text and its Enter.

- *Where:* in `TypeSession` in `internal/store`. Every call ends there, from any window or device, by the socket, HTTPS or the relay, because one process owns the store. `keyedLocks` there already does this for the answers to a card.
- *Its key* is the pane, and not the name in the call, since a session can be named by its id, its agent's name or the crew member's name.
- *If the caller has gone* by the time its turn comes, nothing is typed.
- *It is not a lock on typing.* It ends with the call. No window holds it, and there is nothing to renew or give back.
- *What it does not cover:* the Escape of `InterruptSession`, what the daemon types or presses itself, and a person at the pane.

Then before each thing in the call, in this order:

3. **Nothing is unread.** The pane's terminal says how many typed bytes the program has not read yet. The yard waits until there are none, for two seconds at most, and then refuses. It refuses a terminal in line mode at once: an agent's own screen should never use it, which bead 2 confirms first, and a program that is ending does.
4. **The program.** The pane has the shell yardr recorded, and the program in front is the one that was there when typing began. The live stream tells the window which one that is, in one new field.
5. **The place.** At the harness's own input there is no more to check, so ordinary typing is never held up by a screen that moves. Anywhere else, the pane is asking something. Then the rows from the line above the question to the last answer must be the rows the window showed 0.4 seconds before the press. The row with the cursor is left out, so Down and then Enter works.

**In what form.** Enter, Tab, Esc and any key with Ctrl or Alt go as CSI u. Those bytes and text go by herdr's `pane.send_text`. The other named keys go by `agent.send_keys`, with herdr's own check of the program, and the six it has no name for (trial 1) as their bytes. The window sends names, and the yard alone turns them into bytes.

If a check fails, that thing is not typed and the rest of the call and the keys waiting behind it are dropped. The window sends short hashes of the rows and not their text.

**What happens in the shell.** The window that the critique found stays open: herdr has no send that checks the program and writes to its terminal in one step. An ending in that window sends a key, or a text and a key, to the shell. This is what stands in the way, in the order it matters:

1. **The key does nothing there.** A shell runs a line on Enter, and in some shells on a few other keys, and none of those is ever sent in a form that bash, zsh or dash knows. This does not depend on time, so it also covers a check that looked too early.
2. **Checks 3 and 4 keep it rare.** They stop the row of keys at the first one that finds the program gone or going.

For the same reason a paste with a line break is refused: every line break is an Enter in its usual form.

What is left, and I would accept it:

- **Your text can stay on the shell's line** until somebody at that pane presses Enter. The window says so.
- **bash set to vi keys** can open an editor on that line. It takes a text, then Enter or Esc, and then a `v`, all let through by checks 3 and 4 and all read by the shell.
- **A person's own shell settings** can give any key any meaning.

Other shells, fish among them, get no Type button. The yard reads the shell's name when typing begins. A herdr that checked and wrote in one step would still not close the window, because the program can end after the write and before it reads. Only a pane with no shell behind the agent would, and herdr's `agent start` needs a shell to type the agent's command into.

**Why a question is not as safe.** The last look at the screen comes before the key, and the program reads the key after it. If the question changes in between, the key answers the new one. A send in herdr that compares the screen would make the gap smaller and not close it, because a program can move on before it draws. So **a key at a question fails the strict requirement**, that nothing is sent when the question has changed. The next smallest path that meets it does not use the pane: the harness hands the yard one request, and the answer names that request. Claude Code has a hook for that, `PermissionRequest`, which I saw named in its program and did not try. It would be a design of its own for each harness, and it would not cover a trust question. Question 1 in section 5 puts the choice.

0.4 seconds is a choice: long enough that a question which appears under your finger does not take the key, short enough not to be in the way.

A harness gets a Type button only when two things are known of it: that it reads CSI u, which is a new field in `harnesses/<kind>.yaml` and is shown today for Claude Code and Codex, and how its input looks. Pi has no such marks yet, so its input cannot be told from a question.

### The yard's own typing

The first key at the harness's input puts the existing hold on the session, and the daemon lifts it as it does today. **No take, renew or release call is needed.** A nudge the daemon had already decided on could still go out, so the first bead comes before the call itself: the daemon looks at the hold again just before it types. What stays open is the few milliseconds between that look and its typing. A nudge in them lands behind your first letters and submits them.

If you leave half a line and walk away, the hold ends after ten minutes. The next nudge then lands behind your words and submits them. That is the hold's rule today, and I would keep it.

### The seven questions

| Question | Recommendation | How I know |
|---|---|---|
| Who may | The operator alone, checked on every call | tested: a member's device gets the "no such call" answer |
| From where | A sealed device, or the yard's own machine: `linkSealed`, as for saving a prompt. Question 2 in section 5 | the refusals are tested; the choice is the operator's |
| Is a send weighed | Once, when typing is turned on. The call says that the unlock was given, and the yard refuses one that does not. Question 3 in section 5 | read |
| Which panes | Builders and reviewers: everything. Crew: everything at a prompt, and at their own input keys but no text. Question 4 in section 5. Exec sessions have no pane | read |
| What is kept | One event, `pane_send`, for every call: who, which device, which session, and `key` or `sentence`, as the call itself says. It is written before the checks, so a refused call has one too. Never the keys, their number or their text, in any event, log or error, with a test for it | tested on one refused call: its text was in neither the answer nor the log. The event is not built |
| Limits | 100 things and 8 KiB of text in a call. No control characters or line breaks in text, pasted or not. One call at a time for a pane, kept by the yard, and ten a second from a window | the sizes are guesses |
| What the person sees | The table below | proposed |

| What happened | What the head says |
|---|---|
| the question changed | "Not sent: the screen asks something new. Look, then press again." |
| the program ended | "The program in this pane has ended. Some of your text may be on the shell's line." Typing is off. |
| the program reads no keys | "Not sent: the program is not taking keys." |
| a paste of several lines | "Only one line can be pasted here." |
| no answer from the yard | "The yard did not answer. Look at the pane before you type again." Typing is off. |
| text at a crew member's input | "Write to them by mail: it is kept there." |
| the call was refused on its way | the yard's own words, which say where it can be done |

### The three points, and the cases

- **Keys** hold at the harness's own input. At a question they do not hold in the strict sense, as said above.
- **A sentence** holds. It needs no call of its own, and the existing hold covers it.
- **The ended program:** a key can still reach the shell, and does nothing there in bash, zsh and dash, but for the one case in bash with vi keys. So this holds by the form of the key and not by a check.

| Case | Held? | How it was seen |
|---|---|---|
| A late key at the next prompt | **Not held** in the last few milliseconds. Held before that | Trial 3: 1 of 100 and 10 of 1,036 answered the wrong question, where it changed every 1.2 s and every 0.7 s |
| A key sent twice | Held | Read, not tried: the window repeats only reads, and the yard has a test that refuses a sealed call played back |
| An ended program: a typed line runs in bash, zsh or dash as they come | Held, by the form of the key | Trial 4: 0 of 280 with everything typed into the shell, against 280 of 280 with the usual Enter |
| The same, in bash with vi keys | **Not held** for a text, Enter or Esc, and then `v`, if all of them pass the checks | Trial 4: `v` opened the editor, and the line ran when it closed |
| The same, in another shell or with a person's own key settings | No Type button in another shell. **Not held** for own settings | Trial 4: fish ran the line 10 of 10; own settings not tried |
| An ended program: a key reaches the shell at all | **Not held** | Read in herdr's source, and forced in trial 4 |
| An ended program: text without Enter stays on the shell's line | **Not held** | Trial 4: 48 of 124 endings, with a program that keeps its unread keys |
| Another program put in place under the same process number | **Not held** | Read. The yard sees no difference. No harness is known to do it |
| A reused pane | Held | Tried: the pane was closed and another opened; the send was refused |
| The yard's nudge, once the hold stands | Held | Trial 5: 8 of 8 |
| The yard's nudge, already decided on | **Not held** in the last few milliseconds. Held before that, by bead 1 | Read, not tried |
| A user who is not an operator | Held | A test with a member's device |
| Two active clients: the operator types in the same pane from two windows or two devices | **Held** within a call: a sentence and its Enter are not split. **Not held** between calls: letters typed one by one can mix, and a sentence can land behind the other's half line | Read, not tried. The yard gives each call its turn at the pane, and the shell rule rests on the form of the key. At a question check 5 refuses the second answer once the first has changed the screen |

**No lock for two active clients.** I looked at this again, because one operator can well have two devices paired. Both windows show the pane live, so mixed letters are seen in both before Enter is pressed. A lock would need somebody to hold it, a way to take it over from a laptop left open elsewhere, and words for both. That is the take, renew and release this design does without. The cost of leaving it out: two people who share the operator's name could send a sentence made of both. If a yard gets several operators, this is the first thing to look at again.

### If you would rather have the line

The fallback is a line under the Screen. You write a sentence, press Enter, and the yard types and submits it as it does a nudge. Prompts get buttons for their answers. It uses the same call and checks, and the window needs no keyboard rules. But it cannot use a harness's menus, its history or its shortcuts.

### What it costs

One call, one row in `transports` (the table that says how each call may travel), one event kind, one field on the stream. No state is stored beyond the events and the existing hold.

An event for every call is the dearest part. A minute of steady typing makes some 300 events, each adds about 12 ms to its call, and the daemon wakes for a pass on every write, at most every 100 ms. I have not measured that last cost, so bead 2 does. The events go when the yard prunes its log, as all do.

Lines are counted as the gate counts them: all lines of Go files that are neither tests nor generated. The first trial's lines were counted with `git diff --numstat`, the room with `sh .yardr/test sizes` at d1269cadf.

| Package | Trial | Expected | Room left |
|---|---|---|---|
| `internal/dispatch` (bead 1) | none | about 35, a guess | 634 |
| `internal/runner/herdr` (bead 2) | 194 | about 275, with the form of the keys and the look at the terminal for macOS and Linux | no ceiling |
| `internal/agents` (bead 2) | none | about 5, for the new field | no ceiling |
| `internal/store` (bead 2) | 76 | about 105, with the turn and the kind | 89, so it needs a raise of about 20 |
| `internal/rpc` (bead 2) | 6 | about 12 | 17 |
| `internal/server` (bead 2) | 1 | 1 | 12 |
| footplate (bead 3) | none | about 400, a guess from the prototype (footplate-wwcz) | not counted |

## 4. Left out

- **The line of its own**, unless you pick it.
- **A paste of several lines:** each line break is an Enter in its usual form, and the shell could run them. It needs a paste that the program is known to take as one piece.
- **An answer bound to the harness's own request:** the one way to answer a question with no gap (section 3), and a design of its own for each harness.
- **The mouse:** needs a way to send clicks, and a rule for selecting text.
- **Resizing the pane:** needs herdr's control mode, which changes the pane for everyone who looks at it.
- **Phones:** need a row for Esc, Tab, Ctrl and the arrows, and an answer to question 2 for phones.
- **The web view:** needs a live Screen, which it does not have, and a route of the yard's web server that makes the call, as its other forms do. That route needs no sealing. Only a browser that comes through the edge raises it, because the edge can read what passes: there the page would have to seal the keys, or not offer typing. Either way it gets no key that the browser keeps for itself.
- **A stream in, and any change to herdr or the relay:** a stream is needed only if one call at a time proves too slow. A guarded send in herdr would make the gap at a question smaller and not close it.

## 5. Open questions

**Question 1. May a key answer a question, when it can in rare cases answer the wrong one?** For that, the question must be replaced in the few milliseconds before your key is read, and by something other than your key: somebody at the pane, a hook, or the yard pressing a card's answer.

- **A. Yes, with the checks of section 3.** A yes lets a key approve a question you have not seen, where that question replaced the one you were looking at. The cost: what you approve that way runs, and you learn of it afterwards. The yard's cards for a crew member's prompt already carry this risk.
- **B. No. At a question the yard types nothing.** This lets no key answer any question. The strict requirement then holds, and the call is smaller. The cost: you cannot answer a prompt from the Screen, which is half of what this was for, until there is a way bound to the harness's own request.
- **C. Only keys that approve nothing: Esc and Ctrl+C.** This lets a key refuse or stop a question you have not seen, and never approve one. The cost: you can stop a wrong step but not allow a right one.

I would take **A**, because a question that replaces itself in those milliseconds without your key is rare, and your own second press is refused by the 0.4 s rule. If "almost never" is not good enough for an approval, take C.

**Question 2. From where may you type?** Typing into a pane is running commands: Claude Code, for one, runs a line that begins with `!` in a shell.

| You are at | A. `linkSealed` | B. the yard's machine only | C. `linkPaired` |
|---|---|---|---|
| the yard's own machine | yes | yes | yes |
| a sealed device, through the relay | yes | no | yes |
| a device paired without sealing, through the relay | no; on a hosted yard yes | no | yes |
| a laptop that reaches the yard directly over HTTPS, sealed or not | yes | no | yes |
| any other machine over plain HTTP | no | no | no |

The rule about sealing is asked only of a call that comes through the relay. A laptop that reaches the yard directly over HTTPS is judged by the listener instead (`inTheClear` in `internal/rpc/userclear.go`): it is taken when the proxy that ends HTTPS runs on the yard's own machine, and refused when that proxy is another machine. HTTPS keeps others from reading the keys, but the device's token alone is then enough to type. Saving a prompt works the same way today.

- **A. The yard's own machine, any sealed device, and a direct laptop over HTTPS.** The relay carries only ciphertext. A hosted yard also takes it unsealed, since the same service runs both the relay and the machine. A yes lets each of these devices put input into a pane that runs commands with the yard's authority. The cost: whoever steals such a device, or its token and keys, gets that too. Over direct HTTPS, and on a hosted yard, the token alone is enough. Approving a card from a device never gave anyone that.
- **B. The yard's own machine only.** This gives no device anything new, so a stolen device or token cannot type. That keeps the rule for stolen devices whole. The cost: you cannot answer a prompt from your laptop elsewhere, and the yard needs a new check, because a proxy on its own machine looks local too.
- **C. Any paired device.** A yes lets every device you have paired put input into a pane that runs commands with the yard's authority. The cost: whoever steals any of them, or only its token, gets that too, which approving a card never gave. And the relay could read what you type, passwords included.

I would take **A**, because a Screen that takes keys only on the yard's machine saves little over opening the terminal there. If the rule for stolen devices matters more to you, take B.

**Question 3. Does typing ask for the system's unlock?**

- **A. Once, each time typing is turned on.** One unlock lets that window type until typing ends. The unlock happens on the device. It proves that somebody there meant to type, and says nothing about who holds a stolen token: a thief's own program never asks for it. The cost: a fingerprint or password each time, and a stray key acts at once after that.
- **B. For each send.** One unlock lets one send through. It proves no more than A does, and stops a stolen token no better. With keystrokes that would be for each key, so it only fits the line.
- **C. Never.** Then nothing shows that anybody meant to type, and an unlocked laptop is enough. For a thief with what question 2 says is needed, the token or the token and keys, all three are the same.

footplate has the system's prompt on macOS, and on Linux where its polkit action is installed. It has none on Windows (`src/unlock.rs`). There footplate asks you to type a name back before it saves a prompt, and typing would do the same with the bead's id or the crew member's name. That shows you meant it. It does not show who you are, so on Windows an unlocked laptop is enough under A too. Refusing to type from Windows would avoid that, and leave Windows without the feature.

I would take **A**, with the name typed back where there is no prompt. The unlock protects a laptop left open. It does not stop somebody who has taken the device's token and keys, because the yard has only the window's word that it was asked.

**Question 4. May you type text at a crew member's own input?** You can already write to them by mail, and mail is kept.

- **A. Keys but no text there, and everything at a prompt.** You can answer, interrupt and choose. A yes still lets keys answer and run things: Enter submits whatever already stands at the input, and the arrows can bring back an earlier line for it. All that A keeps out is text that the yard has no record of. The cost: no slash commands, and the pane is not quite "every keystroke".
- **B. Everything, as in a builder's pane.** A yes lets you type any text there, commands included. The cost: what you say to them that way is in no record of the yard.

I would take **A**. B is about five lines less.

## 6. The beads it would become

**All of these are proposed and not filed.** Lines leave out tests.

| | Bead | Depot | Lines | After |
|---|---|---|---|---|
| 1 | Look at the hold again just before the yard types | yardr | about 35 | |
| 2 | Type into a session's pane with one checked call | yardr | about 400 | 1 |
| 3 | Type on the Screen | footplate | about 400 | 1 and 2 |

**1. Look at the hold again just before the yard types** (proposed, not filed)

- *Goal:* a nudge that was decided on before the hold was set is not typed. It is of use by itself, for the holds the yard sets today.
- *Where to look:* `CheckSendFence` in `internal/dispatch/sendfence.go`, which the herdr runner already asks just before it types; `crewGatedNudge` in `internal/dispatch/prenudge.go`, which sets that fence only where a `pre_nudge_gate` is configured; `typeText` in `internal/dispatch/prompt.go` and `nudgeDirect` in `internal/dispatch/notetell.go`. A fence also makes a nudge go to the recorded pane and not to one the agent moved to (`livePane`), which should stay as it is today.
- *Done when:* a test sets the hold between the decision and the typing, for a crew member and for a bead's session, by `Nudge` and by `NudgeDirect`, and nothing is typed; the nudge goes out once the hold is lifted.

**2. Type into a session's pane with one checked call** (proposed, not filed)

- *Goal:* `TypeSession` as in section 3, with its checks, limits, hold and event, and the program's name on the screen stream. If question 1 is answered with B or C, check 5 becomes a refusal at any question, with those keys let through that the answer names, and the hashes of rows fall away.
- *Where to look:* the three trial patches on yardr-jyh7; `internal/store/sessionpane.go`; `ownsPane`, `inputBody` and `inputDialog` in `internal/runner/herdr`; `transports` in `internal/rpc/userclear.go`; `OperatorCalls` in `internal/rpc/api.go`; `internal/rpc/screenstream.go`. The pane's terminal is on the session's handle as `shell_tty`. The raise for `internal/store` is a file of its own under `docs/contracts/raises/`.
- *First step:* try CSI u with each other harness the yard starts, and write down in its file which read it. Show that the look at the pane's terminal (nothing unread, not in line mode) works on Linux and with the real Claude Code, idle and at work. If it does not, the shell rule still stands, but late keys at a question get more likely.
- *Done when:*
  - a test covers each row of the case table that says "Held";
  - with the checks passed over, a text and then each key that has a CSI u form are typed straight into bash, zsh and dash, on macOS and Linux, and nothing runs; the same test sees a command run with the usual Enter, so that it can fail;
  - two clients each send a text and its Enter to one pane at the same moment, one naming the session by its id and the other by its agent's name, and the program reads each text with its own Enter right behind it; the same test without the turn sees them mixed, so that it can fail; and a call whose caller goes while it waits types nothing;
  - a stand-in ended by force between the checks and the write runs nothing in the shell, once with the text read and once in line mode with the text unread;
  - no path sends Enter, Tab, Esc or a key with Ctrl or Alt in its usual form, and a pane whose shell is not bash, zsh, dash or sh is refused;
  - recorded screens of Claude Code and Codex, at their input and at a question, are told apart, and an answer with the cursor on it and a rule under the list is not taken for an input;
  - every call leaves one event that says who, which session, and the kind the call named, refused calls too: a `sentence` of one letter and a `key` call with a run of ten letters are both recorded as named; a call with no kind is refused; and nothing is typed when the event cannot be written;
  - a test types a known word through every path, refusals too, and finds it in no event, log or error;
  - the note says what a minute of typing costs the daemon;
  - a set of rows with their hashes is written down for footplate to test against;
  - `docs/api.md` and `docs/users.md` say it, with what a stolen device can now do, that bash with vi keys is not fully covered, and that a key can in rare cases answer a question that has just changed.

**3. Type on the Screen** (footplate; proposed, not filed)

- *Goal:* the button, the unlock or the name typed back, the ring and words, the keys, paste and input-method text, one call at a time, and the refusals.
- *Where to look:* `src/window/screen.rs`, `src/window/keys.rs`, `src/unlock.rs`, `src/grid.rs`; `gate.rs` and `view.rs` in the patch on footplate-wwcz; gpui's `intercept_keystrokes`.
- *First step:* show that the rows footplate draws hash the same as the rows the yard reads, on recorded screens. The rule for questions rests on it, and it is not tried yet.
- *Done when:* tests cover Esc and Ctrl+K going to the pane and coming back to footplate; every key of trial 1; a refused key with others waiting behind it; a paste of several lines, which is refused; a system without an unlock; a call with no answer, which is not repeated; each way that typing ends; and a yard without the call, which shows no button.
