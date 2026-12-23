# One way in, from yardr.dev to a yard on your phone

Design yardr-h5pa, proposed 2026-12-23. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead. Where it differs from the proposal, a sentence marked "Decided on 23 Dec 2026" stands beside the text and says so; build from that.

A person who has never used yardr arrives at yardr.dev. They have an account with Claude, ChatGPT, Gemini or Copilot, a Mac or a Linux machine, and a phone. Nothing is installed, and they do not use a terminal. This page shows the way they take today, the way they should take, and the small steps between the two.

**The main question is when they make their account: before the download, or after yardr runs. This page recommends after, as the last step of setup, which everyone is led to.** The free account stays on the main path, because the phone needs it.

Some words first. A *yard* is one installation of yardr: the place where work is kept and agents do it. A *bead* is one piece of work. The *yardmaster* is the agent a person talks to. *footplate* is the app, on the desktop and on the phone. The *relay* is my.yardr.dev, which a yard connects out to so that a phone can reach it; an account there is free. The *station* is a yard that is run for you, by invitation. A *card* is a question that waits for a person. A *harness* is the agent program on the computer: Claude Code for Claude, Codex for ChatGPT, Antigravity for Gemini, Copilot CLI for Copilot.

## 1. The way today

Each step is marked **walked** (done, on 23 December 2026) or **read** (taken from the code or the page's source). What was walked:

- the live pages, at 1280 and 390 pixels wide;
- footplate 0.12.0 with yardr 0.25.0 on a clean Debian 13 desktop in a container, by clicks, from the first screen to an open pairing;
- on a Mac, only the commands under footplate's first steps, in an empty home. Its window there is read;
- the installers of Codex, Antigravity and Copilot CLI and the start of each one's sign-in, as an ordinary user on a clean Debian 13 in a container;
- what Codex prints at sign-in, recorded in a container and led through yardr's own login code.

No account was made and no agent was logged in, so nothing past those points is walked. File lines are of yardr c2005e8bc, footplate 3f9dbbb, yardr-hosted 33e583f and yardr.dev 45a6ff4.

| # | Where | What they do | What they see when it worked | Where it breaks | Source |
|---|---|---|---|---|---|
| 1 | yardr.dev | Press "Download footplate" | The file for their system downloads | The full path is a small link further down. The account is one line in a list under the cards | walked; yardr.dev `src/pages/index.astro:110`, `:128`, `:169` |
| 2 | Their computer | Mac: drag footplate to Applications and open it. Linux: unpack, show hidden files, copy two files into hidden folders | footplate's first screen, "No yard has been made here yet" | Linux: five steps in the file manager, and footplate does not start without `libasound2` | Mac read, Linux program walked; footplate `README.md:31-96` |
| 3 | footplate | Press "set up a yard here", then "install yardr" | "yardr itself" is ticked | | walked on Linux; footplate `src/window/yards.rs:2348`, `src/window/firstrun.rs:1496` |
| 4 | footplate, "What this needs" | Install git, herdr (it runs the agents' windows) and a harness | "go on" lights up | **Linux: git has only "open its page". Claude and Codex have no button, and the line that says how to install them runs off the window** (picture below). Mac: a button each for herdr, Claude and Codex; git comes by Apple's own dialog | Linux walked, Mac read; `firstrun.rs:1516-1573`, yardr `harnesses/claude.yaml:23`, `harnesses/codex.yaml:19` |
| 5 | footplate, "Your terminal" | Press "not now", or let it add a line to their shell's file | The next step | A step about a terminal, for a person who has none | walked; `firstrun.rs:1574` |
| 6 | footplate, "Your yard" | Give a name, pick the agent and model, press "create" | "Logging in" | | walked; `firstrun.rs:1673` |
| 7 | footplate, "Logging in", and a browser | Choose "Claude subscription", sign in, copy the code back | The next step | **With Claude Code 2.1.357 there is no "open the page" button.** If the browser does not open by itself, there is no way on (yardr-41w0) | walked to the code field; `firstrun.rs:1805`, yardr `harnesses/claude.yaml:277` |
| 8 | footplate, "Start the yard" | Press "start the yard" | "The yard runs" | | walked; `firstrun.rs:1853` |
| 9 | footplate, "A folder to work in" and "A first piece of work" | Choose a folder, write what should be done, press "hand it on" | The yardmaster's conversation | **The agents can stop on Claude Code's own first screen, "Choose the text style". footplate says "idle" and "Nothing to decide", and its Screen shows the question but takes no key** (yardr-vqzb). The setup ends here and names no account, relay or phone | walked, with no login; `firstrun.rs:1869`, `:1890`, yardr `harnesses/claude.yaml:388` |
| 10 | Back to yardr.dev/get-started | Find the page again; read step 2 | A link to the sign-up | Nothing in footplate sends them here | walked; yardr.dev `src/pages/get-started.astro:47` |
| 11 | my.yardr.dev/signup | Type a handle and an email address | "Check your mail" | | form walked, not sent; yardr-hosted `router/internal/router/signup.go:51-78` |
| 12 | Their mail, then my.yardr.dev | Follow the link, set a password | "Choose your yard" | The page shows a terminal command. It does not say where to get footplate | read; yardr-hosted `router/kratos/kratos.yml:67`, `router/internal/router/page.go:577-582` |
| 13 | **A terminal** | Type `yardr edge connect https://my.yardr.dev` | Two keys and a code | **Needs a terminal.** The terminal finds `yardr` only if they took the offer in step 5 | read; `get-started.astro:62-73`, yardr `internal/cli/edge.go:140` |
| 14 | my.yardr.dev/connect | Type the code, compare the key, name the yard, press "Connect this yard" | "Your yard is connected" | "Go back to your terminal." The code lasts ten minutes | read; `page.go:671-707` |
| 15 | Their phone | Install footplate from the store | "Pair this phone with a yard" | The phone's first sentence names a terminal command, `yardr user device pair` | store pages walked, app read; footplate-ios `Footplate/UI/PairScreen.swift:40`, footplate-android `app/src/main/res/values/strings.xml:6` |
| 16 | footplate on the desktop | Decide, then "Pair a phone", then "Open" | A code to scan | Before step 14 there is nothing to scan: "this yard names no address: type the code". A phone sends a typed code to my.yardr.dev, where this yard is not yet. It works only for a yard with an address of its own | walked without an account; footplate `src/window/asks.rs:7250` |
| 17 | Their phone | Scan, then sign in with the account's email address and password | The yard's questions | get-started does not mention the sign-in | read; footplate-ios `Footplate/UI/SignInScreen.swift:24`, `get-started.astro:80-90` |
| 18 | Their phone | Answer the first card | The card is gone and the work goes on | A plain folder's work goes from builder to reviewer to done. **If no agent has a question, no card ever comes** | read; yardr `packs/dir/line.yaml`, `flows` |

![footplate on Linux: git has a page and no install, and the harness line runs off the window](2026-12-23-yardr-h5pa-one-way-in/linux-needs.png)

*Step 4 on a clean Linux desktop, after herdr was installed.*

![Pair a phone on a yard with no account: a code and nothing to scan](2026-12-23-yardr-h5pa-one-way-in/pair-no-account.png)

*Step 16 before the yard is connected.*

### Every place that needs a terminal

"New" means a gap in part 4.

| Place | macOS | Linux | What removes it |
|---|---|---|---|
| Installing git (step 4) | no, by Apple's dialog | **yes** | new, gap 11 |
| Installing Claude or Codex (step 4) | no | **yes** | new, gaps 4 and 11 |
| Installing Gemini's or Copilot's program (step 4) | **yes** | **yes** | new, gaps 7 and 8 |
| Signing in to ChatGPT (step 7) | **yes** | **yes** | yardr-xvjf, filed |
| Signing in to Gemini or Copilot (step 7) | **yes** | **yes** | new, gaps 7 and 8 |
| Claude Code's first screen (step 9) | **yes**, if it is 2.1.357 | **yes** | yardr-vqzb, landed and not yet released |
| Connecting to the relay (step 13) | **yes** | **yes** | footplate-xeqx, landed and not yet released |
| Pages that tell them to use a terminal (steps 12 to 14) | **yes** | **yes** | new, gaps 13 and 22 |
| The phone's first sentence (step 15) | **yes** | **yes** | new, gaps 14 and 15 |

The Mac's pinned Claude Code, 2.1.296, does not have the faults of steps 7 and 9. A Mac that already has a newer one does.

So a person with Claude meets six of these on Linux and four on a Mac; with ChatGPT, six and four; with Gemini or Copilot, six and five.

### Which agent: the four side by side

The first run asks for a "provider" in step 6, but only among programs that are already installed (`firstrun.rs:1675`), and it picks the first of them itself (`firstrun.rs:883`), which is Claude wherever Claude is there (yardr `internal/agents/harness.go:43`). On a clean Mac, step 4 shows only the programs yardr can download: Claude and Codex (yardr `internal/cli/needs.go`, `machineNeeds`). Once one is installed, the others are gone from the page. The words are the programs' names, so a person who knows "ChatGPT" or "Gemini" has to know that these mean Codex and Antigravity.

| | Claude | ChatGPT | Gemini | Copilot |
|---|---|---|---|---|
| Program | Claude Code | Codex | Antigravity (`agy`) | Copilot CLI |
| What the person needs | A paid Claude plan (Pro or higher), or an Anthropic API account | A ChatGPT account. OpenAI says every plan has Codex, Free and Go too, with limits | A personal Google account. The free plan has a weekly limit and fewer models | A GitHub account with a Copilot plan. The Free plan has a small allowance and picks the model itself |
| Offered on a clean Mac | yes, "install" | yes, "install" | no | no |
| Offered on a clean Linux machine | a line of text, no button | the same | the same | the same |
| Offered if installed by hand | yes | yes | yes, marked "needs a terminal once to log in" | the same mark |
| Sign-in without a terminal | yes: a page, then a code to copy back | meant to be: a page, and a code to type there. **Neither is shown today** (next row) | not in yardr. The program can do it: `agy login --no-browser` prints a page and waits for a code | not in yardr. The program can do it: `copilot login --device-code` prints a page and a code to type there |
| Where it breaks | The missing page button and the first screen (steps 7 and 9), both landed in yardr and not yet released | **Codex colours the lines that carry the page and the code, and yardr's recipe does not match a coloured line, so the window shows neither** (yardr-xvjf). After that, OpenAI's own page says a person must first turn on "device code login" in ChatGPT's security settings, and footplate does not say so. Codex's ordinary browser sign-in needs no such setting | No download, no sign-in recipe. No first-start screen is known to yardr but the folder question. No unattended mode is set, so it may stop to ask permission | No download, no sign-in recipe. It asks whether to trust the folder, which yardr's file for it does not name. It keeps the sign-in in the system's password store. Where there is none, it asks in the terminal whether to keep it in a plain file. yardr runs it without a terminal, and there its own help says it saves nothing and ends as failed |
| **First agent today, no terminal** | **Mac: yes. Linux: no** | **no**, until yardr-xvjf is fixed | **no** | **no** |
| Source | walked and read; yardr `harnesses/claude.yaml:23`, `:277`; [Anthropic on sign-in](https://code.claude.com/docs/en/authentication) | sign-in's start walked, with codex-cli 0.162.1 (the version yardr installs) and 0.177.3; `harnesses/codex.yaml:19`, `:57`; [OpenAI on sign-in](https://learn.chatgpt.com/docs/auth), [on plans](https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan) | install and sign-in's start walked; `harnesses/agy.yaml`; [Google on plans](https://antigravity.google/docs/plans/) | install and sign-in's start walked; `harnesses/copilot.yaml`; `copilot login --help` of 1.0.129; [GitHub on sign-in](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli), [on installing](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli), [on plans](https://docs.github.com/en/copilot/get-started/plans) |

**Gemini runs through Antigravity, and needs no `gemini.yaml`.** yardr has `harnesses/agy.yaml`, with the Gemini 4 models in it. herdr can also start the older Gemini CLI, but Google has ended its sign-in for personal accounts and points people to Antigravity ([Google's notice](https://developers.google.com/gemini-code-assist/docs/deprecations/code-assist-individuals)).

Nobody has tried Gemini or Copilot as a new yard's yardmaster for this page. The files for Claude and Codex recommend a model for the yardmaster; the files for these two do not.

### What only a real person can tell

A real login, a real first answer from the yardmaster, the Mac's dialogs, the sign-up mail, and the camera on a phone were not tried. footplate-zdzx is a trial with one person who installs footplate, reaches the yardmaster and works with it for a week. It covers rows 2 to 9 and stops there. **No planned trial covers the account, connecting the yard, pairing the phone or answering on it** (rows 10 to 18); gap 23 is that trial. No findings from earlier trials exist yet (reports-0y9e and reports-21vp have not run).

## 2. The way it should be

**The one entry point is yardr.dev/get-started.** The front page's main button goes there. It shows three paths and marks one.

| Path | Who it is for | What it does from there |
|---|---|---|
| **Self-hosted with the relay** (recommended) | Most people | Download footplate, set up, then make the free account as the last step and scan with the phone |
| Self-hosted | A person who wants no account | The same download and setup. They press "not now" at the last step. The yard works at the desk, and "Pair a phone" leads back to that step |
| Station, by invitation | A person with no machine for it, or on Windows, who has or can get an Anthropic API key | They ask by mail. Once invited they sign up, make the yard, and give it a model login. The steps are below. They install nothing on a computer |

A teammate invited to a yard that already runs does not start here: their way begins at the invitation (yardr-hosted-jpvk).

The steps below are larger than the rows of part 1 (step 2 covers rows 3 to 5), so the two counts do not compare. What goes away is the terminal: up to six places on Linux and five on a Mac today, none here.

### Picking the agent

The choice comes first in the setup, before anything is installed, because it decides what to install. In "What this needs", the one line about a harness becomes a question:

```text
 Which of these do you have?

   [ Claude ]     [ ChatGPT ]    [ Gemini ]      [ Copilot ]
    Claude Code    Codex          Antigravity     Copilot CLI
    a paid plan    any plan       any plan        any plan

 footplate installs its program and signs you in on the maker's page.
 You can add the others later.
```

- The four have the same size and the same weight. None is chosen beforehand, also when one is installed already; that one says "installed".
- The name a person knows is on top, and the program's name is under it.
- Pressing one installs its program. Signing in comes after the yard has a name, as today.
- The model is the one yardr recommends for that agent, and can be changed there. On Copilot's Free plan it is "Auto".
- A second agent is added later, in the Providers view. That view stays what it is: settings, and not a welcome.

yardr's own mechanisms carry most of this. A harness file with a download is offered by the first run, and one with a sign-in recipe is led through its login. So Gemini and Copilot need two files filled in, and not a new flow.

**Decided on 23 Dec 2026: this question is not built.** There is no plain-file sign-in for Copilot and no `storeTokenPlaintext`. On a machine with no password store, Copilot is shown with one line why, and is not offered. The proposal was:

One question is new, and only Copilot needs it. On a computer with no password store, Copilot's sign-in cannot be kept unless the person agrees to a plain file. Most desktops have a store, so few people see this:

```text
 This computer has no password store. Copilot can keep its sign-in in a
 plain file in your home folder. Anyone who can read your files could use it.

   [ Keep it in a file ]     [ Pick another agent ]
```

- "Keep it in a file" turns on Copilot's own setting for it (`storeTokenPlaintext`), and the sign-in runs once more.
- "Pick another agent" saves nothing and goes back to the four choices. The yard keeps its name.

### Station, drawn as steps

```text
 yardr.dev/get-started
   1  Press "Ask for an invite"; wait for the invitation by mail
   2  Follow its link, set a password
   3  Tick the statement about the agents' login, press "Make the yard"
      ───────────── a person on our side approves the machine; they wait ─────────────
   4  "Your yard is ready": open it in the browser
   5  The first card: "…is not logged in: how should the yard log in its harness?"
      Choose "API key", paste an Anthropic API key
      ───────────── the yardmaster starts ─────────────
   6  Write to the yardmaster what should be done
   7  Install footplate on the phone, pair it with the yard's code, sign in
   8  Answer the next card on the phone
```

All of this is read, not walked. The statement is at yardr-hosted `router/internal/router/page.go:517`, the approval in `provision/README.md` ("The box flow"), and the card at yardr `internal/dispatch/harnesslogin.go:429`.

- **What they need is an Anthropic API key, paid by use.** The hosted machine has only Claude Code on it (`image/Dockerfile:110`), so ChatGPT, Gemini and Copilot do not work there today.
- **A Claude subscription is offered on the same card and can sign in, but this page does not promise it.** The statement they tick makes them responsible for their provider's terms, and says an API key is the way those terms most plainly allow.
- Until step 5 is done the yard has no working agent. The page must therefore name the key before they ask for an invite.

### Account later, drawn as steps (recommended)

```text
 yardr.dev/get-started
   1  Download and open footplate
   2  Press "set up a yard here", pick your agent; footplate installs what is missing
   3  Name the yard
   4  Sign in to Claude, ChatGPT, Gemini or Copilot in the browser
   5  Choose a folder, say what should be done
      ───────────── an agent is at work: they see it work ─────────────
   6  "Use it from your phone": press "Make a free account"
      handle and email address → link in the mail → password
   7  Press "Connect", type the code in the browser, approve
   8  Install footplate on the phone, scan, sign in
   9  Answer the first card on the phone
```

### Account first, drawn as steps

```text
 yardr.dev/get-started
   1  Press "Make a free account"
      handle and email address → link in the mail → password
   2  my.yardr.dev says: download footplate
   3  Download and open footplate
   4  Press "set up a yard here", pick your agent; footplate installs what is missing
   5  Name the yard
   6  Sign in to Claude, ChatGPT, Gemini or Copilot in the browser
   7  Choose a folder, say what should be done
      ───────────── an agent is at work: they see it work ─────────────
   8  Press "Connect", type the code in the browser, approve
   9  Install footplate on the phone, scan, sign in
  10  Answer the first card on the phone
```

### What each asks before anything works

| | Account later | Account first |
|---|---|---|
| Steps before an agent is at work | 5 | 7 |
| Accounts they must have by then | 1, which they already have (Claude, ChatGPT, Google or GitHub) | 2, one of them new |
| Things they make up and type for the account by then | 0 | 3 (handle, email address, password) |
| Times they must leave for their mail by then | 0 | 1 |
| Steps in all, to the first card | 9 | 10 |
| What it gives in return | They see it work first | An address to write to if they give up, and the account ready when Connect asks |

**Recommendation: account later.** The account does nothing for them until a yard runs, and asking first adds a trip to the mailbox to the part where people give up. The risk is that they stop at step 5 and never meet the relay, as happens today. So step 6 is a step of the setup, with its own number, and not a row to find. "Not now" leaves it, and "Pair a phone" brings it back.

One detail decides whether step 6 feels smooth. The code from Connect lasts ten minutes, and a sign-up by mail can take longer. So the step has two buttons in order, "Make a free account" and then "Connect", and the code is asked for only at the second.

## 3. The yardr.dev page

One page, `/get-started`, replaces the four steps there now. It is a rough layout, not a finished look; the source is [get-started.html](2026-12-23-yardr-h5pa-one-way-in/get-started.html).

![The page at 1280 pixels: three cards in a row, the first marked Recommended, and five steps beneath](2026-12-23-yardr-h5pa-one-way-in/wide.png)

*Wide, 1280 pixels.*

![The page at 390 pixels: the three cards stacked, the recommended one on top](2026-12-23-yardr-h5pa-one-way-in/narrow.png)

*Narrow, 390 pixels. A phone cannot run the download, so the card says to open the page on a computer.*

The words:

| Place | Words |
|---|---|
| Heading | Get started |
| Line under it | Three ways to run yardr. Most people want the first. |
| Card 1, self-hosted with relay, Recommended | **Your computer, and your phone.** yardr runs on your Mac or Linux machine. With a free account, your phone reaches it from anywhere while that machine is on. |
| Its button and note | Download for macOS (on a Linux machine: Download for Linux). Setup asks for the account once yardr runs. Other platforms. |
| Card 2, self-hosted | **Your computer alone.** The same download, with no account. You answer at your desk, and can add the phone later. |
| Its button and note | The same button. On a server? Install from a terminal. |
| Card 3, station, by invitation | **A computer we run.** We run yardr for you. You open it in a browser and on your phone, and install nothing on a computer. You bring an Anthropic API key. |
| Its button and note | Ask for an invite. On Windows? This, or a Mac or Linux machine beside it. |
| Steps | Download footplate · Pick your agent (Claude, ChatGPT, Gemini or Copilot, with the plan you have) · Hand it some work · Make your free account · Scan with your phone |
| Last lines | No developers on your team? yardr.team is for you. Before you connect: what the relay can read and keep. |

- **The front page** changes in one place: its main button reads "Get started" and goes here. The download cards stay further down for those who know what they want.
- **yardr.team** gets one line at the foot of this page and no card, since it is another site for another reader.
- **Windows** has no yard of its own. footplate there opens a yard on another machine. The page says so on the third card, so that nobody downloads it and finds nothing to set up.
- **The four agents** are named in one step, in the same weight. If one of them is not ready when the page goes out, the page names the others and leaves it out.
- **No promise about Google's mail or calendar.** There is no sign that Google has verified yardr's app, so the page does not offer those connections. Signing in to Gemini is separate: it goes through Google's own program.

## 4. The gaps, in landing order

None of the new ones is filed; they wait for the picks in part 5. **Decided on 23 Dec 2026: all are filed but 6 and 24, which are dropped.** They are 4 yardr-nehb, 7 yardr-hfjf, 8 yardr-rw3h, 9 yardr-63ce, 10 footplate-5wc4, 11 footplate-sc6s, 12 footplate-gzsw, 13 yardr-hosted-gx0w, 14 footplate-ios-hkkt, 15 footplate-android-q117, 16 yardr-khwv, 17 yardr-kkav, 18 footplate-s7pe, 19 footplate-ios-j994, 20 footplate-android-cngt, 21 yardr-hosted-gnj2, 22 yardr.dev-jyep and 23 footplate-zdzx. Sizes are the yard's own words. The one estimate the yard gives today is for footplate-xeqx, a medium bead: 25 minutes to 1 hour 8 minutes. A small one should take less.

| # | Depot | Goal in one line | Bead | Size |
|---|---|---|---|---|
| 1 | yardr | Read the sign-in address of newer Claude Code, so the login shows its page | yardr-41w0, landed | small |
| 2 | yardr | Answer newer Claude Code's first screen, so the agents start | yardr-vqzb, landed | small |
| 3 | footplate | Connect to the relay from the window | footplate-xeqx, landed | medium |
| 4 | yardr | Give Claude and Codex a Linux download, as they have for a Mac. The files exist at both makers for both processors | new | small |
| 5 | yardr | ChatGPT: show the sign-in page and its code, which yardr misses because Codex colours those lines | yardr-xvjf, filed | small |
| 6 | yardr | ChatGPT: offer Codex's ordinary browser sign-in first, and keep the device code as the second choice (see below). **Decided on 23 Dec 2026: dropped.** Codex keeps the device code only; the page and the setup say which ChatGPT setting it needs | new, after 5 | small |
| 7 | yardr | Gemini as a first agent: a pinned Antigravity download for Mac and Linux, a sign-in recipe on `agy login --no-browser`, its first-start screens, a permission mode and a recommended model | new | medium |
| 8 | yardr | Copilot as a first agent: a pinned download for Mac and Linux, a sign-in recipe on `copilot login --device-code`, its folder question, a recommended model, and the plain-file question of part 2 (see below). **Decided on 23 Dec 2026: no plain-file question.** With no password store on the machine, Copilot is shown with one line why, and is not offered | new | medium |
| 9 | yardr | `yardr doctor` names all four agents, installed or not, each with the name people know it by. The name is one new field in the harness files | new, after 4, 5, 7 and 8 | small |
| 10 | footplate | The first run asks "Which of these do you have?", with four equal choices and none picked beforehand, and can show the plain-file question. **Decided on 23 Dec 2026: no plain-file question.** Where Copilot cannot keep a sign-in, its choice shows the line why and cannot be picked | new, after 9 | medium |
| 11 | footplate | "What this needs" works by clicks on Linux: the lines wrap, and git is asked for only when the folder is a repository (question 3) | new, after 10 | small |
| 12 | footplate | Setup ends with "Use it from your phone": account, Connect, the phone's app, the code to scan, and an offer to start the yard at login. "Pair a phone" on an unconnected yard leads here | new, after 3 and 11 | medium |
| 13 | yardr-hosted | `/connect` offers "Sign up" beside "Sign in" when signed out; `/ready` and `/connect` name footplate first and the terminal second | new, after 3 | small |
| 14 | footplate-ios | The first sentence says: in footplate on your computer, choose "Pair a phone" | new | small |
| 15 | footplate-android | The same sentence | new | small |
| 16 | yardr | A new yard's first piece of work brings one card (question 4) | new | small |
| 17 | yardr | Release it, with gaps 1, 2, 4 to 9 and 16 | new, after those, the operator's | small |
| 18 | footplate | Release the desktop app with gaps 3, 10, 11 and 12, taking the yardr of gap 17 | new, after 12 and 17, the operator's | small |
| 19 | footplate-ios | Release the app with gap 14, and wait until the App Store serves it | new, after 14, the operator's | small, plus the store's review |
| 20 | footplate-android | Release the app with gap 15, and wait until Google Play serves it | new, after 15, the operator's | small, plus the store's review |
| 21 | yardr-hosted | Put gap 13 on the live my.yardr.dev | new, after 13 and 18, the operator's | small |
| 22 | yardr.dev | Build the page of part 3 and change the front page's button | new, after 18, 19, 20 and 21 | medium |
| 23 | footplate | One person who uses no terminal goes the whole way, from yardr.dev to a card answered on their phone, and each stop is written down | new, after 22 | an hour or two, by a person |
| 24 | yardr-hosted | Put Codex on the hosted machine, so that Station works with ChatGPT too. The page does not wait for it. **Decided on 23 Dec 2026: dropped.** No Codex on Station | new | small |

The page comes after all five releases on purpose. It promises a way without a terminal and a card on the phone, and that is true only once yardr, the desktop app, both phone apps and my.yardr.dev carry the changes. Gap 21 waits for the desktop release, so that my.yardr.dev does not name a button people do not have yet.

Gaps 10, 11 and 12 follow each other because all three change the same setup screens in `src/window/firstrun.rs`. Built side by side, they would collide.

footplate-zdzx, the week's trial of footplate at the desk, can run any time after gap 18. It does not replace gap 23.

Gemini and Copilot are each their own bead, so one that turns out hard does not hold the other. If either is late, gaps 9 and 10 go out with those that work.

**Decided on 23 Dec 2026: gap 6 is dropped, and what it needs with it.** The proposal was:

**What gap 6 needs beyond the recipe.** One `open_url` pattern takes both of Codex's pages; that was tried on both recordings. Two other things stand in the way (yardr `internal/cli/harnesslogin.go`):

- The browser sign-in prints its page on the error output, and yardr looks for the page only on the ordinary output (`:371`). It has to read both.
- A recipe with a `code` pattern holds the page back until a code arrives (`loginScreen.Write`), and the browser sign-in prints no code. The device code needs that pattern. So a method must be able to say that it has no code: one optional mark on a method, and no patterns of its own.

Without these the browser usually still opens, because Codex opens it itself. But there would be no button if it does not, which is the fault yardr-41w0 has just removed for Claude.

**Decided on 23 Dec 2026: gap 8 asks no plain-file question, so none of this is built.** The proposal was:

**What gap 8 needs for the plain file.** GitHub's page describes the question Copilot asks in a terminal, but not what happens when a person says no. Its help says what happens with no terminal: the sign-in is not saved and the command ends with status 1. So yardr must recognise that ending and ask the question itself. The setting is not one that `copilot config` can change; Copilot says to edit its `settings.json`. The exact words Copilot prints at that ending were not seen, since no sign-in was finished: the builder reads them on a machine with no password store.

yardr-dz5e, which refuses phones that do not seal their calls, changes no step here: the apps in the stores today seal them.

## 5. The open questions

The first option of each is the simplest and is recommended. **Decided on 23 Dec 2026: option a, for each of the six.**

1. **When does a person make the account?**
   - a. Later, as the last step of setup. *Recommended.*
   - b. First, before the download.
   - c. Their choice: both buttons on the first card.
2. **Where does the front page's main button go?**
   - a. To `/get-started`, where the three paths are. *Recommended: one link changes.*
   - b. It stays a download, with "Three ways to run it" as the second button.
   - c. The three cards move onto the front page, and `/get-started` goes.
3. **What happens on a Linux machine without git?**
   - a. Setup goes on, and asks for git only if the folder is a repository. *Recommended. A yard was set up, started and given a plain folder and a bead with no git on the machine; an agent working in it was not tried.*
   - b. git stays needed, and the page shows the command for their system. That is a terminal.
   - c. footplate installs it through the system's own password dialog, with one way for each kind of Linux.
4. **How does the first card come about?**
   - a. The yardmaster asks one real question about the first piece of work, as a card. *Recommended: words in its role, no code.*
   - b. A finished first piece waits for the person's yes before it is done.
   - c. Nothing special: a card comes when an agent has a question.
5. **How does the page link to yardr.team?**
   - a. One line at the foot of `/get-started`. *Recommended.*
   - b. A fourth card beside the three.
   - c. No link.
6. **What does the page offer a person on Windows?**
   - a. One sentence: ask for the station, or use a Mac or Linux machine beside it. *Recommended.*
   - b. The same, and the Windows download leaves the page's button for the list of other platforms.
   - c. A guide to running yardr inside Windows' own Linux. That needs a terminal and is untested.

## Left out

Prices, new product names, new ways to sign in, yardr.team's own words and look, and building the page.
