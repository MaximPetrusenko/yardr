package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

const (
	// SearchBeads and SearchNames are how many beads, and how many depots,
	// lines and crew members each, a search answers.
	SearchBeads = 12
	SearchNames = 5
	// searchIDEnd is how many characters the end of an id has to have
	// before it puts its bead first: one or two end many ids.
	searchIDEnd = 3
	// searchRecent is how long after its close the texts of a bead are
	// still read by a full search that does not ask for all.
	searchRecent = 30 * 24 * time.Hour
	// searchTime is how long a full search reads texts before it answers
	// with what it has.
	searchTime = 2 * time.Second
	// searchBatch is how many beads' texts are read in one transaction: a
	// write that has to grow the file waits for the reads that are open.
	searchBatch = 200
)

// SearchResult is what a search found, best first.
type SearchResult struct {
	Beads  []FoundBead `json:"beads"`
	Depots []FoundName `json:"depots"`
	Lines  []FoundLine `json:"lines"`
	Crew   []FoundName `json:"crew"`
	// More is how many beads matched beyond those in Beads.
	More int `json:"more"`
	// Cut says that a full search ended before it had read every text.
	Cut bool `json:"cut"`
}

// FoundBead is a bead a search found. In is where a word of it stands that
// only the texts have: "text" for the body, "note" for a note.
type FoundBead struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Depot  string `json:"depot"`
	Stage  string `json:"stage"`
	Type   string `json:"type"`
	Status string `json:"status"`
	In     string `json:"in,omitempty"`
}

// FoundName is a depot or a crew member a search found.
type FoundName struct {
	Name string `json:"name"`
}

// FoundLine is a flow that governs a depot.
type FoundLine struct {
	Name  string `json:"name"`
	Depot string `json:"depot"`
}

// searchRow is a bead as a search looks through it, its text to match in
// lower case. It is shared by every search and never changed.
type searchRow struct {
	uuid    string
	found   FoundBead
	closed  time.Time // zero while it is open
	updated time.Time
	id      string // lower case, as title is
	title   string
	fields  string // the id, depot, stage and labels, a line each: no word holds white space, so none matches across two
}

func newSearchRow(b *Bead) *searchRow {
	r := &searchRow{uuid: b.UUID, updated: b.UpdatedAt, id: strings.ToLower(b.ID), title: strings.ToLower(b.Title),
		found: FoundBead{ID: b.ID, Title: b.Title, Stage: b.Stage, Type: b.Type, Status: b.Status}}
	if b.Depot != nil {
		r.found.Depot = *b.Depot
	}
	if b.ClosedAt != nil {
		r.closed = *b.ClosedAt
	}
	r.fields = r.id + "\n" + strings.ToLower(r.found.Depot+"\n"+b.Stage+"\n"+strings.Join(b.Labels, "\n"))
	return r
}

func (r *searchRow) open() bool { return r.found.Status == "open" }

// searchList is every bead that is work, kept in memory from the first
// search on: reading them all from the file takes half a second at 70,000,
// and a client searches at each pause in typing. It is not kept in the file.
type searchList struct {
	// mu is held while the rows are brought up to date, so that searches
	// that arrive together read the file once.
	mu sync.Mutex
	// rows are in the order of their UUIDs. The slice is replaced and never
	// changed, so a search goes through the one it was given without mu.
	rows []*searchRow
	// marked are the beads written since the rows were read, nil until the
	// first search: a store nobody searches gathers none. It has a lock of
	// its own, so no write waits for the file to be read.
	markMu sync.Mutex
	marked map[string]bool
}

// mark says that the beads uuids were written or removed, by a write that is
// committed.
func (l *searchList) mark(uuids []string) {
	if len(uuids) == 0 {
		return
	}
	l.markMu.Lock()
	defer l.markMu.Unlock()
	if l.marked == nil {
		return
	}
	for _, u := range uuids {
		l.marked[u] = true
	}
}

// take empties the marks. It comes before the read that answers them, so
// that a write after the read began is marked for the next one.
func (l *searchList) take() map[string]bool {
	l.markMu.Lock()
	defer l.markMu.Unlock()
	marked := l.marked
	l.marked = map[string]bool{}
	return marked
}

