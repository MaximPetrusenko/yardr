package pack

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// A repository line is a depot's own line, kept in its repository
// (store.RepoLineFile) and read from the tip of its base branch. The store
// follows its flows from there, so an import of it stores no flow and points
// at none: it makes the line's script and people groups, and clears the
// pointers that stood in front of its flows.

// repoAt is the commit a repository line was read at, "" in a dir depot.
type repoAt struct {
	commit string
	files  []string
}

// RepoFiles names every file the digest covers for a depot's own line,
// including the ones followed in place and never installed in the yard.
func (p *Plan) RepoFiles() []string {
	if p.repo == nil {
		return nil
	}
	return slices.Clone(p.repo.files)
}

// RepoLine reads the flows of the line whose directory is fsys, as the store
// follows them (store.LineReader).
func RepoLine(fsys fs.FS) ([]store.RepoFlow, error) {
	p, err := Load(fsys, store.RepoLineDir)
	if err != nil {
		return nil, err
	}
	var out []store.RepoFlow
	for _, f := range p.Flows {
		sf := f.StoreFlow(f.Name)
		out = append(out, store.RepoFlow{Name: f.Name, Type: f.Type, Flow: &sf})
	}
	return out, nil
}

// Catalogue is agents.Catalogue with the reader of the depots' own lines: what
// a yard's store is opened with.
func Catalogue() store.Catalogue {
	c := agents.Catalogue()
	c.Line = RepoLine
	return c
}

