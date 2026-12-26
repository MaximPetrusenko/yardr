package preview

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A link to a kept page (store.PageLink) opens on a host the edge keeps for
// the page's links alone, apart from the page's own. The edge gives that host
// in its answer to a report that says the page has a link (reportOf), so
// whoever makes a link waits here for the pass that reports it. The command,
// an approved card's carrying out and a paired device make one by the same
// function.

var (
	// LinkHostWait is how long a new link waits for its host: a pass runs each
	// second, and a call to the edge takes up to fifteen.
	LinkHostWait = 20 * time.Second
	linkHostPoll = 200 * time.Millisecond
	// linkCardHold is the longest a code card shows a link's address.
	linkCardHold = 24 * time.Hour
)

// MakePageLink makes a link to the page id as actor, and answers it with its
// address. Where the edge gives none the link is taken back and the error says
// why, so an address is answered whole or no link stands.
func MakePageLink(ctx context.Context, st store.API, id string, version, days int, actor string) (*store.PageLink, string, error) {
	if why, err := noLinkHost(ctx, st, id); err != nil {
		return nil, "", err
	} else if why == noEdge {
		return nil, "", fmt.Errorf("no link was made to page %s: %s", id, why)
	}
	made, err := st.LinkPage(ctx, id, version, days, actor)
	if err != nil {
		return nil, "", err
	}
	host, err := awaitLinkHost(ctx, st, made.Page)
	if err != nil {
		return nil, "", errors.Join(err, takeBackLink(ctx, st, &made.PageLink, actor))
	}
	return &made.PageLink, "https://" + host + "/" + made.Token, nil
}

// takeBackLink ends a link whose address nobody was told, though ctx is over.
func takeBackLink(ctx context.Context, st store.API, l *store.PageLink, actor string) error {
	_, err := st.UnlinkPage(context.WithoutCancel(ctx), l.Page, l.ID, actor)
	if err == nil || errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return fmt.Errorf("the link still stands, with nobody holding its address; end it with yardr page unlink %s %s: %w", l.Page, l.ID, err)
}

// awaitLinkHost waits for the host of the page's links, until the edge refuses
// the report that says the page has one or LinkHostWait is over. A refusal from
// before the link is waited past, since the edge may take the new report.
func awaitLinkHost(ctx context.Context, st store.API, page string) (string, error) {
	wait, stop := context.WithTimeout(ctx, LinkHostWait)
	defer stop()
	poll := time.NewTicker(linkHostPoll)
	defer poll.Stop()
	for {
		p, err := st.GetPreview(ctx, store.WatchApp(page))
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		if err == nil && p.Kind == store.PreviewKindPage && p.Bead == page {
			if p.LinkHost != "" {
				return p.LinkHost, nil
			}
			if strings.HasPrefix(p.StateDetail, refusedLinkDetail) {
				return "", fmt.Errorf("the link to page %s was taken back: %s", page, store.OneLine(p.StateDetail))
			}
		}
		select {
		case <-poll.C:
		case <-wait.Done():
			if ctx.Err() != nil {
				return "", fmt.Errorf("the link to page %s was taken back: %w", page, ctx.Err())
			}
			why, err := noLinkHost(ctx, st, page)
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("the link to page %s was taken back: %s", page, why)
		}
	}
}

const noEdge = "this yard is connected to no edge, which gives a link its address (yardr edge connect)"

// noLinkHost is why the page id has no host for its links.
func noLinkHost(ctx context.Context, st store.API, id string) (string, error) {
	settings, err := st.Settings(ctx)
	if err != nil {
		return "", err
	}
	if _, connected, err := store.EdgeOf(settings); err != nil {
		return "", err
	} else if !connected {
		return noEdge, nil
	}
	if p, err := st.GetPreview(ctx, store.WatchApp(id)); err == nil && isRefusal(p.StateDetail) {
		return store.OneLine(p.StateDetail), nil
	}
	return fmt.Sprintf("the edge gave no address for the page's links in %s", LinkHostWait), nil
}

