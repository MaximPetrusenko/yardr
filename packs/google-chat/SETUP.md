# Setting up Google Chat

The connector wires a Google Chat app into the yard as the declared source
`google-chat`. The yard hears the messages that mention the app in a space
and the direct messages sent to it, which are all that Chat sends an app. It
only hears. Nothing is posted back to Chat.

You need a Google Workspace Business or Enterprise account and a Google Cloud
project, and the people who use the app belong to your Workspace organization.
These steps are for a hosted yard, or one connected to the edge: it already
has the public address that Google calls.

Nothing here needs a terminal. Google's pages are in a browser, the app is
added in Chat, and the yard asks for the rest on cards that you answer in
footplate or in the web view. Ask the yardmaster to set up Google Chat, and it
files the cards below.

1. **Add the connector, on a card.** The yardmaster files it:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Add Google Chat to the yard?
   C: The yard hears the mentions of a Chat app and the messages sent to it.
   R: connector apply google-chat
   ASK
   ```
   The card shows the declaration whole, with the address of the keys that
   Google's calls are checked against, and the one script with its checksum.
   Press **Approve**.

2. **The app's address.** There is nothing to set: a hosted or connected yard
   has its public address from the edge. The yardmaster reads it with
   `yardr settings get hook_public_url` and sends you the address your app will
   call, which is that value followed by `/google-chat`.

3. **The app, in a browser.** In the Google Cloud console, choose or make a
   project and enable the **Google Chat API** in it. Google lists an OAuth
   consent screen as a step before the Chat settings: give it the app's name,
   your support address and a contact address, and choose **Internal** for the
   audience, which keeps the app in your organization and needs no test users.
   Then open the Google Chat API, choose **Manage**, then **Configuration**:
   - Leave **Build this Chat app as a Google Workspace add-on** ticked.
     Unticked, Google sends an older kind of event that the connector cannot
     read.
   - App name (at most 25 characters), avatar URL and description (at most 40).
   - Turn interactive features on. Tick **Join spaces and group
     conversations** if the app should sit in spaces.
   - Under **Connection settings**, choose **HTTP endpoint URL**. Under
     **Triggers**, choose **Use a common HTTP endpoint URL for all triggers**
     and paste the address from step 2, exactly, with no slash at the end.
     Google puts it into each call, and the yard refuses a call that names
     another.
   - Under **Visibility**, make the app available to yourself and to whoever
     else will use it.

   Press **Save**, then copy the **Service Account Email** that the connection
   settings show. It looks like
   `service-<project number>@gcp-sa-gsuiteaddons.iam.gserviceaccount.com`.

4. **The hook's value, on a secret card.** The yardmaster files it:
   ```sh
   yardr bead ask <bead> - --secret-hook google-chat --source google-chat <<'ASK'
   The Google Chat app's service account email
   On the app's Configuration page, under Connection settings. It is no secret.
   The yard keeps it to refuse calls from any other account.
   ASK
   ```
   The card calls this the hook's signing secret. Paste the service account
   email from step 3 and press **Give**.

5. **The hook, on a card.** The yardmaster files it:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Set up the Google Chat webhook?
   C: The yard takes the app's mentions and direct messages at POST /hooks/google-chat.
   R: hook add google-chat --source google-chat --unknown unknown
   ASK
   ```
   Press **Approve**. `--unknown unknown` means that a message from someone the
   yard does not know is held on a card (step 8).

6. **Who the app is, on a card.** So that a mention of the app reaches the
   yardmaster, the yardmaster files a general card:
   ```sh
   yardr bead ask <bead> - <<'ASK'
   Q: Let the yardmaster be the Chat app?
   C: A mention of the app then reaches the yardmaster.
   G: crew
   G: identity
   G: yardmaster
   G: --source
   G: google-chat
   G: --key
   G: app
   ASK
   ```
   The card shows those words one to a line, says that the yard has not checked
   the command, and lasts one hour. If the words match, press **Approve**. The
   key is the word `app` because Chat gives no id for the app to look up.

7. **The subscriptions.** Nothing for you to do. The yardmaster subscribes
   itself from its own session, to mentions, and to direct messages whole:
   ```sh
   yardr subscribe yardmaster google-chat --scope mentions --where type=message
   ```
   ```sh
   yardr subscribe yardmaster google-chat --scope all --where type=message --where room=dm
   ```

8. **Add the app in Chat and say hello.** In Google Chat, press **New chat**,
   type the app's name and pick it for a direct message. In a space, @mention it
   and choose **Add to space**. Your first message puts a card in front of you:
   ```text
   A message reached google-chat from 1180… in channel spaces/AAAA…. Who is this?
   ```
   Pick your own name. The yard then knows you, and the message reaches the
   yardmaster.

   Nothing is posted back, so Chat may say under your message that the app did
   not respond. Ask the yardmaster whether the message arrived.

**Who is heard.** A person the yard knows is heard as themselves. For anyone
else you get the card above. Pick the yard user they are, **Someone new** (and
type their name), **Let in, once**, or **Nobody — ignore this sender**. An
ignored sender brings no more cards. To hear one again, ask the yardmaster, who
files a card for you.

**What is not heard.** Chat sends an app only the messages that mention it and
its direct messages. Slash commands, buttons, reactions, edits and deletes are
not read. Files are not fetched. A message that is only a file or a picture
arrives as `[file]`.

**If nothing arrives** and no card appears, ask the yardmaster to look at
`yardr hook list`. It shows the last call the yard refused and which value did
not match, such as the app's address or its service account email.
