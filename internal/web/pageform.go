package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// A plain HTML form on a published page is sent in four steps, each a request
// to the view. /pages/<id>/v/<n> shows the page under formPolicy, and
// its form submits by GET to the address it stands at. That request comes from
// a sandboxed page, which counts as another site, so the browser leaves the
// view's Strict cookie off it and the view cannot say who the reader is. It is
// answered with a small page of the view that moves the browser on, which
// brings the cookie back, to /pages/<id>/v/<n>/send: the confirm screen, which
// lists what the form would send. Send on that screen posts the same query to
// the same address, which files it: as a comment on the page, or, where the
// form has the field yardr:files, as a new bead.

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
	// filesField the one such name there is: <type>@<depot>, the bead the form
	// files.
	reservedField = "yardr:"
	filesField    = "yardr:files"
	titleField    = "title"
	// metaForm is the prefix a field's name has in the metadata of the bead its
	// form files, where the stages' scripts read it.
	metaForm = "form."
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
	// Files is the bead Send files, nil for a form that sends a comment.
	Files *FormBead `json:"files,omitempty"`
	// Refused is why this form cannot be sent, "" for one that can.
	Refused string `json:"refused,omitempty"`
	// Query is the form's query as it came, which Send posts back whole: with
	// an input for each field, a page's field named csrf would be the view's.
	Query string `json:"-"`

	head uint64
}

// FormBead is the bead a form files, as the confirm screen names it.
type FormBead struct {
	Type  string `json:"type"`
	Depot string `json:"depot"`
	// Stage is the first stage of its flow, where it starts.
	Stage string `json:"stage"`
	// Login is the user whose login builds it there, "" for a stage no agents
	// work.
	Login string `json:"login,omitempty"`
}

// Page is the viewer's address of the page, and Form the address of the
// version the form stands on.
func (p PageForm) Page() string { return "/pages/" + url.PathEscape(p.ID) }
func (p PageForm) Form() string { return pageVersionPath(p.ID, strconv.Itoa(p.Version)) }

// Send is the address of the confirm screen, which Send posts to.
func (p PageForm) Send() string { return p.Form() + "/send" }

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
	d, err := s.pageForm(r, r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondPageForm(w, r, d)
}

func (s *Server) respondPageForm(w http.ResponseWriter, r *http.Request, d *PageForm) {
	s.respond(w, r, Page{Template: "pageform", Kind: "bead", Title: "Send this form?", Data: *d, head: d.head})
}

