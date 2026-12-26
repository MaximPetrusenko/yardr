package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// devices is newMembers' yard behind the listener's handler, with the page
// link calls handed in as the server hands them in: ada the operator, cy the
// originator of the page and bob a member, each with a device. The listener,
// the store and the supervisor all log to members.log.
type devices struct {
	*members
	h      http.Handler
	tokens map[string]string
}

func newDevices(t *testing.T) *devices {
	t.Helper()
	m := newMembers(t)
	log := slog.New(slog.NewTextHandler(m.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	users := rpc.NewUserServer(m.st, func(context.Context) string { return "south" }, log)
	users.SetPageLinks(DeviceLinks{Store: m.st, Seen: users.CheckBeadPage}.Methods())
	d := &devices{members: m, h: users.Handler(), tokens: map[string]string{}}
	for _, name := range []string{"ada", "bob", "cy"} {
		dev, err := m.st.AddDevice(context.Background(), name, name+"-phone", "ada")
		must(t, err)
		d.tokens[name] = dev.Token
	}
	return d
}

// answered is what the listener answers the call of user's device: its result,
// or the code and the words of its refusal.
func (d *devices) answered(t *testing.T, user, method, body string) (result []byte, refusal string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/user/call/"+method, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+d.tokens[user])
	w := httptest.NewRecorder()
	d.h.ServeHTTP(w, r)
	var reply struct {
		Result json.RawMessage
		Error  *struct{ Code, Message string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s's %s %s = %d %s", user, method, body, w.Code, w.Body)
	}
	if reply.Error != nil {
		return nil, reply.Error.Code + ": " + reply.Error.Message
	}
	return reply.Result, ""
}

// ok is a call that is answered, read into into, and its answer as it was sent.
func (d *devices) ok(t *testing.T, user, method, body string, into any) string {
	t.Helper()
	result, refusal := d.answered(t, user, method, body)
	if refusal != "" {
		t.Fatalf("%s's %s %s is refused: %s", user, method, body, refusal)
	}
	must(t, json.Unmarshal(result, into))
	return string(result)
}

// keepsNo fails t where an event, a note of the page or a log line holds one of
// the tokens.
func (d *devices) keepsNo(t *testing.T, tokens ...string) {
	t.Helper()
	ctx := context.Background()
	events, err := d.st.EventsSince(ctx, 0, 1000)
	must(t, err)
	notes, err := d.st.Notes(ctx, d.page)
	must(t, err)
	kept, err := json.Marshal([]any{events, notes})
	must(t, err)
	for _, token := range tokens {
		if strings.Contains(string(kept), token) || strings.Contains(d.log.String(), token) {
			t.Errorf("a token is kept:\n%s\n%s", kept, d.log.String())
		}
	}
}

// The operator's device and that of the page's originator each make a link,
// whose address opens the page and is told in that answer alone. The links are
// listed first made first, with no token, and one is ended alone.
func TestDeviceMakesListsAndEndsPageLinks(t *testing.T) {
	t.Parallel()
	d := newDevices(t)
	d.connect(t)
	d.supervise(t)
	ctx := context.Background()
	page := `"page":"` + d.page + `"`

	var listed []store.PageLink
	if raw := d.ok(t, "cy", "LinksOfPage", "{"+page+"}", &listed); raw != "[]" {
		t.Errorf("LinksOfPage of a page with no link = %s, want []", raw)
	}
	var ids, tokens []string
	for _, c := range []struct {
		user, args    string
		version, days int
	}{
		{"ada", "", 0, store.PageLinkDays},
		{"cy", `,"version":1,"days":30`, 1, 30},
	} {
		var made DeviceLink
		d.ok(t, c.user, "MakePageLink", "{"+page+c.args+"}", &made)
		u, err := url.Parse(made.Address)
		must(t, err)
		token := strings.TrimPrefix(u.Path, "/")
		if got, err := d.st.OpenPageLink(ctx, d.page, token); err != nil || got.ID != made.ID || u.Scheme != "https" {
			t.Errorf("%s's address %s opens %+v, %v", c.user, made.Address, got, err)
		}
		if made.Page != d.page || made.By != c.user || made.Version != c.version || !made.Expires.Equal(made.At.AddDate(0, 0, c.days)) {
			t.Errorf("%s made %+v, want version %d for %d days", c.user, made.PageLink, c.version, c.days)
		}
		if printed := fmt.Sprintf("%v %+v %#v", made, &made, made); strings.Contains(printed, token) {
			t.Errorf("a link prints its token: %s", printed)
		}
		ids, tokens = append(ids, made.ID), append(tokens, token)
	}

	raw := d.ok(t, "cy", "LinksOfPage", "{"+page+"}", &listed)
	if len(listed) != 2 || listed[0].ID != ids[0] || listed[1].ID != ids[1] {
		t.Errorf("LinksOfPage = %s, want %v in that order", raw, ids)
	}
	if strings.Contains(raw, tokens[0]) || strings.Contains(raw, tokens[1]) {
		t.Errorf("LinksOfPage tells a token: %s", raw)
	}

	var ended store.PageLink
	d.ok(t, "cy", "EndPageLink", "{"+page+`,"link":"`+ids[0]+`"}`, &ended)
	if ended.ID != ids[0] || ended.By != "ada" {
		t.Errorf("EndPageLink = %+v, want %s", ended, ids[0])
	}
	if _, err := d.st.OpenPageLink(ctx, d.page, tokens[0]); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the ended link opens: %v", err)
	}
	if _, err := d.st.OpenPageLink(ctx, d.page, tokens[1]); err != nil {
		t.Errorf("the other link does not open: %v", err)
	}
	d.ok(t, "ada", "LinksOfPage", "{"+page+"}", &listed)
	if len(listed) != 1 || listed[0].ID != ids[1] {
		t.Errorf("after one ended, LinksOfPage = %+v, want %s", listed, ids[1])
	}
	d.keepsNo(t, tokens...)
}

// Every call holds the rule of a link's making before it reads, makes or ends
// one, and a refusal changes nothing.
func TestDevicePageLinksAreRefused(t *testing.T) {
	t.Parallel()
	d := newDevices(t)
	// Connected, so that a refusal is for what is wrong and not for want of an
	// edge; no supervisor runs, so a link that is let through waits and fails.
	d.connect(t)
	ctx := context.Background()
	standing := d.linkTo(t, d.page, 0)
	task, err := d.st.CreateBead(ctx, store.NewBead{Title: "work"}, "ada")
	must(t, err)
	d.share(t, true)

	// each is the three calls on the page id, by one user, each refused in
	// words that hold want.
	each := func(user, id, extra, want string) {
		t.Helper()
		for method, args := range map[string]string{
			"LinksOfPage":  "",
			"MakePageLink": "",
			"EndPageLink":  `,"link":"` + standing.ID + `"`,
		} {
			body := `{"page":"` + id + `"` + args + extra + `}`
			if _, refusal := d.answered(t, user, method, body); !strings.Contains(refusal, want) {
				t.Errorf("%s's %s %s = %q, want %q", user, method, body, refusal, want)
			}
		}
	}
	each("bob", d.page, "", "linking page "+d.page+" is cy's or")
	d.share(t, false)
	each("bob", d.page, "", "not-found: bead "+d.page+": not found")
	each("cy", "", "", "not-found: ")
	each("cy", task.ID, "", "bead "+task.ID+" is a task, not a page")
	each("cy", d.page, `,"actor":"ada"`, `this device calls as cy: "actor" is cy or left out`)

	for _, c := range []struct{ method, args, want string }{
		{"EndPageLink", "", "no link is named"},
		{"EndPageLink", `,"link":""`, "no link is named"},
		{"EndPageLink", `,"link":"nosuch"`, "not-found: page " + d.page + " has no link nosuch that stands"},
		{"MakePageLink", `,"days":31`, "stands for 1 to 30 days, not 31"},
		{"MakePageLink", `,"days":-1`, "stands for 1 to 30 days, not -1"},
		{"MakePageLink", `,"version":9`, "has no version 9"},
	} {
		body := `{"page":"` + d.page + `"` + c.args + `}`
		if _, refusal := d.answered(t, "cy", c.method, body); !strings.Contains(refusal, c.want) {
			t.Errorf("cy's %s %s = %q, want %q", c.method, body, refusal, c.want)
		}
	}

	if links, err := d.st.PageLinks(ctx, ""); err != nil || len(links) != 1 || links[0].ID != standing.ID {
		t.Errorf("links = %+v, %v, want the one that stood", links, err)
	}
}

// With no edge there is no host for an address, so the call says so and no link
// stands.
func TestDevicePageLinkNeedsAnEdge(t *testing.T) {
	t.Parallel()
	d := newDevices(t)
	body := `{"page":"` + d.page + `"}`
	if _, refusal := d.answered(t, "cy", "MakePageLink", body); !strings.Contains(refusal, "this yard is connected to no edge") {
		t.Errorf("MakePageLink with no edge = %q", refusal)
	}
	if links, err := d.st.PageLinks(context.Background(), ""); err != nil || len(links) != 0 {
		t.Errorf("links = %+v, %v, want none", links, err)
	}
}
