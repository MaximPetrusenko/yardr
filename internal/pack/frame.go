package pack

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"yardr.dev/yardr/packs"
)

// MaxFrame bounds a pack's page frame. It is copied into every page made
// under it, so what it weighs, it weighs once for each of them.
const MaxFrame = 256 << 10

// maxFrameFaults is how many faults of a frame a check names: a frame can
// have one for every few bytes, and the rest is said as a count.
const maxFrameFaults = 25

// FrameFile is a pack's page frame (pack.yaml's frame): the one HTML file new
// pages are made in. File is its slash path in the pack and Bytes what it
// holds, which the plan says beside the digest that pins it.
type FrameFile struct {
	File  string `json:"file"`
	Bytes int    `json:"bytes"`
}

// isFrame reports whether rel is one of the pack's frames, of any kind.
func (p *Pack) isFrame(rel string) bool { return slices.Contains(p.frameFiles(), rel) }

// script reports whether the pack's file rel is a script: what a run: group
// names, which runs as the user who runs the yard, and so is copied
// executable. The frame is not one, though nothing is filled in it either: a
// reader's browser runs its script, and only when the reader chooses.
func (p *Pack) script(rel string) bool {
	return slices.ContainsFunc(p.Groups, func(g Group) bool { return g.Run == rel })
}

// frame reads the pack's frame of kind, where e is it (the frame key, or the
// kind's entry of frames): the file as rel reads a role, then what only this
// file is held to. It must have something in it, hold at most MaxFrame bytes
// and meet the title contract, which names where the page's title and content
// go (frameFaults), and a deck or a board frame must say its kind in its head
// (kindProblem). Its path may be no other file's of the pack, since the frame
// is copied as it stands and a role is filled in, a script run, so one path
// read two ways would be one of them wrongly. A pack of kind source has its
// own refusal of the key, and the file is not read.
//
// A mistake of the whole file is told at the frame key, where the pack names
// it. One at a place in it is told at that line of the frame, for the author
// who has the frame open.
func (r *reader) frame(p *Pack, e *entry, kind string) *FrameFile {
	if e == nil || p.Kind == KindSource {
		return nil
	}
	what := frameWhat(kind)
	clean := r.rel(e.v, e.path, what)
	if clean == "" {
		return nil
	}
	if uses := p.pathUses(clean); len(uses) > 0 {
		r.errf(e.v, e.path, "%s %s is also %s: a path is one thing, and the frame is copied as it stands where that would have it filled in or run", what, clean, strings.Join(uses, " and "))
	}
	text, err := r.reads.file(clean)
	switch {
	case err != nil:
		r.errf(e.v, e.path, "%s %s: %v", what, clean, err)
		return nil
	case strings.TrimSpace(string(text)) == "":
		r.errf(e.v, e.path, "%s %s is empty: a frame is a whole page, with a place for its title and one for its content", what, clean)
		return nil
	case len(text) > MaxFrame:
		r.errf(e.v, e.path, "%s %s holds %d bytes: at most %d, since it is copied into every page made under it", what, clean, len(text), MaxFrame)
		return nil
	}
	faults := frameFaults(text)
	for i, f := range faults {
		if i == maxFrameFaults {
			r.errf(e.v, e.path, "%s %s has %d more faults than these: mend these, and check again", what, clean, len(faults)-i)
			break
		}
		if f.line == 0 {
			r.errf(e.v, e.path, "%s %s %s", what, clean, f.msg)
			continue
		}
		r.late = append(r.late, Error{File: joinName(r.dir, clean), Line: f.line, Key: e.path, Msg: f.msg})
	}
	if msg := kindProblem(kind, text); msg != "" {
		r.errf(e.v, e.path, "%s %s %s", what, clean, msg)
	}
	return &FrameFile{File: clean, Bytes: len(text)}
}

