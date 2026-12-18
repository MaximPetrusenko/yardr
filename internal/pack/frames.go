package pack

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// The kinds of page a frame is made for: a document, a slide deck and a
// design board. A page says its own kind in its head (<meta
// name="yardr:kind">, source.PageKindOf); a line files each frame it carries
// under the kind of page it dresses (docs/design/2026-12-14-yardr-mpps-page-kinds.md,
// section 3.4).
const (
	FrameKindPage  = "page"
	FrameKindDeck  = "deck"
	FrameKindBoard = "board"
)

// FrameKinds are the kinds a frame is filed under, in the order a plan, a
// record and a message list them: page first, since frame: is its shorthand.
var FrameKinds = []string{FrameKindPage, FrameKindDeck, FrameKindBoard}

// framesAPI is the pack API that brought frames: (the frame of each kind).
const framesAPI = 18

// frameOf is the pack's frame for kind, nil where it names none.
func (p *Pack) frameOf(kind string) *FrameFile {
	if kind == FrameKindPage {
		return p.Frame
	}
	return p.Frames[kind]
}

// frameFiles are the slash paths of the pack's frames, whatever their kind,
// in the order of FrameKinds.
func (p *Pack) frameFiles() []string {
	var out []string
	for _, kind := range FrameKinds {
		if f := p.frameOf(kind); f != nil {
			out = append(out, f.File)
		}
	}
	return out
}

// hasFrames reports whether the pack carries a frame of any kind.
func (p *Pack) hasFrames() bool { return p.Frame != nil || len(p.Frames) > 0 }

// frameOf is the plan's frame for kind, as Pack.frameOf says of the pack's.
func (p *Plan) frameOf(kind string) *FrameFile {
	if kind == FrameKindPage {
		return p.Frame
	}
	return p.Frames[kind]
}

// hasFrames reports whether the plan's pack carries a frame of any kind.
func (p *Plan) hasFrames() bool { return p.Frame != nil || len(p.Frames) > 0 }

// installedFrames are the absolute paths an import of this plan would leave
// the pack's deck and board frames at, by kind, as installedFrame says of the
// page's; nil for a pack with neither, so that the record of a pack that
// carries one frame is byte for byte what it was.
func (p *Plan) installedFrames() map[string]string {
	var out map[string]string
	for _, kind := range FrameKinds[1:] {
		if p.Frames[kind] != nil {
			if out == nil {
				out = map[string]string{}
			}
			out[kind] = p.installedFrame(kind)
		}
	}
	return out
}

// recordedFrame is the absolute path of the installed frame of kind that the
// import record rec brought, "" where it brought none.
func recordedFrame(rec store.PackImport, kind string) string {
	if kind == FrameKindPage {
		return rec.Frame
	}
	return rec.Frames[kind]
}

// recordedFrames are the paths of every installed frame the record names.
func recordedFrames(rec store.PackImport) []string {
	var out []string
	for _, kind := range FrameKinds {
		if path := recordedFrame(rec, kind); path != "" {
			out = append(out, path)
		}
	}
	return out
}

// kindProblem is what is wrong with text as the frame of kind, in the words
// that follow a frame's name, or "" where nothing is. A frame for a deck or a
// board carries <meta name="yardr:kind" content="<its kind>"> in its head, so
// that every page made in it says its kind in its own bytes, where a view or a
// peer reads it (source.PageKindOf). A page frame is held to nothing: a line's
// frame: may already be one that says deck, and the pages made in it read as
// decks, as they do today.
func kindProblem(kind string, text []byte) string {
	if kind == "" || kind == FrameKindPage || source.PageKindOf(text) == kind {
		return ""
	}
	return fmt.Sprintf("does not say it is a %[1]s: its head holds no <meta name=\"yardr:kind\" content=\"%[1]s\">, which each page made in it carries so that a view shows it as a %[1]s", kind)
}