// LoadYardDir reads a directory in the context of a yard. A depot's own
// line belongs to that depot alone, even through a link to its directory.
// Only an absent line leaves the directory to the ordinary pack reader.
func LoadYardDir(ctx context.Context, st store.API, dir, depot string) (*Pack, *store.Depot, error) {
	resolved, err := store.ResolvePackDir(dir)
	if err != nil {
		return nil, nil, err
	}
	depots, err := st.Depots(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range depots {
		if r.Path == "" {
			continue
		}
		own, err := store.ResolvePackDir(filepath.Join(r.Path, store.RepoLineDir))
		if err != nil {
			return nil, nil, err
		}
		if resolved != own {
			continue
		}
		p, err := loadRepo(ctx, r)
		if err != nil {
			return nil, nil, err
		}
		if p == nil {
			continue
		}
		if depot != "" && depot != r.Name {
			return nil, nil, fmt.Errorf("%s is depot %s's own line, which cannot be applied to depot %s", dir, r.Name, depot)
		}
		return p, &r, nil
	}
	p, err := LoadDir(dir)
	return p, nil, err
}

// RepoBase names where the depot's own line is read.
func RepoBase(r store.Depot) string {
	if r.IsDir() {
		return r.Path
	}
	return or(r.Base, "origin/main")
}

// LoadRepo reads depot r's own line from the tip of its base branch, or a dir
// depot's from its directory.
func LoadRepo(ctx context.Context, r store.Depot) (*Pack, error) {
	p, err := loadRepo(ctx, r)
	if err == nil && p == nil {
		return nil, fmt.Errorf("depot %s has no line of its own: there is no %s at %s", r.Name, store.RepoLineFile, RepoBase(r))
	}
	return p, err
}

func loadRepo(ctx context.Context, r store.Depot) (*Pack, error) {
	var tree fs.FS
	commit := ""
	base := RepoBase(r)
	if r.IsDir() {
		// A dangling manifest is still a broken line, not no line.
		if _, err := os.Lstat(filepath.Join(r.Path, store.RepoLineFile)); err == nil {
			tree = os.DirFS(filepath.Join(r.Path, store.RepoLineDir))
		}
	} else if r.Path != "" {
		sha, err := store.ResolveRef(ctx, r.Path, base+"^{commit}")
		if err != nil {
			return nil, fmt.Errorf("depot %s: resolving base %s in %s: %w", r.Name, base, r.Path, err)
		}
		commit = strings.TrimSpace(string(sha))
		if tree, err = store.LineTreeAt(ctx, r.Path, commit); err != nil {
			return nil, fmt.Errorf("depot %s: reading %s at %s: %w", r.Name, store.RepoLineDir, base, err)
		}
	}
	if tree == nil {
		return nil, nil
	}
	p, err := Load(tree, store.RepoLineDir)
	if err != nil {
		return nil, err
	}
	if p.Noun() != "line" {
		return nil, fmt.Errorf("depot %s: %s is a %s, and a depot's own is a line", r.Name, store.RepoLineFile, p.Noun())
	}
	p.repo = &repoAt{commit: commit, files: p.named()}
	return p, nil
}

// FS is the pack's directory.
func (p *Pack) FS() fs.FS { return p.fsys }

// LoadRecord reads the line rec records from its depot's repository: st is
// asked where that is.
func LoadRecord(ctx context.Context, st store.API, rec store.PackImport) (*Pack, error) {
	r, err := st.GetDepot(ctx, rec.Depot)
	if err != nil {
		return nil, err
	}
	return LoadRepo(ctx, *r)
}

// FromRepo reports whether rec is the import of a depot's own line. Any other
// line in a directory is recorded with an absolute one.
func FromRepo(rec store.PackImport) bool { return rec.Source == store.RepoLineDir }

// repoLine readies the planner for a repository line.
func (b *planner) repoLine() error {
	if err := b.repoOptions(); err != nil {
		return err
	}
	pointers, err := b.st.FlowPointers(b.ctx)
	if err != nil {
		return err
	}
	b.plan.repo = b.p.repo
	b.replaced(pointers)
	b.repoInstall()
	return nil
}

// repoOptions refuses what an import of a repository line does not take: the
// repository says it, for every reader of the depot, and a second answer in
// the yard would drift from it.
func (b *planner) repoOptions() error {
	if len(b.o.Max)+len(b.o.Pace) > 0 {
		return fmt.Errorf("--max and --pace are for a line the yard stores: depot %s's own says them in %s", b.o.Depot, store.RepoLineFile)
	}
	if b.o.Flow != "" {
		return fmt.Errorf("--flow %s: depot %s follows every flow of its own line, the one named default for a type with none", b.o.Flow, b.o.Depot)
	}
	for _, g := range b.p.Groups {
		if to, told := b.o.Groups[g.Name]; told && g.Agent != "" {
			return fmt.Errorf("--group %s=%s: %s is an agent role, whose groups are its seat's (yardr seat list %s)", g.Name, to, g.Name, g.Name)
		}
	}
	return nil
}

// covers reports whether the line has a flow for the depot's beads of typ, ""
// being the depot's own flow, the one named default.
func (b *planner) covers(typ string) bool {
	return slices.ContainsFunc(b.p.Flows, func(f Flow) bool { return f.Type == typ && (typ != "" || f.Name == "default") })
}

// replaced settles which of the depot's other imports the line takes the place
// of: those whose every pointer it has a flow for, where no pointer that stays
// leads to a flow of theirs. What they bound is read as the line's own last
// import would be, so the groups they made stay the depot's.
func (b *planner) replaced(pointers []store.FlowPointer) {
	rec := store.PackImport{}
	if b.rec != nil {
		rec = *b.rec
	}
	rec.Objects = slices.Clone(rec.Objects)
	// The numbers are the repository's to say, whatever an import of another
	// line of this name was told.
	rec.Max, rec.Pace = nil, nil
	// A frame the line itself brought goes when the line drops it.
	if slices.ContainsFunc(recordedFrames(rec), func(f string) bool { return strings.HasPrefix(f, b.plan.Install+string(filepath.Separator)) }) {
		rec.Frame, rec.Frames, rec.FrameActive = "", nil, false
	}
	for _, r := range b.all {
		if r.Depot != b.o.Depot || r.Pack == b.p.Name || !b.replaces(r, pointers) {
			continue
		}
		b.plan.Replaces = append(b.plan.Replaces, r.Pack)
		rec.Groups, rec.Crew = under(rec.Groups, r.Groups), under(rec.Crew, r.Crew)
		rec.OpenThreads, rec.Calls, rec.Expose = under(rec.OpenThreads, r.OpenThreads), under(rec.Calls, r.Calls), under(rec.Expose, r.Expose)
		rec.SourceBase = under(rec.SourceBase, r.SourceBase)
		if r.FrameActive {
			rec.Frame, rec.Frames, rec.FrameActive = r.Frame, r.Frames, true
		}
		for _, o := range r.Objects {
			if o.Kind == "group" && !slices.ContainsFunc(rec.Objects, func(have store.PackObject) bool { return have.Key() == o.Key() }) {
				rec.Objects = append(rec.Objects, o)
			}
		}
		if n := (PackNumbers{r.Max, r.Pace}).String(); n != "" {
			b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("depot %s's own numbers on line %s (%s) go with its record: %s says the depot's now", b.o.Depot, r.Pack, n, store.RepoLineFile))
		}
	}
	b.rec, b.plan.last = &rec, &rec
}

