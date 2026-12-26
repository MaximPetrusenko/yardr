package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/store"
)

// PagesList is /pages: published pages the acting user holds a boundary leg to,
// newest first. A view with no acting user lists none.
type PagesList struct {
	As    string          `json:"as,omitempty"`
	Pages []store.PageRow `json:"pages"`
	Head  uint64          `json:"head"`
}

func (p PagesList) Line() string {
	return countWords(len(p.Pages), "page", "pages") + ", newest first"
}

func (p PagesList) RowAge(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return age(time.Since(at))
}

// PageVersion is one published version of a page on /pages/<id>.
type PageVersion struct {
	Version int        `json:"version"`
	Seq     uint64     `json:"seq"`
	Author  string     `json:"author"`
	At      time.Time  `json:"at"`
	Note    string     `json:"note"`
	Ref     string     `json:"ref,omitempty"`
	Files   []PageFile `json:"files"`
}

// PageFile is one file of a version on /pages/<id>.
type PageFile struct {
	store.BlobRef
	// PresentURL is the view's own path that presents a deck: the same blob at
	// its first slide, under the page policy, where the browser's full screen
	// over the snapping slides is the present mode. Empty for anything else.
	PresentURL string `json:"present_url,omitempty"`
}

// PageComment is one comment note on /pages/<id>.
type PageComment struct {
	Seq    uint64    `json:"seq"`
	Author string    `json:"author"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
	// On is the slide or frame the comment points at, and OnURL that version's
	// file opened at it: empty for a file the yard no longer has.
	On    *store.PageAt `json:"on,omitempty"`
	OnURL string        `json:"on_url,omitempty"`
}

// PageViewer is /pages/<id>: the current version's files, the version history,
// comments, and the backlink to the bead that published it.
type PageViewer struct {
	As         string          `json:"as,omitempty"`
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Body       string          `json:"body,omitempty"`
	Originator string          `json:"originator,omitempty"`
	Status     string          `json:"status"`
	Shared     bool            `json:"shared"`
	Depot      string          `json:"depot,omitempty"`
	PageFrom   string          `json:"page_from,omitempty"`
	Version    int             `json:"version"`
	Current    *PageVersion    `json:"current,omitempty"`
	Versions   []PageVersion   `json:"versions"`
	Comments   []PageComment   `json:"comments"`
	Error      string          `json:"error,omitempty"`
	Head       uint64          `json:"head"`
	People     map[string]bool `json:"-"`
	Missing    map[string]bool `json:"-"`
	RunBase    string          `json:"-"`
	// Host is the host the edge gave the page, and NoHost why there is none
	// yet. An operator sees Host or NoHost for private and shared pages; a
	// reader of a shared page sees Host too.
	Host   string `json:"host,omitempty"`
	NoHost string `json:"-"`
	// MayLink says the reader is the page's originator or an operator, who
	// alone are shown its links, and MakesLinks that this view makes one
	// (pagelink.go).
	MayLink    bool             `json:"may_link,omitempty"`
	Links      []store.PageLink `json:"links,omitempty"`
	MakesLinks bool             `json:"-"`
}

// AtAddress reports whether f is the file the page's address serves: the first
// of the current version's files that is a page, as KeptPageHandler picks it.
func (p PageViewer) AtAddress(f PageFile) bool {
	if p.Current == nil {
		return false
	}
	i := slices.IndexFunc(p.Current.Files, func(c PageFile) bool { return c.IsPage() })
	return i >= 0 && p.Current.Files[i].Hash == f.Hash && p.Current.Files[i].Name == f.Name
}

// Anchored are the current version's files that a comment can point into.
func (p PageViewer) Anchored() []PageFile {
	var out []PageFile
	if p.Current != nil {
		for _, f := range p.Current.Files {
			if len(f.Anchors) > 0 {
				out = append(out, f)
			}
		}
	}
	return out
}

// CommentOnID is the "Comment on" list's id, by which a page that reads itself
// again keeps the choice (hx-preserve). It counts the reader's own comments, so
// that a sent comment's choice does not stand for the next one, and it names
// the version, whose slides or frames the list holds.
func (p PageViewer) CommentOnID() string {
	own := p.ownComments()
	return elementID("page-comment-on", p.ID, strconv.Itoa(p.Version), strconv.Itoa(own))
}

func (p PageViewer) ownComments() int {
	own := 0
	for _, c := range p.Comments {
		if c.Author == p.As {
			own++
		}
	}
	return own
}

// OpenURL is where f, a page of the current version, opens inert: the version's
// own address for the file AtAddress names, whose form can be sent from there
// (pageform.go), and the blob for any other.
func (p PageViewer) OpenURL(f PageFile) string {
	if p.AtAddress(f) {
		return pageVersionPath(p.ID, strconv.Itoa(p.Version))
	}
	return blobURL(f.Hash, f.Name)
}

func (p PageViewer) Self() string { return "/pages/" + url.PathEscape(p.ID) }

// CommentID is the comment box's id, which htmx preserves across refreshes.
// It changes with the reader's own comment count, never with another user's
// comment or the page's version, so a sent comment starts an empty box.
func (p PageViewer) CommentID() string {
	return elementID("page-comment", p.ID, strconv.Itoa(p.ownComments()))
}

func (p PageViewer) Person(name string) bool { return p.People[name] }
func (p PageViewer) IsMissing(h string) bool { return p.Missing[h] }

// VersionsDesc returns the versions newest first for the viewer's version list.
func (p PageViewer) VersionsDesc() []PageVersion {
	out := slices.Clone(p.Versions)
	slices.Reverse(out)
	return out
}

// FileLabel is the display label for a version file: its framed title, file name,
// or kind and short hash.
func (p PageViewer) FileLabel(f PageFile) string {
	if f.Framed != nil && f.Framed.Title != "" {
		return f.Framed.Title
	}
	if f.Name != "" {
		return f.Name
	}
	short := f.Hash
	if len(short) > 8 {
		short = short[:8]
	}
	return f.Kind() + " " + short
}

// FileSize formats a blob's byte count concisely.
func (p PageViewer) FileSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// KeptPageHandler answers a kept page at the address of its own that a yard
// connected to an edge has for it (a preview of kind page, internal/preview,
// which hands it what the edge carries): the current version's page at the
// address itself and version n's at v/<n>/, and anything else is 404. Two
// readers reach it. The account that owns the yard is let in by the edge
// alone, forwarded with no identity, and is answered under the sandbox
// origin's policy, with the page's scripts running. A member of the yard
// reads a page shared with them, which the supervisor has held to the
// yard's reading rule before it asks here (inert), and is answered under the
// page policy, inert, as a device shows the page: the page's author is not
// theirs to trust with a script (docs/web.md, "Published pages").
func KeptPageHandler(st store.API, home string, log *slog.Logger) preview.PageServer {
	if log == nil {
		log = slog.Default()
	}
	return func(w http.ResponseWriter, r *http.Request, page, rest string, inert bool) {
		h := w.Header()
		if inert {
			inertHeaders(h)
		} else {
			scriptedHeaders(h)
		}
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex")
		version, ok := keptPageVersion(rest)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "a kept page is read-only", http.StatusMethodNotAllowed)
			return
		}
		ref, err := keptPageFile(r.Context(), st, page, version)
		var f *os.File
		if err == nil {
			f, err = os.Open(store.BlobPath(home, ref.Hash))
		}
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			log.Error("web: a kept page is not read", "page", page, "err", err)
			http.Error(w, "could not read the page", http.StatusInternalServerError)
			return
		}
		defer f.Close()
		h.Set("Content-Type", ref.Type)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.Copy(w, f)
	}
}

// keptPageVersion reads the path past a page's address as the version it names:
// the current one, 0, for the address itself, n for v/<n>/, and nothing else.
func keptPageVersion(rest string) (int, bool) {
	if rest == "" {
		return 0, true
	}
	number, prefixed := strings.CutPrefix(rest, "v/")
	number, slashed := strings.CutSuffix(number, "/")
	n, err := strconv.Atoi(number)
	return n, prefixed && slashed && err == nil && n > 0 && strconv.Itoa(n) == number
}

// keptPageFile is the page version n of the kept page holds, 0 being the
// current one.
func keptPageFile(ctx context.Context, st store.API, page string, n int) (store.BlobRef, error) {
	versions, err := keptPageVersions(ctx, st, page)
	if err != nil {
		return store.BlobRef{}, err
	}
	return versionPage(versions, page, n)
}

// keptPageVersions are the versions of a kept page, the first one first, as
// /pages/<id> numbers them.
func keptPageVersions(ctx context.Context, st store.API, page string) ([]store.Note, error) {
	notes, err := st.Notes(ctx, page)
	if err != nil {
		return nil, err
	}
	versions := slices.DeleteFunc(notes, func(n store.Note) bool { return !store.IsPageVersion(n) })
	slices.SortStableFunc(versions, func(a, b store.Note) int { return cmp.Compare(a.Seq, b.Seq) })
	return versions, nil
}

// versionPage is the page that version n of versions holds, 0 being the newest:
// the first of the version's files that is a page.
func versionPage(versions []store.Note, page string, n int) (store.BlobRef, error) {
	if n == 0 {
		n = len(versions)
	}
	if n >= 1 && n <= len(versions) {
		if i := slices.IndexFunc(versions[n-1].Files, store.BlobRef.IsPage); i >= 0 {
			return versions[n-1].Files[i], nil
		}
	}
	return store.BlobRef{}, fmt.Errorf("version %d of page %s: %w", n, page, store.ErrNotFound)
}

func (s *Server) blobPresent(ctx context.Context, as, hash string) (*store.BlobRef, error) {
	ref, err := s.st.NoteBlob(ctx, hash)
	if errors.Is(err, store.ErrNotFound) && as != "" {
		ref, err = s.st.KeptPageBlob(ctx, as, hash)
	}
	return ref, err
}

func (s *Server) filterPointerNotes(ctx context.Context, as string, notes []store.Note) ([]store.Note, error) {
	out := make([]store.Note, 0, len(notes))
	cache := map[string]bool{}
	for _, n := range notes {
		if n.Ref != "" {
			ok, seen := cache[n.Ref]
			if !seen {
				var err error
				if ok, err = s.st.KeptPageCanSee(ctx, as, n.Ref); err != nil {
					return nil, err
				}
				cache[n.Ref] = ok
			}
			if !ok {
				continue
			}
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Server) handlePages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	head, err := s.st.Head(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	as := s.acting(ctx)
	rows, err := s.st.Pages(ctx, as)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := PagesList{As: as, Pages: rows, Head: head}
	s.respond(w, r, Page{Template: "pages", Kind: "list", Title: "Pages", Data: d, head: head, stream: "seq", live: liveStage,
		pages: rows})
}

// readablePage is the published page id where the acting user may read it: one
// they may not read, no page and a request that acts as no one are all the same
// missing page.
func (s *Server) readablePage(ctx context.Context, id string) (*store.Bead, error) {
	as := s.acting(ctx)
	if as == "" {
		return nil, fmt.Errorf("page %s: %w", id, store.ErrNotFound)
	}
	if ok, err := s.st.KeptPageCanSee(ctx, as, id); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("page %s: %w", id, store.ErrNotFound)
	}
	b, err := s.st.GetBead(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Type != store.TypePage {
		return nil, fmt.Errorf("page %s: %w", id, store.ErrNotFound)
	}
	return b, nil
}

func (s *Server) pageViewer(ctx context.Context, id, hostport string) (*PageViewer, error) {
	as := s.acting(ctx)
	head, err := s.st.Head(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.readablePage(ctx, id)
	if err != nil {
		return nil, err
	}
	notes, err := s.st.Notes(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(notes, func(a, b store.Note) int { return cmp.Compare(a.Seq, b.Seq) })
	users, err := s.st.Users(ctx)
	if err != nil {
		return nil, err
	}
	people := make(map[string]bool, len(users))
	for _, u := range users {
		people[u.Name] = true
	}
	d := &PageViewer{
		As: as, ID: b.ID, Title: b.Title, Body: store.NoteLetters(b.Body),
		Originator: b.Originator, Status: b.Status,
		Shared:   slices.Contains(b.Labels, store.LabelPageShared),
		Versions: []PageVersion{}, Comments: []PageComment{},
		Head: head, People: people, RunBase: s.runBase(ctx, hostport),
	}
	if b.Depot != nil {
		d.Depot = *b.Depot
	}
	d.PageFrom, _ = b.Metadata[store.MetaPageFrom].(string)
	for _, n := range notes {
		switch {
		case store.IsPageVersion(n):
			v := PageVersion{
				Version: len(d.Versions) + 1, Seq: n.Seq, Author: n.Author, At: n.At,
				Note: store.NoteLetters(n.Text), Ref: n.Ref, Files: make([]PageFile, len(n.Files)),
			}
			for i, f := range n.Files {
				v.Files[i] = PageFile{BlobRef: f}
				if _, err := s.blobPresent(ctx, as, f.Hash); err != nil {
					if !errors.Is(err, store.ErrNotFound) {
						return nil, err
					}
					if d.Missing == nil {
						d.Missing = map[string]bool{}
					}
					d.Missing[f.Hash] = true
				} else if f.PageKind == pack.FrameKindDeck {
					v.Files[i].PresentURL = blobURL(f.Hash, f.Name) + "#s1"
				}
			}
			d.Versions = append(d.Versions, v)
		case (n.Kind == "" || n.Kind == store.NoteNote) && len(n.Files) == 0:
			d.Comments = append(d.Comments, PageComment{
				Seq: n.Seq, Author: n.Author, At: n.At, Text: store.NoteLetters(n.Text),
				On: n.On, OnURL: d.anchorURL(n.On),
			})
		}
	}
	d.Version = len(d.Versions)
	if len(d.Versions) > 0 {
		cur := d.Versions[len(d.Versions)-1]
		d.Current = &cur
	}
	if s.isOperator(ctx) || d.Shared {
		if d.Host, d.NoHost, err = preview.PageAddress(ctx, s.st, b.ID); err != nil {
			return nil, err
		}
		if d.NoHost != "" && s.isOperator(ctx) {
			d.NoHost = strings.ToUpper(d.NoHost[:1]) + d.NoHost[1:]
		} else if d.NoHost != "" {
			d.NoHost = ""
		}
	}
	if d.MayLink = s.mayLink(ctx, b); d.MayLink {
		d.MakesLinks = s.jwt != nil
		if d.Links, err = s.st.PageLinks(ctx, b.ID); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// anchorURL is the file a comment points into, opened at its slide or frame.
func (p PageViewer) anchorURL(on *store.PageAt) string {
	if on == nil || p.Missing[on.Hash] || on.Version > len(p.Versions) {
		return ""
	}
	for _, f := range p.Versions[on.Version-1].Files {
		if f.Hash == on.Hash {
			return blobURL(f.Hash, f.Name) + "#" + (&url.URL{Fragment: on.ID}).EscapedFragment()
		}
	}
	return ""
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	d, err := s.pageViewer(r.Context(), r.PathValue("id"), r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondPage(w, r, d)
}

func (s *Server) respondPage(w http.ResponseWriter, r *http.Request, d *PageViewer) {
	s.respond(w, r, Page{Template: "page", Kind: "bead", Title: d.Title, Data: d, head: d.Head,
		stream: "seq", live: liveStage, self: d.Self()})
}

// handlePagePost takes the forms of /pages/<id>, whose button names the write:
// none is a comment, link and unlink are the page's links (pagelink.go).
func (s *Server) handlePagePost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes writes to a page only from its own pages: the request's origin is "+quoted(origin)+", not this view's",
			http.StatusForbidden)
		return
	}
	ctx := r.Context()
	b, err := s.readablePage(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch action := r.PostFormValue("action"); action {
	case "":
		s.commentOnPage(w, r, b)
	case "link", "unlink":
		s.handlePageLinkPost(w, r, b, action)
	default:
		s.pageAgain(w, r, b.ID, fmt.Sprintf("no page write is named %q", action))
	}
}

// commentOnPage files the comment of the page's form on the page b.
func (s *Server) commentOnPage(w http.ResponseWriter, r *http.Request, b *store.Bead) {
	ctx := r.Context()
	as := s.acting(ctx)
	comment := strings.TrimSpace(r.PostFormValue("comment"))
	if comment == "" {
		s.pageAgain(w, r, b.ID, "write a comment before sending")
		return
	}
	var err error
	if at := r.PostFormValue("at"); at != "" {
		_, err = s.st.CommentPage(ctx, b.ID, comment, at, as)
	} else {
		err = s.st.AddNote(ctx, b.ID, comment, as)
	}
	if err != nil {
		s.pageAgain(w, r, b.ID, err.Error())
		return
	}
	redirect(w, r, "/pages/"+url.PathEscape(b.ID))
}

// pageAgain re-reads the page id after a POST that wrote nothing, with the
// reason on the redrawn page.
func (s *Server) pageAgain(w http.ResponseWriter, r *http.Request, id, why string) {
	d, err := s.pageViewer(r.Context(), id, r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Error = why
	s.respondPage(w, r, d)
}
