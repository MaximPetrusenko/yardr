# Watching one live pane and taking control of it: a spike

Spike yardr-109y, 2026-12-24. A report of measurements, not a description of what the code does today. It built nothing that ships: the measuring code was thrown away.

A *pane* is a terminal that herdr, the terminal multiplexer yardr runs agents in, holds for one agent. The *relay* is the hosted router a device reaches a yard through when it cannot reach it directly. The *link* is the WebSocket a yard keeps open to the relay. A *frame* is one update of a pane's screen.

## 1. The answer in short

**It is feasible, fast enough, and safe only if the yard adds the safety itself.** herdr 0.9.5 as shipped has a documented live stream of one pane. A key pressed on a paired device showed on its screen after 6 ms on the same machine, and after 73 ms (median; 87 ms p95) through the relay's own code with the measured hosted round trip added to both of its legs. Today's Screen reads again every 2 seconds and takes no keys.

**For footplate's follow-up (footplate-wwcz): the program's raw bytes do not exist outside herdr.** What herdr streams is its own drawing of its screen grid, sent as ANSI, first whole and then only what changed. libghostty-vt could parse it, but would gain nothing by it: the scrollback and the terminal modes it is good at are not in the stream. Take herdr's frames and draw them on a small grid. The `vte` parser footplate already carries can read them, though today's `ansi.rs` drops cursor moves and clears, which the frames are made of.

**herdr's own control mode is not enough, and should not be used for this.** It resizes the agent's real pane, it does not stop the yard from typing, and it sends a late key to whatever is in the pane. The smallest path (section 9) watches with herdr's read-only stream and sends keys through a yard call that checks each one first.

**One thing needs mckean's word:** whether a device that is not sealed may use this through the relay (section 4). The stale-key rule follows the bead's safety requirement: a changed screen requires a new press (section 7.2).

## 2. How it was measured

- **Versions.** herdr 0.9.5, protocol 22, the installed program copied into the yard. yardr 6d06f0580, yardr-hosted d43301d, footplate dc47caa. herdr's source was read at b431a063, three commits after the 0.9.5 release commit; none of the three changes the terminal stream's own code. Everything said of herdr below was seen on the installed program unless it says "read".
- **The yard.** `contrib/isolated-yard`, with its own home, its own herdr server and a stand-in agent. The live yard, its panes and its link were not touched.
- **The bridge.** About 350 throwaway lines in a scratch copy of yardr: one stream and three calls (take, key, release), served beside the device calls and reached with a device's token.
- **The relay leg.** The relay's real router code, run in a test process on the same machine, with a real yard linked to it. The hosted service was asked only for its public health page.
- **What the numbers are worth.** The machine was busy (load 5 to 35 on 10 cores) and ran this session at low priority, which made timers fire 3 to 6 times late. Waits on input are not timers, but p95 and maximum should be read as upper bounds. A key means one character echoed by the kernel's terminal to `cat`: an agent's own time to redraw comes on top, and so does the device's drawing.

## 3. Attaching to a pane (question 1)

`herdr terminal session observe <pane>` prints one JSON line per frame. `herdr terminal session control <pane>` prints the same and takes input on stdin. Both are in herdr's CLI reference.

| Question | Answer on 0.9.5, protocol 22 |
|---|---|
| Initial state | Yes. The first frame is the whole screen, marked `full`, about 5 KB at 119x40. It came 0.27 s after the command started, nearly all of it start-up. |
| Changes after | Yes, pushed. Each frame holds only what changed. herdr draws at most once in 16 ms (read); a flood of output came as 51 frames a second. |
| Reconnect | It never resumes. Each attach starts again at `seq` 1 with a full screen, so the screen is right at once. Output that scrolled past in between is not in the stream, and nothing says so. 200 lines printed between two attaches: the last screenful was in the new frame, and the rest was still in `herdr pane read --source recent`. |
| Raw bytes | No. A window title and a mode switch the program sent were absent from the frames, and its colours arrived rewritten in herdr's own form. |
| Several watchers | Yes, and they take nothing from each other. |
| Size | `observe` leaves the pane alone. Asked for a smaller size than the pane has, it shows the top left part. |
| The end | When the pane closes, a `terminal.closed` line says so. When only the program ends, nothing does: the stream goes on with the shell. |

