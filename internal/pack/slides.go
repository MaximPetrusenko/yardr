package pack

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"
)

// slideClass is the class that makes an element a slide of a deck.
const slideClass = "slide"

// maxSlidesNamed is how many slides without an id a refusal names one by one:
// a deck made in a hurry can have a hundred, and the rest are said as a count.
const maxSlidesNamed = 5

// slideProblem is what is wrong with the slides of a deck's fragment, as the
// sentence that refuses it, or "" where nothing is. Every slide needs an id,
// because a link (#s3) and a comment name a slide by it, so a slide with none
// is named by what the author can find in the file: its number among the
// slides, its line and its tag. The slides are found as a browser finds
// elements, by the start tags the scan read, so a class in a comment, a script
// or an attribute's value makes no slide, and an id that is empty is no id.
func slideProblem(s *frameScan) string {
	var bare []string
	slides, first := 0, 0
	for _, sp := range s.spans {
		if sp.kind != spanTag {
			continue
		}
		tag := s.src[sp.start:sp.end]
		// An end tag, a doctype and a tag the file ends in are no element.
		if len(tag) < 3 || !htmlAlpha(tag[1]) || tag[len(tag)-1] != '>' {
			continue
		}
		class, _ := startAttribute(tag, "class")
		if !slices.Contains(strings.FieldsFunc(html.UnescapeString(class), asciiSpace), slideClass) {
			continue
		}
		slides++
		if id, _ := startAttribute(tag, "id"); strings.TrimFunc(html.UnescapeString(id), asciiSpace) == "" {
			if first == 0 {
				first = slides
			}
			bare = append(bare, fmt.Sprintf("slide %d at line %d (%s)", slides, s.line(sp.start), shownTag(tag)))
		}
	}
	if len(bare) == 0 {
		return ""
	}
	named, more := bare, ""
	if len(bare) > maxSlidesNamed {
		named, more = bare[:maxSlidesNamed], fmt.Sprintf(", and %d more", len(bare)-maxSlidesNamed)
	}
	has := "a slide with no id"
	if len(bare) > 1 {
		has = fmt.Sprintf("%d slides with no id", len(bare))
	}
	return fmt.Sprintf("the fragment has %s, %s%s: give every slide an id of its own, as <section class=\"slide\" id=\"s%d\">, since a link and a comment name a slide by its id (yardr page show --kind deck)",
		has, strings.Join(named, ", "), more, first)
}

// asciiSpace is what HTML splits a class list on and trims an id of.
func asciiSpace(r rune) bool { return r < unicode.MaxASCII && htmlSpace(byte(r)) }

// shownTag is a start tag as a refusal quotes it: on one line, with no control
// character, and cut where it runs on, so that the author finds the slide by it.
func shownTag(tag []byte) string {
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(string(tag)), " "))
	if runes := []rune(text); len(runes) > 72 {
		text = string(runes[:69]) + "..."
	}
	return text
}
