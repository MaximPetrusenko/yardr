package pack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

// ResolvedFrame is the frame that dresses a new page in one scope: the
// pack it came from, where its bytes stand, and the SHA-256 of the bytes
// read. Bytes are those bytes, so the sum is always of what a page would
// be made from, never of what an import once installed.
type ResolvedFrame struct {
	// Pack is the name of the pack the frame came from: the pack whose
	// import is its scope's active one, or pageframe, the embedded
	// default.
	Pack string `json:"pack"`
	// File is the frame's slash path in its pack, the key a pack names it
	// by: what a page made in it records beside the pack's name, since the
	// absolute path below is this yard's own.
	File string `json:"file"`
	// Path is the installed frame's absolute path under the yard's home.
	// It is empty for the embedded default, whose bytes are read from the
	// binary (packs.FS) and stand in no installed file.
	Path string `json:"path,omitempty"`
	// SHA256 is the sum of Bytes as read. An installed frame edited by
	// hand since its import is used as it stands, so this sum can differ
	// from the one the import recorded on its file object (the checked
	// and imported bytes): the two name different bytes, and each test
	// holds them apart.
	SHA256 string `json:"sha256"`
	// Bytes are the frame's bytes as read, the ones SHA256 sums and the
	// ones a page is dressed from.
	Bytes []byte `json:"-"`
	// Chosen is which step of the resolution chose the frame: "depot" for
	// the depot's own active frame, "yard" for the yard's, "default" for the
	// embedded one.
	Chosen string `json:"chosen"`
	// Noun names what the frame's pack is ("frame" or "line") for messages.
	Noun string `json:"-"`
	// Kind is the kind of page the frame was resolved for (FrameKinds): the
	// frame is the one a page of that kind is made in, and a deck or a board
	// frame is held to saying so (kindProblem).
	Kind string `json:"kind"`
}

func (f ResolvedFrame) noun() string {
	if f.Noun != "" {
		return f.Noun
	}
	return "frame"
}

// FrameFor is frameFor for a depot ("" for a bead with no depot, and for
// a mail page, which likewise takes the yard's frame) and a kind of page
// (FrameKinds): the depot's active frame, then the yard's, then the embedded
// default of the pageframe pack. It reads the store's records and the one
// installed file they name, never a pack's source and never a URL: a pack
// read from a URL was installed by its apply from the bytes its plan hashed,
// so the installed copy is the only copy wrapping ever reads.
func FrameFor(ctx context.Context, st store.API, home, depot, kind string) (ResolvedFrame, error) {
	return frameFor(ctx, st, home, depot, kind)
}

// frameFor resolves the frame for depot as FrameFor says, from the default
// line the binary carries. The read that sections 3.3 and 3.7 of the
// page-frame design use lives here, beside planner, so the store is never
// asked to read a pack file.
func frameFor(ctx context.Context, st store.API, home, depot, kind string) (ResolvedFrame, error) {
	sub, err := fs.Sub(packs.FS, packs.PageFrame)
	if err != nil {
		return ResolvedFrame{}, err
	}
	return frameForIn(ctx, st, home, depot, kind, sub)
}

// An export can skip a kind with no frame, but must report a frame it
// cannot read, even when the installed file is missing.
var errNoFrame = errors.New("the depot's line and the yard's bring none")

// frameForIn is frameFor with the default line read from defaults, the
// directory of a line as packs.FS holds pageframe's. Each kind resolves on
// its own, by the three steps: the depot's active line's frame for the kind,
// then the yard's, then the default line's, a step that has none for the
// kind passing the kind down. So a line that brings a document frame alone
// gets the next step's deck, and the default line is the last.
func frameForIn(ctx context.Context, st store.API, home, depot, kind string, defaults fs.FS) (ResolvedFrame, error) {
	if !slices.Contains(FrameKinds, kind) {
		return ResolvedFrame{}, fmt.Errorf("no frame is made for %q: a frame is for one of %s", kind, strings.Join(FrameKinds, ", "))
	}
	recs, err := st.Packs(ctx)
	if err != nil {
		return ResolvedFrame{}, err
	}
	installed := func(scope, chosen string) (f ResolvedFrame, ok bool, err error) {
		rec, found := activeFrame(recs, scope)
		path := recordedFrame(rec, kind)
		if !found || path == "" {
			return f, false, nil
		}
		f, err = readInstalled(home, rec, path)
		f.Chosen, f.Kind = chosen, kind
		return f, true, err
	}
	if depot != "" {
		if f, ok, err := installed(depot, "depot"); ok {
			return f, err
		}
	}
	if f, ok, err := installed("", "yard"); ok {
		return f, err
	}
	// The embedded default: read from the binary as it stands, so every
	// page can always be made, imported or not.
	p, err := Load(defaults, packs.Embedded)
	if err != nil {
		return ResolvedFrame{}, fmt.Errorf("the embedded default frame does not read as a frame, which is a mistake of yardr, not of the yard: %w", err)
	}
	frame := p.frameOf(kind)
	switch {
	case frame != nil:
	case kind == FrameKindPage:
		return ResolvedFrame{}, fmt.Errorf("the embedded frame %s carries no frame, which is a mistake of yardr, not of the yard", packs.PageFrame)
	default:
		return ResolvedFrame{}, fmt.Errorf("no %s frame applies: %w, and the default line %s carries none", kind, errNoFrame, p.Name)
	}
	text, err := fs.ReadFile(defaults, frame.File)
	if err != nil {
		return ResolvedFrame{}, err
	}
	return ResolvedFrame{Pack: p.Name, File: frame.File, SHA256: sum(text), Bytes: text, Chosen: "default", Noun: "frame", Kind: kind}, nil
}

