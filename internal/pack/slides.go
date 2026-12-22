package pack

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"
)

// An idClass is a class whose elements must each have an id of their own: a
// refusal calls the element by the class, and offers an id that begins with id,
// as the s of s1.
type idClass struct{ class, id string }

// idRule holds the classes a kind of page names by id and why. An element of
// two classes counts as the first of them.
type idRule struct {
	classes []idClass
	reason  string
}

var idRules = map[string]idRule{
	FrameKindDeck: {
		classes: []idClass{{"slide", "s"}},
		reason:  "since a link and a comment name a slide by its id",
	},
	FrameKindBoard: {
		classes: []idClass{{"lane", "lane"}, {"frame", "frame"}},
		reason:  "since a link may name a lane or a frame and a comment may name a frame by its id",
	},
}

// maxNamed is how many elements without an id a refusal names one by one: a
// deck made in a hurry can have a hundred, and the rest are said as a count.
const maxNamed = 5

// idProblem is what is wrong with the ids in a fragment of kind, as the
// sentence that refuses it, or "" where nothing is, as for a kind that asks for
// none. Every slide of a deck, and every lane and frame of a board, needs an id,
// because a link (#s3) and a comment name it by that, so an element with none is
// named by what the author can find in the file: its number among those of its
// class, its line and its tag. The elements are found as a browser finds them,
// by the start tags the scan read, so a class in a comment, a script or an
// attribute's value makes no element, and an id that is empty is no id.
func idProblem(s *frameScan, kind string) string {
	rule, ok := idRules[kind]
	if !ok {
		return ""
	}
	classes := rule.classes
	seen, missing := make([]int, len(classes)), make([]int, len(classes))
	var bare []string
	example := ""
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
		names := strings.FieldsFunc(html.UnescapeString(class), asciiSpace)
		i := slices.IndexFunc(classes, func(c idClass) bool { return slices.Contains(names, c.class) })
		if i < 0 {
			continue
		}
		seen[i]++
		if id, _ := startAttribute(tag, "id"); strings.TrimFunc(html.UnescapeString(id), asciiSpace) != "" {
			continue
		}
		missing[i]++
		if example == "" {
			example = fmt.Sprintf("<section class=\"%s\" id=\"%s%d\">", classes[i].class, classes[i].id, seen[i])
		}
		bare = append(bare, fmt.Sprintf("%s %d at line %d (%s)", classes[i].class, seen[i], s.line(sp.start), shownTag(tag)))
	}
	if len(bare) == 0 {
		return ""
	}
	named, more := bare, ""
	if len(bare) > maxNamed {
		named, more = bare[:maxNamed], fmt.Sprintf(", and %d more", len(bare)-maxNamed)
	}
	var has, every []string
	for i, c := range classes {
		every = append(every, c.class)
		switch {
		case missing[i] == 1:
			has = append(has, "a "+c.class)
		case missing[i] > 1:
			has = append(has, fmt.Sprintf("%d %ss", missing[i], c.class))
		}
	}
	return fmt.Sprintf("the fragment has %s with no id, %s%s: give every %s an id of its own, as %s, %s (yardr page show --kind %s)",
		strings.Join(has, " and "), strings.Join(named, ", "), more, strings.Join(every, " and "), example, rule.reason, kind)
}

// asciiSpace is what HTML splits a class list on and trims an id of.
func asciiSpace(r rune) bool { return r < unicode.MaxASCII && htmlSpace(byte(r)) }

// shownTag is a start tag as a refusal quotes it: on one line, with no control
// character, and cut where it runs on, so that the author finds the element by
// it.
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