// replaces reports whether the line takes the place of the import r.
func (b *planner) replaces(r store.PackImport, pointers []store.FlowPointer) bool {
	has := false
	for _, o := range r.Objects {
		switch o.Kind {
		case "pointer":
			if !b.covers(o.Type) {
				return false
			}
			has = true
		case "flow":
			if slices.ContainsFunc(pointers, func(p store.FlowPointer) bool {
				return p.Depot == b.o.Depot && p.Flow == o.Name && !b.covers(p.Type)
			}) {
				return false
			}
		}
	}
	return has
}

// under is own with what more says of the names own does not have.
func under[V any](own, more map[string]V) map[string]V {
	out := maps.Clone(more)
	if out == nil {
		return own
	}
	maps.Copy(out, own)
	return out
}

// repoFlows plans the flows of a repository line: none is stored, each is an
// object the record keeps, and each pointer that stands in front of one is
// cleared.
func (b *planner) repoFlows(have []store.Flow, pointers []store.FlowPointer, now map[string]string) error {
	want := map[string]store.Flow{}
	stages := map[string]bool{}   // the flows' stage files, by their path in the line
	var after []store.FlowPointer // what the depot follows afterwards, as pointers
	for _, f := range b.p.Flows {
		sf := f.StoreFlow(f.Name)
		want[f.Name] = sf
		for _, s := range f.Stages {
			at := store.StageFilePath(f.Name, s.Name)
			if s.File != "" && store.RepoLineDir+"/"+s.File != at {
				b.refuse("flow %s: the file of stage %s is %s/%s, and a repository's stage file is read at %s alone", f.Name, s.Name, store.RepoLineDir, s.File, at)
			}
			stages[strings.TrimPrefix(at, store.RepoLineDir+"/")] = true
		}
		if slices.ContainsFunc(have, func(h store.Flow) bool { return h.Name == f.Name }) {
			b.refuse("flow %s: the yard stores a flow of that name, which a pin or a pointer would find first: give the line's its own name", f.Name)
		}
		b.add(Object{Kind: "flow", Name: f.Name, Action: Unchanged, Flow: &sf})
		if f.Type == "" && f.Name != "default" {
			b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("flow %s governs the beads that pin it alone: it names no type, and the depot's own flow is the one named default", f.Name))
			continue
		}
		after = append(after, store.FlowPointer{Depot: b.o.Depot, Type: f.Type, Flow: f.Name})
		b.plan.Governs = append(b.plan.Governs, Governs{Type: f.Type, Flow: f.Name, Source: "repo", Now: now[f.Type], InPack: true})
	}
	// The depot's own first: until it is gone a type whose pointer is cleared
	// would follow it, where the type is to follow the line.
	slices.SortStableFunc(pointers, func(p, q store.FlowPointer) int { return strings.Compare(p.Type, q.Type) })
	for _, p := range pointers {
		switch {
		case p.Depot != b.o.Depot:
			continue
		case !b.covers(p.Type):
			after = append(after, p)
			b.plan.Governs = append(b.plan.Governs, Governs{Type: p.Type, Flow: p.Flow, Source: "store", Now: now[p.Type]})
			if p.Type == "" && len(b.p.Flows) > 0 {
				b.refuse("depot %s points at flow %s for all its beads, which wins over every flow of its own line: give the line a flow named default, or clear the pointer (yardr depot flow %s --clear)", b.o.Depot, p.Flow, b.o.Depot)
			}
			continue
		}
		clear := store.FlowPointer{Depot: p.Depot, Type: p.Type}
		o := Object{Kind: "pointer", Name: p.String() + " -> " + p.Flow, Action: Change, Pointer: &clear, Changes: []Diff{{"flow", p.Flow, "cleared: " + store.RepoLineFile + " says it"}}}
		b.add(o)
	}
	var unread []string
	err := fs.WalkDir(b.p.fsys, ".", func(p string, e fs.DirEntry, err error) error {
		switch {
		case err != nil || e.IsDir():
		case strings.HasPrefix(p, "flows/") && strings.HasSuffix(p, ".flow"):
			unread = append(unread, store.RepoLineDir+"/"+p)
		case stages[p] && !e.Type().IsRegular():
			// A link is refused, as a file the line names is, and not
			// followed: what it points to would reach whoever works the
			// stage unchecked, and following it would take a guard against
			// a link that leads to itself.
			b.refuse("%s/%s is not a regular file: a repository's stage file is read in place, and a link's target is not checked", store.RepoLineDir, p)
		case stages[p]:
			return b.refuseUnfilled(p)
		}
		return err
	})
	if err != nil {
		return err
	}
	if len(unread) > 0 {
		b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("no longer read, since the depot follows its line: %s", strings.Join(unread, ", ")))
	}
	for _, name := range b.plan.Replaces {
		b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("the line takes the place of line %s in depot %s: its script and people groups go into this one's record, and its own is removed", name, b.o.Depot))
	}
	return b.strays(want, after)
}

