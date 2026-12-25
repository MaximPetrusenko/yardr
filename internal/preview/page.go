package preview

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"yardr.dev/yardr/internal/presenter"
	"yardr.dev/yardr/internal/store"
)

// A kept page (store.PreviewKindPage) is a preview that runs nothing, as a
// watch is: the edge gives it a host of its own, and the supervisor answers
// there with the page's versions. Its row is the store's, made when the page
// is published and gone with it, so nothing here starts, ends or reaps it.

// PageServer answers a request on a kept page's row: page is the page's bead,
// and rest the path past the app. inert is set for a member's read on the
// member path and for a link's, which are answered with the page's scripts
// off, as a device shows it; the owner's on /preview/ runs. The server builds it from
// internal/web (KeptPageHandler), where the policies a page runs under are.
type PageServer func(w http.ResponseWriter, r *http.Request, page, rest string, inert bool)

// WithPages gives the supervisor, before it runs, what answers its kept pages'
// rows, and returns it.
func (s *Supervisor) WithPages(pages PageServer) *Supervisor {
	s.pages = pages
	return s
}

// PageAddress is the host the edge gave the kept page id, from the row its
// address is served from, and where there is none, why, in the words the
// Previews page's card uses: the yard is connected to no edge, or the edge has
// not answered yet, with its refusal after that where it refused. A row that
// another preview's name holds is not the page's and reads as no row.
func PageAddress(ctx context.Context, st store.API, id string) (host, why string, err error) {
	p, err := st.GetPreview(ctx, store.WatchApp(id))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", "", err
	}
	if err != nil || p.Kind != store.PreviewKindPage || p.Bead != id {
		p = &store.Preview{}
	}
	if p.Host != "" {
		return p.Host, "", nil
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return "", "", err
	}
	if _, connected, err := store.EdgeOf(settings); err != nil || !connected {
		return "", "this yard is connected to no edge", nil
	}
	if p.StateDetail != "" {
		return "", "no address from the edge yet; " + store.OneLine(p.StateDetail), nil
	}
	return "", "no address from the edge yet", nil
}

// keepPageRows gives the pages published before a page had one their rows, on
// the supervisor's first pass; the report that pass wakes then asks the edge
// for each one's host.
func (s *Supervisor) keepPageRows(ctx context.Context) {
	if err := s.Store.KeepPageRows(ctx); err != nil {
		s.Log.Warn("preview: the kept pages' rows are not made", "err", err)
	}
}

// serveMember serves the preview link's member path, /member/<app>/<rest>: a
// request the edge let through for a member of the yard rather than its owner,
// with the member's address in presenter.Header. Only a kept page's
// row is served there, by GET or HEAD, to exactly one presenter who maps to a
// user the yard still has and who reads the page by the yard's own rule
// (KeptPageCanSee, as a device's reads are held to), and inert. Anything else
// is 404, as a version that does not exist is, so a refusal says no more than
// that: the edge's word that a page is shared may be older than an unshare.
// That the path is a member's is the edge's word too, signed on the frame
// with the presenter: a yardr from before it answers 404 on every path but
// /preview/, so no member is served by a yard that does not check.
func (s *Supervisor) serveMember(w http.ResponseWriter, r *http.Request, path string) {
	app, rest, ok := strings.Cut(path, "/")
	if !ok || app == "" || store.CheckPreviewApp(app) != nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	p, err := s.Store.GetPreview(ctx, app)
	if err != nil || p.Kind != store.PreviewKindPage || !s.memberReads(ctx, r.Header.Values(presenter.Header), p.Bead) {
		http.NotFound(w, r)
		return
	}
	s.servePreviewPage(w, r, p, rest, true)
}

// memberReads reports whether the presenter named, the header's values as the
// request carries them, is a user of the yard who reads page. An address that
// maps to no user is warned of by the page, never the address, as a pairing's
// is: the member is told 404, so the log is where the operator learns why.
func (s *Supervisor) memberReads(ctx context.Context, named []string, page string) bool {
	user, _, err := presenter.User(ctx, s.Store, named)
	switch {
	case errors.Is(err, presenter.ErrNone):
		return false
	case err != nil && !errors.Is(err, presenter.ErrBlank):
		s.Log.Error("preview: a page reader's presenter could not be mapped", "page", page, "setting", store.WebJWTUsersSetting, "err", err)
		return false
	case user == "":
		s.Log.Warn("preview: a page reader's presenter maps to no user", "page", page, "setting", store.WebJWTUsersSetting)
		return false
	}
	// The mapping can outlive the user it names; a user the yard removed reads
	// nothing, though their name may still stand as a page's originator.
	if _, err := s.Store.GetUser(ctx, user); err != nil {
		return false
	}
	reads, err := s.Store.KeptPageCanSee(ctx, user, page)
	return err == nil && reads
}

// servePreviewPage is servePreview for a kept page: the request is counted in
// flight and is the row's latest, as a watch's is, and the answer is the
// server's page handler's, inert where the member path or a link asked it.
func (s *Supervisor) servePreviewPage(w http.ResponseWriter, r *http.Request, p *store.Preview, rest string, inert bool) {
	leave, ok := s.admit(w, r, p.App)
	if !ok {
		return
	}
	defer leave()
	now := time.Now()
	_, _ = s.Store.UpdatePreview(r.Context(), p.App, store.PreviewUpdate{LastRequest: &now})
	if s.pages == nil {
		http.NotFound(w, r)
		return
	}
	s.pages(w, r, p.Bead, rest, inert)
}
