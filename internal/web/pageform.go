package web

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// A plain HTML form on a published page is sent in three steps, each an
// address of the view. /pages/<id>/v/<n> shows the page under formPolicy, and
// its form submits by GET to the address it stands at. That request comes from
// a sandboxed page, which counts as another site, so the browser leaves the
// view's Strict cookie off it and the view cannot say who the reader is. It is
// answered with a small page of the view that moves the browser on, which
// brings the cookie back, to /pages/<id>/v/<n>/send: the confirm screen, which
// lists what the form would send.

// formPolicy is pagePolicy with the two words a form needs: the sandbox lets
// it submit, and it may submit to the view alone. It is made from pagePolicy,
// so what that forbids stays forbidden here, scripts first.
var formPolicy = strings.NewReplacer("sandbox ", "sandbox allow-forms ", "form-action 'none'", "form-action 'self'").Replace(pagePolicy)

const (
	// maxFormQuery and maxFormFields bound a submission: the encoded query in
	// bytes, and the fields, each value of a repeated name counted.
	maxFormQuery  = 8 << 10
	maxFormFields = 50
	maxFieldName  = 64
	// reservedField is the prefix of the names that speak to the yard, and
	// filesField the one such name there is.
	reservedField = "yardr:"
	filesField    = "yardr:files"
	titleField    = "title"
)

// FormField is one value a page's form sent, under the name the page gave it.
type FormField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// PageForm is /pages/<id>/v/<n>/send: what the form on version Version of a
// published page would send as the acting user, and why it cannot where it
// cannot.
type PageForm struct {
	As      string `json:"as"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Version int    `json:"version"`
	// Current is the page's newest version, which is past Version for a page
	// left open while its author published again.
	Current int `json:"current"`
	// Fields are in the order the browser sent them, a repeated name once for
	// each value.
	Fields []FormField `json:"fields"`
	// Refused is why this form cannot be sent, "" for one that can.
	Refused string `json:"refused,omitempty"`
}

// Page is the viewer's address of the page, and Form the address of the
// version the form stands on.
func (p PageForm) Page() string { return "/pages/" + url.PathEscape(p.ID) }
func (p PageForm) Form() string { return pageVersionPath(p.ID, strconv.Itoa(p.Version)) }

// pageVersionPath is the address that shows version n of a published page
// with its form able to submit.
func pageVersionPath(id, n string) string {
	return "/pages/" + url.PathEscape(id) + "/v/" + url.PathEscape(n)
}

// handlePageVersion is /pages/<id>/v/<n>: the version's page itself, or, asked
// with a query, a submit of the form on it. A lone "?" is a submit too: it is
// what a form with no named field sends.
func (s *Server) handlePageVersion(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		s.movePageForm(w, r)
		return
	}
	ctx := r.Context()
	b, err := s.readablePage(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := formVersion(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ref, err := keptPageFile(ctx, s.st, b.ID, n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Security-Policy", formPolicy)
	// The address stays while who may read it changes, so a browser asks each
	// time. It may keep the bytes, with what was typed into them, for Back.
	w.Header().Set("Cache-Control", "no-cache")
	serveBlob(w, r, s.home, ref.Hash, &ref)
}

// formVersion is the version the request's path names, as a kept page's own
// address reads it, or a missing page.
func formVersion(r *http.Request) (int, error) {
	n, ok := keptPageVersion("v/" + r.PathValue("n") + "/")
	if !ok {
		return 0, fmt.Errorf("version %q of page %s: %w", r.PathValue("n"), r.PathValue("id"), store.ErrNotFound)
	}
	return n, nil
}

// movePageForm answers a submit with a page that moves the browser on to the
// confirm screen with the same query. A redirect would not do: the browser
// holds the Strict cookie back from every hop of a navigation another site
// began, and only a page of the view's own begins a new one. The reader is not
// known here, so nothing is checked and nothing read: the answer is the same
// whether or not there is such a page.
func (s *Server) movePageForm(w http.ResponseWriter, r *http.Request) {
	set, err := s.set(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	to := pageVersionPath(r.PathValue("id"), r.PathValue("n")) + "/send?" + r.URL.RawQuery
	var buf bytes.Buffer
	if err := set.pages["pageform"].ExecuteTemplate(&buf, "pageform-move", to); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// handlePageForm is /pages/<id>/v/<n>/send, the confirm screen. Opening it
// changes nothing, so an address that leads here unasked gains nothing.
func (s *Server) handlePageForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	head, err := s.st.Head(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	b, err := s.readablePage(ctx, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := formVersion(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	versions, err := keptPageVersions(ctx, s.st, b.ID)
	if err == nil {
		_, err = versionPage(versions, b.ID, n)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := PageForm{As: s.acting(ctx), ID: b.ID, Title: b.Title, Version: n, Current: len(versions)}
	d.Fields, d.Refused = formFields(r.URL.RawQuery)
	s.respond(w, r, Page{Template: "pageform", Kind: "bead", Title: "Send this form?", Data: d, head: head})
}

// formFields reads a form's query into its fields, in the order sent, which
// url.ParseQuery loses, and says why it is refused, "" where it is not. The
// fields of a refused form are answered all the same, so its reader sees what
// came; a query over the limit is not read. A value is kept as the view shows
// a writer's words (store.NoteLetters), so nothing in it hides or reorders
// what the reader is asked to confirm.
func formFields(query string) (fields []FormField, refused string) {
	fields = []FormField{}
	if len(query) > maxFormQuery {
		return fields, fmt.Sprintf("the form sent %d bytes, and a form may send %d", len(query), maxFormQuery)
	}
	refuse := func(format string, args ...any) {
		if refused == "" {
			refused = fmt.Sprintf(format, args...)
		}
	}
	sent := map[string]int{}
	for _, pair := range strings.Split(query, "&") {
		if pair == "" {
			continue
		}
		rawName, rawValue, _ := strings.Cut(pair, "=")
		name, nameErr := url.QueryUnescape(rawName)
		value, valueErr := url.QueryUnescape(rawValue)
		if nameErr != nil || valueErr != nil {
			refuse("the address does not read as a form's: %s", strconv.Quote(clip(pair)))
			name, value = rawName, rawValue
		}
		sent[name]++
		switch {
		case strings.HasPrefix(name, reservedField) && name != filesField:
			refuse("the field %s is none the yard knows: of the names that begin with %s there is %s alone", strconv.Quote(clip(name)), reservedField, filesField)
		case name != filesField && !fieldName(name):
			refuse("the field name %s is not 1 to %d of the letters a to z and A to Z, digits, dots, underscores and hyphens", strconv.Quote(clip(name)), maxFieldName)
		case sent[name] == 2 && (name == filesField || name == titleField):
			refuse("the form sent the field %s twice, and it may be sent once", name)
		}
		fields = append(fields, FormField{Name: store.OneLine(name), Value: store.NoteLetters(value)})
	}
	if len(fields) > maxFormFields {
		refused = fmt.Sprintf("the form sent %d fields, and a form may send %d", len(fields), maxFormFields)
	}
	return fields, refused
}

// fieldName reports whether a page may give a field this name. What a form
// sends is later kept under its fields' names and written with one at the head
// of a line, so a name is one plain word.
func fieldName(name string) bool {
	if name == "" || len(name) > maxFieldName {
		return false
	}
	return !strings.ContainsFunc(name, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-')
	})
}

// clip is s short enough to stand in a sentence.
func clip(s string) string {
	if r := []rune(s); len(r) > maxFieldName {
		return string(r[:maxFieldName]) + "..."
	}
	return s
}
