# A signed-in member opens the address of a page shared with them

Design yardr-rrhm, proposed 2026-12-16. A proposal as it was decided on, not a
description of what the code does today; the decision is on the bead.

Read at yardr `7368c3023` and yardr-hosted `2f51436`.

## 1. The question

A **kept page** is a bead of type `kept-page` whose notes with files are its
versions (`yardr page publish`). Since yardr-2az5 each kept page has an
**address** of its own at the edge, a host such as `p-41.yardr.page`, and that
address opens for one person only: the account that owns the yard. The
operator wants to send a **member** of the yard (a person the operator invited
with `yardr user invite`, who signs in at the edge with an account of their
own) the address of a page shared with them (`yardr page share`), as one
sends the link to a shared document, and have it open in that member's
browser. The member can already read the page on a paired footplate device;
the address refuses them. The operator picked "Members at page addresses" on
the 2az5 bead's ask. The goal, in the bead's words: "a member of a yard,
signed in at the edge with their own account, opens the address of a kept
page that is shared with them, in a browser, and sees the page. Nothing else
of the yard opens to them by this."

The bead asks eight things: who is let in and which side checks what; how the
member's identity reaches the yard; which reading rule the yard applies; what
a member can reach from a page host and nothing more; hosted and connected
yards; sign-in from the link; what the owner sees; and the beads, with the
lines each adds. It asks that the design be treated as a security change,
naming every way it could let in more than a shared page's reader and the
test that shows each closed.

