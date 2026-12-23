# A form on a page, sent by the person who reads it

Design yardr-pyj7, proposed 2026-12-23. A proposal as it was decided on, not a
description of what the code does today; the decision is on the bead.

Read at yardr 553c18e52, yardr-hosted 4fda1dd, footplate fbb6051,
footplate-android a86f8230 and footplate-ios 3352c12.

Words used below. A **page** is a kept page: a bead of type `kept-page` whose
notes with files are its versions (`yardr page publish`). A **view** is what
shows it to a person: the web view, footplate on the desktop, or a phone app.
The **cage** is the set of limits a view opens a page under. The **reader** is
the signed-in user of the yard who has the page open. A **submit** is what a
browser does when a form's button is pressed.

## 1. The question

mckean, 17 Dec 2026: "what about the idea of being able to have a form that can
land on a line? like having the logic of pages allowing to become a source for a
bead (like with webhooks) or also become outputs of a line (agents
creating/updating pages)". And after a first proposal of a page kind `form`: "do
we need the separate kind? or is it just possible to have a form on a page?" The
bead asks where a form ends and an ask begins, who the originator of a bead made
by a form is and whose subscription builds it, which view comes first and what
the others show meanwhile, what it costs in core lines, and how a page is kept
from passing off a form of its own as the view's. Prompt injection is not a
question here. mckean decided that it belongs to the operator and the use case,
since a line can begin with a stage that people work.

The second half of the first quote, pages as outputs of a line, exists already:
an agent publishes a page and its later versions with `yardr page publish` and
`--id`. Nothing is proposed for it.

An older design bead in backlog, yardr-212y, asks the same question about forms.
This document answers it too, except for its point on scripts from a CDN.

## 2. What exists today

**What a reader can send.** `POST /pages/<id>` takes a comment (`handlePagePost`,
`internal/web/keptpages.go`). It checks that the request comes from the view's
own page and that the user may read the page, then writes a note under the
user's name with `AddNote` or `CommentPage`. The store then writes a pointer note
on the bead that published the page and prompts that bead's session if it has one
(`pageCommentPointer`, `internal/store/keptpage.go`).

**How a person files work from a client.** `FileBead`
(`internal/store/ownwork.go`) files a task for the caller alone, in a project they
name, at the first stage of that depot's flow. Every paired device may call it
(`rpc.Calls`), and the MCP tool `ask_for_something` is built on it. It is a thin
wrapper over `CreateBead`, which also takes a type and metadata and is on
`store.API`, which the web view holds whole.

**How a delivery makes a bead.** The receiver (`internal/hooks/receiver.go`)
verifies a webhook and stores it with `RecordHook`. The daemon then puts the event
to the hook's `makes` lines, such as `event=issues action=opened -> issue:triage`,
and creates a bead for the first line that matches (`internal/dispatch/makes.go`).
Five facts about that path matter here:

- `RecordHook` is deliberately not on `store.API`. Its comment says why: "so no
  client can forge one".
- Every hook needs a secret file (`putHook`, `internal/store/hooks.go`).
- `make` ignores an event that belongs to no outside thread, unless its source is
  `token`.
- A bead made from such a `token` event is always the operator's, because the
  sender's name is the sender's own claim (`madeStandaloneBead`).
- The `token` adapter cuts every field to 500 characters and collapses its line
  breaks (`truncate`, `internal/hooks/hooks.go`).

**The cage.** The web view opens a page under `pagePolicy`
(`internal/web/beads.go`): scripts off, no network, `form-action 'none'`, and a
`sandbox` without `allow-forms`. Under Run, and in footplate, the page's scripts
do run, under `scriptedPolicy`, which forbids forms in the same two ways.
Footplate cancels every link and offers the address on a line of its own, which
takes no press for the first second (`Navigation::Ask` and `ASK_HOLD`,
`src/webview.rs`). The phones do the same with a dialog.

**What an engine does with a submit.** The bead left this unchecked. It was
measured on 23 Dec 2026 with throwaway probes: WebKit through a `WKWebView` on
macOS 26.5, and Chrome 159. The WebKit submits were made by a script. In Chrome
both a script's submit and a real click on a page with scripts off were tried.