// frames reads the pack's frame keys: frame, the page frame (API 4), and
// frames (API 18), a mapping of a kind to the frame file made for it, of which
// frame is the shorthand for the page's entry. A line gives one of them, since
// both would name the page frame twice. Each file is read as frame is, and a
// deck or a board frame must also say its kind (kindProblem). The page frame is
// answered apart from the others because it is what the plan, the record and
// the exports of API 4 have always called the frame. root is searched for
// frames here, where the rest of the frame reading is, and not by a case of the
// loop over the root's keys, which has already checked that it stands once.
func (r *reader) frames(p *Pack, root *yaml.Node, frame *entry) (*FrameFile, map[string]*FrameFile) {
	page := r.frame(p, frame, FrameKindPage)
	k, v := lookup(root, "frames")
	if k == nil {
		return page, nil
	}
	if p.Kind == KindSource {
		r.errf(k, "frames", "a connector carries sources alone, and no frames")
		return nil, nil
	}
	if p.API < framesAPI {
		r.errf(k, "frames", "frames requires api: %d or higher (this line says api: %d; docs/pack-api.md)", framesAPI, p.API)
	}
	if frame != nil {
		r.errf(k, "frames", "frames and frame both name the page frame: frame: <file> is frames: {page: <file>}, so give one of them")
	}
	if v.Kind == yaml.MappingNode && len(v.Content) == 0 {
		r.errf(v, "frames", "empty: name a frame for a kind of page (%s), or leave frames out", strings.Join(FrameKinds, ", "))
		return page, nil
	}
	others := map[string]*FrameFile{}
	byPath := map[string]string{}
	for _, e := range r.entries(v, "frames", FrameKinds...) {
		f := r.frame(p, &e, e.key)
		if f == nil {
			continue
		}
		if kind, ok := byPath[f.File]; ok {
			r.errf(e.v, e.path, "%s %s is also the %s frame: a path is one thing, and a frame is for one kind of page", frameWhat(e.key), f.File, kind)
			continue
		}
		byPath[f.File] = e.key
		if e.key == FrameKindPage {
			page = f
			continue
		}
		others[e.key] = f
	}
	if len(others) == 0 {
		others = nil
	}
	return page, others
}

// frameWhat names a frame of kind in a message: "frame" for the page's, which
// is what it has been called, else "deck frame" or "board frame".
func frameWhat(kind string) string {
	if kind == FrameKindPage {
		return "frame"
	}
	return kind + " frame"
}

// lookup is the key and value of m's entry named key, nil where it has none.
func lookup(m *yaml.Node, key string) (k, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Kind == yaml.ScalarNode && m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// isKindFrame reports whether path is a deck or a board frame the record names.
func isKindFrame(rec store.PackImport, path string) bool {
	return slices.Contains(slices.Collect(maps.Values(rec.Frames)), path)
}

// leftFrames says in the export's Left each deck and board frame that an
// import of the depot's brought, and the one of each kind that the yard's
// active line brings where the depot's own has none, since that is the frame
// the depot's decks and boards are made in: an export carries the page frame
// alone, and what it leaves is never left unsaid, as a page frame the depot
// does not use is not.
func (e *exporter) leftFrames(all []store.PackImport) {
	active, _ := activeFrame(all, e.depot.Name)
	yard, hasYard := activeFrame(all, "")
	for _, kind := range FrameKinds[1:] {
		var brought []store.PackImport
		for _, rec := range all {
			if rec.Depot == e.depot.Name && rec.Frames[kind] != "" {
				brought = append(brought, rec)
			}
		}
		if hasYard && yard.Frames[kind] != "" && active.Frames[kind] == "" {
			brought = append(brought, yard)
		}
		for _, rec := range brought {
			rel, err := filepath.Rel(config.At(e.o.Home).Pack(rec.Pack), rec.Frames[kind])
			if err != nil {
				rel = rec.Frames[kind]
			}
			e.left("frame: %s: not in the line: %s %s brought the %s frame %s, which an export does not carry: it carries the page frame alone, so a %s made under an import of the export is made in the %s frame of the yard's line, or else of the default line", rec.Pack, RecordNoun(rec), rec.Pack, kind, filepath.ToSlash(rel), kind, kind)
		}
	}
}
