# Setting up Calendar

The connector wires Calendar into the yard as the declared source
`google-calendar`: events listed and read, the calendars listed, timed
events created and edited without inviting anyone. Each call goes out with
a short-lived token minted either through yardr's consent flow at the edge
or from a `gws` login on this machine, so no new copy of a secret is stored
on the yard. The shared setup — both sign-in ways, the account, the local
mint and calling as a user — is said once in `yardr docs google`.

## Sign in with yardr

On a hosted yard, choose `gws` on the setup card. The yardmaster relays the
Google client ID, the client secret and the pasted redirect address on
secret cards, while the person's own browser performs the consent. Google may
show "Google hasn't verified this app"; choose "Go to <the app name>
(unsafe)" and not "Back to safety". `yardr docs google` has the console
steps and the four cards as of 9 December 2026.

On a yard connected to an edge (`yardr edge connect <url>`), this is the
shortest way: no `gws` install and no Google Cloud project.

1. **Run the setup card and pick `yardr`.** Have a crew member ask for the
   connector's setup card (or run `yardr connector setup` in a terminal):
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Calendar for the yardmaster?
   C: The yardmaster lists and reads calendar events to work beads.
   R: connector setup google-calendar --crew yardmaster --preset read --account new
   ASK
   ```
   On a connected yard, the card offers `yardr` first (the default) and
   `gws` second; on a hosted yard it offers `gws` first and `yardr` second,
   so pass `--sign-in yardr` to pick yardr there (or with `--account keep`
   to switch an existing source). Use `--account <source>` instead of
   `--account new` if another Google source already holds `GOOGLE_ACCOUNT`.
2. **Open the connect link and approve.** Open the edge's Google connection
   page (`https://<edge>/connectors/google`, such as
   `https://my.yardr.dev/connectors/google`), review the scopes shown on the
   disclosure page, and approve Google's consent screen for your account.
   The hosted mint checks `https://www.googleapis.com/auth/calendar.events`
   and `https://www.googleapis.com/auth/calendar.calendarlist.readonly`.
