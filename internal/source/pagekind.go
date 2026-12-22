package source

import "bytes"

// pageKindLimit bounds how much of a page's head PageKindOf scans, so a large
// HTML file without a closing head tag cannot force a full-file read.
const pageKindLimit = 64 << 10

// PageKindOf scans the HTML head of b for the first
// <meta name="yardr:kind" content="..."> element, stopping at </head>, <body,
// or at most the first 64 KiB. Tag and attribute names are matched ASCII
// case-insensitively. It returns "deck" or "board", and "" for anything else.
func PageKindOf(b []byte) string {
	if len(b) > pageKindLimit {
		b = b[:pageKindLimit]
	}
	for i := 0; i < len(b); {
		n := bytes.IndexByte(b[i:], '<')
		if n < 0 {
			return ""
		}
		i += n
		rest := b[i:]
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			end := bytes.Index(rest[4:], []byte("-->"))
			if end < 0 {
				return ""
			}
			i += 4 + end + 3
		case len(rest) > 2 && rest[1] == '/' && htmlAlpha(rest[2]):
			name, nameEnd := htmlTagName(b, i+2)
			if asciiEqualFold(name, "head") {
				return ""
			}
			end := bytes.IndexByte(b[nameEnd:], '>')
			if end < 0 {
				return ""
			}
			i = nameEnd + end + 1
		case len(rest) > 1 && htmlAlpha(rest[1]):
			name, nameEnd := htmlTagName(b, i+1)
			if asciiEqualFold(name, "body") {
				return ""
			}
			isMeta := asciiEqualFold(name, "meta")
			attrs, end, whole := htmlTagAttrs(b, nameEnd, isMeta)
			if !whole {
				return ""
			}
			i = end
			if isMeta && attrs.hasName && string(attrs.name) == "yardr:kind" {
				// Only the first <meta name="yardr:kind"> counts: an unknown or
				// missing content value reads as a document even if another follows.
				switch string(attrs.content) {
				case "deck":
					return "deck"
				case "board":
					return "board"
				default:
					return ""
				}
			}
		default:
			i++
		}
	}
	return ""
}

type metaAttrs struct {
	hasName, hasContent bool
	name, content       []byte
	id, class           []byte // as written, nil for a tag without one
}

func htmlSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func htmlAlpha(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

func htmlTagName(b []byte, i int) ([]byte, int) {
	j := i
	for j < len(b) && !htmlSpace(b[j]) && b[j] != '/' && b[j] != '>' {
		j++
	}
	return b[i:j], j
}

// asciiEqualFold reports whether b equals lower (an all-lowercase ASCII string)
// ignoring ASCII letter case.
func asciiEqualFold(b []byte, lower string) bool {
	if len(b) != len(lower) {
		return false
	}
	for i := range b {
		c := b[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// htmlTagAttrs scans a tag's attributes from i until its closing '>'. When
// collect is true, it records the first name, content, id and class attributes
// seen.
func htmlTagAttrs(b []byte, i int, collect bool) (metaAttrs, int, bool) {
	var out metaAttrs
	for i < len(b) {
		switch c := b[i]; {
		case htmlSpace(c):
			i++
		case c == '>':
			return out, i + 1, true
		case c == '/' && i+1 < len(b) && b[i+1] == '>':
			return out, i + 2, true
		case c == '/':
			i++
		default:
			nameStart := i
			i++
			for i < len(b) && !htmlSpace(b[i]) && b[i] != '/' && b[i] != '>' && b[i] != '=' {
				i++
			}
			attrName := b[nameStart:i]
			j := i
			for j < len(b) && htmlSpace(b[j]) {
				j++
			}
			var val []byte
			if j < len(b) && b[j] == '=' {
				for j++; j < len(b) && htmlSpace(b[j]); j++ {
				}
				if j >= len(b) {
					return out, len(b), false
				}
				switch b[j] {
				case '"', '\'':
					k := bytes.IndexByte(b[j+1:], b[j])
					if k < 0 {
						return out, len(b), false
					}
					val = b[j+1 : j+1+k]
					i = j + 1 + k + 1
				case '>':
					i = j
				default:
					vStart := j
					for j < len(b) && !htmlSpace(b[j]) && b[j] != '>' {
						j++
					}
					val = b[vStart:j]
					i = j
				}
			}
			if collect {
				switch {
				case !out.hasName && asciiEqualFold(attrName, "name"):
					out.hasName = true
					out.name = val
				case !out.hasContent && asciiEqualFold(attrName, "content"):
					out.hasContent = true
					out.content = val
				case out.id == nil && asciiEqualFold(attrName, "id"):
					out.id = val
				case out.class == nil && asciiEqualFold(attrName, "class"):
					out.class = val
				}
			}
		}
	}
	return out, len(b), false
}