// activeFrame is the record of scope (a depot, or "" for the yard) whose
// frames are the chosen ones, by the written FrameActive flag. At most one
// stands per scope, because RecordPack clears the rest; a record with no
// frame path, of any kind, is never the choice, whatever an old record says.
func activeFrame(recs []store.PackImport, scope string) (store.PackImport, bool) {
	for _, r := range recs {
		if r.Depot == scope && r.FrameActive && len(recordedFrames(r)) > 0 {
			return r, true
		}
	}
	return store.PackImport{}, false
}

// readInstalled reads the installed frame the record rec names at frame, as
// it stands: a hand edit is the operator's, so the bytes and their sum are of
// the file as found, not of the bytes the import recorded. The record is
// written by whoever the yard's policy lets apply the pack, the operator by
// the core's rule, or by a delegated run held to the server's own reading of
// the pack (store.RecordPack), never by a crew member's pane. It is read back
// here all the same, and the bytes go into pages others read, so the path is
// read only inside the pack's own installed directory, through a root that
// refuses a .. or a symlink leading out of it: a record naming another file
// (a key, the yard's config) is refused, never read.
func readInstalled(home string, rec store.PackImport, frame string) (ResolvedFrame, error) {
	noun := RecordNoun(rec)
	dir := config.At(home).Pack(rec.Pack)
	rel, err := filepath.Rel(dir, frame)
	if err != nil || filepath.Base(rec.Pack) != rec.Pack || !filepath.IsLocal(rec.Pack) || !filepath.IsLocal(rel) {
		return ResolvedFrame{}, fmt.Errorf("the frame of %s %s, %s: not a file of its installed directory %s", noun, rec.Pack, frame, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ResolvedFrame{}, fmt.Errorf("the frame of %s %s, %s: %w", noun, rec.Pack, frame, err)
	}
	defer root.Close()
	text, err := root.ReadFile(rel)
	if err != nil {
		return ResolvedFrame{}, fmt.Errorf("the frame of %s %s, %s: %w", noun, rec.Pack, frame, err)
	}
	return ResolvedFrame{Pack: rec.Pack, File: filepath.ToSlash(rel), Path: frame, SHA256: sum(text), Bytes: text, Noun: noun}, nil
}

// FrameOnly reports whether the pack is its frames and nothing beside them:
// a frame of any kind, and with name and api at most the setup notes, with no
// kind, flows, groups, crew, sources or presets. Such a pack is YardWide
// without being of kind source, so it alone beside a source pack may be
// applied with no --depot, as the yard's frame. A frame beside anything
// more is applied per depot as any pack is, or its frame is split into a
// frame-only pack for the yard.
func (p *Pack) FrameOnly() bool {
	return p.hasFrames() && p.Kind == "" && len(p.Flows) == 0 && len(p.Groups) == 0 && len(p.Crew) == 0 &&
		len(p.Sources) == 0 && len(p.Declared) == 0 && len(p.Presets) == 0
}

// frameObject plans the pack's frames as the files of a yard-wide plan
// (buildWithoutDepot), each copied and hashed exactly as planner.files copies
// a depot pack's frame: planner.file gives it mode 0644, since Pack.script
// spares the frame, and nothing is filled in it.
func (b *planner) frameObject() error {
	for _, rel := range b.p.frameFiles() {
		op := &FileOp{To: b.installed(rel), Fill: b.p.Filled(rel)}
		if err := b.file(rel, op); err != nil {
			return err
		}
	}
	return nil
}

// frameUse settles the plan's frame lines from the scope's active record
// before anything is written, never from the newest import's At: a frame is
// chosen for the scope only where the scope has none yet, so a second pack
// with a frame does not take the scope from the one it has.
func (b *planner) frameUse() {
	if !b.p.hasFrames() {
		return
	}
	scope := b.o.Depot
	if rec, ok := activeFrame(b.all, scope); ok {
		b.plan.frameActive = rec.Pack == b.p.Name || slices.Contains(b.plan.Replaces, rec.Pack)
	} else {
		b.plan.frameActive = true
		b.plan.FrameUse = fmt.Sprintf("frame: %s would use %s's frame (was %s's)", inDepot(scope), b.p.Name, packs.PageFrame)
	}
	// One installed copy serves every scope whose active record names
	// this path, so newly created or replaced bytes reach them together.
	for _, o := range b.plan.Objects {
		if o.Kind != "file" || !b.p.isFrame(o.Name) || (o.Action != Create && o.Action != Change) {
			continue
		}
		installed := b.installed(o.Name)
		for _, r := range b.all {
			if r.Depot != scope && r.FrameActive && slices.Contains(recordedFrames(r), installed) && !slices.Contains(b.plan.FrameShared, inDepot(r.Depot)) {
				b.plan.FrameShared = append(b.plan.FrameShared, inDepot(r.Depot))
			}
		}
	}
	slices.Sort(b.plan.FrameShared)
}

// installedFrame is the absolute path an import of this plan would leave
// the pack's frame of kind at, under the home the plan was made for.
func (p *Plan) installedFrame(kind string) string {
	f := p.frameOf(kind)
	if f == nil {
		return ""
	}
	return filepath.Join(config.At(p.Home).Pack(p.Pack), filepath.FromSlash(f.File))
}