// current is the rows as of now: the ones kept, with the marked beads read
// again from the file.
func (l *searchList) current(s *Store) ([]*searchRow, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	marked, rows := l.take(), l.rows
	if rows != nil && len(marked) == 0 {
		return rows, nil
	}
	n := 0
	defer func() { s.beadReads.Add(int64(n)) }()
	err := s.read(func(tx *bolt.Tx) error {
		if rows == nil {
			rows = []*searchRow{}
			return each(tx, bBeads, "", func(_ []byte, r *beadRow) error {
				n++
				if !NotWork[r.Type] {
					rows = append(rows, newSearchRow(&r.Bead))
				}
				return nil
			})
		}
		rows = slices.Clone(rows)
		for u := range marked {
			n++
			var r beadRow
			ok, err := get(tx, bBeads, u, &r)
			if err != nil {
				return fmt.Errorf("%s/%q: %w", bBeads, u, err)
			}
			i, kept := slices.BinarySearchFunc(rows, u, func(r *searchRow, u string) int { return cmp.Compare(r.uuid, u) })
			switch work := ok && !NotWork[r.Type]; {
			case work && kept:
				rows[i] = newSearchRow(&r.Bead)
			case work:
				rows = slices.Insert(rows, i, newSearchRow(&r.Bead))
			case kept:
				rows = slices.Delete(rows, i, i+1)
			}
		}
		return nil
	})
	if err != nil {
		// Still owed: the next search reads them.
		for u := range marked {
			l.mark([]string{u})
		}
		return nil, err
	}
	l.rows = rows
	return rows, nil
}

// The places a word is found in, the best first. A whole id and the end of
// one are places of the words together.
const (
	placeID = iota
	placeIDEnd
	placeTitle  // the start of the title
	placeWord   // the start of a word in the title
	placeInside // inside a word of the title
	placeField  // the id, depot, stage or labels
	placeText
	placeNote
)

// searchRank is how well a bead answers the words: by the word found in the
// worst place, and of two as good by all of them together.
type searchRank struct{ worst, sum int }

func (k searchRank) compare(other searchRank) int {
	return cmp.Or(cmp.Compare(k.worst, other.worst), cmp.Compare(k.sum, other.sum))
}

// searchWords are the words of a search, lower case, each once, and all of
// them as they were typed. A word of one letter counts, unlike in a recall
// (newRecallQuery): a client asks while its person is still typing.
type searchWords struct {
	words  []string
	phrase string
}

func newSearchWords(words string) searchWords {
	fields := strings.Fields(strings.ToLower(words))
	q := searchWords{phrase: strings.Join(fields, " ")}
	slices.Sort(fields)
	q.words = slices.Compact(fields)
	return q
}

// rank is how well r answers the words, and whether every one of them was
// found. text and notes are r's body and notes in lower case, where they were
// read.
func (q searchWords) rank(r *searchRow, text string, notes []string) (searchRank, bool) {
	switch {
	case r.id == q.phrase:
		return searchRank{worst: placeID}, true
	case utf8.RuneCountInString(q.phrase) >= searchIDEnd && strings.HasSuffix(r.id, q.phrase):
		return searchRank{worst: placeIDEnd}, true
	}
	var k searchRank
	for _, w := range q.words {
		place, ok := titlePlace(r.title, w)
		switch {
		case ok:
		case strings.Contains(r.fields, w):
			place = placeField
		case strings.Contains(text, w):
			place = placeText
		case slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, w) }):
			place = placeNote
		default:
			return searchRank{}, false
		}
		k.worst = max(k.worst, place)
		k.sum += place
	}
	return k, true
}

// titlePlace is the best place w has in title, both in lower case.
func titlePlace(title, w string) (int, bool) {
	place, ok := placeInside, false
	for from := 0; ; {
		i := strings.Index(title[from:], w)
		if i < 0 {
			return place, ok
		}
		at := from + i
		if at == 0 {
			return placeTitle, true
		}
		if r, _ := utf8.DecodeLastRuneInString(title[:at]); !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return placeWord, true
		}
		ok, from = true, at+1
	}
}

// foundRow is a bead that answers the words.
type foundRow struct {
	row  *searchRow
	rank searchRank
}

func compareFound(a, b foundRow) int {
	open := func(f foundRow) int {
		if f.row.open() {
			return 0
		}
		return 1
	}
	return cmp.Or(a.rank.compare(b.rank), cmp.Compare(open(a), open(b)), b.row.updated.Compare(a.row.updated), cmp.Compare(a.row.uuid, b.row.uuid))
}

// bestBeads keeps the best SearchBeads of the beads found, in order, and
// counts them all: a word most beads have is not worth sorting them for.
type bestBeads struct {
	kept []foundRow
	n    int
}

func (b *bestBeads) add(f foundRow) {
	b.n++
	i, _ := slices.BinarySearchFunc(b.kept, f, compareFound)
	if i == SearchBeads {
		return
	}
	if len(b.kept) == SearchBeads {
		b.kept = b.kept[:SearchBeads-1]
	}
	b.kept = slices.Insert(b.kept, i, f)
}

