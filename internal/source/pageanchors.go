package source

import (
	"bytes"
	"cmp"
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxPageAnchors is how many of a page's slides or frames PageAnchors lists,
// so that what the yard keeps with a page stays small whatever the page is.
const MaxPageAnchors = 200

// An id that is longer than maxAnchorID is no anchor, and a heading is cut at
// maxAnchorHeading characters: both are kept with the page and shown on a line.
const (
	maxAnchorID      = 200
	maxAnchorHeading = 120
)

// PageAnchor is one place of a page a comment can point at: a slide of a deck
// or a frame of a board, by its id, with the first heading inside it.
type PageAnchor struct {
	ID      string `json:"id"`
	Heading string `json:"heading,omitempty"`
}

// anchorClass is the class that makes an element an anchor of a page of a kind
// (PageKindOf): a board's lanes are rows of frames and none themselves.
var anchorClass = map[string]string{"deck": "slide", "board": "frame"}

// rawElements hold text and no markup up to their own end tag. noscript is not
// among them: a page is read where its scripts are off, and there it is markup.
var rawElements = []string{"script", "style", "title", "textarea", "xmp", "iframe", "noembed", "noframes"}

// voidElements have no content, so no heading can stand in one.
var voidElements = []string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr"}

// PageAt is an anchor of one version of a published page, as that version has
// it: what a comment on the page points at. Hash is the version's file.
type PageAt struct {
	Hash    string `json:"hash"`
	ID      string `json:"id"`
	Heading string `json:"heading,omitempty"`
	Version int    `json:"version"`
}

// Says names the place as every view shows it: "on B: two steps, version 1".
func (p PageAt) Says() string {
	return fmt.Sprintf("on %s, version %d", cmp.Or(p.Heading, p.ID), p.Version)
}

// openAnchor is a listed anchor whose element is not closed yet: depth counts
// the open elements of its own tag name, itself included.
type openAnchor struct {
	at    int
	tag   string
	depth int
}

// PageAnchors lists the anchors of a page of kind, in file order, at most
// MaxPageAnchors. total is how many a page with more has, and 0 for a page whose
// anchors are all listed. An
// element with no id is none, and nor is one with an id an earlier element
// has, since a link to that id opens the earlier one. Tags are read as a
// browser finds them, so a class in a comment, a script or an attribute's
// value makes no anchor. Every step moves on through b, so the work stays in
// proportion to the page, however it is made.
func PageAnchors(b []byte, kind string) (list []PageAnchor, total int) {
	class := anchorClass[kind]
	if class == "" {
		return nil, 0
	}
	seen := map[string]bool{}
	var open []openAnchor
	var heading *strings.Builder // the heading being read, nil outside one
	endHeading := func() {
		if heading == nil {
			return
		}
		text := anchorHeading(heading.String())
		for _, o := range open {
			if list[o.at].Heading == "" {
				list[o.at].Heading = text
			}
		}
		heading = nil
	}
	for i := 0; i < len(b); {
		n := bytes.IndexByte(b[i:], '<')
		if n < 0 {
			n = len(b) - i
		}
		if heading != nil && heading.Len() < 8*maxAnchorHeading {
			heading.Write(b[i : i+min(n, 8*maxAnchorHeading)])
		}
		i += n
		rest := b[i:]
		switch {
		case len(rest) == 0:
		case bytes.HasPrefix(rest, []byte("<!--")):
			i += commentEnd(rest)
		case len(rest) > 2 && rest[1] == '/' && htmlAlpha(rest[2]):
			raw, nameEnd := htmlTagName(b, i+2)
			_, end, _ := htmlTagAttrs(b, nameEnd, false)
			i = end
			name := strings.ToLower(string(raw))
			closes := headingTag(name)
			for j := range open {
				if open[j].tag == name {
					open[j].depth--
					closes = closes || open[j].depth == 0
				}
			}
			// A heading nobody closed ends with its slide, before the slide goes.
			if closes {
				endHeading()
			}
			open = slices.DeleteFunc(open, func(o openAnchor) bool { return o.depth == 0 })
		case len(rest) > 1 && htmlAlpha(rest[1]):
			raw, nameEnd := htmlTagName(b, i+1)
			attrs, end, whole := htmlTagAttrs(b, nameEnd, true)
			if !whole {
				i = len(b) // a browser drops a tag that the file ends in
				continue
			}
			i = end
			name := strings.ToLower(string(raw))
			for j := range open {
				if open[j].tag == name {
					open[j].depth++
				}
			}
			if id := html.UnescapeString(string(attrs.id)); hasClass(attrs.class, class) && anchorID(id) && !seen[id] {
				seen[id] = true
				if total++; total <= MaxPageAnchors {
					list = append(list, PageAnchor{ID: id})
					if !slices.Contains(voidElements, name) {
						open = append(open, openAnchor{at: len(list) - 1, tag: name, depth: 1})
					}
				}
			}
			switch {
			case headingTag(name):
				endHeading()
				if slices.ContainsFunc(open, func(o openAnchor) bool { return list[o.at].Heading == "" }) {
					heading = &strings.Builder{}
				}
			case name == "plaintext":
				// HTML never leaves plaintext mode: the rest is text, even if
				// it looks like the end of plaintext or another slide.
				i = len(b)
			case slices.Contains(rawElements, name):
				i += rawEnd(b[i:], name)
			case heading != nil && name == "br":
				heading.WriteByte(' ')
			}
		default:
			if heading != nil {
				heading.WriteByte('<')
			}
			i++
		}
	}
	endHeading()
	if total <= MaxPageAnchors {
		total = 0
	}
	return list, total
}

func headingTag(name string) bool {
	return len(name) == 2 && name[0] == 'h' && '1' <= name[1] && name[1] <= '6'
}

func hasClass(value []byte, class string) bool {
	names := strings.FieldsFunc(html.UnescapeString(string(value)), func(r rune) bool { return r < utf8.RuneSelf && htmlSpace(byte(r)) })
	return slices.Contains(names, class)
}

// anchorID reports whether id can name an anchor: it goes in a link and in an
// `at`, on one line.
func anchorID(id string) bool {
	return id != "" && len(id) <= maxAnchorID && utf8.ValidString(id) && !strings.ContainsFunc(id, unseen) && !strings.ContainsFunc(id, unicode.IsSpace)
}

// unseen is a character that draws nothing or turns the line around it, which
// neither an id nor a heading may put in the yard's own lines.
func unseen(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// anchorHeading is a heading's markup text as one line of words.
func anchorHeading(raw string) string {
	text := strings.Join(strings.Fields(html.UnescapeString(strings.ToValidUTF8(raw, ""))), " ")
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unseen(r) {
			return -1
		}
		return r
	}, text))
	if runes := []rune(text); len(runes) > maxAnchorHeading {
		text = string(runes[:maxAnchorHeading-3]) + "..."
	}
	return text
}

// commentEnd is how many bytes the comment that b opens with takes, by the ways
// a browser ends one: `<!-->`, `<!--->`, `-->` and `--!>`, or the end of b.
func commentEnd(b []byte) int {
	for _, whole := range []string{"<!-->", "<!--->"} {
		if bytes.HasPrefix(b, []byte(whole)) {
			return len(whole)
		}
	}
	for i := len("<!--"); ; i++ {
		n := bytes.Index(b[i:], []byte("--"))
		if n < 0 {
			return len(b)
		}
		i += n
		for _, end := range []string{"-->", "--!>"} {
			if bytes.HasPrefix(b[i:], []byte(end)) {
				return i + len(end)
			}
		}
	}
}

// rawEnd is where the end tag of the raw text element name starts in b, or the
// end of b for one that is never closed.
func rawEnd(b []byte, name string) int {
	for i := 0; ; i += 2 {
		n := bytes.Index(b[i:], []byte("</"))
		if n < 0 {
			return len(b)
		}
		i += n
		if tag, _ := htmlTagName(b[i:min(len(b), i+2+len(name)+1)], 2); asciiEqualFold(tag, name) {
			return i
		}
	}
}