Terms used below. The **edge** is the hosted router (yardr-hosted
`router/internal/router`). A **connected yard** runs on its person's own
machine and keeps an outbound link to the edge (`yardr edge connect`); a
**hosted yard** runs on a box the service runs. A **preview** is anything the
edge gives a host under `yardr.page`: an app the yard runs, a **watch** (a
bead's files), or a kept page. The **preview link** is the second socket a
yard keeps to the edge, which carries requests to those hosts. A **reading
leg** is the yard's word for a user's right to read a page at the boundary.

## 2. What exists today

**Who reads a page, on the yard.** `keptPageReaderTx` in
`internal/store/pagesee.go` is the rule: a user reads a page when they are its
originator (an empty originator reads as the operator), when they are an
operator, or when the page carries the label `page:shared` and they are a
named user of the yard. `KeptPageCanSee(viewer, handle)` applies it to a page
by id, and answers false for an erased page. Every boundary reader goes
through that one call: the web view (`internal/web/keptpages.go`,
`beadpage.go`, `acts.go`) and footplate's device calls
(`internal/rpc/userpages.go`). `yardr page share` and `unshare`
(`SharePage` in `internal/store/keptpage.go`) add and take away the label,
and log `page_shared` or `page_unshared`. Shared means shared with every
user of the yard; there is no per-user list.

**How a page is served at its address.** Each live kept page has a preview
row of kind `page` (`store.PreviewKindPage`), made on publish and dropped on
erasure (`keepPageRow`, `ErasePage`). The preview supervisor reports every
row to the edge (`internal/preview/report.go`, `reportOf` and
`reportPass`, sending `edgelink.PreviewReport{App, Port, Kind, State}`) and
keeps the host the edge answers on the row. A request on that host arrives
down the preview link as `/preview/<app>/...`; `servePreview` in
`internal/preview/proxy.go` hands a page row to `servePreviewPage`
(`internal/preview/page.go`), which counts the request and calls the page
server the yard was built with, `web.KeptPageHandler`
(`internal/web/keptpages.go`). That handler answers `/` with the current
version's page and `/v/<n>/` with version n's, under `scriptedPolicy`, with
`no-store` and `noindex`, and 404 for anything else. Its comment says why it
asks no reading leg: the edge lets in the owner alone and forwards no
identity. docs/web.md, "Published pages", says the same.

**What the yard believes of a request on the preview link.** The handler
`supervisor.Handler()` is served only on the preview link
(`KeepEdge(..., "preview", ...)` in `internal/server/server.go`); no local
listener serves it. Every request frame on a link is checked by
`Link.check` (`internal/edgelink/link.go`) with `yardkey.VerifyFrame`: signed
with the edge's key that the yard pinned when it connected, over the link's
session, a sequence number past the last one taken, and the request's method,
path, headers (`HeaderDigest`) and body. So a header on a frame is the edge's
signed word, provided the edge drops any copy the browser sent. The yard
removes the edge's header names before a request reaches an app
(`edgeHeaders` and `stripEdgeCredentials` in `proxy.go`: `X-Edge-Token`,
`X-Edge-JWT`, `X-Edge-Yard`, `X-Edge-Refusal`, and the edge's two cookies).

**A header the edge already sets for this purpose.** `X-Edge-Presenter`
(`rpc.PresenterHeader`, `internal/rpc/userpair.go`; the router's
`PresenterHeader` in `router.go`) names the account that presents a pairing
code: the edge sets it to the email of the session it resolved, drops every
sender's copy on every path, and the yard maps the address to a user through
`web_jwt_users` (`presenter` in `userpair.go`, case folded as the web view
folds a token's email) and refuses an address that maps to no one as a wrong
code, logging why without the address. That is how a member's pairing on a
connected yard is redeemed for that member and no one else (docs/edge.md,
under "Connecting a yard").

**The address-to-user table.** `web_jwt_users` maps an email to a yard user.
An invite writes the member's address into it before it reports the member
to the edge, and a removal takes it out after (`internal/server/carry_teammate.go`),
so on every yard, connected or hosted, a member's invited address maps to
their user whether or not the web view runs in JWT mode. The web view reads
the same table for its gateway's tokens (`internal/web/jwt.go`, `verify`), and
refuses a mapped user the yard has since removed (`verifyJWT`,
`jwtUserStatus`).

**The edge's preview hosts** (`router/internal/router/preview.go`). The
registry (`previewRegistry`) holds one row per (handle, yard, app) with an
id, port and state; it does not keep the kind, which is checked when the
report is made (`checkPreviewKind`, which takes `page` with no port since
yardr-hosted-sj1k). A request on a host goes to `servePreviewHost`; without
a valid `__Host-edge_preview` cookie it is bounced to
`https://my.yardr.dev/preview/auth?to=<host and path>`. `servePreviewAuth`
resolves the session and answers `previewForbidden` (403, "that preview is
not yours to open") unless the session's handle is the entry's; with no
session it answers `refuseSession`, a JSON 401, not a sign-in page. On a
match it mints a one-minute ticket bound to the host; `servePreviewRedeem`
checks the session again and mints a single-use code; `servePreviewComplete`
sets the cookie: host-only, `Secure`, `HttpOnly`, `SameSite=Lax`, thirty
minutes, its claims the preview id, handle, yard, app and Kratos identity.
`previewCookieOK` then admits each request by the cookie's preview id and
handle alone, with no second look at the session. `servePreviewApp` sends the
request down the preview link with headers from `previewLinkHeader`, which
keeps the browser's headers except the hop headers and the edge's own names
(the session token, `X-Edge-Yard`, `X-Edge-Presenter`, `X-Edge-JWT`,
`X-Preview-Handle`, `X-Preview-App`) and the edge's cookies. Previews exist
for `vps` and `connected` yards alone (`previewBackendOK`); a hosted yard on
a shared docker host or a dialled droplet has none.

**Members at the edge.** A member is an `edgemap.Membership`: the yard (handle
and name), the invited address, the Kratos identity recorded at invite, the
yard user, and a state (`invited`, `active`, `removed`). `activeMemberships`
in `router.go` reads them by Kratos identity on each request, with no cache.
A member is refused a yard's web view (yardr-hosted-rajq), except the pairing
pages of a hosted yard (`memberDoor` in `memberdoor.go`); a connected yard's
view is the owner's alone. Members on a yard's own host, `y-<id>`, are
yardr-hosted-vqvf, in backlog until after launch.

**Sign-in with a way back.** The edge already sends a browser to Kratos's
login with a `return_to` on its own origin, for a strong card's fresh
sign-in (`reauth.go`: `return_to` must be one path on `my.yardr.dev`).

**Labels.** yardr-hosted-0tpd (designed 15 Dec, not built) replaces the
running number in `p-<number>` with sixteen random characters, so a host
cannot be counted or guessed. The site boundary still stands: `yardr.page` is
not on the public suffix list, so every host under it is one browser site
(2az5, section 2).

**Room in the code** (`sh .yardr/test sizes`, today): `internal/store` is
106,220 lines against 106,227, seven lines of room; `internal/rpc` is 7,176
against 7,180, four. `internal/preview` and `internal/edgelink` have no
package ceiling, and their files are far under 1,000. yardr-hosted has no
line ceilings (its `.yardr/test` and `router/test.sh` hold none);
`preview.go` is 1,684 lines.

## 3. The proposal

### 3.1 The shape in one paragraph

The edge lets a signed-in account through a page host's sign-in bounce when
it owns the yard, as today, or when it is an active member of that yard and
the yard has told the edge that this page is shared. A member's request goes
down the preview link on a path of its own, `/member/<app>/...`, which only a
yardr that checks the reader serves, and carries the member's address in the
presenter header the yard already trusts for pairing. The yard maps that
address to a user through `web_jwt_users`, as it does for pairing, and serves
the page only when `KeptPageCanSee` says that user reads it; otherwise it
answers 404. A yardr from before this change answers 404 to every request on
that path, so a member is never served by a yard that does not check. The
owner is served on `/preview/<app>/...` as today. Nothing else changes for
apps and watches: they stay the owner's alone.

What exists carries almost all of it: the preview host, its bounce, ticket and
host-only cookie; the signed preview link; the presenter header and its
mapping; `web_jwt_users` kept by invites; `KeptPageCanSee`; the report and
its retries. What is new is one field in the page report (`shared`), one
column in the edge's registry, the member branch of the bounce and the
cookie, the member path on the link, and the yard's check on that path before
it calls the page handler.

### 3.2 Who is let in, and who decides (question 1)

Two checks, one on each side, and a request is served only when both pass.

**The edge checks the account.** For a page entry, it admits:

- the account that owns the yard (the session's handle is the entry's), as
  today; or
- an account with an `active` membership of the entry's yard (the entry's
  handle and yard name, not any yard), read by the session's Kratos identity
  as `activeMemberships` reads it, when the entry was last reported
  `shared`.

Apps and watches admit the owner alone, as today; the member branch exists
only where the registry says `page` and `shared`. A membership that is
`invited` or `removed` admits nothing.

**The edge learns which pages are shared from the yard.** The page report
gains `"shared": true` for a page that carries `page:shared`, and the edge
keeps it in its registry beside the row. The flag keeps a member's requests
for an unshared page off the yard's machine. It is not what keeps an older
yardr safe, and cannot be: the registry is a file that outlives a link
(`previewRegistry`), and `servePreviewApp` forwards on a valid cookie over
whatever preview link is live. A yard that reported `shared` and is then
rolled back to an older yardr, or whose machine reconnects running one, keeps
its entries marked shared until the old yardr's first reports land, and a
member's thirty-minute cookie outlives even that. An older yardr serves a
page to every request on `/preview/<app>/...` with no reading leg asked
(`KeptPageHandler`), so a member's request must never reach it on that path.

**A member's request goes where only a checking yard answers.** The edge
sends every request it admitted on the member branch down the link as
`/member/<app>/<rest>`, never as `/preview/<app>/<rest>`. A yardr from before
this change serves every path on the preview link through `servePreview`,
which answers 404 to a path that does not begin `/preview/`, and its socket
handler (`serveSocket`, `internal/preview/socket.go`) rejects such a socket
with 404. So whatever the registry holds, whichever yardr the link reaches,
and however old the member's cookie, a member is served only by a yard that
runs the check below. The edge needs no capability handshake and no reset on
reconnect for this; the path is the capability.

**The yard checks the user and the page.** On every request on the member
path the yard reads who the edge says is reading (section 3.3).

 It maps the address through `web_jwt_users`, refuses an address that maps to no user or
to a user the yard has removed, and calls `KeptPageCanSee(user, page)`. A
page unshared since the edge's last report, a member whose mapping was taken
out, and an erased page are all refused here on the next request, whatever
the edge still believes.

Neither side trusts the other blindly. The edge never forwards a member's
request to a page the yard did not report shared, and never to a yard the
member does not belong to. The yard never serves a member a page its own rule
does not let them read. The edge's check keeps every request of a stranger,
and of a member asking for an unshared page, away from the yard's machine;
the yard's check is the one that decides.

The owner's path keeps today's rule on the yard: the edge's owner check, with
no reading leg asked. Whether the yard should check the owner too is open
question 4.

### 3.3 How the member's identity reaches the yard (question 2)

The path says which branch of the edge's check admitted the request: the
owner's requests go down the link on `/preview/<app>/...`, as today, and a
member's on `/member/<app>/...` (section 3.2). On a member's request the edge
also sets one header on the frame, after dropping any copy the browser sent:
`X-Edge-Presenter`, the address on the membership. It keeps the meaning it
has for pairing: the address of the account that presents the request, which
the yard maps through `web_jwt_users`. The membership's address is the one the
yard's invite wrote into `web_jwt_users`, so the two match even if the
account's sign-in address has changed since. The owner's requests carry no
presenter, as today.

The yard believes the path and the header for the reason it believes the
pairing header: only the edge sets them, the edge drops every sender's copy
of the header (`previewLinkHeader` already drops `X-Edge-Presenter`) and
builds the path itself from the entry, and the frame that carries both is
signed with the edge's pinned key over its method, path, headers, session and
sequence (section 2). The preview handler is reachable on the preview link
alone, so no local process can send either.

On `/member/<app>/<rest>` the yard answers as follows, before it calls the
page server:

- a page row, exactly one presenter, which maps to a user the yard has not
  removed, who reads the page by `KeptPageCanSee`: served, as the owner is
  served on `/preview/`.
- anything else, including an app or watch row, no presenter, a presenter
  sent twice, an empty or unmapped presenter, a removed user, a user who does
  not read the page, a method other than GET or HEAD, or a socket: 404, with
  the same body as a version that does not exist. A member whose address maps
  to no user gets one warning in the yard's log, naming the page and not the
  address, as pairing logs it.

`/preview/<app>/...` is unchanged: no presenter is read there, and a page row
is served as today. The yard drops `X-Edge-Presenter`, with the rest of
`edgeHeaders`, from every request it forwards to an app, and a watch never
reads it, so no app learns a reader's address.

A signed token in `X-Edge-JWT`, as the web view takes, was weighed and set
aside: the frame's signature already proves who said it, to which yard and
when, and a token would need the yard to know the edge's key set and the
`web_jwt_*` settings, which a connected yard leaves unset unless its operator
types them. Open question 2 puts the choice to the operator.

### 3.4 The reading leg (question 3)

The rule is `keptPageReaderTx` in `internal/store/pagesee.go`, reached through
`KeptPageCanSee` on `store.API`. Footplate's reads go through it in
`internal/rpc/userpages.go` (`Pages`, a page bead, a page's blobs), and the
web view in `internal/web/keptpages.go`. The page host calls the same
`KeptPageCanSee`, from `servePreviewPage` in `internal/preview/page.go`,
with the user mapped from the presenter and the page row's bead. There is no
copy of the rule, and nothing in `internal/store` changes for it.

### 3.5 What a member can reach, and nothing more (question 4)

A member reaches one thing by this: the page host of a page shared with them,
and on it only what the host serves to anyone it admits, `/` and `/v/<n>/`
of that one page, by GET or HEAD (`KeptPageHandler`). Everything else stays as
it is:

- **No other page.** A host names one preview row, and a page row names one
  bead (`servePreviewPage` passes `p.Bead`). A cookie is bound to its host's
  preview id (`previewCookieOK`), and is host-only (`__Host-`), so the
  browser sends it nowhere else. A member opens another shared page through
  that page's own bounce.
- **No app or watch host.** The member branch of the bounce takes only an
  entry the registry holds as `page` and `shared`; any other entry answers as
  it does today for an account that is not the owner.
- **No web view.** `my.yardr.dev/y/<name>/` keeps refusing a member
  (yardr-hosted-rajq), except a hosted yard's pairing pages (`memberDoor`).
  The bounce sets no cookie on `my.yardr.dev` beyond the session the member
  already has from signing in.
- **No cookie another host accepts.** The preview cookie stays host-only,
  `Secure`, `HttpOnly`, `SameSite=Lax`, bound to one preview id; the edge
  strips it, the session cookie and the yard pick at the link, and drops a
  page's `Set-Cookie` for another domain (`previewAnswerHeader`). The
  2az5 host rules hold as they stand: one host per page, credentials
  stripped at the link, signed-in hosts and any later public host kept
  apart (2az5, section 3.6; yardr-7hqe).
- **Nothing after removal.** The cookie lasts thirty minutes, so for a
  member the edge does not stop at the cookie: on every request it reads the
  membership again (no cache, as `activeMemberships` does) and refuses one no
  longer active. The yard refuses a removed user on the same request. Owner
  cookies keep today's check.

- **No socket.** A page serves no WebSocket. The edge refuses an upgrade on
  a member's cookie, and the yard rejects a socket on the member path, as an
  older yardr already does for any socket not on `/preview/`.

**Scripts.** The page host runs a page's script under `scriptedPolicy`
(2az5, open question 1 (a), taken). For the owner that was their own yard's
page. For a member the page's author is someone else: the operator, another
user, or an agent of the yard. Under the policy the script makes no fetch,
holds no storage or cookie (the sandbox makes its origin opaque), opens no
frame, worker or popup, and posts no form. What the policy does not contain
is written down beside it (`scriptedPolicy` and `scriptedHeaders` in
`internal/web/beads.go`; docs/web.md, "Published pages"), and each is a way
out for a script a member's browser runs:

1. **A top-level navigation of its own.** The page is opened top-level, so
   the script can set its own location to any address with anything it
   holds in the address: the page's own words, the time, the screen, and,
   by the request itself, the member's network address. The author learns
   that this member opened the page, when and from where. Only a browser that
   honours `Connection-Allowlist` (Chromium 152 and later) stops it; any
   other lets it through.
2. **WebRTC.** The policy's `webrtc 'block'` binds only a browser that
   enforces that directive. Elsewhere the script can open a peer connection
   to a server of its author's, with the same news as the navigation and no
   visible change of page. `Connection-Allowlist` narrows it to one STUN
   request on Chromium, which still carries the member's address.
3. **A navigation that carries the member's cookies.** The preview cookie
   and the edge's session cookie are `SameSite=Lax` (yardr-hosted
   `preview.go`, `servePreviewComplete`; `router.go`), and a browser sends a
   `Lax` cookie on a top-level GET navigation from any site. A script that
   navigates the member's tab to one of the member's own preview hosts, or to
   `my.yardr.dev`, makes a GET there as the member. The author cannot read
   the answer, but an app of the member's that acts on a GET acts. The
   author needs the address: under today's numbered hosts a preview host is
   a guess of a small number; under yardr-hosted-0tpd's random labels it is
   not a guess anyone can make, but `my.yardr.dev` is known to everyone.

Random labels close the guess in (3) and nothing in (1) or (2). No test the
yard or the edge runs can show (1) or (2) closed, because they are closed by
the browser or not at all; a test can show only which policy and headers the
member is answered with. Served inert, under `pagePolicy` (no
`allow-scripts`, `script-src 'none'`), the page runs no script in any
browser, so none of the three exists; what is left is the member following a
link by clicking it (`allow-top-navigation-by-user-activation`), which is
theirs to choose. Footplate draws the same page with scripts off. Whether a
member is served the page inert, as footplate shows it, or running, as the
owner is, is open question 1.

### 3.6 Hosted and connected yards (question 5)

Both at once. A page host is served the same way for both kinds of yard that
have previews, a `vps` hosted yard and a connected one: down the preview
link, by `servePreviewApp`, with no branch by backend. Memberships exist for
both. The case the operator reported is a connected yard whose member reads
the page on a sealed footplate, so a design that left connected yards for
later would leave the reported case out. The difference `memberDoor` draws
between the two kinds is about the web view (a connected yard's operator
pairs members at the yard's own machine), and does not bear on a page.
Hosted yards on a shared docker host or a dialled droplet have no previews,
so no page hosts, and gain nothing here.

### 3.7 Sign-in from the link (question 6)

A member who is not signed in opens `https://p-<label>.yardr.page/`. The host
has no cookie for them, so it sends them to
`https://my.yardr.dev/preview/auth?to=...`, as today. There, a browser with
no session (a GET that prefers HTML) is sent on to Kratos's login, with a
`return_to` of that same `/preview/auth?to=...` path on `my.yardr.dev`, as
the fresh sign-in of `reauth.go` does. After signing in, Kratos sends them
back to `/preview/auth`, which runs the bounce and lands them on the page. A
client that does not ask for HTML keeps today's JSON 401. The owner gains the
same: today an owner with no session meets the 401.

An account that is signed in and is not admitted (no member of that yard, a
member asking for a page the registry does not hold as shared, an invited or
removed membership) is answered at `/preview/auth` exactly as a host the
registry does not hold is answered: the edge's 404, the same status, body
and headers. It does not say whether the page exists, whether it is shared,
or whose yard it is. The 403 "not yours to open" stays for apps and watches,
whose audience is unchanged; only page entries move to the 404. Before
sign-in, the host itself answers a live label with the bounce and an unknown
one with 404, as yardr-hosted-0tpd decided (its answer 4): with a random
label, someone who can tell the two apart was given the link already.

A member the edge admits but the yard refuses (an unshare not yet reported, a
mapping the operator took out) gets the yard's 404 through the link. That
404 is the yard's and not the edge's, so it reads apart from the edge's; the
member learns only that the page host exists, which they learned by being
admitted.

### 3.8 What the owner sees and does (question 7)

Nothing new to run. `yardr page share <id>` is already the owner's word that
the yard's users read the page, and it is now also the word that the
address opens for them. The words follow:

```text
$ yardr page share yd-jgdg
page yd-jgdg: shared with the yard's users on their devices and at its address

$ yardr page show yd-jgdg
...
  status: open (shared)
  url: http://127.0.0.1:8791/pages/yd-jgdg
  address: https://p-7k2mq9x4vt3hd8ns.yardr.page/ (the yard's members open it too)

$ yardr page show yd-k7m2          # a private page
...
  address: https://p-3wq8hzt0mxk2c9ra.yardr.page/ (you alone)
```

With `--json` nothing changes but the words: `host` and `shared` are there
already. `/pages/<id>` shows the address to an operator as today, and now to
every reader of a shared page, with the same words beside it. The device call
`Pages` answers `host` for a shared page to every reader, not only to an
operator (`Pages` in `pagesee.go`: the condition that gives the host widens
from an operator to an operator or a shared page). Footplate's "Open in
browser" (2az5's F1, A1 and I1) then appears for the member on a shared
page, with no change of its own. `yardr page unshare` says the address is
the owner's alone again.

The address a member is sent is the one the owner sees; there is no second
link.

### 3.9 Every way this could let in more, and the test that closes it

The tests named are the ones the beads in section 5 add.

| # | How more could get in | What closes it | Test |
|---|---|---|---|
| 1 | A member of yard B opens a page host of yard A | the membership must be of the entry's handle and yard | H1: a member of another yard of the same owner, and of another account's yard, gets the 404 |
| 2 | A member opens an app or watch host | the member branch takes only entries held as `page` and `shared` | H1: a member's bounce for an app entry and a watch entry of their yard gets today's 403 |
| 3 | A member opens an unshared page | the edge's `shared` flag, then the yard's `KeptPageCanSee` | H1: unshared entry, 404 and nothing reaches the yard; Y1: a member-path request for an unshared page answers 404 |
| 4 | A page unshared after the cookie was set | the yard checks the leg on every request | Y1: share, read, unshare, the next request 404s |
| 5 | A removed member keeps a thirty-minute cookie | the edge reads the membership on each request; the yard refuses a removed user | H1: remove the membership after the cookie, next request refused; Y1: a removed user's presenter gets 404 |
| 6 | An invited (not yet active) membership | `active` only | H1: invited membership gets the 404 |
| 7 | A browser sends its own `X-Edge-Presenter`, or asks for a `/member/` path itself | the edge drops the header before setting its own and builds the link path from the entry and the cookie's branch; frames are signed | H1: a member's browser sending `X-Edge-Presenter` of another address reaches the yard with the membership's address alone; a browser path of `/member/...` on a page host reaches the yard as `/member/<app>/member/...` for a member and `/preview/<app>/member/...` for the owner |
| 8 | An old yardr that checks no leg, behind the new edge: never upgraded, or rolled back or reconnected after its entries were reported `shared` | a member's request goes down the link only on `/member/`, which an old yardr answers 404, whatever the registry holds and however old the cookie | H1: an entry reported `shared: true`, a member's cookie set, then the link reconnected to a stand-in yard that serves `/preview/` alone, as an old yardr does: the member's next request reaches it on `/member/` and the member gets 404, while the owner's still reaches `/preview/`; Y1: a test that pins the pre-change answer, `servePreview` and `serveSocket` 404 on any path not under `/preview/` or `/member/` |
| 9 | The edge sends a member's request on the owner's path | the edge picks the path in one place, from the branch the cookie records | H1: for every request and socket a member's cookie admits, the frame's path begins `/member/`; an owner's, `/preview/` |
| 10 | A member's address maps to no user, or to another user | the yard maps the presenter itself, through its own table | Y1: unmapped presenter 404 with a log line that names no address; presenter of user A reads only what A reads |
| 11 | An app learns a reader's address | the yard drops `X-Edge-Presenter` with the other edge headers before an app; a member never reaches an app | Y1: an app preview receives no `X-Edge-Presenter`; a member-path request for an app row is 404 and the app sees nothing |
| 12 | A cookie of one page host admits another | host-only cookie bound to the preview id (unchanged) | H1: a member's cookie for page A presented on page B's host is bounced |
| 13 | The refusal tells a stranger the page exists | one 404 for every refusal after sign-in on a page entry | H1: the answers for an unknown host, a non-member, an unshared page and an invited member are byte for byte the same |
| 14 | A shared page's script, running in a member's browser, navigates the tab away with what it holds, telling its author who read it, when and from where | inert (`pagePolicy`) closes it in every browser; running, only `Connection-Allowlist` on Chromium 152 and later closes it | Y1: a member's answer carries the policy open question 1 chooses; if inert, no `allow-scripts` and `script-src 'none'`. No server test can show it closed under "run" in another browser |
| 15 | The sign-in's return is used to leave the edge's origin | `return_to` is a path on `my.yardr.dev`, as `reauthReturn` requires | H1: an unsigned browser is sent to login with a return to `/preview/auth` on the main origin, and a `to` that names no registry host is a 404 before any login |
| 16 | A running script opens a WebRTC connection to its author | inert closes it; running, only a browser that enforces `webrtc 'block'`, and Chromium narrows it to one STUN request | as row 14; no server test can show it closed under "run" |
| 17 | A running script navigates the member's tab to their own preview host or to `my.yardr.dev`, which carries their `SameSite=Lax` cookies on a top-level GET | inert closes it; running, random labels (yardr-hosted-0tpd) make a preview host unguessable, and nothing makes `my.yardr.dev` so | as row 14; open question 1 |
| 18 | A member opens a WebSocket on a page host | the edge refuses an upgrade on a member's cookie; the yard rejects a socket on `/member/` | H1: a member's upgrade on a page host is refused and no socket reaches the link; Y1: a socket on `/member/<page>/` is rejected 404 |
| 19 | A member writes to a page host (POST, PUT) | the yard serves GET and HEAD alone on the member path | Y1: a member-path POST answers 404 |

## 4. Left out

- **A link for anyone who holds it.** yardr-7hqe, built on 2az5 section 3.6.
  This design admits signed-in members alone.
- **The whole web view for members.** yardr-hosted-vqvf. A member reaches one
  page host, not the view, the page list or comments.
- **Sharing with some users and not others.** `page:shared` means every user
  of the yard; a list per page would change the reading leg for footplate and
  the web view too, which no one has asked for.
- **Scripts in pages and page kinds.** yardr-mpps. Open question 1 asks only
  which of the two existing policies a member gets.
- **A version's other files on the host.** As 2az5 left them: they stay on
  the web view.
- **The random label itself.** yardr-hosted-0tpd. This design does not wait
  for it unless open question 1 is answered "run"; section 5 says where.
- **Telling the member anything.** Sending the address is the owner's, by
  mail or any other way; the yard sends no notice when a page is shared.

## 5. The beads it would become

In the order they land. H is the yardr-hosted depot, Y is yardr. Y1 and H1
are each safe without the other: before H1 no request reaches the member
path, and before Y1 every member request H1 sends is answered 404 by the
yard. Y1 lands first so that a yard which has upgraded serves its members as
soon as H1 is deployed.

**Y1. The yard reports which pages are shared and serves a page to its
readers on the member path.** Goal: sections 3.2, 3.3 and 3.4 on the yard.
`edgelink.PreviewReport` gains `Shared bool` (`json:"shared,omitempty"`;
the edge's report decoder ignores a field it does not know, so an edge
before H1 takes it); the report pass sets it for each page row from one read
per pass of the kept pages that carry `page:shared` (`ListBeads` with the
type and the label), so a share or unshare is reported on the supervisor's
next pass, and every page again after the link comes up (`LinkUp`, as
today). `servePreview` serves `/member/<app>/<rest>` beside
`/preview/<app>/<rest>`: a page row alone, GET and HEAD alone; it reads
exactly one `X-Edge-Presenter`, maps it through `web_jwt_users` as
`presenter` in `internal/rpc/userpair.go` does, refuses a removed user, and
calls `KeptPageCanSee` before it calls the page server, answering 404
otherwise; the member is served under the policy open question 1 chooses
(`pagePolicy`, inert, or `scriptedPolicy`), which the supervisor tells
`KeptPageHandler` by the path it took. `serveSocket` rejects a socket on the
member path. `edgeHeaders` gains `X-Edge-Presenter`. `/preview/` is
unchanged. `KeptPageHandler`'s comment and docs/web.md "Published pages" and
docs/edge.md "Previews through the edge" say who reads a page at its
address. The stand-in edge (`internal/standin/edge.go`) sends a member's
request as the edge does, for the tests. Where to look:
`internal/preview/proxy.go` (`servePreview`, `edgeHeaders`), `page.go`,
`socket.go` (`serveSocket`), `report.go` (`reportOf`, `reportPass`,
`LinkUp`), `internal/edgelink/edgelink.go` (`PreviewReport`),
`internal/rpc/userpair.go` (`presenter`; share it rather than copy it, if it
can move to a package both import, and say which in the note),
`internal/store/pagesee.go` (`KeptPageCanSee`), `internal/web/keptpages.go`
and `beads.go` (`pagePolicy`, `scriptedHeaders`). Lines: none in
`internal/store` or `internal/rpc` (if `presenter` moves out of
`internal/rpc`, that package shrinks); about 70 in `internal/preview` and 3
in `internal/edgelink`, neither with a package ceiling. Depends on nothing.
Done when: the Y1 rows of section 3.9 each have a test; the owner's page host
answers as before through the stand-in edge; a share and an unshare are each
reported on the next pass; `sh .yardr/test` passes.

**H1. The edge admits a yard's members to its shared pages' hosts.**
Goal: sections 3.2, 3.3, 3.5 and 3.7 on the edge. The page report's `shared`
is kept in a new registry column (false where absent, and refused on any
kind but `page`) and updated by each report; the bounce
(`servePreviewAuth`, `servePreviewRedeem`, `servePreviewComplete`) admits
an active member of the entry's yard for an entry held as `page` and
`shared`; the ticket, code and cookie carry which branch admitted it; for a
member `servePreviewApp` reads the membership again on each request, refuses
an upgrade, and sends the request down the link on `/member/<app>/<rest>`
with `X-Edge-Presenter` set to the membership's address, after
`previewLinkHeader` drops the browser's copy; the owner's requests keep
`/preview/` and carry no presenter; the path is chosen in one place from the
cookie's branch; a browser with no session at `/preview/auth` is sent to
Kratos's login with a `return_to` on the main origin; every refusal after
sign-in on a page entry is the unknown host's 404. Where to look:
`router/internal/router/preview.go` (the registry and its schema,
`servePreviewReport`, `checkPreviewKind`, the bounce, `previewCookieOK`,
`servePreviewApp`, `servePreviewSocket`, `previewLinkHeader`), `router.go`
(`activeMemberships`, `PresenterHeader`, `refuseSession`), `reauth.go`
(`reauthReturn`), `memberdoor.go` for how a member's path is written and
tested, `router/README.md`. Lines: about 150 in `preview.go` and 300 of
tests; the router has no ceiling. Depends on nothing for safety; it serves
members only on yards that run Y1. Done when: the H1 rows of section 3.9
each have a test, row 8's downgrade test among them; an owner's page, app and
watch hosts behave as before (today's tests pass unchanged);
`router/test.sh` passes.

**Y2. yardr says who opens a page's address, and shows it to a shared page's
readers.** Goal: section 3.8. `Pages` gives `host` to every reader of a shared
page (`pagesee.go`, the operator condition widened; no net lines in
`internal/store`); `/pages/<id>` shows the address to the same readers with
the words of section 3.8; `yardr page show`, `page publish`, `page share` and
`page unshare` say who opens the address. Where to look:
`internal/store/pagesee.go` (`Pages`), `internal/web/keptpages.go`
(`PageViewer.Host`) and its template, `internal/cli/pagekept.go`
(`pageAddress`, `pageShareCmd`, `showKeptPage`), docs/web.md "Published
pages", `docs/api.md` (the `Pages` section, by its golden command where the
field's words change). Lines: 0 net in `internal/store` (seven of room), none
in `internal/rpc`. Depends on Y1 and on H1 being deployed, so that the
address it shows a member opens for them. Done when: the CLI and web tests
show both wordings and the address shown to a shared page's reader who is no
operator, and not shown to a reader of a private page who is none; `Pages`
answers `host` on the same terms; `sh .yardr/test` passes.

Footplate needs no bead: where 2az5's F1, A1 and I1 have landed, "Open in
browser" appears for a member as soon as `Pages` gives them the host.

If open question 1 is answered "run", H1 also waits for yardr-hosted-0tpd to be
deployed. That closes only the guess of a preview host (section 3.5, item
3); the navigation and WebRTC ways out stay open in every browser but recent
Chromium, and choosing "run" accepts them.

Order in short: Y1; H1, deployed; then Y2.

## 6. Open questions

Each in plain words, with what I would take.

1. **Should a page run its script for a member, or show inert?** The owner's
   browser runs it; footplate never runs one. A running page can tell its
   author who opened it, when and from where, in any browser but recent
   Chrome, and random host labels do not stop that. I would show it inert to
   members, as footplate does, since the author is not the reader.
2. **How should the edge tell the yard who is reading?** In a header on the
   link the edge already signs, as it does for pairing, or in a signed token
   as the web view takes. Either way a member's request takes a path an
   older yard refuses. I would use the header: it is proven the same way,
   and a connected yard needs no new settings.
3. **What does a member see if their address no longer maps to a yard
   user?** The same "not found" as anyone refused, or a sentence telling
   them to ask the yard's operator. I would show "not found" and log it on
   the yard, as a pairing does.
4. **Should the yard check the owner too, not only members?** Today the
   yard trusts the edge that the owner is the owner. I would keep that: on a
   connected yard the owner's address is often not in the yard's table, and
   checking it would lock owners out of their own pages.
5. **Hosted and connected yards together, or one first?** I would do both
   together: the code path is the same, and the case reported is a connected
   yard.
