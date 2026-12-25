package store_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// linkYard is a yard of the operator jo and the users ada and bob, with a page
// of ada's that has two versions.
func linkYard(t *testing.T) (store.API, *store.Store, string) {
	t.Helper()
	api, s := storetest.NewOwned(t)
	ctx := context.Background()
	if err := api.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"ada", "bob"} {
		if _, err := api.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	page := store.NewPage{Title: "September", For: "ada"}
	for _, text := range []string{"one", "two"} {
		ref := putHTML(t, api, ctx, text)
		page.Files = []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}
		pub, err := api.PublishPage(ctx, page, "jo")
		if err != nil {
			t.Fatal(err)
		}
		page = store.NewPage{ID: pub.Bead.ID}
	}
	return api, s, page.ID
}

// A link is the page's originator's or an operator's to make, for 1 to 30 days
// and of a version the page has. Its token has the one form the edge passes on
// (43 characters of base64url with no padding), and the yard answers it once:
// no list, event or record holds it. Anyone in the yard takes a link back, and
// one is gone with its page.
func TestPageLinkMadeListedAndTakenBack(t *testing.T) {
	t.Parallel()
	api, s, page := linkYard(t)
	ctx := context.Background()

	for _, c := range []struct {
		who           string
		version, days int
		want          string
	}{
		{"bob", 0, 7, "linking page " + page + " is ada's or "},
		{"some-agent", 0, 7, "linking page " + page + " is ada's or "},
		{"ada", 0, 31, "a link to a page stands for 1 to 30 days, not 31"},
		{"ada", 0, 0, "not 0"},
		{"ada", 3, 7, "has no version 3: it has 2 versions"},
		{"ada", -1, 7, "has no version -1"},
	} {
		if l, err := api.LinkPage(ctx, page, c.version, c.days, c.who); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("LinkPage of version %d for %d days by %s = %+v, %v, want %q", c.version, c.days, c.who, l, err, c.want)
		}
	}
	work, err := api.CreateBead(ctx, store.NewBead{Title: "work"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.LinkPage(ctx, work.ID, 0, 7, "jo"); err == nil || !strings.Contains(err.Error(), "not a page") {
		t.Errorf("LinkPage of a bead of work = %v", err)
	}
	if links, err := api.PageLinks(ctx, ""); err != nil || len(links) != 0 {
		t.Fatalf("the refused links left %+v, %v", links, err)
	}

	var made []*store.NewPageLink
	for _, c := range []struct {
		who           string
		version, days int
	}{{"ada", 0, 7}, {"jo", 1, 30}} {
		l, err := api.LinkPage(ctx, page, c.version, c.days, c.who)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(l.Token) {
			t.Errorf("the token %q is not 43 characters of base64url", l.Token)
		}
		if len(l.ID) != 8 || l.Page != page || l.Version != c.version || l.By != c.who || !l.Expires.Equal(l.At.AddDate(0, 0, c.days)) {
			t.Errorf("the link = %+v", l.PageLink)
		}
		if got, err := s.OpenPageLink(ctx, page, l.Token); err != nil || got.ID != l.ID {
			t.Errorf("OpenPageLink = %+v, %v", got, err)
		}
		made = append(made, l)
	}
	for name, c := range map[string][2]string{"another page": {work.ID, made[0].Token}, "a wrong token": {page, made[0].Token[1:] + "A"}, "no token": {page, ""}, "its hash": {page, made[0].ID}} {
		if l, err := s.OpenPageLink(ctx, c[0], c[1]); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s opened %+v, %v", name, l, err)
		}
	}
	links, err := api.PageLinks(ctx, page)
	if err != nil || len(links) != 2 || links[0].ID != made[0].ID || links[1].ID != made[1].ID {
		t.Fatalf("PageLinks = %+v, %v", links, err)
	}

	if ended, err := api.UnlinkPage(ctx, page, made[1].ID, "some-agent"); err != nil || len(ended) != 1 || ended[0].ID != made[1].ID {
		t.Fatalf("an agent's UnlinkPage = %+v, %v", ended, err)
	}
	if _, err := s.OpenPageLink(ctx, page, made[1].Token); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a link taken back opens: %v", err)
	}
	if _, err := api.UnlinkPage(ctx, page, made[1].ID, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a second UnlinkPage = %v", err)
	}
	evs, err := api.Events(ctx, page, 100)
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, e := range evs {
		if e.Kind == "page_linked" || e.Kind == "page_unlinked" {
			told = append(told, e.Kind+" "+e.Actor+" "+e.Data["link"].(string))
			if e.Data["expires"] == nil || e.Data["version"] == nil {
				t.Errorf("%s says %v", e.Kind, e.Data)
			}
		}
	}
	if want := "page_linked ada " + made[0].ID + ",page_linked jo " + made[1].ID + ",page_unlinked some-agent " + made[1].ID; strings.Join(told, ",") != want {
		t.Errorf("the events say %q, want %q", strings.Join(told, ","), want)
	}
	raw, err := json.Marshal([]any{evs, links})
	if err != nil || strings.Contains(string(raw), made[0].Token) || strings.Contains(string(raw), made[1].Token) {
		t.Errorf("a token is in the events or the list (%v): %s", err, raw)
	}

	if err := api.ErasePage(ctx, page, "ada"); err != nil {
		t.Fatal(err)
	}
	if links, err := api.PageLinks(ctx, ""); err != nil || len(links) != 0 {
		t.Errorf("the erased page's links = %+v, %v", links, err)
	}
	if _, err := s.OpenPageLink(ctx, page, made[0].Token); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a link of the erased page opens: %v", err)
	}
}