// pathUses says what else the pack's file rel is: the role of a group or a
// crew member, the script of a group, a stage file, the setup notes, a
// declaration or a program of one.
func (p *Pack) pathUses(rel string) []string {
	var uses []string
	for _, g := range p.Groups {
		if g.Agent == rel {
			uses = append(uses, "the role of group "+g.Name)
		}
		if g.Run == rel {
			uses = append(uses, "the script of group "+g.Name)
		}
	}
	for _, m := range p.Crew {
		if m.Role == rel {
			uses = append(uses, "the role of crew member "+m.Name)
		}
	}
	for _, f := range p.Flows {
		for _, s := range f.Stages {
			if s.File == rel {
				uses = append(uses, fmt.Sprintf("the stage file of stage %s of flow %s", s.Name, f.Name))
			}
		}
	}
	if p.Setup == rel {
		uses = append(uses, "the setup notes")
	}
	for _, d := range p.Declared {
		if d.File == rel {
			uses = append(uses, "the declaration of source "+d.Name)
		}
		for _, c := range d.Declaration.Commands() {
			if use := "a program of the declaration of source " + d.Name; c.Relative() && path.Join(declDir(d.File), c.Argv[0]) == rel && !slices.Contains(uses, use) {
				uses = append(uses, use)
			}
		}
	}
	return uses
}

// frames copies the installed bytes a new page of each kind would use.
// The embedded defaults have no installed file to carry.
func (e *exporter) frames() error {
	carried := map[string]string{}
	for _, kind := range FrameKinds {
		eff, err := frameFor(e.ctx, e.st, e.o.Home, e.depot.Name, kind)
		if errors.Is(err, errNoFrame) {
			continue
		}
		if err != nil {
			return err
		}
		if eff.Path == "" {
			e.left("frame: %s: not in the line: depot %s uses the default %s frame of frame %s, which is read from the binary and stands in no line file: an import of this line falls back to it", packs.PageFrame, e.depot.Name, kind, packs.PageFrame)
			continue
		}
		rel := e.framePath(eff)
		f := &FrameFile{File: rel, Bytes: len(eff.Bytes)}
		if kind == FrameKindPage {
			e.p.Frame = f
		} else {
			if e.p.Frames == nil {
				e.p.Frames = map[string]*FrameFile{}
			}
			e.p.Frames[kind] = f
		}
		e.files[rel] = exportFile{text: eff.Bytes, mode: 0o644, from: eff.Path}
		carried[kind] = eff.Path
	}
	all, err := e.st.Packs(e.ctx)
	if err != nil {
		return err
	}
	e.leftFrames(all, carried)
	return nil
}

// A role, script, stage file or frame from another line may already
// use the frame's path, even as a directory. The usual fallback can
// itself be the path another kind brought.
func (e *exporter) framePath(f ResolvedFrame) string {
	taken := func(rel string) bool {
		for file := range e.files {
			if file == rel || strings.HasPrefix(file, rel+"/") || strings.HasPrefix(rel, file+"/") {
				return true
			}
		}
		return false
	}
	if !taken(f.File) {
		return f.File
	}
	rel := "frames/" + f.Kind + ".html"
	for n := 2; taken(rel); n++ {
		rel = fmt.Sprintf("frames-%d/%s.html", n, f.Kind)
	}
	return rel
}

// head uses the oldest API that can name the exported stages and frames, so a
// line with a page frame alone still reads under API 4.
func (e *exporter) head(root *yaml.Node) {
	add(root, "name", str(e.p.Name))
	api := 0
	if len(e.p.Frames) > 0 {
		api = framesAPI
	} else if e.p.Frame != nil {
		api = 4
	}
	for _, f := range e.p.Flows {
		for _, s := range f.Stages {
			if s.Max != 0 || s.Pace != "" || len(s.For) > 0 {
				api = max(api, stageKeysAPI)
			}
		}
	}
	if api != 0 {
		add(root, "api", scalar("!!int", strconv.Itoa(api)))
	}
	if len(e.p.Frames) > 0 {
		frames := mapping(true)
		for _, kind := range FrameKinds {
			if f := e.p.frameOf(kind); f != nil {
				add(frames, kind, str(f.File))
			}
		}
		add(root, "frames", frames)
	} else if e.p.Frame != nil {
		add(root, "frame", str(e.p.Frame.File))
	}
}