// refuse adds a reason the plan must not be applied.
func (b *planner) refuse(format string, args ...any) {
	b.plan.Refused = append(b.plan.Refused, fmt.Sprintf(format, args...))
}

// refuseUnfilled refuses each placeholder but {{operator}} in the line's stage
// file rel, which the depot reads from its repository as it is: that one is
// filled there (store.RepoFlows), while a crew member's name comes from the
// record of an import.
func (b *planner) refuseUnfilled(rel string) error {
	text, err := b.p.read(rel)
	if err != nil {
		return err
	}
	for i, line := range strings.Split(string(text), "\n") {
		for _, m := range placeholder.FindAllString(line, -1) {
			if m != "{{"+Operator+"}}" {
				b.refuse("%s/%s:%d: placeholder %s: a repository's stage file is read in place, where {{%s}} alone is filled", store.RepoLineDir, rel, i+1, m, Operator)
			}
		}
	}
	return nil
}

// repoInstall refuses a line name another depot's import has: the files both
// install are one copy, under <home>/packs/<name>.
func (b *planner) repoInstall() {
	for _, r := range b.all {
		if r.Pack == b.p.Name && r.Depot != b.o.Depot {
			b.refuse("line %s is also the name of an import into %s, and their scripts would be one copy under %s: give the depot's own line another name", b.p.Name, inDepot(r.Depot), b.plan.Install)
		}
	}
}

// repoFiles are the files an import of a repository line installs: not a role
// that agent groups alone have, since the import makes none of them.
func (b *planner) repoFiles(files []string) []string {
	return slices.DeleteFunc(files, func(rel string) bool {
		return slices.ContainsFunc(b.p.Groups, func(g Group) bool { return g.Agent == rel }) &&
			!slices.ContainsFunc(b.p.Crew, func(m CrewMember) bool { return m.Role == rel })
	})
}
