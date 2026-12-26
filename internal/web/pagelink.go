package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/store"
)

// /pages/<id> lists a page's links (store.PageLink) for whoever may link it,
// its originator and the operators, who take one back there and, behind a
// gateway, make one.

// linkDay is how the day a link ends is written.
const linkDay = "2 Jan 2006"

// mayLink reports whether the request's user is shown the links of the page b
// and changes them: whoever the yard's policy lets link it (ActLinkPage).
// LinkPage holds its own write to that rule, and UnlinkPage asks nobody, so
// for a link taken back here this is the only judge.
func (s *Server) mayLink(ctx context.Context, b *store.Bead) bool {
	as := s.acting(ctx)
	return as != "" && s.st.May(ctx, as, store.ActLinkPage, store.Object{Kind: store.KindBead, Name: b.ID, Whose: b.Originator}) == nil
}

// LinkShows is what a link opens, as its row says it.
func (p PageViewer) LinkShows(l store.PageLink) string {
	if l.Version == 0 {
		return "the current version"
	}
	return fmt.Sprintf("version %d alone", l.Version)
}

// LinkEnds is the day a link ends.
func (p PageViewer) LinkEnds(l store.PageLink) string { return l.Expires.Local().Format(linkDay) }

// LinkVersionID and LinkDaysID are the ids of the form's choices, by which a
// page that reads itself again keeps them (hx-preserve). The first counts the
// versions, whose list the choice holds.
func (p PageViewer) LinkVersionID() string {
	return elementID("page-link-version", p.ID, strconv.Itoa(p.Version))
}
func (p PageViewer) LinkDaysID() string { return elementID("page-link-days", p.ID) }

// LinkDays and MaxLinkDays are the days a link stands unless its maker says,
// and the most it may.
func (p PageViewer) LinkDays() int    { return store.PageLinkDays }
func (p PageViewer) MaxLinkDays() int { return store.MaxPageLinkDays }

// PageLinkMade is the answer to Make a link: the link and its address, which
// the yard keeps only a hash of and so cannot say again.
type PageLinkMade struct {
	Page    string         `json:"page"`
	Title   string         `json:"title"`
	Link    store.PageLink `json:"link"`
	Address string         `json:"address"`
}

func (p PageLinkMade) Self() string { return "/pages/" + url.PathEscape(p.Page) }
func (p PageLinkMade) Ends() string { return p.Link.Expires.Local().Format(linkDay) }

// handlePageLinkPost takes the two link writes of /pages/<id> to the page b:
// unlink, which takes one link back and lands on the page, and link, which
// makes one and answers with its address. A refusal redraws the page.
func (s *Server) handlePageLinkPost(w http.ResponseWriter, r *http.Request, b *store.Bead, action string) {
	ctx := r.Context()
	switch {
	case !s.mayLink(ctx, b):
		s.pageAgain(w, r, b.ID, "only the page's originator or an operator makes and takes back its links")
	case action == "unlink":
		s.unlinkPage(w, r, b)
	default:
		s.linkPage(w, r, b)
	}
}

func (s *Server) unlinkPage(w http.ResponseWriter, r *http.Request, b *store.Bead) {
	ctx := r.Context()
	// The store reads an empty id as every link of the page.
	link := r.PostFormValue("link")
	if link == "" {
		s.pageAgain(w, r, b.ID, "no link is named to take back")
		return
	}
	if _, err := s.st.UnlinkPage(ctx, b.ID, link, s.acting(ctx)); err != nil {
		s.pageAgain(w, r, b.ID, err.Error())
		return
	}
	redirect(w, r, "/pages/"+url.PathEscape(b.ID))
}

// linkPage makes a link, which only a view behind a gateway does: its signed
// token says who the person is. On a view with --as, whoever reads the view's
// token file acts as its user, and an agent on the machine runs as the same
// system user, so a link made there would pass round the rule that no agent
// makes one.
//
// The address is in this answer alone: it is written to no log, redirect,
// event or note.
func (s *Server) linkPage(w http.ResponseWriter, r *http.Request, b *store.Bead) {
	ctx := r.Context()
	if s.jwt == nil {
		s.pageAgain(w, r, b.ID, "this view makes no link: make one with yardr page link, or on a card")
		return
	}
	version, err := strconv.Atoi(r.PostFormValue("version"))
	if err != nil {
		s.pageAgain(w, r, b.ID, fmt.Sprintf("%q is no version of the page", r.PostFormValue("version")))
		return
	}
	days, err := strconv.Atoi(r.PostFormValue("days"))
	if err != nil {
		s.pageAgain(w, r, b.ID, fmt.Sprintf("a link to a page stands for 1 to %d days, not %q", store.MaxPageLinkDays, r.PostFormValue("days")))
		return
	}
	link, address, err := preview.MakePageLink(ctx, s.st, b.ID, version, days, s.acting(ctx))
	if err != nil {
		s.pageAgain(w, r, b.ID, err.Error())
		return
	}
	// The answer has no live leaf: reading /pages/<id> again at the next event
	// would wipe the address, which is shown this once.
	s.respond(w, r, Page{Template: "pagelink", Kind: "bead", Title: b.Title, stream: "seq",
		Data: PageLinkMade{Page: b.ID, Title: b.Title, Link: *link, Address: address}})
}