| the page's policy | WebKit | Chrome |
|---|---|---|
| today's cage | nothing sent, and the app's navigation delegate is not asked | nothing sent |
| `allow-forms`, `form-action 'none'` | the same | nothing sent |
| no `allow-forms`, `form-action` names the target | the same | nothing sent |
| both, form uses GET | the delegate gets the whole address with every field; the request carries a `SameSite=Lax` cookie and no `Strict` one | the same request, with the same cookies |
| both, form uses POST | the delegate gets the body too; the request has `Origin: null` and neither cookie | the same request |
| both, form aimed at an address not named | the delegate is not asked | nothing sent |

So a view **cannot catch a submit while the cage stays exactly as it is**. The
engine drops the submit before anyone is told. A form needs two words changed in
the policy: `allow-forms`, and a `form-action` that names one place.

Three more results shape the web view's part:

- A form with no `action` submits to the address of its own document.
  `form-action 'self'` lets that through in both engines. A page therefore needs
  no knowledge of where it is served.
- A caged page counts as another site, so a cookie marked `SameSite=Strict`, as the
  web view's own is (`internal/web/viewtoken.go`), is not sent with its submit. It is
  sent again when the view answers with a small page of its own that moves the
  browser on: by `<meta http-equiv="refresh">` after a GET, or by a form of its own that
  a script of the view submits, after a GET or a POST. Each was measured in both engines,
  and the browser's Back button then leads to the page with the form.
- After a GET, Chrome's history file on disk holds the address with every field in it.
  After a POST it holds the address alone.

**What stands in front of the view.** In JWT mode the view sits behind a gateway that
signs people in, and refuses any request without the gateway's token (`verifyJWT`,
`internal/web/server.go`). This is the mode in which several people use one view, each
as themselves. Whether a submit gets through there depends on the gateway's cookie:

- The hosted edge uses Ory Kratos, whose session cookie is `Lax` unless told otherwise,
  and `router/kratos/kratos.yml` does not tell it (`docs/psl.md` in yardr-hosted). A
  caged GET therefore arrives signed in. A caged POST arrives with no session and is
  answered 401, and what was typed is lost. A GET with no session is sent to sign in and
  back to the same address with its query (`bounceToSignIn`,
  `router/internal/router/router.go`).
- Cloudflare Access documents `None` as the default for its cookie, which lets both
  through, and lets an administrator choose `Lax` or `Strict`.

**What the apps' engines report**, by their documentation and not measured. Android's
`shouldOverrideUrlLoading` "is not called for POST requests". WebView2's
`NavigationStarting` gives the address and the headers of a navigation and no body.

WebView2, Android's WebView, WPE (footplate on Linux), Safari itself and Firefox were
not probed. The WebKit results are from a `WKWebView`.

## 3. The proposal

### 3.1. A plain form, and no page kind

A page holds an ordinary HTML form. Nothing declares it, and yardr does not parse
the page. The author writes:

```html
<form>
  <input type="hidden" name="yardr:files" value="request@webapp">
  <label>What do you need? <input name="title" required></label>
  <label>Team <select name="team"><option>blue</option><option>green</option></select></label>
  <label>Why <textarea name="why"></textarea></label>
  <button>Send</button>
</form>
```

Against a page kind `form`, whose fields each view would draw natively:

| | a plain form | a page kind |
|---|---|---|
| the cage | two words change, on one route | unchanged |
| each view must build | one confirm screen, the same for every form | a form renderer with every field type, plus sending |
| the author | writes HTML, styled as the page is | learns a declaration, and the form stands apart from the page |
| store lines | none | a field on `BlobRef` and its reader, as page kinds and anchors took |
| scripts on | a script can fill in and submit, and the confirm screen stops it | a script never touches the values |

The kind is stronger on the last row and dearer on the others. The confirm screen
answers that row, so I propose the plain form.

### 3.2. In the web view, step by step

