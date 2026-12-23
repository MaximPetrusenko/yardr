# Google in the yard

Six connectors wire Google in, grouped by what a person turns on: each
is applied alone, and a yard takes only the Google access it needs.

| connector | wires in | the login's services |
|---|---|---|
| `google-mail` | Gmail read, drafts listed, written and edited, never sent (`google-mail`) | `gmail` |
| `google-drive` | Drive files and folders, shared with one address, copied whole, renamed and moved, the empty Docs and Slides the Docs connector fills, Docs, Sheets and Slides files exported to other formats, comments read and replied to, and files uploaded and downloaded (`google-drive`) | `drive` |
| `google-drive-shared` | Shared Drives listed, one Shared Drive's files listed, read and downloaded; changes nothing; minted by gws login only (`google-drive-shared`) | `drive` |
| `google-docs` | Docs read, appended to, replaced in place, given a picture, and laid out with a table and styled text, Slides read and appended to (`google-docs`, `google-slides`) | `docs,slides` |
| `google-calendar` | Events listed, read, created and edited without invitations, calendars listed (`google-calendar`) | `calendar` |
| `google-sheets` | Spreadsheets' tabs and values read, rows appended after a range's table, and a range's values overwritten (`google-sheets`) | `sheets` |

The `google-chat` connector is not one of them. It hears and answers a Chat
app, which acts as itself with the key of its own service account, so it
shares no Google sign-in with these six, and nothing on this page sets it up
([integrations.md](integrations.md#google-chat-where-it-differs)).

Drive (`google-drive`), Docs and Slides (`google-docs`), Calendar
(`google-calendar`) and Sheets (`google-sheets`) can sign in through yardr's
consent flow at the edge ([Sign in with yardr](#sign-in-with-yardr)) or from
your own `gws` login on the yard's machine
([Use your own Google login](#use-your-own-google-login)). Gmail
(`google-mail`) and Shared Drives (`google-drive-shared`) stay on a local
`gws` login alone.

Each connector's own steps are its setup notes (`yardr connector show
google-mail`, `yardr connector show google-drive`, `yardr connector show
google-drive-shared`, `yardr connector show google-docs`, `yardr connector
show google-calendar` and `yardr connector show google-sheets`): its setup
card, its presets and grants, and the operator checking and trying what they
set up. This page has what the six share: signing in with yardr, using your
own `gws` login, the account (step 3), the mint (step 4), and calling as a
user. The steps
use `ada` for a second person, `mckean` for the operator's user name
and `yardmaster` for the crew member; replace each with this yard's
where they differ.

Two identities can call. The yard's own account answers the plain
calls, `yardr call google-mail search …`, made with the credential
the yard holds for each source. A person's own account answers the
calls made as them, `yardr call google-mail search --as ada …`, made
with the credential in their user file. The steps below set the
yard's account up first, then one person's, ada's; the operator's own
is a second person of the same shape, with an address of its own: an
address belongs to one holder, so the yard's address is never also a
person's (step 3).

Everything a crew member asks for — a user added, a connector's whole
setup, a grant plain or `as` — is a card, answered in
footplate or in `yardr chat` (`ctrl+o`). Setting a connector up is one
run card per connector: the apply, the account, the sign-in and the grants
together (`connector setup`), the address given once, then taken. The
sign-in happens through yardr's consent flow at the edge, or on the yard's
machine with `gws`. The operator tries what they set up in the yard's
terminal. The local mint (step 4) comes with the connector.

## Sign in with yardr

### Hosted yard: make a Google client once

On a hosted yard, the person makes the OAuth client in their own Google Cloud
project once. The yard does not run `gws auth setup` and does not need gcloud
on the hosted box.

These console steps follow Google's pages as of 9 December 2026. Labels may
move, so match them by meaning. A hand proof on a hosted yard will check and
correct this text where Google changes its labels or screens.

1. In Google Cloud Console, choose a project or make one.
2. Open Menu, then Google Auth platform. If Google says it is not configured,
   choose Get Started.
3. Enter an app name you will recognize later in Google's linked-apps list,
   your Google address as the support email and the contact email. Under
   Audience, choose Internal if the account belongs to a Google Workspace
   organization; otherwise choose External. Agree to the policy and choose
   Create.
4. If the audience is External, open Audience and add the person's Google
   address under Test users.
5. Open Menu, Google Auth platform, Clients. Choose Create Client, choose
   Desktop app as the application type, give the client a name and create it.
6. Copy the client ID and client secret. Keep the window open until the
   sign-in has used both. A Desktop app client is appropriate here; Google
   calls a Desktop app's secret no secret and does not treat it as confidential.

Choose Internal for a Workspace organization. Otherwise publish the External
app to Testing or In production as the organization's rules require. Google
has a 7-day refresh-token limit for an External app in Testing; the person
must renew its sign-in if it lapses. The hand proof will also record the
publishing status and the words on the consent page. The API list needs no
enabling before this first sign-in unless Google's console or gws names an
API to enable.

### Hosted yard: sign in by cards

The yardmaster leads the first sign-in with four cards. It applies the setup
card for the connector, and the person answers it through footplate or chat.

1. **Set up the connector.** On a hosted yard, a setup card offers `gws`
   first and `yardr` second for Drive, Docs, Slides, Calendar and Sheets.
   Gmail offers `gws` alone, so it has no hosted `yardr` sign-in. The setup
   card takes the Google address in `GOOGLE_ACCOUNT`; it names the account
   in the later cards. Its sign-in line says `the sign-in is gws, of gws or
   yardr. You sign in to Google in your own browser with a client of your own,
   and paste back the address your browser could not open into a secret card
   the yardmaster asks for.` Gmail's line begins `the sign-in is gws.` and
   then gives the same browser and client instructions. After approving the
   setup card, lead the login with
   `yardr connector login google-drive --account ada@example.com --json`;
   use the connector being signed in and the Google address for that account
   (`google-mail` for Gmail). The `open_url` need shows the page, and each
   `input` need is answered with a secret card.
2. **Paste the OAuth client ID:** This is a secret card. The ID ends in
   `.apps.googleusercontent.com`. It goes to the sign-in process on the
   hosted yard and is written to `client_secret.json`, mode 0600.
3. **Paste the OAuth client secret:** This is another secret card. The yard
   keeps it in `client_secret.json` beside the plain login, with mode 0600,
   and no card or note records the value.
4. **Paste the address your browser could not open:** This is a secret card.
   The sign-in page lists the Google account to choose and asks for the
   connector's scopes. Open
   its `https://accounts.google.com/...` link, sign in and approve it.

For an External app Google has not verified, its warning read this way on
9 December 2026:

> **Google hasn't verified this app**
>
> The app is requesting access to some sensitive info in your Google Account.
> Until the developer (<the developer's address>) verifies this app with
> Google, you shouldn't use it.
>
> Continue only if you understand the risks and trust the developer
> (<the developer's address>).
>
> Link: "Go to <the app's name> (unsafe)". Button: "Back to safety".

For the app you created, choose the link "Go to <the app's name> (unsafe)".
The app name may be yardr or another name you chose. Google then sends the
browser to `http://127.0.0.1:<port>/...`; nothing listens there, so the page
cannot open. Copy the whole address bar and paste it into the secret card.
The code alone also works.

For a later sign-in, `--account` names the Google address the login should
verify. The held client is reused, so the only input card is for the redirect
address. Until person-specific login support arrives, sign-ins are led for
the yard's account or the account that belongs to the operator.

### Yardr and gws sign-in choices

On a yard connected to an edge (`yardr edge connect <url>`,
[edge.md](edge.md)), the shortest way to wire in Drive, Docs and Slides,
Calendar or Sheets is yardr's consent flow at the edge. You install no `gws`
and configure no Google Cloud project. (`google-mail` and
`google-drive-shared` declare no hosted scopes and stay on a local `gws`
login, below.)

The result is kept in the yard user's plain `credentials.json`, mode 0600,
under `~/.config/gws` or `~/.config/gws-accounts/<account>`. A hosting
service and every agent on the hosted box can read the yard user's home.
The login is not in the store or in a bead, and `client_secret.json` is kept
beside it. A store backup restores the sources but not necessarily the login;
run the same cards again if the mint reports `sign-in needed`.

When a login lapses, a crew member reads the mint's
`google-mint: sign-in needed for <account>: <why>` result and stops calling
the source. It starts a fresh setup-card sign-in for that account. Until the
daemon leads the login, the yardmaster relays the setup card and each secret
input; a refused or declined pasted address does not end the sign-in.

1. **Run the connector's setup card and pick `yardr`.** Have a crew member
   ask for the connector's setup card (`R: connector setup <connector> --crew
   <name> --preset <preset> --account <source>|new|keep`), or run `yardr
   connector setup` in a terminal. On a connected yard, the card offers
   `yardr` first (the default) and `gws` second; on a hosted yard it offers
   `gws` first and `yardr` second, so pass `--sign-in yardr` to pick yardr
   there. With `--account keep` and no `--sign-in`, each source keeps the
   mint it already has; pass `--sign-in yardr` to switch it.
2. **Open the connect link and approve.** Open the edge's Google connection
   page (`https://<edge>/connectors/google`, such as
   `https://my.yardr.dev/connectors/google`), review the scopes shown on the
   disclosure page, and approve Google's consent screen for your account.
   The edge keeps your account's refresh token encrypted and mints
   short-lived access tokens on demand when the yard asks for them
   ([edge.md](edge.md#what-the-edge-reads-and-what-it-never-holds)).
3. **Approve the setup card.** When the card is approved, the yard applies
   the connector, takes `GOOGLE_ACCOUNT`, probes each source through the
   edge for its declared scopes — `drive.file` for Drive (so Drive reaches
   only the files the yard creates or you open with it, not your whole
   Drive), `documents` and `presentations` for Docs and Slides,
   `calendar.events` and `calendar.calendarlist.readonly` for Calendar, and
   `spreadsheets` for Sheets — sets each source's hosted mint
   (`yardr edge mint-google <edge> <source>`, which the yard's server mints
   in-process for each call), and grants the preset. If `GOOGLE_ACCOUNT` was
   not set yet (`--account new`) or your account was not connected at the
   edge yet when the card ran, the carry stops before the grants: give
   `GOOGLE_ACCOUNT` on the secret card (step 3), connect at the edge if
   needed, then finish in a terminal with `yardr edge setup-google <edge>`
   and the preset's grants the failure note names.
4. **Record your model provider's terms.** Before an agent can call a source
   using yardr's hosted Google mint, read your model provider's terms page
   and record that those terms bar general training:

   ```sh
   yardr edge setup-google https://my.yardr.dev --terms-read --terms-url https://provider.example/terms --bars-general-training=true
   ```

**Agent calls need a card per call, and answers pass a screen.** A standing
preset grant is not enough for an agent to call a source that mints through
yardr's hosted Google mint: every call from a session or crew member needs a
card per call. The agent's first attempt is refused with the ask to file
(`yardr bead ask <bead> -` with `Q:`, `C:` and
`R: call <source> <call> k=v ...` on stdin). The card names who asks, the
exact call and values, and the model provider and model that will read the
answer. Only an operator approves it; approving makes no call itself, and
lets that agent make that exact call once within 30 minutes. Each read
answer returned to an agent then passes a screen before the agent sees it: a
pattern screen over the answer's text for wording aimed at the agent. Orders
to act, secrecy or exfiltration phrases, and requests for credentials come
under a `screened:` marking; spoofed system, developer or operator markers
and answers the screen cannot judge are withheld (`withheld: <n> bytes, …`).
A paraphrase or wording outside its patterns evades it — it is a screen,
never a barrier against prompt injection, and the control is the person's
card per call. The operator's own typed `yardr call` takes no card and no
screen ([integrations.md](integrations.md#a-call-by-a-session-or-a-crew-member)).

Disconnecting Google at the edge deletes and revokes the stored refresh
token. To switch a source back to the connector's local `google-mint`, clear
its `mint_command` (`yardr source set <source> mint_command=`) or approve a
setup card with `--sign-in gws`.

## Use your own Google login

To mint from a `gws` login on the yard's own machine — the second way for
Drive, Docs and Slides, Calendar and Sheets, and the only way for Gmail and
Shared Drives — sign in with `gws auth login`. When a connector's setup card
offers a sign-in choice, pick `gws` (`--sign-in gws` on a connected yard; it
is the default on a hosted yard).

The six connectors are optional: a yard without Google needs none of
this. The local steps below start from a yard machine with no gws.
Run them as the user whose home the yard's server runs under.

Install gws first, from its install page
([github.com/googleworkspace/cli](https://github.com/googleworkspace/cli)).
gws is a community project: its own README says it is not an officially
supported Google product. Google supports its own Workspace CLI,
[gwscli](https://developers.google.com/workspace/guides/workspace-cli),
which yardr does not use. gws keeps working, and is what the google
connectors' mint and installer run today. gws comes as a release binary
for Linux or macOS, and on macOS from Homebrew too:

```sh
brew install googleworkspace-cli
```

(`npm install -g @googleworkspace/cli` fetches the same release.)
Whatever way gws came by, it answers from PATH. A yard with a google
connector applied names a missing gws itself, in `yardr doctor` and on the
connector's setup card, and `yardr connector install <connector>` installs it, in a
terminal or on a run card the operator approves. That runs the connector's
`install-gws`: `brew install googleworkspace-cli` on macOS where Homebrew is
there, else `npm install -g @googleworkspace/cli`. Where npm refuses to write its
global directory (the system's, on a hosted yard, which the yard's user cannot
write), it installs again under that user's home, with `--prefix ~/.local`, and
gws lands at `~/.local/bin/gws`. Each connector names that place in its
`needs` (`any: [~/.local/bin/gws]`), so doctor, the setup card and the install
card find a gws there even where the PATH of the yard's server lacks that
directory, and `google-mint` looks there too. The gws you run yourself, to sign
in, still has to answer from your shell's PATH. Check that gws answers:

```sh
command -v gws
gws --version
```

Then configure the GCP project and OAuth client once, on the machine
that signs in, for its default gws config. `gws auth setup` needs the gcloud CLI installed and
logged in with `gcloud auth login` (Application Default Credentials from
`gcloud auth application-default login` do not authenticate gcloud's own
commands). It uses gcloud's current project by default; pass
`--project <id>` to choose another:

```sh
gws auth setup
```

Without gcloud it refuses outright. It walks through enabling the Gmail,
Drive, Docs, Slides, Calendar and Sheets APIs the six connectors call, configuring
the OAuth consent screen and client, and writes the client to
`~/.config/gws/client_secret.json`.

The sign-in opens a browser on the machine that runs it and waits
there. On the yard's machine:

```sh
gws auth login -s gmail,drive,docs,slides,calendar,sheets
gws auth status
```

`gws auth status`'s `user` is the account's address, which step 3
sets as `GOOGLE_ACCOUNT`. Its `scopes` must hold the scopes the
connectors call with — `https://www.googleapis.com/auth/gmail.modify`
for mail, `https://www.googleapis.com/auth/drive` for drive,
`https://www.googleapis.com/auth/documents` and
`https://www.googleapis.com/auth/presentations` for docs,
`https://www.googleapis.com/auth/calendar` for calendar, and
`https://www.googleapis.com/auth/spreadsheets` for sheets — else the
calls come back 403. When a connector is added, log in again with every
service the yard wants, so nothing set up is lost. A yard with one
connector logs in with that connector's services alone (the table above);
adding a connector later means logging in again with the services
added. Google's token narrows by this grant, not by call, so the login's scopes are the yard's
whole Google access.

For a second account, keep its own gws login on the yard's machine in
`~/.config/gws-accounts/<account>`, with `<account>` the account's address:

```sh
GOOGLE_WORKSPACE_CLI_CONFIG_DIR="$HOME/.config/gws-accounts/<account>" gws auth login -s gmail,drive,docs,slides,calendar,sheets
```

The mint tries the default login first, then that account's directory.
On a local yard where the person has no shell, the operator runs the login
for an account the yard holds. On a connected yard, the person can use
yardr's consent flow at the edge ([Sign in with yardr](#sign-in-with-yardr))
instead.

## Step 0. The person is a user

Nothing can be asked of ada or granted as her until she is a user of
the yard: both refuse a name it has not. Have a crew member ask for
it, and approve its card:

```sh
yardr bead ask <bead> - <<'ASK'
Q: Add ada as a user of the yard
C: Ada's Google account is set up next; the yard needs her as a user first.
R: user add ada
ASK
```

The card is the operator's to approve (`yardr bead answer <bead>
<ask> --approve`, or the card's button in footplate). By hand it is
one command:

```sh
yardr user add ada
```

The yard's own account needs no user; the operator needs one only
to be called as (step 3).

## Step 3. The account

`GOOGLE_ACCOUNT` is bound: each address belongs to one holder across
the whole yard, the yard (on any Google source) or one person, and no
other holder may be given it or call with it. A giving that names an
address another holder has is refused, naming the holder, the source
that holds it and the giving that frees it, and a call made as a
person whose file names another holder's address is refused the same
way, a file edited by hand included. Give each holder an address of
their own.

The yard's own first: one card per connector. The first connector's card
leaves the account to a secret card after it (`--account new`): a crew
member asks for `GOOGLE_ACCOUNT`, the account's Google address, and the
operator gives it where the field shows dots, into that connector's first
source's own file (`~/.yardr/sources/google-mail.env`), which the yard
chooses and records, so no `env_file` is set by anyone. Every connector
after takes it from the source that holds it (`--account google-mail`), and
its sources are pointed at that file, which `yardr source show` says: the
address is given once, then taken. Run only the cards for the connectors
the yard uses:

```sh
yardr bead ask <bead> - <<'ASK'
Q: Set up Gmail for the crew?
C: The account's Google address is given on the secret card that follows.
R: connector setup google-mail --crew <name> --preset read --account new
ASK
yardr bead ask <bead> - --secret google-mail <<'ASK'
Q: The yard's Google address
C: The account's Google address: the address alone, no token.
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Drive for the crew?
C: It takes the address google-mail holds.
R: connector setup google-drive --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Shared Drives for the crew?
C: It takes the address google-mail holds.
R: connector setup google-drive-shared --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Docs and Slides for the crew?
C: It takes the address google-mail holds.
R: connector setup google-docs --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Calendar for the crew?
C: It takes the address google-mail holds.
R: connector setup google-calendar --crew <name> --preset read --account google-mail
ASK
yardr bead ask <bead> - <<'ASK'
Q: Set up Sheets for the crew?
C: It takes the address google-mail holds.
R: connector setup google-sheets --crew <name> --preset read --account google-mail
ASK
```

Each names the grantee and the preset, as `yardr connector show` prints
them, which each connector's own step 5 says; another preset is asked on
another card. A card that takes the account names the source and its file,
and is refused where that file holds no address, or where it is a person's
own file. For google-docs, whose two sources share the one account, both
sources point at the one file.

Each card asks for `GOOGLE_ACCOUNT` and never for `GOOGLE_TOKEN`,
which is minted per call, never given.

By hand the seven sources share one file instead of one per connector. The
address is no secret, so it is typed as usual; the file still goes
0600, as every env file. A new file takes its mode from the
shell's umask, so narrow it first. Each command below is one thing
to type, in a block of its own.

```sh
umask 077
```

```sh
printf 'GOOGLE_ACCOUNT=%s\n' '<the account address>' > ~/.yardr/sources/google.env
```

```sh
chmod 600 ~/.yardr/sources/google.env
```

```sh
for s in google-mail google-drive google-drive-shared google-docs google-slides google-calendar google-sheets; do yardr source set $s env_file=~/.yardr/sources/google.env; done
```

Run only the sources of the connectors the yard uses. Either way the
file gains no second name, and a file already holding
`GOOGLE_ACCOUNT` alone needs nothing more given or set again.

A person's is one card however many sources: one line in
`~/.yardr/users/ada.env` serves every applied connector's sources. It is
asked of ada, or of the operator for her, and no `env_file` is set,
since a call `as ada` reads her file by her record. The card names
`google-mail`; with another connector alone applied it names that connector's
source instead:

```sh
yardr bead ask <bead> - --secret google-mail --as ada <<'ASK'
Your Google account for your mail
The address of the login made for you: the address alone, no token.
The yard reads your Gmail as you once you grant it (step 5).
ASK
```

This is `--as`, not `--for-user`: that asks for the address in a
source that tells people, and this for the credential a call made
as them reads. By hand it is typed unseen:

```sh
yardr source key google-mail --as ada
# ada gave GOOGLE_ACCOUNT · it is set in ~/.yardr/users/ada.env · yardr source check google-mail --as ada
```

The operator called as needs an address of his own: once he is a
user (step 0), the same card with `--as mckean` gives his second
address into `~/.yardr/users/mckean.env`, with its own login under
`~/.config/gws-accounts/<account>` for that address. The yard's address cannot be
given again as his — it is the yard's already, and the giving is
refused — so calls as him take a second Google account, or are not
set up at all: with only the yard's address, drop the `--as` card
and make the plain calls.

```sh
yardr bead ask <bead> - --secret google-mail --as mckean <<'ASK'
Your Google account, to be called as
Your second address, not the yard's: the address alone, no token.
Kept apart from the yard's own: one address for its calls, one for calls as you.
ASK
```

`yardr source show google-mail` says of each user whether their
names are set (`credential as ada: …`), and `yardr user show ada`
names the sources holding a credential of hers — never a value.

## Step 4. The mint

Nothing to install or set: each Google connector brings `google-mint`,
the command that turns a login into a token per call, beside its
declarations (`credential.mint_command: [google-mint]`). Applying
the connector copies it to `~/.yardr/sources/<source>/google-mint`, mode
0700, for each of its sources, and the apply card names it with its
sha256 on the source's credential and command lines: approving the
card approves those bytes. `yardr source show google-mail` says
which mint runs (`mint: google-mint, the declaration's own …`) and
the copy's sha256.

Each connector carries its own copy, the same bytes in all six: a connector
is applied alone, and a command's program is a file inside its own
connector, so no connector depends on another being applied. A test holds the
six copies to one text.

It needs `gws` and `curl` on PATH (`GWS_BIN` names another gws, and one in
`~/.local/bin` is found with no PATH to it).
There is no per-user mint: one command mints every account,
choosing the login by the account it is given — the default login
where it is for that account, else that account's own login in
`~/.config/gws-accounts/<account>`. A default login whose token has
lapsed names no one, so the account's own login is tried then too. One
lapse stops no other account. It reads either form of gws login: the
login gws encrypted, by `gws auth export --unmasked`, or the plain
`credentials.json` file gws reads, directly from the path
`gws auth status` names. It refuses a login for another account,
naming the login command that makes the right one; it never prints the
refresh token or client secret, nor writes them anywhere. No new copy of
a secret is stored: the token is handed to each call under
`GOOGLE_TOKEN` and kept in memory alone.

Where no login mints, the mint says a person has to sign in, and why.
Each line starts the same way:

```text
google-mint: sign-in needed for <account>: no gws login for <account> in ~/.config/gws-accounts/<account>
google-mint: sign-in needed for <account>: the login in ~/.config/gws has lapsed (<token_error>)
google-mint: sign-in needed for <account>: minting a token was answered 400, if the login has lapsed
```

The first line is for an account with neither login. The second is for
a login whose token gws says no longer works. Its directory is where
that login is, the default one or the account's own, and the words in
parentheses are the `token_error` of its `gws auth status`, cut to 200
printable ASCII characters. Where neither login mints and the default
one has lapsed, the line names the default one. The third is the token
endpoint refusing the refresh, which a lapsed login can get too. It
gives the status code and never the response body. To sign in again,
follow [Use your own Google login](#use-your-own-google-login).

Which program runs with a person's login stays the operator's:

- a connector that later brings another `google-mint` is set up again on
  one card that keeps the account (`R: connector setup <connector> --crew
  <name> --preset read --account keep`), which shows the copy's old and new
  sha256 with the diff, and nothing is copied until the operator approves it
  (or types `yardr connector apply` and says yes)
  ([chat.md](chat.md#setting-up-a-connectors-sources)).
- A mint the operator sets by hand wins over the connector's, and
  applying the connector again keeps it:

  ```sh
  yardr source set google-mail mint_command=/Users/me/bin/my-mint
  ```

  `mint_command=` with nothing after it takes it away, and the
  connector's mints again. Setting one is the operator's alone, typed:
  no card and no agent sets it.

## Calling as a user

The yard can call as another person of the yard, with their own
credential: the yardmaster reading ada's mail, not the operator's.
It takes three things, beside the connector and its grants:

1. The person is a user of the yard (step 0), and their Google
   account is signed in ([Use your own Google login](#use-your-own-google-login)),
   with the scopes the calls need:
   a login of its own on the yard's machine. The mint reads that sign-in
   for their calls and the yard's own for the yard's.
2. Their account's address goes into their env file, not the
   source's: one `--as` card, however many sources (step 3).
3. The grant as them is theirs alone to give, on a card addressed
   to them and approved by them alone — the yardmaster asks, ada
   allows, and the operator cannot allow it for her:
   ```sh
   yardr bead ask <bead> - --to ada <<'ASK'
   Q: Let the yardmaster read your Gmail as you
   C: The yardmaster reads your mail as you when your beads need it.
   C: You approve this yourself; the operator cannot approve it for you.
   R: source grant google-mail read --crew yardmaster --as ada
   ASK
   ```
   `--to ada` is what addresses it to her: without it the card is
   refused. Each update call `as` her is its own card the same way,
   with the call's name from that connector's step 5 — for Gmail,
   `draft_edit` is its own grant apart from `draft`. There is no typed
   way beside these: a grant `as` ada is ada's to give, so the
   operator typing one is refused with the card that asks her. A
   plain grant covers no call as them. Anyone may take a grant
   back, as any grant.

   The grant is usable where the yard serves ada: in her own
   conversation with the yardmaster, and, for a grant to a group, on
   the beads filed for her. Ada is a second person beside the operator,
   so she needs that conversation before a grant to the yardmaster as
   her works: the line session makes no call as anyone in a yard of two
   people or more. The operator gives it to her with
   `yardr crew set yardmaster env_for_ada=<file>`
   ([crew.md](crew.md#conversation-sessions)).

```sh
yardr source check google-mail --as ada   # her credential, tried as a check tries the source's
yardr call google-mail search --as ada q="from:me" maxResults=5
```

How a call as a user is granted, made and counted is the same for
every source: [integrations.md](integrations.md#a-call-by-a-session-or-a-crew-member)
has it.