// handlePageFormPost is Send on the confirm screen. It reads the form by the
// code that drew the screen, so it files what the reader saw or nothing; a
// refusal draws the screen again with the reason.
func (s *Server) handlePageFormPost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web sends a page's form only from its own confirm screen: the request's origin is "+quoted(origin)+", not this view's",
			http.StatusForbidden)
		return
	}
	d, err := s.pageForm(r, r.PostFormValue("query"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	to := d.Page()
	if d.Refused == "" {
		if d.Files == nil {
			err = s.st.AddNote(r.Context(), d.ID, d.comment(), d.As)
		} else {
			var b *store.Bead
			if b, err = s.st.CreateBead(r.Context(), d.bead(), d.As); err == nil {
				to = "/beads/" + url.PathEscape(b.ID)
			}
		}
		if err != nil {
			d.Refused = err.Error()
		}
	}
	if d.Refused != "" {
		// The address keeps the form's query, so a reload shows the form again
		// and not one without fields.
		w.Header().Set("HX-Push-Url", "false")
		s.respondPageForm(w, r, d)
		return
	}
	redirect(w, r, to)
}

// pageForm is what the form on the version r's path names sends with query, as
// the acting user, who must be able to read the page. A form that cannot be
// sent is no error: Refused says why.
func (s *Server) pageForm(r *http.Request, query string) (*PageForm, error) {
	ctx := r.Context()
	head, err := s.st.Head(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.readablePage(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	n, err := formVersion(r)
	if err != nil {
		return nil, err
	}
	versions, err := keptPageVersions(ctx, s.st, b.ID)
	if err != nil {
		return nil, err
	}
	if _, err := versionPage(versions, b.ID, n); err != nil {
		return nil, err
	}
	d := &PageForm{As: s.acting(ctx), ID: b.ID, Title: b.Title, Version: n, Current: len(versions), Query: query, head: head}
	d.Fields, d.Refused = formFields(query)
	if files, ok := d.field(filesField); ok && d.Refused == "" {
		if d.Files, d.Refused, err = s.formBead(ctx, files); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// field is the value of the form's first field of that name.
func (p PageForm) field(name string) (string, bool) {
	i := slices.IndexFunc(p.Fields, func(f FormField) bool { return f.Name == name })
	if i < 0 {
		return "", false
	}
	return p.Fields[i].Value, true
}

// text is the form's fields as a note or a body holds them: an entry for each
// value, in the order sent. The further lines of a value are indented, which no
// name is, so a line break inside a value is told from a second value.
func (p PageForm) text() string {
	entries := make([]string, len(p.Fields))
	for i, f := range p.Fields {
		entries[i] = f.Name + ": " + strings.ReplaceAll(f.Value, "\n", "\n  ")
	}
	return strings.Join(entries, "\n")
}

// comment is the note a form without yardr:files leaves on its page.
func (p PageForm) comment() string {
	if len(p.Fields) == 0 {
		return fmt.Sprintf("Form sent from version %d, with no field.", p.Version)
	}
	return fmt.Sprintf("Form sent from version %d:\n%s", p.Version, p.text())
}

// bead is the bead a form with yardr:files files, for its reader and in the
// first stage of its flow. The body says where the fields came from, so nobody
// takes the page's words for the reader's. In the metadata a name has always
// one string, the values of a repeated one joined by a line break, so that a
// script does not meet a list where two boxes are ticked.
func (p PageForm) bead() store.NewBead {
	title, _ := p.field(titleField)
	if title = store.CutTitle(strings.TrimSpace(store.OneLine(title))); title == "" {
		title = p.Title
	}
	meta := map[string]any{}
	for _, f := range p.Fields {
		if f.Name == filesField {
			continue
		}
		key, value := metaForm+f.Name, f.Value
		if before, ok := meta[key].(string); ok {
			value = before + "\n" + value
		}
		meta[key] = value
	}
	return store.NewBead{
		Title: title,
		Body: fmt.Sprintf("Sent by %s from the page “%s” (%s, version %d): the fields below come from a form on that page.\n\n%s",
			p.As, store.OneLine(p.Title), p.ID, p.Version, p.text()),
		Type: p.Files.Type, Depot: p.Files.Depot, Priority: store.DefaultPriority,
		For: p.As, Metadata: meta,
	}
}

// formBead is the bead files, a value of yardr:files that filesFault passed,
// makes for the acting user: the stage its flow starts it in, and whose login
// builds it there. A depot the yard has not, and one whose flows do not read,
// refuse the form.
func (s *Server) formBead(ctx context.Context, files string) (bead *FormBead, refused string, err error) {
	typ, depot, _ := strings.Cut(files, "@")
	if _, err := s.st.GetDepot(ctx, depot); errors.Is(err, store.ErrNotFound) {
		return nil, err.Error(), nil
	} else if err != nil {
		return nil, "", err
	}
	flows, err := s.st.DepotFlows(ctx, depot)
	if err != nil {
		return nil, "the yard cannot say where a bead of " + depot + " starts: " + s.flowError(ctx, err), nil
	}
	// The type's own flow, else the depot's, else the stage a bead no flow
	// governs starts in, as the store has it.
	out := &FormBead{Type: typ, Depot: depot, Stage: "new"}
	for _, t := range []string{typ, ""} {
		if i := slices.IndexFunc(flows, func(f store.DepotFlow) bool { return f.Type == t }); i >= 0 && len(flows[i].Flow.Stages) > 0 {
			out.Stage = flows[i].Flow.Stages[0]
			break
		}
	}
	out.Login, err = s.buildsOn(ctx, store.Bead{Stage: out.Stage, Type: typ, Depot: &depot, Priority: store.DefaultPriority, Originator: s.acting(ctx)})
	return out, "", err
}

// buildsOn is the user whose login builds b in its stage, by the first group
// that would take it: the one the group declares, the operator for a group of
// agents that declares none, and "" where no group takes it or one that starts
// no agents.
func (s *Server) buildsOn(ctx context.Context, b store.Bead) (string, error) {
	routes, err := s.st.Routes(ctx)
	if err != nil {
		return "", err
	}
	settings, err := s.st.Settings(ctx)
	if err != nil {
		return "", err
	}
	groups, err := s.st.Groups(ctx)
	if err != nil {
		return "", err
	}
	byName := make(map[string]store.Group, len(groups))
	for _, g := range groups {
		byName[g.Name] = g
	}
	seats, err := store.ReadSeating(ctx, s.st)
	if err != nil {
		return "", err
	}
	operator := settings[store.OperatorSetting]
	r := seats.Match(routes, b, operator, byName)
	if r == nil {
		return "", nil
	}
	if g := byName[r.Worker()]; g.LoginFor() != "" || g.StartsAgents(settings[store.DefaultKindSetting]) {
		return g.EffectiveLogin(operator), nil
	}
	return "", nil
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
		value = store.NoteLetters(value)
		sent[name]++
		switch {
		case strings.HasPrefix(name, reservedField) && name != filesField:
			refuse("the field %s is none the yard knows: of the names that begin with %s there is %s alone", strconv.Quote(clip(name)), reservedField, filesField)
		case name != filesField && !fieldName(name):
			refuse("the field name %s is not 1 to %d of the letters a to z and A to Z, digits, dots, underscores and hyphens", strconv.Quote(clip(name)), maxFieldName)
		case sent[name] == 2 && (name == filesField || name == titleField):
			refuse("the form sent the field %s twice, and it may be sent once", name)
		case name == filesField:
			if fault := filesFault(value); fault != "" {
				refuse("%s", fault)
			}
		}
		fields = append(fields, FormField{Name: store.OneLine(name), Value: value})
	}
	if len(fields) > maxFormFields {
		refused = fmt.Sprintf("the form sent %d fields, and a form may send %d", len(fields), maxFormFields)
	}
	return fields, refused
}

// filesFault says why value, a form's yardr:files, names no bead a form may
// file, "" where it names one.
func filesFault(value string) string {
	typ, depot, _ := strings.Cut(value, "@")
	switch {
	case typ == "" || depot == "":
		return fmt.Sprintf("the field %s is %s, and it names a type and a depot, as in request@webapp", filesField, strconv.Quote(clip(value)))
	case store.NotWork[typ] || typ == store.TypeQuestion:
		return fmt.Sprintf("a form files work, and a bead of type %s is none", typ)
	}
	return ""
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