// DeviceLinks are the calls a paired device makes on a page's outside links.
// The listener serves them by the names Methods gives (internal/rpc cannot
// import this package, so the server hands them in), and each holds one rule
// before it reads, makes or ends a link (mayLink).
type DeviceLinks struct {
	Store store.API
	// Seen answers a page the calling user cannot read as not found.
	Seen func(ctx context.Context, page string) error
}

// Methods are the calls by name, each taking the arguments rpc.Calls names.
func (d DeviceLinks) Methods() map[string]any {
	return map[string]any{"LinksOfPage": d.linksOf, "MakePageLink": d.makeLink, "EndPageLink": d.endLink}
}

// mayLink is the id of the page a call names, once the caller can read it, it
// is a page and actor may link it (store.ActLinkPage). LinkPage holds its own
// write to that rule; a read of the links and their end are held to it here
// alone. The read check comes first, so that another's page answers as missing
// and not in words that tell of it, and the bead is read before the rule, so
// that an empty id is refused as naming no bead: PageLinks reads it as every
// page.
func (d DeviceLinks) mayLink(ctx context.Context, id, actor string) (string, error) {
	if err := d.Seen(ctx, id); err != nil {
		return "", err
	}
	b, err := d.Store.GetBead(ctx, id)
	if err != nil {
		return "", err
	} else if b.Type != store.TypePage {
		return "", fmt.Errorf("bead %s is a %s, not a page", b.ID, b.Type)
	}
	return b.ID, d.Store.May(ctx, actor, store.ActLinkPage, store.Object{Kind: store.KindBead, Name: b.ID, Whose: b.Originator})
}

// linksOf is the links that stand on the page, first made first.
func (d DeviceLinks) linksOf(ctx context.Context, page, actor string) ([]store.PageLink, error) {
	id, err := d.mayLink(ctx, page, actor)
	if err != nil {
		return nil, err
	}
	return d.Store.PageLinks(ctx, id)
}

// DeviceLink is a link as the device that made it is answered, with its
// address, which is told this once. Printed, it names the link alone: whoever
// holds the address reads the page, so no log may take it.
type DeviceLink struct {
	store.PageLink
	Address string `json:"address"`
}

func (l DeviceLink) String() string   { return "page link " + l.ID }
func (l DeviceLink) GoString() string { return l.String() }

// makeLink is MakePageLink for a device, for store.PageLinkDays unless the call
// says. The rule is held first, so that a refusal is in its own words and not
// with the command LinkPage's refusal offers a pane.
func (d DeviceLinks) makeLink(ctx context.Context, page string, version, days int, actor string) (*DeviceLink, error) {
	id, err := d.mayLink(ctx, page, actor)
	if err != nil {
		return nil, err
	}
	if days == 0 {
		days = store.PageLinkDays
	}
	link, address, err := MakePageLink(ctx, d.Store, id, version, days, actor)
	if err != nil {
		return nil, err
	}
	return &DeviceLink{*link, address}, nil
}

// endLink ends the link of the page and answers it. An empty link is refused
// before the store is asked to, since UnlinkPage reads it as every link of the
// page.
func (d DeviceLinks) endLink(ctx context.Context, page, link, actor string) (*store.PageLink, error) {
	id, err := d.mayLink(ctx, page, actor)
	if err != nil {
		return nil, err
	}
	if link == "" {
		return nil, errors.New("no link is named")
	}
	ended, err := d.Store.UnlinkPage(ctx, id, link, actor)
	if err != nil {
		return nil, err
	}
	return &ended[0], nil
}