1. On `/pages/<id>`, **Open** for the current version's primary page leads to a new
   route, `GET /pages/<id>/v/<n>`. It serves the same bytes as today under a new
   `formPolicy`, which is `pagePolicy` with `allow-forms` and
   `form-action 'self'`. Scripts stay off. The route is held to the page's
   reading rule. `/blobs/...`, Run and the page's own address at the edge keep
   today's policies.

   A version can hold several HTML files. The **primary page** is the first of them,
   which is already the one the page's own address serves (`keptPageFile`,
   `PageViewer.AtAddress`). Only that file can send a form. Every other HTML file, and
   every file in the list of older versions, opens at `/blobs/...` as today, and a form
   in it does nothing. The address names a version so that a page left open still sends
   what its reader saw. If a newer version exists by then, the confirm screen says so.
2. The reader fills in the page's own form and presses its button. The browser
   asks for `/pages/<id>/v/<n>?title=...&team=...`. The view answers any such
   request with a query by a page of its own that moves the browser on to
   `/pages/<id>/v/<n>/send?...`. This step does nothing but bring the view's own
   cookie back. Outside JWT mode the request comes without it, so the view does not yet
   know the reader. It therefore answers alike for every id, whether or not such a page
   exists, and the reading rule is applied at the next address. In JWT mode the gateway
   has already said who the reader is, and the step is the same.
3. `/send` is the **confirm screen**, a page of the view:

   ```text
   Send this form?
   The page "Request a box" (webapp-7k2p, version 3) wants to send this as ada.

     title   A staging box for the demo
     team    blue
     why     The old one is gone.
             It is needed by Friday.

   It files a request in webapp, as your work. It starts in triage.

   [Send]  [Back to the page]
   ```

4. **Send** posts to the view with the same origin and CSRF checks as every other
   form of the view. The view files the bead and shows its id with a link. If the
   yard refuses, its words are shown and nothing is sent.

The confirm screen lists every field that arrived, hidden ones included, under
the names the page gave them, as escaped text. Opening it changes nothing, so a
link or a page that leads there unasked gains nothing without the press. The view
already forbids being framed (`frame-ancestors 'none'`).

A submission is at most 8 KiB of encoded query and 50 fields. Past either, the
confirm screen says so and offers no Send.

**The form uses GET, and that has a cost**: the answers stand in the browser's history,
and in the access log of a proxy in front of the view if it writes addresses. A form
is then not the place for a password or for anything private, and the docs say so.
POST would avoid this and can be made to work, without parking anything in the yard:

| | GET | POST |
|---|---|---|
| in the browser's history and a proxy's log | every field, under two addresses | the address alone |
| how the answers reach the confirm screen | the query is carried on | the view answers with a page that holds them as escaped hidden fields, which posts them on with the reader's cookie |
| a view with `--as` | works | works, once `admit` lets two addresses take a POST without the CSRF value, the first of them without the cookie too; neither writes |
| the hosted edge | works | 401, and the answers are lost |
| another gateway | works if its cookie is `None` or `Lax` | works only if its cookie is `None` |
| Android, later | the app is told of the submit | the app is not told |
| WebView2, later | the address holds every field | another event must be found to read the body |

I propose GET because POST fails at the hosted edge, where the people a page is shared
with would open it, and because one page must work in every view. POST stays possible
beside it: the route could later take both, and a page already published would not
change. Open question 4 puts the choice to the operator.

### 3.3. Where a submission goes

There are two destinations, and the page picks one with the reserved field
`yardr:files`:

- **Left out: a comment on the page.** The fields are written as text through
  `AddNote`, exactly as the comment box does. The publishing bead gets its pointer
  note, and its session is prompted if it has one. This is a form as a structured
  answer to the agent that made the page.
- **`<type>@<depot>`: a new bead.** The view calls `CreateBead` with that type and
  depot, `For` the reader, no stage, and the default priority. The bead starts at
  the first stage of its flow, which is how a line is reached. Its title is the
  field `title`, or the page's title if there is none. Its body names the page,
  the version and the sender, then lists the fields. Each field also rides as
  metadata `form.<name>`, as a token delivery's fields ride as `hook.<name>`, so
  that a stage's script can read them.

**A name sent more than once.** HTML allows this, as when several checkboxes share a
name. Each value counts as one of the 50 fields.

- The confirm screen, the comment and the bead's body give every value a line of its
  own under its name, in the order the browser sent them.
- The metadata `form.<name>` is always one string, with the values joined by line
  breaks. It is never a list, so that a script does not meet a string when one box is
  ticked and a list when two are. A script that must tell a line break inside a value
  from one between two values reads the body.