// A page's first link drops the link host its row held, which the edge may
// have ended with the links before it; another link of a linked page keeps it.
func TestPageLinkForgetsTheHostOfEndedLinks(t *testing.T) {
	t.Parallel()
	api, s, page := linkYard(t)
	ctx, app := context.Background(), store.WatchApp(page)
	host := "s-1.preview.example.net"
	for _, want := range []string{"", host} {
		if _, err := s.UpdatePreview(ctx, app, store.PreviewUpdate{LinkHost: &host}); err != nil {
			t.Fatal(err)
		}
		if _, err := api.LinkPage(ctx, page, 0, 7, "ada"); err != nil {
			t.Fatal(err)
		}
		if p, err := api.GetPreview(ctx, app); err != nil || p.LinkHost != want {
			t.Errorf("the row's link host = %+v, %v, want %q", p, err, want)
		}
	}
}

// A link opens nothing from the moment it ends, with no prune in between, and
// is on no list. Prune then deletes its record, and leaves one that stands.
func TestPageLinkEnds(t *testing.T) {
	// Sequential: the clock is the package's.
	api, s, page := linkYard(t)
	ctx := context.Background()
	week, err := api.LinkPage(ctx, page, 0, 7, "ada")
	if err != nil {
		t.Fatal(err)
	}
	month, err := api.LinkPage(ctx, page, 0, 30, "ada")
	if err != nil {
		t.Fatal(err)
	}
	at := week.Expires.Add(-time.Second)
	store.SetClockForTest(func() time.Time { return at })
	t.Cleanup(func() { store.SetClockForTest(time.Now) })
	if _, err := s.OpenPageLink(ctx, page, week.Token); err != nil {
		t.Fatalf("a second before its end: %v", err)
	}
	at = week.Expires
	if _, err := s.OpenPageLink(ctx, page, week.Token); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("at its end the link opens: %v", err)
	}
	if links, err := api.PageLinks(ctx, page); err != nil || len(links) != 1 || links[0].ID != month.ID {
		t.Errorf("PageLinks after one ended = %+v, %v", links, err)
	}
	if n := s.PageLinkRecords(t); n != 2 {
		t.Fatalf("%d records before the prune, want 2", n)
	}
	if _, err := api.Prune(ctx, store.Retention{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if n := s.PageLinkRecords(t); n != 1 {
		t.Errorf("%d records after the prune, want the one that stands", n)
	}
	if _, err := s.OpenPageLink(ctx, page, month.Token); err != nil {
		t.Errorf("the link that stands: %v", err)
	}
}

// A crew member proposes a link on a card, which the operator approves; from
// a crew member's pane, whatever --actor says, a link is neither made nor its
// card approved or declined, and the refusal names the command for the person.
func TestPageLinkCard(t *testing.T) {
	t.Parallel()
	_, s, page := linkYard(t)
	ctx := context.Background()
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "jo"); err != nil {
		t.Fatal(err)
	}
	work, err := s.CreateBead(ctx, store.NewBead{Title: "work"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	propose := func(command string) (uint64, error) {
		return s.AddAsk(ctx, work.ID, store.Ask{Question: "Link it?", To: "jo", Context: []string{"a reader outside asked"},
			Run: &store.AskRun{Argv: []string{command}}}, "yardmaster")
	}
	if _, err := propose("page link " + page); err == nil || !strings.Contains(err.Error(), "this yard is connected to no edge") {
		t.Errorf("a card on a yard with no edge = %v", err)
	}
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.EdgeSetting, store.Edge{URL: "https://edge.example.net", Key: store.Public(key), Handle: "jo", Name: "mac"}.String(), "jo"); err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]string{
		"page link " + page + " --for 31":        "1 to 30 days, not 31",
		"page link " + page + " --version 3":     "has no version 3",
		"page link " + page + " --version 0":     "--version is a number from 1",
		"page link " + page + " --for 2 --for 3": "--for once",
		"page link":                              "one page, not 0 words",
		"page link " + work.ID:                   "not a page",
		"page link " + page + " --version one":   "--version is a number from 1",
	} {
		if _, err := propose(command); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("asking %q = %v, want %q", command, err, want)
		}
	}
	card := func(seq uint64) store.AskRun {
		t.Helper()
		notes, err := s.Notes(ctx, work.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range store.ResolveAsks(notes, time.Now()) {
			if r.Note.Seq == seq {
				return *r.Ask.Run
			}
		}
		t.Fatalf("no ask %d", seq)
		return store.AskRun{}
	}
	follows, err := propose("page link " + page + " --for 7")
	if err != nil {
		t.Fatal(err)
	}
	run, does := card(follows), strings.Join(card(follows).Does, "\n")
	if strings.Join(run.Argv, " ") != "page link "+page || run.Back != "yardr page unlink "+page {
		t.Errorf("the card's command is %v, taken back with %q", run.Argv, run.Back)
	}
	for _, want := range []string{page, `"September"`, "follows the current version", time.Now().AddDate(0, 0, 7).Format("2 Jan 2006"),
		"Anyone who has the address can read the page", "can keep a copy", "Cloudflare, in front of the edge, sees it whole"} {
		if !strings.Contains(does, want) {
			t.Errorf("the card does not say %q:\n%s", want, does)
		}
	}
	pinned, err := propose("page link " + page + " --version 1")
	if err != nil {
		t.Fatal(err)
	}
	if does := strings.Join(card(pinned).Does, "\n"); !strings.Contains(does, "shows version 1 alone") {
		t.Errorf("the card of a pinned link says:\n%s", does)
	}

	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	if err := s.CrewStartedFor(ctx, "yardmaster", "", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	pane := store.WithCaller(ctx, me)
	if _, err := s.LinkPage(pane, page, 2, 9, "jo"); err == nil || !strings.HasSuffix(err.Error(), ". For them to run: yardr page link "+page+" --version 2 --for 9") {
		t.Errorf("LinkPage from the yardmaster's pane as jo = %v", err)
	}
	if _, err := s.ApproveAsk(pane, work.ID, pinned, "jo", true, nil, 0); err == nil {
		t.Error("a crew member's pane approved the card")
	}
	if err := s.DeclineAsk(pane, work.ID, pinned, "no", "jo"); err == nil {
		t.Error("a crew member's pane declined the card")
	}
	if links, err := s.PageLinks(ctx, ""); err != nil || len(links) != 0 {
		t.Errorf("the refusals left %+v, %v", links, err)
	}

	// The approval waits for the server, and one of a page that changed since
	// is refused.
	done, err := s.ApproveAsk(ctx, work.ID, pinned, "jo", true, nil, 0)
	if err != nil || done.Result != "approved, to be carried out" {
		t.Fatalf("the approval = %+v, %v", done, err)
	}
	ref := putHTML(t, s, ctx, "three")
	if _, err := s.PublishPage(ctx, store.NewPage{ID: page, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveAsk(ctx, work.ID, follows, "jo", true, nil, 0); err == nil || !strings.Contains(err.Error(), "another title, originator or versions") {
		t.Errorf("the approval of a card whose page changed = %v", err)
	}
}