**`control` changes the pane it controls.** Opened at 90x20 on a 119x40 pane, it resized the agent's terminal to 90x20, and the pane stayed at that size after release. Opened at the pane's own size, the program got no resize signal. A herdr window was attached in one trial and the size stayed there too, but I did not confirm that the window was showing that pane.

**The events do not help.** `events.wait` on `pane_output_changed` is still refused (`unsupported_event_wait_match`), and the `revision` herdr reports of a pane stayed 0 however much was printed.

**An abandoned `observe` stays alive.** It does not notice that its reader has gone until the pane next prints. Whatever starts one has to end it.

### What depends on herdr

- **Works on 0.9.5 as shipped, documented:** `terminal session observe`; `pane.send_text`, `pane.send_keys`, `pane.read`, `pane.get` and `pane.process_info` on herdr's JSON socket. The smallest path uses only these.
- **Leans on a private protocol:** connecting to `herdr-client.sock` directly, to save a process for each watcher. herdr's docs call that numbered binary protocol one for "same-install and internal operations". The spike did not use it. The `observe` command speaks it underneath, so the command and the running server must be of one herdr version.
- **Needs herdr to grow:** input that herdr itself refuses when the pane has another process or another screen than the caller saw (section 7.2); a screen number that callers can read; the program's raw bytes, if they are ever wanted.

## 4. Carrying it to a device (question 2)

**Direct, it works today.** The yard's listener already serves `GET /user/events` as a response that stays open, and a pane stream is served the same way. Keys go the other way as ordinary calls on another connection.

**Through the relay, one way is a stream and the other is calls, and that is enough.** The link already carries answers that stay open, so no two-way channel is needed.

| Kind of device | What the relay does today | What has to change |
|---|---|---|
| Sealed (paired end to end) | Opens any sealed call marked long-lived as a stream. It cannot see which call it is. | **Yard:** it refuses a marked call that is not `/user/events` (`internal/rpc/usere2e.go`, `isEventsCall`). Let the pane stream through too. **Relay:** nothing. |
| Plain token | Opens only `GET /user/events` as a long-lived stream. Any other answer is cut after 30 s of silence and after 16 MiB. | **Relay:** know the new path. Without that the yard must write an empty line every few seconds, and the app must reconnect after 16 MiB. |

The spike ran the plain-token way with an empty line every 10 s. The sealed way was read in both repositories and not run.

**I recommend sealed devices only when the call comes through the relay.** With a plain token the relay could read the screen and the keys, and could type as the device. A sealed stream also checks before each record that the device is still paired, so removing the device ends its watching at the next frame.

**The two-way socket frames are not the way.** `internal/edgelink/socket.go` has them, but the relay opens them only on the link of a yard's previews, for a browser. Using them would change the relay, to save little: a key call already costs one round trip.

**Limits that apply:** 16 streams a device, 64 open calls and streams a link.

## 5. Latency (question 3)

### Key to visible

| Path | Round trip of the same path | Key to visible: median | p95 | Keys |
|---|---|---|---|---|
| herdr alone: `send_keys`, then the `observe` frame | 0.2 ms | 2.2 to 5.8 ms | 3.9 to 23 ms | 150 and 80 |
| herdr alone: `control` in, its own frame out | 0.2 ms | 2.0 to 5.2 ms | 18 to 21 ms | 150 and 80 |
| herdr alone: `send_keys`, then `pane.read` in a loop | 0.2 ms | 2.0 ms | 4.4 ms | 150 |
| Device to yard, direct, same machine | 0.1 ms | 6.2 ms | 8.2 ms | 80 |
| Device to relay to yard, no network between | 0.2 ms | 5.2 ms | 7.9 ms | 80 |
| The same with 14 ms added each way on both legs | 59.9 ms | **72.8 ms** | **87.2 ms** | 80 |
| Today's Screen, a read every 2 s (computed; it takes no keys) | | about 1.1 s | about 2 s | |

The herdr rows show two runs where there were two. The third row agrees with mckean's own 2.8 ms and 3.2 ms. The bridge's checks and the send took 0.7 ms of the direct figure.

### The hosted leg is emulated, not measured

Linking a disposable yard to the hosted relay takes an enrolment that a signed-in person approves, which would have put a test yard in a real account. So the round trip was measured and then added:

- One request to the relay's public health page on an open connection: median 28.1 ms, p95 35.8 ms, 40 requests, from the yard's machine. It passes through Cloudflare, whose nearest point answers in 5.6 ms, so most of the time lies behind it.
- A key crosses four one-way legs: device to relay, relay to yard, and back. With 28 ms for each pair that is 56 ms, plus what the direct path costs. The emulated run agrees.
- **A phone is slower by its own network.** Replace the first 28 ms by the phone's own round trip to the relay.

A real measurement needs a test account on the hosted service, a person to approve one disposable yard into it, and a build of the bridge. The relay needs no change for it.

## 6. What to send (question 4)

Bytes a second over 10 s, pane 119x40. "Changed rows" compares styled `pane.read` screens about 4.5 times a second and counts the rows that differ. "Snapshot" is one such screen every 2 s, as the Screen reads today.

| What the pane does | herdr's frames, ANSI | The same as herdr's JSON lines | Changed rows | Snapshot every 2 s |
|---|---|---|---|---|
| Sits at a prompt | 0 | 0 | 0 | 84 |
| One line spins, 10 a second | 465 | 1,207 | 141 | 142 |
| A log, about 20 lines a second | 3,239 | 5,064 | 8,957 | 1,091 |
| A flood (`yes`) | 5,667 | 12,854 | 115 (the rows all look alike) | 884 |

One typed character is a frame of 77 bytes, 206 as a JSON line.

**Send herdr's frames.** None of these figures matters on a phone's network, so delay decides. A frame arrives as the pane changes. Rows compared by the yard arrive when it next looks, and looking 4.5 times a second already adds up to 220 ms and keeps herdr busy for a pane that is standing still. Scrolling makes changed rows the dearer form, since every row differs. If a client that cannot place a cursor has to be served, the yard can keep the grid itself and send rows from the same frames.

The link encodes a body as base64 once more, which adds a third.

## 7. Safety (question 5)

"Bridge" is the spike's own yard-side check. Each case was run directly and through the relay with the delay added, with the same outcome, unless it says otherwise.

| Case | herdr's `control` alone | With the bridge |
|---|---|---|
| **Countdown prompt.** A script denies by itself after 5 s; the "person" answers 1.5 s after seeing it. | Not tried | **Held.** The answer was drawn 1.53 s after the prompt directly, 1.63 s through the relay. One refused key and a second try are in those times. |
| **Late key, next prompt**, same process | Not held: nothing ties a key to a screen | **Held** with the right check, **not held** with a weak one (7.2). |
| **Key sent twice** | Not held | **Held.** Keys are numbered; the second was refused and one character showed. |
| **Program ended, shell in the pane** | **Not held.** The typed line ran in the shell. | **Held.** Refused, and control ended. |
| **Pane closed, another opened** | Held: the stream closes | **Held.** Refused; the new pane got nothing. |
| **Program replaces itself in place** (`exec`) | Not held | **Not tried with a key.** herdr reported the same process group before and after, so the check on the process cannot see it. Only the check on the screen could. |
| **Two controllers** | Held: the second is refused, or takes over by `--takeover` | **Held.** The second is told who holds control and goes on watching. |
| **Connection drops during control** | Held: control was free when tried 0.3 s after the controller was killed | **Held.** Free after 2 ms directly, 64 ms through the relay. The old control's next key was refused, and the new stream began with the whole screen. |
| **Idle past a bound** (2.5 s in the trial) | No such bound (read) | **Held.** |
| **A user who is not an operator** | | **Held.** 403. Direct only. |
| **The yard's own typing** | **Not held** (7.3) | **Held.** Direct only. |

Not run: a crew member's session restarting under a controller. It opens a new pane, so it should end as "pane closed" does. A network that vanishes without closing was not run either, and matters: the relay notices a silent device only when a write to it stalls, for up to 2 minutes. So control must be renewed by the app and must lapse when it is not. I suggest a renewal every 5 s and an end after 15 s.

### 7.1 A countdown can be answered

The path adds under 0.15 s, so the person's own time decides. With today's Screen a prompt shows up to 2 s late and cannot be answered at all. A person who is not looking needs to be told that the prompt is there; that is a separate piece of work, begun in yardr-8q8g.