- `yardr:files` and `title` may each be sent once. A form that sends either twice gets
  a confirm screen that says so and offers no Send.

A box left unticked is not sent at all, so it appears nowhere.

No stage can be named, so a form never skips a flow's first stage. Any other
field name beginning with `yardr:` is refused, which keeps the prefix free.

This departs from the bead's second point, that a submission be a delivery put to
hook rules. A delivery is how the yard hears from someone who is not in the room:
it needs a secret to show who sent it, and a rule to say what the text may do. A
signed-in reader pressing Send is a user filing work, which they may already do
from a phone or over MCP. Going through hooks would mean opening `RecordHook` to
clients, a hook with no secret, a third case in `make`, and a wait for the daemon
before the reader learns the bead's id. The hook path fits the later public form,
whose sender is a stranger. Open question 1 puts this choice to the operator.

### 3.4. Who the bead belongs to and whose subscription builds it

The originator is the reader who pressed Send, as for anything they file. The
author of the page is named in the body and has no part in it.

The routes decide the rest, with no new rule (`docs/groups.md`, "Which beads a route
takes"). What a route takes when it names no originator depends on its first group:

- **The group starts no agents** (people, a script, another yard). `route add` makes the
  route `--originator any`, so it takes every reader's bead and spends no local
  subscription. A flow whose first stage is worked by people takes in everyone's
  submissions this way, with nothing to set.
- **The group starts agents.** The route takes the operator's beads alone. A member's
  bead is built on the member's own login where a route for them leads to one, and on
  the operator's where the operator has opened a route to that member or to `any`. With
  no such route the bead waits at that stage as unrouted.

So sharing a page with a form in it does not by itself let its readers spend the
operator's subscription. When the operator presses Send, it is the operator's work and
spends theirs, which is one reason the confirm screen names the type, the depot and the
first stage.

### 3.5. Where an ask ends and a form begins

**If a bead cannot go on without the answer, it is an ask.** An ask names one
person, waits in their queue, is answered once, and moves a bead. A form waits for
nobody. Anyone who may read the page can send it, any number of times or never. It
appears in no queue, has no state of answered or declined, and never moves an
existing bead. No `Q:` line, option or answer record is shared between the two. An
agent that wants a decision from a named person uses `yardr bead ask`, even where
it has published a page to explain the choice.

### 3.6. A page that pretends

There is only one form on the page, and it is the page's. The view draws nothing
beside it, so there is no real form to imitate there. What a page can imitate is
the confirm screen, or a message that something was sent. Neither sends anything:
a bead or a comment exists only after a press on the view's own page. A reader can
be fooled into thinking they sent a form, and the filed bead's id and link are how
they know that they did.

A page can also give a field a misleading name, or put words in a hidden field.
The confirm screen shows both. The bead's body says that the fields came from a
form on that page, so nobody downstream takes the page's words for the reader's.

### 3.7. The other views until then

The web view is first and is enough to use the feature. In footplate, on the
phones, under Run, and at the page's own address at the edge, the page looks the
same and its button does nothing. That is today's behaviour. The docs tell authors
to put a line under the button: "To send this, open the page in the yard's web
view."

An app joins later by making the same two changes to its policy, reading the
submit in the navigation hook it already has, and showing the confirm screen
outside the page's area, as it does for a link. In the views that run scripts, a
script can submit with no press at all, so that confirm keeps the one-second hold.
No app adds a bridge that the page can call. The submit is a cancelled
navigation, which is what the cage proof already watches (footplate-d9jf,
footplate-v3yq).

### 3.8. What it costs

| package | lines, estimated | ceiling |
|---|---|---|
| `internal/store` | 0 | full: 107,895 of 107,895 |
| `internal/rpc` | 0 | 3 lines of room |
| `internal/hooks`, `internal/dispatch` | 0 | not touched |
| `internal/web` | about 240 in a new file, a few in `server.go` (946 of 1,000) | no package ceiling |

Nothing needs a pack. A line that wants a form publishes a page with one, and its
flow for the named type does the rest. A form template could later sit in
`packs/pageframe` beside the three frames.

## 4. Left out

- **Payments, file uploads, multi-page forms and conditional fields**, by the bead.
- **A public form.** It needs a public page first (yardr-7hqe, in backlog). Its
  sender is a stranger, so it should arrive as a hook delivery marked `outsider`,
  with a rate limit at the edge, and the 500-character cut on fields would have to
  go. Nothing here stands in its way.
- **Forms at the page's own address at the edge.** The owner's requests arrive
  there with no identity (`KeptPageHandler`), so there is no user to send as.
- **A form that moves an existing bead.** That is an ask.
- **Forms in the other HTML files of a version.** Sending from them needs a file's place
  in the address and on the confirm screen. An author who wants a form puts it in the
  first file.
- **Checking fields in the yard.** `required` and the like are the browser's. The
  first stage of the flow judges the content, as for any filed bead.
- **A table of answers.** Comments and beads can be listed today. A summary can be
  the page's next version.
- **A guard against sending twice.** Two presses of Send on two loads of the
  confirm screen file two beads, as two comments are two comments.

## 5. Open questions

All six are the operator's.

1. **Is a member's submission filed directly, or put to hook rules?**
   (a) Directly, as section 3.3 has it: no store lines, and the reader sees the
   bead's id at once. The page says what is filed, and the reader confirms it.
   (b) As a delivery of a new source `page`, with lines such as
   `page=<id> -> request:triage@webapp`. The operator then holds the table of what
   pages may make and can filter on answers. It costs a new store call, a hook
   without a secret, and a change to `make`: by my estimate 120 to 180 lines in
   `internal/store` and 60 in `internal/dispatch`.
   I would take (a).
2. **May the page's own bytes name the type and depot?**
   (a) Yes, in `yardr:files`, shown on the confirm screen. No store lines. The
   agent that writes the page decides, and it could already create such a bead
   itself, though under its own bead's originator and not the reader's.
   (b) No, it is set with `yardr page publish --form-files request@webapp` and kept
   on the page. A later version cannot then change it unnoticed. About 25 lines in
   `internal/store`, and more in the command. The same agent usually runs that
   command, so it guards little.
   I would take (a).
3. **May the web view loosen the page policy on one route?** This is a security
   rule, so it is asked even though the proposal rests on it.
   (a) Yes, on `/pages/<id>/v/<n>` alone, with scripts off. The page gains one
   ability: on a press, it can open an address of the view, which a link in it can
   do today. (b) No. The view then has to read the form out of the page's bytes and
   draw its own, which is the page kind's cost under another name.
   I would take (a).
4. **Is it acceptable that answers stand in the browser's history and perhaps a
   proxy's log?** The table in section 3.2 compares the two methods.
   (a) Yes: GET, with the warning in the docs. Nothing measured or read so far rules it
   out in any view.
   (b) No: POST alone. The answers stay out of both places. By my estimate it costs
   about 40 more lines in `internal/web` and an exception in the view's guard on writes
   (`admit`), which is a security rule. Forms then do not work at the hosted edge until
   its session cookie or its handling of such a POST changes, and Android needs another
   way or none.
   (c) Both: GET now, and POST later for a page whose author asks for it with
   `method="post"`, on the views where it gets through. It costs what (b) costs, when it
   is built, and an author must then know which views the readers use.
   I would take (a), and (c) once someone needs a form for private answers.
5. **What follows the web view?** (a) Nothing until forms have been used there.
   (b) The phones, two beads and one new call. (c) The desktop, with three engines
   to probe. I would take (a), then (b), because a shared form is most likely to be
   opened on a phone.
6. **What becomes of yardr-212y?** (a) Close it as answered here, and file its
   question on CDN scripts separately if it is still wanted. (b) Keep it open for
   that question alone. I would take (a).

## 6. The beads it would become

Beads 1 to 3 are the first step, in this order. Beads 4 to 6 wait for the answer to
question 5.

1. **Serve a kept page's version at an address of the view that lets its form submit**
   (yardr, no dependency).
   Goal: `GET /pages/<id>/v/<n>` serves the version's primary page, the first of its HTML
   files, under `formPolicy`. Open on the current version's primary page leads there, and
   a submit reaches a confirm screen that lists the fields. There is no Send yet, and the
   screen says so.
   Where to look: `internal/web/keptpages.go` (`keptPageFile`, `pageViewer`),
   `internal/web/beads.go` (`pagePolicy`, `inertHeaders`), `internal/web/server.go`
   (`routes`, `policy`), `internal/web/viewtoken.go`, `templates/page.html`. New code
   goes in `internal/web/pageform.go`.
   Done when: the policy differs from `pagePolicy` in the two directives alone, and a
   test holds that. `/blobs/...` and `KeptPageHandler` still answer `form-action
   'none'`. A page the user may not read answers 404 on the page's route and on `/send`,
   and the answer in between is the same for an id that does not exist. A submit made
   in a browser against a view with `--as` shows the confirm screen as that user, in
   Chrome, Safari and Firefox, and in JWT mode as the user of the token. A second HTML file
   of the version still opens at `/blobs/...`. A version that is no longer the current
   one says so on the confirm screen. A name sent twice shows both values in order. A
   query over 8 KiB or 50 fields is refused in words. A
   field holding HTML is shown as text. A form that posts to `/pages/<id>` is refused.
2. **Send a page's form as a comment or as a new bead** (yardr, after 1).
   Goal: Send does what section 3.3 says, and shows what was made.
   Where to look: `handlePagePost`, `ownOrigin` (`internal/web/talk.go`), `CreateBead`,
   `NotWork` (`internal/store/beads.go`), and `madeStandaloneBead`
   (`internal/dispatch/makes.go`) for the shape of the body.
   Done when: without `yardr:files`, the page has one new comment by the reader and the
   publishing bead has its pointer note. With `request@webapp`, a `request` is in its
   flow's first stage with the reader as creator and originator and `form.team` in its
   metadata. A name sent twice has both values in the body and one string in the metadata,
   joined by a line break. A second `yardr:files` or `title`, a depot the yard has not, a type in `NotWork` and an unknown `yardr:`
   field each file nothing and say why. A Send without the CSRF value or from another
   origin is refused. `internal/store` has not grown.
3. **Tell authors how to put a form on a page** (yardr, after 2).
   Goal: `docs/users.md` (Pages) has the example of section 3.1, the two destinations,
   the rule of section 3.5, that a form leaves `method` out, the warning about secrets
   and private answers, and the line for the views that
   cannot send. `docs/web.md` (Published pages) describes the routes.
   Done when: the example, published as written into a yard with those names, files the
   bead that the page says it does.
4. **Send a page's form for a device** (yardr, after 2 and question 5).
   Goal: a call `SendPageForm(page, version, fields, actor)` in `rpc.Calls`, so that
   every app sends alike and none composes the bead's text. The composing code moves out
   of `internal/web` into a package both use, as `internal/cards` is shared. It needs a
   grant of lines in `internal/rpc`, which has 3 left.
   Where to look: `internal/cards`, `internal/rpc/userpages.go` (`addNote`),
   `internal/rpc/userself.go`, AGENTS.md, "New socket call".
   Done when: a device's call and the web view's Send make the same bead from the same
   fields, and a page the device's user may not read answers as missing.
5. **Confirm and send a page's form on iOS** (footplate-ios, after 4) and **on Android**
   (footplate-android, after 4), one bead each.
   Goal: the app's page view hands a submit to the app's own confirm sheet.
   Where to look: `Footplate/UI/PageWebView.swift` (`navigate`, `pagePolicy`);
   `ui/PageView.kt` (`shouldOverrideUrlLoading`, which today passes on only what is a
   link under the finger).
   Done when: the first commit is a probe of what the engine reports of a GET submit by
   a press and by a script, with its result on the bead. A script's submit sends nothing
   without a press on the sheet, and the page cage's tests still pass.
6. **Confirm and send a page's form on the desktop** (footplate, after 4).
   Goal: as bead 5, on the line that asks about a link today.
   Where to look: `src/webview.rs` (`SCRIPTED_POLICY`, `navigation`, `ASK_HOLD`),
   `src/wpe.rs` (`decide`), `src/cage_proof.rs`.
   Done when: the submit is measured on WKWebView, WebView2 and WPE, an engine that does
   not report one leaves the button dead as today, and the cage proof passes with a row
   for a submit made by a script.
