package hooks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// The google-chat pack held to the design (docs/design/2026-12-09-yardr-p32z-
// google-chat.md, sections 3.1, 3.2, 3.5 and 3.8): what it declares, the
// envelope its normalize prints for each body under testdata, and a signed
// delivery through the receiver. The bodies are written from Google's field
// tables, not recorded from the service, and the tokens are the stand-in
// signer's (jwt_test.go).

const (
	googleChatJWKS = "https://www.googleapis.com/oauth2/v3/certs"
	chatAda        = "111000000000000000001"
	chatHal        = "222000000000000000002"
	chatDM         = "spaces/DMAAAAAAAAA"
	chatRoom       = "spaces/AAAAAAAAAAA"
)

// googleChatParse is the pack's declaration as the yard would read it, its
// text and its directory.
func googleChatParse(t *testing.T) (*source.Declaration, string, string) {
	t.Helper()
	dir := filepath.Join("..", "..", "packs", "google-chat")
	text, err := os.ReadFile(filepath.Join(dir, "google-chat.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := source.Parse(filepath.Join(dir, "google-chat.yaml"), text)
	if err != nil {
		t.Fatal(err)
	}
	return d, string(text), dir
}

// googleChatDecl is the declared source with its command copied as yardr
// source add copies it, and the home it was copied under.
func googleChatDecl(t *testing.T) (hooks.Declared, string) {
	t.Helper()
	needPackTools(t)
	d, _, dir := googleChatParse(t)
	home := t.TempDir()
	if err := d.CopyCommandFiles(dir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	return hooks.Declared{D: d, Home: home}, home
}

// The pack declares what sections 3.1 and 3.2 say: a hook whose deliveries
// carry a token Google signed, checked by the keys it publishes against the
// hook's address and the add-on account in the hook's file, the body's copy
// of it stripped and the message's name the delivery id; hearing by identity
// on the sender; and, since it only hears, no call, thread command or
// credential.
func TestGoogleChatPackDeclaration(t *testing.T) {
	d, _, _ := googleChatParse(t)
	if d.Name != "google-chat" || d.Base != "" || d.Credential != nil || len(d.Calls) != 0 || d.Thread != nil || d.Notify != nil {
		t.Errorf("name %q base %q credential %+v calls %d thread %+v notify %+v, want google-chat, which only hears",
			d.Name, d.Base, d.Credential, len(d.Calls), d.Thread, d.Notify)
	}
	h := d.Hook
	if h == nil {
		t.Fatal("the pack declares no hook key")
	}
	want := &source.HookJWTVerify{
		Token:    source.HookTokenAt{Header: "Authorization", Prefix: "Bearer "},
		JWKS:     googleChatJWKS,
		Issuer:   []string{"https://accounts.google.com", "accounts.google.com"},
		Audience: "{hook_url}",
		Claims:   []source.HookClaim{{Name: "email", Value: "{secret}"}, {Name: "email_verified", Value: true}},
		Strip: []string{"authorizationEventObject.systemIdToken",
			"authorizationEventObject.userIdToken", "authorizationEventObject.userOAuthToken"},
	}
	if v := h.Verify; v.Scheme != source.HookJWT || !reflect.DeepEqual(v.JWT, want) || v.Delivery.Body != "chat.messagePayload.message.name" {
		t.Errorf("verify = %+v with jwt %+v", v, v.JWT)
	}
	if h.Bodies != source.BodiesUnique || !h.Untimed || h.Challenge != nil {
		t.Errorf("bodies %q untimed %v challenge %+v, want unique, untimed, none", h.Bodies, h.Untimed, h.Challenge)
	}
	if strings.Join(h.Normalize, " ") != "google-chat/normalize" {
		t.Errorf("normalize = %q", h.Normalize)
	}
	if strings.Join(h.Keys, ",") != "channel,sender,room" {
		t.Errorf("keys = %q, want channel,sender,room", h.Keys)
	}
	if d.Hear == nil || d.Hear.Field != "sender" || d.Hear.By != source.HearByIdentity {
		t.Errorf("hear = %+v, want field sender by identity", d.Hear)
	}
	if len(d.Needs) != 1 || d.Needs[0].Program != "jq" {
		t.Errorf("needs = %+v, want jq", d.Needs)
	}
}

// Each body of section 3.8 becomes its envelope. A message is in the thread
// Chat names, from the sender's numeric id, a mention of the app written app
// beside the ids of the people mentioned, room dm for a direct message with
// the app and channel elsewhere. A message with no words is noted as a file.
// An app added to a space and a slash command are events that name nobody.
func TestGoogleChatPackNormalize(t *testing.T) {
	ad, _ := googleChatDecl(t)
	may := append(append([]string{}, store.WhereKeys...), ad.D.Hook.Keys...)
	msg := func(sender, name, space, room, message, thread, text string, mentions ...string) hooks.Envelope {
		if mentions == nil {
			mentions = []string{}
		}
		return hooks.Envelope{Source: "google-chat", Type: "message", Action: "create",
			Actor: hooks.Party{ID: sender, Name: name}, Thread: hooks.Thread{ID: space + "/threads/" + thread},
			Mentions: mentions, Text: text, Message: space + "/messages/" + message, Parent: space + "/threads/" + thread,
			Fields: map[string][]string{"channel": {space}, "sender": {sender}, "room": {room}}}
	}
	event := hooks.Envelope{Source: "google-chat", Type: "event", Mentions: []string{}}
	for name, want := range map[string]hooks.Envelope{
		"message_dm": msg(chatAda, "Ada", chatDM, "dm", "DDDD.DDDD", "DDDD", "morning — did the shed land?"),
		"mention_space": msg(chatAda, "Ada", chatRoom, "channel", "EEEE.EEEE", "EEEE",
			"@yardr can the shed land on Monday? @Hal", "app", chatHal),
		"reply_thread": msg(chatHal, "Hal", chatRoom, "channel", "EEEE.FFFF", "EEEE", "@yardr yes, Monday", "app"),
		"upload":       msg(chatAda, "Ada", chatDM, "dm", "GGGG.GGGG", "GGGG", "[file]"),
		"drive_file": msg(chatAda, "Ada", chatRoom, "channel", "IIII.IIII", "IIII",
			"@yardr the plans, for Monday", "app"),
		"no_text":        msg(chatAda, "Ada", chatDM, "dm", "LLLL.LLLL", "LLLL", "[file]"),
		"added_to_space": event,
		"slash_command":  event,
	} {
		got, err := ad.Normalize(nil, fixture(t, "google_chat_"+name+".json"))
		if err != nil {
			t.Errorf("%s: normalize: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, &want) {
			wantRaw, _ := json.MarshalIndent(want, "", "  ")
			gotRaw, _ := json.MarshalIndent(got, "", "  ")
			t.Errorf("%s:\n got %s\nwant %s", name, gotRaw, wantRaw)
		}
		for k := range got.Fields {
			if !slices.Contains(may, k) {
				t.Errorf("%s: field %q is in neither hook.keys nor store.WhereKeys", name, k)
			}
		}
	}
}

// What else an event may carry: a group chat is a channel like any space,
// since no room of group is promised; a direct message is told by its
// spaceType where singleUserBotDm is not set; a space given on the message
// alone is still the channel; the app mentioned twice is app once, and an
// annotation that is no user mention names nobody; a long text is cut; a
// body with no message is an event; and a body that is no object is refused
// with one fixed line, holding none of it.
func TestGoogleChatPackNormalizeNotes(t *testing.T) {
	ad, home := googleChatDecl(t)
	message := func(space, rest string) []byte {
		return []byte(`{"chat":{"messagePayload":{` + space + `"message":{"name":"spaces/S/messages/m","sender":{"name":"users/111"},` + rest + `}}}}`)
	}
	long := strings.Repeat("word ", 200) // 1000 characters, collapsed and cut
	const bot = `{"type":"USER_MENTION","userMention":{"user":{"name":"users/9","type":"BOT"}}}`
	for _, tc := range []struct {
		name          string
		body          []byte
		room, channel string
		text          string
		mentions      []string
	}{
		{"a group chat is a channel", message(`"space":{"name":"spaces/G","spaceType":"GROUP_CHAT"},`, `"text":"hi"`),
			"channel", "spaces/G", "hi", []string{}},
		{"a direct message by its spaceType", message(`"space":{"name":"spaces/D","spaceType":"DIRECT_MESSAGE"},`, `"text":"hi"`),
			"dm", "spaces/D", "hi", []string{}},
		{"the space on the message alone", message("", `"text":"hi","space":{"name":"spaces/S"}`),
			"channel", "spaces/S", "hi", []string{}},
		{"mentions", message(`"space":{"name":"spaces/S"},`, `"text":"x","annotations":[`+bot+`,{"type":"SLASH_COMMAND"},{"type":"RICH_LINK"},`+bot+
			`,{"type":"USER_MENTION","userMention":{"user":{"name":"users/222","type":"HUMAN"}}},{"type":"USER_MENTION"}]`),
			"channel", "spaces/S", "x", []string{"app", "222"}},
		{"a long text is cut", message(`"space":{"name":"spaces/S"},`, `"text":"`+long+`"`),
			"channel", "spaces/S", strings.TrimRight(long, " ")[:499] + "…", []string{}},
	} {
		got, err := ad.Normalize(nil, tc.body)
		if err != nil {
			t.Errorf("%s: normalize: %v", tc.name, err)
			continue
		}
		if got.Type != "message" || got.Text != tc.text || !reflect.DeepEqual(got.Mentions, tc.mentions) ||
			!reflect.DeepEqual(got.Fields["room"], []string{tc.room}) || !reflect.DeepEqual(got.Fields["channel"], []string{tc.channel}) {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	for name, body := range map[string]string{
		"a message with no name": `{"chat":{"messagePayload":{"space":{"name":"spaces/S"},"message":{"text":"hi"}}}}`,
		"a card click":           `{"chat":{"buttonClickedPayload":{"message":{"name":"spaces/S/messages/m"}}}}`,
		"a removal":              `{"chat":{"removedFromSpacePayload":{"space":{"name":"spaces/S"}}}}`,
		"nothing of chat":        `{"commonEventObject":{}}`,
	} {
		got, err := ad.Normalize(nil, []byte(body))
		if err != nil || got.Type != "event" || len(got.Fields) != 0 || got.Actor != (hooks.Party{}) {
			t.Errorf("%s: %+v, %v, want an event naming nobody", name, got, err)
		}
	}
	const marker = "MARKER-qd1r-never-printed"
	cmd := exec.Command(filepath.Join(home, "sources", ad.D.Name, ad.D.Hook.Normalize[0]))
	cmd.Stdin = strings.NewReader(`{"headers":{},"body":"` + marker + `"}`)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err == nil || !strings.Contains(out.String(), "google-chat event is not an object") || strings.Contains(out.String(), marker) {
		t.Errorf("a body that is no object: %v, %q, want the one fixed line", err, out.String())
	}
}

// A delivery signed as Chat signs one is heard from a mapped sender: a
// mention reaches the crew member who is the app by the key app, and a
// direct message reaches it whole. The same message again, with a fresh
// token, is one delivery, and no token is kept. An event that is no message
// offers no mapping card, and an unmapped sender's message is held on the
// operator's card.
func TestGoogleChatPackHearsASignedDelivery(t *testing.T) {
	needPackTools(t)
	ctx := context.Background()
	key := jwtKeys()[0]
	keys := newJWTServer(t, key)
	_, text, dir := googleChatParse(t)
	if !strings.Contains(text, googleChatJWKS) {
		t.Fatal("the declaration names no keys address to point at the stand-in")
	}
	text = strings.Replace(text, googleChatJWKS, keys.srv.URL, 1)
	d, err := source.Parse("google-chat.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := d.CopyCommandFiles(dir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	r := newDepot(t)
	r.rc = hooks.NewReceiver(r.own, home, nil)
	r.srv.Config.Handler = r.rc.Handler()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = r.st.PutSource(ctx, "google-chat.yaml", text, "me")
	must(err)
	secretFile := filepath.Join(home, "chat.secret")
	must(os.WriteFile(secretFile, []byte(jwtEmail+"\n"), 0o600))
	_, err = r.st.PutHook(ctx, store.Hook{Name: "google-chat", Source: "google-chat", SecretFile: secretFile}, "me")
	must(err)
	must(r.st.SetSetting(ctx, store.HookPublicURLSetting, jwtHooks, "me"))
	for _, user := range []string{"op", "ada"} {
		_, err = r.st.AddUser(ctx, user, "op")
		must(err)
	}
	must(r.st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	_, err = r.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster"}, "op")
	must(err)
	// Who is who, and the subscriptions, as SETUP.md has them.
	must(r.st.SetIdentity(ctx, "ada", "google-chat", store.Identity{ID: chatAda}, "op"))
	must(r.st.SetIdentity(ctx, "yardmaster", "google-chat", store.Identity{Key: "app"}, "op"))
	must(r.st.AddSubscription(ctx, "yardmaster", store.Subscription{Source: "google-chat",
		Scope: store.ScopeMentions, Where: map[string]string{"type": "message"}}, "yardmaster"))
	must(r.st.AddSubscription(ctx, "yardmaster", store.Subscription{Source: "google-chat",
		Scope: store.ScopeAll, Where: map[string]string{"type": "message", "room": "dm"}}, "yardmaster"))

	var tokens []string
	send := func(name string, at time.Time) {
		t.Helper()
		token := key.sign(t, at, func(c jwt.MapClaims) { c["aud"] = jwtHooks + "/google-chat" })
		tokens = append(tokens, token, "stand-in-user-id-token", "stand-in-user-oauth-token")
		body := bytes.ReplaceAll(fixture(t, "google_chat_"+name+".json"), []byte("stand-in-token"), []byte(token))
		if code := r.post(t, "/hooks/google-chat", body, map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}); code != 200 {
			t.Fatalf("%s: answered %d", name, code)
		}
	}
	counts := func(when string, events, inbox int) {
		t.Helper()
		page, err := r.st.Inbox(ctx, "yardmaster", 0)
		must(err)
		if got := len(r.hookEvents(t)); got != events || page.Total != inbox {
			t.Fatalf("%s: %d hook events and %d in the yardmaster's inbox, want %d and %d", when, got, page.Total, events, inbox)
		}
	}
	now := time.Now()
	send("mention_space", now)
	counts("a mention", 1, 1)
	send("mention_space", now.Add(time.Second))
	counts("the same message again", 1, 1)
	send("message_dm", now)
	counts("a direct message", 2, 2)
	for _, e := range r.hookEvents(t) {
		if got := speakerOf(t, e); got != "ada" {
			t.Errorf("speaker = %q, want ada", got)
		}
		payload, err := r.st.HookPayload(ctx, e.Seq)
		must(err)
		raw, err := json.Marshal(e)
		must(err)
		for _, token := range tokens {
			if strings.Contains(string(payload), token) || strings.Contains(string(raw), token) {
				t.Errorf("a token was kept with delivery %d", e.Seq)
			}
		}
	}

	send("added_to_space", now)
	counts("an event", 2, 2)
	if q, err := r.st.UserAsks(ctx, "op", "op"); err != nil || len(q.Open) != 0 {
		t.Fatalf("open asks after an event = %+v, %v, want none", q, err)
	}
	send("reply_thread", now)
	counts("an unmapped sender", 2, 2)
	card := heldCard(t, r, chatHal)
	if want := "A message reached google-chat from " + chatHal + " in channel " + chatRoom + ". Who is this?"; card.Question != want || card.Identity.Held != 1 {
		t.Errorf("the card asks %q holding %d, want %q holding 1", card.Question, card.Identity.Held, want)
	}
}