3. **Approve the setup card.** Approve the card in footplate or in `yardr
   chat` (`ctrl+o`). Approving applies the connector, takes the
   account, probes `google-calendar` through the edge, sets its hosted mint
   (which the yard's server mints in-process for each call), and grants the
   preset. If `GOOGLE_ACCOUNT` was not set yet (`--account new`) or your
   account was not connected at the edge yet when the card ran, give
   `GOOGLE_ACCOUNT` on the secret card (`yardr bead ask <bead> - --secret
   google-calendar`), connect at the edge if needed, and finish with
   `yardr edge setup-google <edge>` and the grants the failure note names.
4. **Record your model provider's terms.** Before an agent can call
   `google-calendar` through yardr's hosted mint, read your model provider's
   terms page and record that those terms bar general training:
   ```sh
   yardr edge setup-google https://my.yardr.dev --terms-read --terms-url https://provider.example/terms --bars-general-training=true
   ```

**Agent calls need a card per call, and answers pass a screen.** Every call
a session or crew member makes through yardr's hosted Google mint needs an
operator-approved card per call (`R: call google-calendar <call> k=v ...`);
approving lets that agent make that exact call once within 30 minutes. Each
read answer returned to an agent then passes a screen before the agent sees
it: text matching patterns aimed at the agent is marked `screened:`, and
spoofed system or developer instructions or unparseable JSON are withheld.
A paraphrase evades those patterns — it is a screen, and the control is the
person's card per call. The operator's own typed `yardr call` takes no card
and no screen. See `yardr docs google` for the shared details, and Grants,
check and try below for presets and examples.

## Use your own Google login

To mint from a `gws` login on this machine instead, follow the local steps
below.

1. **The gws login.** It needs the Calendar scope,
   `https://www.googleapis.com/auth/calendar`, else the calls come
   back 403. The shared login instructions in `yardr docs google`
   start from a machine with no gws, and show how to check and add
   the `calendar` service while keeping the other applied connectors'
   scopes.
2. **The setup card.** One run card carries the connector's whole setup:
   the connector, the account and a preset's grants. Have a crew member
   ask for it, and approve it, in footplate or in `yardr chat`
   (`ctrl+o`); a person sets up the connectors they want, one card each.
   On a yard connected to an edge where `yardr` is offered first, pass
   `--sign-in gws` to stay on the local `gws` login:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up Calendar for the yardmaster?
   C: The yardmaster lists and reads calendar events to work beads.
   R: connector setup google-calendar --crew yardmaster --preset read --sign-in gws --account new
   ASK
   ```
   The card shows the connector's declarations whole with their mint,
   where the account comes from (step 3) and what the preset grants
   (below). Another preset is asked on another card: decline this one
   with why, and the crew member asks again.
   By hand it is the operator's to type, as one command
   (`yardr connector setup google-calendar --crew yardmaster --preset read
   --sign-in gws --account new`) or step by step, starting with the connector:
   ```sh
   yardr connector apply google-calendar
   # applied connector google-calendar to the yard: 1 created, 0 changed, 0 unchanged
   # source google-calendar is declared: 5 calls under https://www.googleapis.com (yardr source show google-calendar)
   ```
3. **The account.** The yard's Google account for `google-calendar` is
   given once, on the first Google connector set up: `--account new`,
   then its secret card (`yardr bead ask <bead> - --secret google-calendar`). Each
   later connector takes it from the source that holds it,
   `--account <source>`, as described in `yardr docs google`
   (step 3).
4. **The mint.** Nothing to type: the connector brings `google-mint`
   beside its declaration, and applying it (step 2) copies it for
   `google-calendar`, its sha256 on the card. What it needs and refuses,
   and how a mint of the operator's own replaces it, are in
   `yardr docs google`.

## Grants, check and try

1. **The grants.** A connector of kind source asks none at import, so what
   a crew member may call is named on the setup card as one preset (`--preset`).
   The connector's presets, as `yardr connector show google-calendar` prints
   them numbered:
   1. `read`: every read call — events and calendars listed and read —
      and it covers any read call the source is later given; changes
      nothing.
   2. `create`: every read call, and `create`: timed events on the
      yard's calendar; no invitations go out.
   3. `everything`: every read call, `create` and `edit`: events
      created, and edited changing only the fields it names; no
      invitations go out.
   A grantee who comes later gets one preset grant card:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Let the reviewers read Calendar
   C: The reviewers list and read calendar events to check a bead's work; the card names each call it covers.
   R: source grant google-calendar --preset read --group reviewers
   ASK
   ```
   By hand they are the operator's to type:
   ```sh
   yardr source grant google-calendar read --crew yardmaster
   yardr source grant google-calendar create --crew yardmaster
   yardr source grant google-calendar edit --crew yardmaster
   ```
   As ada, the same grants with `--as ada`, on cards addressed to
   ada and approved by ada alone: the shared card is in
   `yardr docs google` ("Calling as a user"), one card per grant, with
   `read`, `create` and `edit` from above. There is no typed way beside
   these: a grant `as` ada is ada's to give.
   `yardr source show google-calendar` lists each call with its kind
   and who may make it, plain and `as` each user.
2. **Check it.** The calendar source's check call lists the
   calendars, minted and live:
   ```sh
   yardr source check google-calendar
   # google-calendar: credential: GOOGLE_ACCOUNT is set in /Users/me/.yardr/sources/google.env, minted, good until 16:59
   # google-calendar: check call calendars (GET /calendar/v3/users/me/calendarList): 200 in 412ms, 1834 bytes
   ```
3. **Try it.** As the operator, who may make any call: the calendars,
   this week's events, one event read, an event created:
   ```sh
   yardr call google-calendar calendars
   yardr call google-calendar events calendarId=primary timeMin=2026-10-20T00:00:00Z timeMax=2026-10-27T00:00:00Z maxResults=10
   yardr call google-calendar event calendarId=primary eventId=<an id the listing showed>
   yardr call google-calendar create calendarId=primary summary="Lunch with Ada" start=2026-10-24T12:00:00+02:00 end=2026-10-24T13:00:00+02:00 location="Cafe Roma"
   ```
   An edit changes only what it names; what it leaves out stays:
   ```sh
   yardr call google-calendar edit calendarId=primary eventId=<an id> location="Cafe Novo"
   ```
   Every call names its calendar: `primary` is the account's own.
   Times are RFC 3339 with their zone, and the event created or
   edited invites no one: no invitation goes out of the yard.

Both write calls set `sendUpdates=none`. Calendar documents that as
no notifications and warns it can prevent syncing to external
calendars or lose events for some users. An edit to an event with
existing guests also sends them no change notice. Use these calls
only when that is intended ([events.patch](https://developers.google.com/workspace/calendar/api/v3/reference/events/patch),
[events.insert](https://developers.google.com/workspace/calendar/api/v3/reference/events/insert)).

Calling as a user — the yard reading another person's calendar with
their own credential — is the shared setup too: `yardr docs google`
has it.

What is not there, on purpose: inviting anyone (no attendees, and
sendUpdates is none); moving or deleting an event; all-day events
(a date without a time); sharing a calendar; paging past the first
page; and no call the connector does not list. The yard's source format
cannot express what is not listed, and the connector does not change
yardr.