// CarryPageLink makes the link the approved card rec asks for, as its
// approver, and shows them its address on a code card of the same bead. It
// answers what the run card reads, which names the link and never its address,
// or why it failed, and then no link stands. ctx is the server's life, for
// which the code card's address is held.
func CarryPageLink(ctx context.Context, st *store.Store, rec *store.Carry, log *slog.Logger) (result, failure string) {
	page, version, days := store.PageLinkOf(rec.Argv)
	link, address, err := MakePageLink(ctx, st, page, version, days, rec.Actor)
	if err != nil {
		return "", err.Error()
	}
	ends := link.Expires.Local().Format("2 Jan 2006")
	undo := fmt.Sprintf("yardr page unlink %s %s", link.Page, link.ID)
	seq, err := st.AddAsk(ctx, rec.Bead, store.Ask{
		Question: "Copy the link to page " + link.Page,
		To:       rec.Actor,
		Context: []string{
			"Anyone who has it can read the page until " + ends + ".",
			"If your phone shows no address here, do not press Done there: read it in footplate on a computer or in the web view.",
			"If it is gone, take the link back (" + undo + ") and ask for a new one.",
		},
		Options:   []store.AskOption{{Label: "Done", Consequence: "the yard forgets the address; the link stands until it ends"}},
		ShowsCode: true,
	}, "yard")
	if err != nil {
		return "", errors.Join(fmt.Errorf("the link was taken back, since no card could show its address: %w", err), takeBackLink(ctx, st, link, rec.Actor)).Error()
	}
	go holdAddress(ctx, st, rec.Bead, seq, address, log)
	return fmt.Sprintf("link %s to page %s stands until %s; its address is on a card of its own, ask %d. Take it back with: %s", link.ID, link.Page, ends, seq, undo), ""
}

// holdAddress shows address on the code card seq until the card is answered or
// linkCardHold has passed, and then takes back a card that still stands. A
// server that stops forgets it with its memory.
func holdAddress(ctx context.Context, st *store.Store, bead string, seq uint64, address string, log *slog.Logger) {
	held, stop := context.WithTimeout(ctx, linkCardHold)
	defer stop()
	go func() {
		if awaitAnswered(held, st, bead, seq) {
			stop()
		}
	}()
	err := st.ShowLoginCode(held, bead, seq, address)
	if errors.Is(held.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		err = st.TakeBackAsk(ctx, bead, seq, "the address was shown for a day", "yard")
	}
	if err != nil && held.Err() == nil {
		log.Warn("preview: a page link's address is not shown", "bead", bead, "ask", seq, "err", err)
	}
}

// awaitAnswered waits until the ask seq on bead stands no more, and reports
// whether it saw that before ctx ended.
func awaitAnswered(ctx context.Context, st *store.Store, bead string, seq uint64) bool {
	for ctx.Err() == nil {
		head, err := st.Head(ctx)
		if err != nil {
			return false
		}
		// Subscribed before the ask is read, so an answer is behind one of them.
		events, err := st.Subscribe(ctx, head)
		if err != nil {
			return false
		}
		if !askStands(ctx, st, bead, seq) {
			return ctx.Err() == nil
		}
		for e := range events {
			if e.Bead != nil && *e.Bead == bead && !askStands(ctx, st, bead, seq) {
				return ctx.Err() == nil
			}
		}
	}
	return false
}

// askStands reports whether the ask waits for its answer. An ask that cannot
// be read counts as standing, since LoginCode refuses one that does not.
func askStands(ctx context.Context, st *store.Store, bead string, seq uint64) bool {
	notes, err := st.Notes(ctx, bead)
	if err != nil {
		return !errors.Is(err, store.ErrNotFound)
	}
	for _, r := range store.ResolveAsks(notes, time.Now()) {
		if r.Note.Seq == seq {
			return r.State == store.AskOpen || r.State == store.AskAside
		}
	}
	return false
}

// serveShared serves the preview link's path /shared/<app>/<token>: the edge's
// request for whoever holds a link's address, with no presenter and nothing
// read of one. The token alone lets it in, held on every request to the yard's
// record, so one taken back or run out is refused at once whatever the edge
// believes. It answers the version the link is for, inert. Anything else is
// the 404 of a page that does not exist, and no log line holds the path.
func (s *Supervisor) serveShared(w http.ResponseWriter, r *http.Request, path string) {
	app, token, _ := strings.Cut(path, "/")
	if app == "" || store.CheckPreviewApp(app) != nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	p, err := s.Store.GetPreview(ctx, app)
	if err != nil || p.Kind != store.PreviewKindPage {
		http.NotFound(w, r)
		return
	}
	link, err := s.Store.OpenPageLink(ctx, p.Bead, token)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rest := ""
	if link.Version > 0 {
		rest = fmt.Sprintf("v/%d/", link.Version)
	}
	s.servePreviewPage(w, r, p, rest, true)
}