// Search finds the beads, depots, lines and crew members that every one of
// words is found in, in any case: a bead by its id, title, depot, stage and
// labels, the others by their name, and a line by its depot's too. It
// answers the best SearchBeads and SearchNames of them, for a client that
// asks at each pause in typing.
//
// A bead whose whole id the words are comes first, then one whose id ends in
// them (searchIDEnd), then by where in the title they are found (searchRank);
// of equals an open bead, then the one that changed last. With full the bodies
// and plain notes are looked through too, of the open beads and those closed
// within searchRecent, or with all of every bead, for searchTime at most and
// no longer than ctx stands; Cut says that it was not all of them.
//
// Only what viewer may read is looked through, so that no answer, count or
// order tells of a word that is withheld from them: a bead they may not see
// is not there, and a note reads as Bead on the listener tells it
// (searchReader). Asks and answers are not looked through at all, since their
// cards hold more that is withheld. Journals, memories and pages are no work
// and are left out, as a listing leaves them. Lines are an operator's.
// Viewer "" is the yard itself, which reads everything.
func (s *Store) Search(ctx context.Context, words string, full, all bool, viewer string) (*SearchResult, error) {
	return s.searchWithin(ctx, words, full, all, viewer, searchTime)
}

// searchWithin is Search with the time a full search has, which a test sets.
func (s *Store) searchWithin(ctx context.Context, words string, full, all bool, viewer string, within time.Duration) (*SearchResult, error) {
	out := &SearchResult{Beads: []FoundBead{}, Depots: []FoundName{}, Lines: []FoundLine{}, Crew: []FoundName{}}
	q := newSearchWords(words)
	if len(q.words) == 0 {
		return out, nil
	}
	rows, err := s.search.current(s)
	if err != nil {
		return nil, err
	}
	var best bestBeads
	var unfound []*searchRow // the beads whose texts a full search reads
	var depots, crew []string
	who := searchReader{viewer: viewer, pages: map[string]bool{}}
	since := now().Add(-searchRecent)
	err = s.read(func(tx *bolt.Tx) error {
		if err := who.read(tx); err != nil {
			return err
		}
		depots, crew = keys(tx, bDepots, ""), keys(tx, bCrew, "")
		for _, r := range rows {
			if rank, ok := q.rank(r, "", nil); !ok {
				if full && (all || r.open() || r.closed.After(since)) && s.maySeeBead(ctx, tx, viewer, r) {
					unfound = append(unfound, r)
				}
			} else if s.maySeeBead(ctx, tx, viewer, r) {
				best.add(foundRow{r, rank})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if full {
		if out.Cut, err = s.searchTexts(ctx, q, unfound, who, within, &best); err != nil {
			return nil, err
		}
	}
	for _, f := range best.kept {
		b := f.row.found
		switch f.rank.worst {
		case placeText:
			b.In = "text"
		case placeNote:
			b.In = "note"
		}
		out.Beads = append(out.Beads, b)
	}
	out.More = best.n - len(best.kept)
	out.Depots, out.Crew = q.names(depots), q.names(crew)
	if who.operator {
		if out.Lines, err = s.searchLines(ctx, q); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) maySeeBead(ctx context.Context, tx *bolt.Tx, viewer string, r *searchRow) bool {
	return s.may(ctx, tx, viewer, ActSee, Object{Kind: KindBead, Name: r.found.ID}) == nil
}

// searchTexts looks for the words in the bodies and notes of rows too, the
// latest changed first, and adds the beads they are found in to best. It
// reports whether it stopped, after within or at the end of ctx, before the
// last of them.
func (s *Store) searchTexts(ctx context.Context, q searchWords, rows []*searchRow, who searchReader, within time.Duration, best *bestBeads) (cut bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	slices.SortFunc(rows, func(a, b *searchRow) int { return b.updated.Compare(a.updated) })
	for batch := range slices.Chunk(rows, searchBatch) {
		err := s.read(func(tx *bolt.Tx) error {
			for _, r := range batch {
				if cut = ctx.Err() != nil; cut {
					return nil
				}
				if !s.maySeeBead(ctx, tx, who.viewer, r) {
					continue
				}
				var b beadRow
				// It may have been removed since the list was read.
				if ok, err := get(tx, bBeads, r.uuid, &b); err != nil {
					return fmt.Errorf("%s/%q: %w", bBeads, r.uuid, err)
				} else if !ok || NotWork[b.Type] {
					continue
				}
				text := strings.ToLower(b.Body)
				rank, ok := q.rank(r, text, nil)
				if !ok {
					notes, err := who.notes(tx, r.uuid)
					if err != nil {
						return err
					}
					if rank, ok = q.rank(r, text, notes); !ok {
						continue
					}
				}
				best.add(foundRow{r, rank})
			}
			return nil
		})
		if err != nil || cut {
			return cut, err
		}
	}
	return false, nil
}

// searchReader is who a search is for, and what the notes of a bead read as
// to them: as the listener's Bead tells them to a device of theirs, whoever
// asks. The yard itself (viewer "") reads them whole.
type searchReader struct {
	viewer   string
	operator bool
	pages    map[string]bool // whether they may read what a note points to, by its handle
}

// read finds out whether the viewer is an operator, by the role of the user
// as the listener reads it (rpc.UserServer.isOperator).
func (v *searchReader) read(tx *bolt.Tx) error {
	if v.viewer == "" {
		v.operator = true
		return nil
	}
	var u User
	ok, err := get(tx, bUsers, v.viewer, &u)
	v.operator = ok && u.IsOperator()
	return err
}

// notes are the plain notes of the bead uuid in lower case, as the viewer is
// told them: none that points to a page they may not read, the yard's own
// words about a failure held from all but an operator (HeldYardNote), and of
// a bead with many the newest MaxToldNotes, asks and answers not counted.
func (v *searchReader) notes(tx *bolt.Tx, uuid string) ([]string, error) {
	var out []string
	prefix := uuid + "\x00"
	c := tx.Bucket(bNotes).Cursor()
	var k, raw []byte
	if after, _ := c.Seek([]byte(uuid + "\x01")); after == nil {
		k, raw = c.Last()
	} else {
		k, raw = c.Prev()
	}
	for told := 0; k != nil && strings.HasPrefix(string(k), prefix); k, raw = c.Prev() {
		var n Note
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, fmt.Errorf("%s/%q: %w", bNotes, k, err)
		}
		if n.Kind == NoteAsk || n.Kind == NoteAnswer || n.Kind == NoteAskSays {
			continue
		}
		if v.viewer != "" {
			if n.Ref != "" {
				ok, seen := v.pages[n.Ref]
				if !seen {
					var err error
					if ok, err = keptPageCanSeeTx(tx, v.viewer, n.Ref); err != nil {
						return nil, err
					}
					v.pages[n.Ref] = ok
				}
				if !ok {
					continue
				}
			}
			if told++; told > MaxToldNotes {
				break
			}
		}
		if n.Kind != "" && n.Kind != NoteNote {
			continue
		}
		if held, ok := HeldYardNote(n.Author, n.Text); ok && !v.operator {
			n.Text = held
		}
		out = append(out, strings.ToLower(n.Text))
	}
	return out, nil
}

// lines are those of all that every word is found in, by name or depot, the
// best SearchNames.
func (q searchWords) lines(all []FoundLine) []FoundLine {
	ranks := map[FoundLine]searchRank{}
	for _, l := range all {
		if k, ok := q.rank(&searchRow{title: strings.ToLower(l.Name), fields: strings.ToLower(l.Depot)}, "", nil); ok {
			ranks[l] = k
		}
	}
	out := make([]FoundLine, 0, len(ranks))
	for l := range ranks {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b FoundLine) int {
		return cmp.Or(ranks[a].compare(ranks[b]), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Depot, b.Depot))
	})
	return out[:min(len(out), SearchNames)]
}

// names is lines for what has a name and no depot.
func (q searchWords) names(all []string) []FoundName {
	named := make([]FoundLine, len(all))
	for i, name := range all {
		named[i].Name = name
	}
	out := []FoundName{}
	for _, l := range q.lines(named) {
		out = append(out, FoundName{l.Name})
	}
	return out
}

// searchLines are the lines the words find: the flows that govern each depot.
// A depot whose flows do not read has none to find, and fails no search.
func (s *Store) searchLines(ctx context.Context, q searchWords) ([]FoundLine, error) {
	depots, err := s.Depots(ctx)
	if err != nil {
		return nil, err
	}
	var all []FoundLine
	for _, d := range depots {
		// The flows as they were last read: asking git where the base
		// stands takes longer than the rest of a search, for each depot.
		repo := s.repos.last(d)
		if repo == nil {
			if repo, err = s.repos.load(ctx, d, ""); err != nil {
				continue
			}
		}
		flows, err := s.depotFlowsOver(d.Name, repo)
		if err != nil {
			continue
		}
		for _, f := range flows {
			all = append(all, FoundLine{f.Flow.Name, d.Name})
		}
	}
	return q.lines(all), nil
}
