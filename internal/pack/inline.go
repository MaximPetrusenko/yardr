package pack

import (
	"encoding/base64"
	"html"
	"net/http"
	"net/url"
	"strings"
)

// InlinePictures writes into page the pictures, by file name, that an <img> of
// it names, each as a data: address: a page loads nothing from outside itself
// (docs/web.md, "Published pages"), so a picture beside it is seen only once
// it is in it. out is page with those src values replaced and no other byte
// changed, or page itself where none was. missing is each address the page
// names that none of the pictures answers, once each, in page order. The
// elements are found as scanFragment reads them, so an <img> in a comment or a
// script names nothing.
func InlinePictures(page []byte, pictures map[string][]byte) (out []byte, missing []string) {
	s := scanFragment(page)
	// The scan reads past a byte order mark, which the page keeps.
	mark := len(page) - len(s.src)
	done, seen := 0, map[string]bool{}
	for _, sp := range s.spans {
		if sp.kind != spanTag {
			continue
		}
		tag := s.src[sp.start:sp.end]
		// An end tag, a doctype and a tag the file ends in are no element.
		if len(tag) < 3 || !htmlAlpha(tag[1]) || tag[len(tag)-1] != '>' {
			continue
		}
		if name, _ := tagName(tag, 1); name != "img" {
			continue
		}
		value, from, to, _ := attributeSpan(tag, "src")
		address := urlText(value)
		if address == "" || hasPrefixFold(address, "data:") {
			continue
		}
		name := PictureName(address)
		data, given := pictures[name]
		kind := ""
		if given {
			kind = pictureType(name, data)
		}
		if kind == "" {
			if !seen[address] {
				seen[address] = true
				missing = append(missing, address)
			}
			continue
		}
		out = append(out, page[done:mark+sp.start+from]...)
		out = append(out, `"data:`+kind+";base64,"...)
		out = base64.StdEncoding.AppendEncode(out, data)
		out = append(out, '"')
		done = mark + sp.start + to
	}
	if out == nil {
		return page, missing
	}
	return append(out, page[done:]...), missing
}

// PictureName is the file name the address of a picture asks for, which is how
// InlinePictures matches it to a file: the last element of its path,
// percent-decoded, without what stands from a ? or a # on. "" for an address
// on a host (http:, https: or //), which names no file of the page's author.
func PictureName(address string) string {
	if strings.HasPrefix(address, "//") || hasPrefixFold(address, "http:") || hasPrefixFold(address, "https:") {
		return ""
	}
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		address = address[:i]
	}
	name := address[strings.LastIndexByte(address, '/')+1:]
	if plain, err := url.PathUnescape(name); err == nil {
		return plain
	}
	return name
}

// urlBreaks takes out the tabs and line breaks a browser takes out of an
// address.
var urlBreaks = strings.NewReplacer("\t", "", "\n", "", "\r", "")

// urlText is the value of an address attribute as a browser reads it: its
// character references resolved, the spaces and control characters at its ends
// taken off, and every tab and line break taken out.
func urlText(value string) string {
	return urlBreaks.Replace(strings.TrimFunc(html.UnescapeString(value), func(r rune) bool { return r <= ' ' }))
}

// hasPrefixFold reports whether s begins with prefix, in any case, as the
// scheme of an address is read.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// pictureType is what a data: address says the file name, holding data, is: an
// image type as the bytes say, or SVG's, which they do not tell, for a name
// ending in .svg. "" for a file that is no picture.
func pictureType(name string, data []byte) string {
	if kind := http.DetectContentType(data); strings.HasPrefix(kind, "image/") {
		return kind
	}
	if strings.HasSuffix(strings.ToLower(name), ".svg") {
		return "image/svg+xml"
	}
	return ""
}