### 7.2 What a key can be bound to

- **Pane and terminal id:** catch a replaced pane, not a new program in the same pane.
- **The pane's foreground process group** (`pane.process_info`): catches an agent that ended or was replaced by another process. It does not catch `exec`, nor the next prompt of the same agent.
- **The screen the person saw.** herdr gives no number for it that a caller can read, so the yard uses the number of the last frame it sent on that stream. Three rules were tried on a prompt that counts down and is followed by another:

| Rule | Late key at the next prompt | Key at a prompt whose count moved on |
|---|---|---|
| Nothing at all has changed since the frame the person saw | Refused | Refused: the person has to press again |
| The old prompt's words are still on the screen | **Answered the wrong prompt** | Taken |
| Everything from the prompt down to the bottom is the same, digits aside | Refused | Taken |

**I recommend the first rule for a key that answers a prompt.** It is the only tested rule that meets the bead's requirement that a delayed key never answer a different prompt. Its cost is a second press after any screen change. The third rule can accept a stale key on a different prompt when only the digits differ ("delete 10 files", "delete 20 files"), so it does not meet that requirement.

Free typing cannot use a screen rule, since each character changes the screen. It is bound to the process, the control and the order of keys, and Enter to the screen as well.

**A gap stays open.** The yard checks and then sends, and herdr cannot do both as one step. All checks and the send took 0.7 ms (median), so a prompt that changes within that time can still get the key. Closing it needs herdr to accept input with a condition.

### 7.3 The yard types over a person today

With the yard as it is, a controller typed "half typed by a person" into the stand-in yardmaster and a letter arrived. After 0.6 s the yard typed its notice behind those words and pressed Enter, and the agent took both as one prompt. herdr's control does not prevent it: `pane.send_text` and `agent prompt` pass while a controller is attached.

Every key the yard types goes through two functions of `internal/runner/herdr`: `run`, for `agent prompt`, and `sendKey`. A refusal in both, with the existing `ErrSendFenced`, held everything back: nothing reached the agent in 10 s and in 12 s of control. After release the letter arrived after 0.6 s, because the event that records the release wakes the daemon. In a first trial, where that event was not written, it took 11.6 s. The hold the yard already has (`nudge_stalled_at`) does not cover the answers to start-up dialogs, so it is no substitute. The trial covered a nudge to a crew member; a first prompt and a dialog answer pass the same two functions and were not tried.

## 8. What is recorded (question 6)

The trial recorded two events, `pane_control_taken` and `pane_control_released`, with the person and the device (`ada via phone`), the pane, and on release why it ended. The words typed were in no event. The store takes only event kinds it knows, so the real thing needs a guarded write of its own in the store, by the person and not by the daemon.

- **Watch is read only.** The stream has no input. Control is a call of its own that the person makes in so many words, and it needs a live stream, so nobody controls what they do not see.
- **The bridge never logs a key**, and a refusal says why and not what was typed. The real thing should hold this with a test. What a program echoes is still on the screen, for every watcher.
- **Nothing answers by itself.** No path here sends a key that a person did not press. Yardr's own answers to start-up dialogs are held back during control like the rest of its typing.

## 9. The smallest viable path

1. **Watch.** A device call that streams one session's pane, for operators alone, named by yard session and not by pane. The yard runs `terminal session observe` at the pane's size and ends it with the stream. The yard lets this call be marked long-lived when sealed.
2. **Take, key, release.** Control belongs to one stream of one device, and ends on release, on the stream's end, on a missed renewal, and when the pane has another process. Each key is numbered and checked as in 7.2, and sent with `pane.send_text` or `pane.send_keys`.
3. **Hold the yard's typing** in the two functions while a person has control.
4. **Record** taken and released: who, which session, why it ended.
5. **footplate** draws the frames on a grid, shows plainly who has control, and shows a refused key as refused.

The relay does not change, and neither does herdr.

**Left out:** scrollback in the live view (`pane read --source recent` can fetch it), resizing the agent's pane from the device, mouse, several panes, a list of sessions, taking control away from another device, plain-token devices through the relay, and sessions with no pane.

**Not settled here:** how an agent's real permission prompt redraws under the third rule of 7.2. The stand-in's prompts are one line; a real one is a box with a moving selection. Try it on real screens before the rule is built.
