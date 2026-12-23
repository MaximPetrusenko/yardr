package pack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/depotfile"
	"yardr.dev/yardr/internal/runner"
	"yardr.dev/yardr/internal/store"
)

// ExportOptions say which depot's way of working Export writes, and where.
type ExportOptions struct {
	Depot string
	Name  string
	Home  string
	Dir   string
	// Operator is who the yard's role and stage files name where a pack
	// says {{operator}}, as Options.Operator is for an import; "" is the
	// yard's operator setting.
	Operator string
}

// Exported is what Export wrote, and what it left in the yard.
type Exported struct {
	Pack  string `json:"pack"`
	Kind  string `json:"kind,omitempty"`
	Depot string `json:"depot"`
	Dir   string `json:"dir"`
	// Flows and Groups are the pack's, each with what of the yard it was
	// read from.
	Flows  []ExportedFlow  `json:"flows"`
	Groups []ExportedGroup `json:"groups"`
	// Files are the files written, as slash paths in the pack.
	Files []string `json:"files"`
	// Operator is the word {{operator}} was put in place of, and Restored
	// each place it was, for the author to read: a word that only equals
	// the name was rewritten too.
	Operator string  `json:"operator,omitempty"`
	Restored []Place `json:"restored"`
	// Left is what the depot has and the pack does not, each with why.
	Left []string `json:"left"`
}

// ExportedFlow is a flow of the pack and the yard's flow it was read from.
type ExportedFlow struct {
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	From   string `json:"from"`
	Stages int    `json:"stages"`
}

// ExportedGroup is a group of the pack and the yard's group it was read
// from. Kind is agent, script or people, and File its role or script.
type ExportedGroup struct {
	Name string `json:"name"`
	Yard string `json:"yard"`
	Kind string `json:"kind"`
	File string `json:"file,omitempty"`
}

// Place is a line of a file of the pack.
type Place struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// Export writes the way of working of one depot as a pack: the flows that
// govern it, their stage files, the roles that work them, and
// those groups' roles and scripts. It is the inverse of an import (Build,
// Apply), and reads only what an import writes. Nothing of the work is
// read at all: no bead, note, mail, setting other than the operator's
// name (which it takes out of the files), and no file of the depot beside
// its flows and roles under .yardr/.
//
// What the depot has and no pack carries is in Exported.Left, so nothing
// is dropped unsaid; what would make a pack that works nothing and says
// nothing is refused, before anything is written. The yard is not written
// to. The directory written is read back as LoadDir reads a pack.
func Export(ctx context.Context, st store.API, o ExportOptions) (*Exported, error) {
	depot, err := st.GetDepot(ctx, o.Depot)
	if err != nil {
		return nil, err
	}
	name := o.Name
	if name == "" {
		name = depot.Name
	}
	if !validName.MatchString(name) {
		return nil, fmt.Errorf("line name %q: use letters, digits, '.', '_' or '-' (--name <name>)", name)
	}
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return nil, err
	}
	if err := emptyDir(dir); err != nil {
		return nil, err
	}
	e := &exporter{ctx: ctx, st: st, o: o, depot: depot, files: map[string]exportFile{},
		p:   &Pack{Name: name},
		out: &Exported{Pack: name, Depot: depot.Name, Dir: dir, Flows: []ExportedFlow{}, Groups: []ExportedGroup{}, Files: []string{}, Restored: []Place{}, Left: []string{}}}
	if slices.Contains(Kinds, depot.Kind) {
		e.p.Kind, e.out.Kind = depot.Kind, depot.Kind
	}
	for _, step := range []func() error{e.flows, e.routes, e.groups, e.names, e.rules, e.frames} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	if err := e.write(dir); err != nil {
		return nil, err
	}
	if _, err := LoadDir(dir); err != nil {
		return nil, fmt.Errorf("the line written to %s does not read back, which is a mistake of yardr line export, not of the yard:\n%w", dir, err)
	}
	return e.out, nil
}

// emptyDir refuses a directory with anything in it: a pack is edited by
// hand once it is written, and an export never merges with that.
func emptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case len(entries) > 0:
		return fmt.Errorf("%s is not empty: a line is written to a new or an empty directory, never over what is there", dir)
	}
	return nil
}

type exportFile struct {
	text []byte
	mode fs.FileMode
	// from is where the yard has the file, for an error that names it.
	from string
	// filled says an import fills the file's placeholders: a role or a
	// stage file, not a script.
	filled bool
}

type exporter struct {
	ctx   context.Context
	st    store.API
	o     ExportOptions
	depot *store.Depot
	p     *Pack
	out   *Exported
	// governing are the depot's flows, as p.Flows in the same order.
	governing []store.DepotFlow
	packs     []store.PackImport
	byName    map[string]store.Group
	files     map[string]exportFile
}

func (e *exporter) left(format string, args ...any) {
	e.out.Left = append(e.out.Left, fmt.Sprintf(format, args...))
}

// flowKey is the pack's name for a flow of the depot, the inverse of
// FlowName: the name the depot's import of a pack recorded for it; else
// the store's name less the pack's that brought it; else the name whole.
// A type's flow in the depot's repository has no name, and is called by
// its type.
func (e *exporter) flowKey(g store.DepotFlow, packs []store.PackImport, repo *store.RepoFlows) string {
	name := g.Flow.Name
	for _, p := range packs {
		if p.Flow != "" && FlowName(p.Pack, p.Flow) == name {
			return p.Flow
		}
	}
	for _, p := range packs {
		if key, ok := strings.CutPrefix(name, p.Pack+"."); ok && slices.ContainsFunc(p.Objects, func(o store.PackObject) bool { return o.Kind == "flow" && o.Name == name }) {
			return key
		}
	}
	if rf := store.ShadowedRepoFlow(repo, g); rf != nil && rf.Flow != nil {
		name = rf.Flow.Name
	}
	if !validName.MatchString(name) && g.Type != "" {
		return g.Type
	}
	return name
}

// flows reads the flows governing the depot, however each is governed, and
// the stage file of each stage as a brief reads it.
func (e *exporter) flows() error {
	governing, err := e.st.DepotFlows(e.ctx, e.depot.Name)
	if err != nil {
		return err
	}
	if len(governing) == 0 {
		return fmt.Errorf("depot %s has no flow: there is nothing to export", e.depot.Name)
	}
	repo, err := e.st.RepoFlows(e.ctx, e.depot.Name)
	if err != nil {
		return err
	}
	all, err := e.st.Packs(e.ctx)
	if err != nil {
		return err
	}
	e.packs = slices.DeleteFunc(all, func(p store.PackImport) bool { return p.Depot != e.depot.Name })
	from := map[string]string{}
	for _, g := range governing {
		f := g.Flow
		key := e.flowKey(g, e.packs, repo)
		if !validName.MatchString(key) {
			return fmt.Errorf("flow %s of depot %s: a line cannot call a flow %q (letters, digits, '.', '_' or '-')", f.Name, e.depot.Name, key)
		}
		if _, dup := from[key]; dup {
			key = g.Flow.Name
			if !validName.MatchString(key) && g.Type != "" {
				key = g.Type
			}
			if other, dup := from[key]; dup {
				return fmt.Errorf("flows %s and %s of depot %s would both be %s in the line: rename one of them in the yard", other, flowOf(g), e.depot.Name, key)
			}
		}
		from[key] = flowOf(g)
		if len(f.Terminal) == 0 {
			return fmt.Errorf("flow %s of depot %s has no stage that closes a bead: a line's flow has one (end: true)", f.Name, e.depot.Name)
		}
		pf := Flow{Name: key, Type: g.Type}
		for _, s := range f.Stages {
			if f.IsTerminal(s) {
				pf.Stages = append(pf.Stages, Stage{Name: s, End: true})
				continue
			}
			ps := Stage{Name: s, Outcomes: slices.Clone(f.Outcomes[s])}
			// The moves no outcome names are a person's or a crew member's. A
			// stage only a limit sends beads to (its then) is named by that
			// outcome, which the pack writes with it.
			for _, to := range f.Transitions[s] {
				if !slices.ContainsFunc(ps.Outcomes, func(o store.Outcome) bool { return o.To == to || o.Then == to }) {
					ps.Manual = append(ps.Manual, to)
				}
			}
			text, path, err := e.stageFile(g, repo, s)
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) != "" {
				ps.File = "flows/" + key + "/" + s + ".md"
				e.files[ps.File] = exportFile{text: []byte(text), mode: 0o644, from: path, filled: true}
			}
			pf.Stages = append(pf.Stages, ps)
		}
		e.p.Flows = append(e.p.Flows, pf)
		e.governing = append(e.governing, g)
		e.out.Flows = append(e.out.Flows, ExportedFlow{Name: key, Type: g.Type, From: flowOf(g), Stages: len(pf.Stages)})
	}
	return nil
}

// flowOf names a flow of the depot as the yard has it: the store's flow, or
// the file in the depot's repository.
func flowOf(g store.DepotFlow) string {
	if !g.Source.InStore() {
		return g.Source.Path
	}
	return g.Flow.Name
}

// stageFile is the stage file of a governing flow's stage: in the yard's
// home for a flow in the store, in the depot's repository beside the flow
// file otherwise. "" for a stage without one.
func (e *exporter) stageFile(g store.DepotFlow, repo *store.RepoFlows, stage string) (text, path string, err error) {
	if g.Source.InStore() {
		sf, err := store.HomeStageFile(e.o.Home, g.Flow.Name, stage)
		if err != nil || sf == nil {
			return "", "", err
		}
		return sf.Text, sf.Path, nil
	}
	path = g.StageFiles[stage]
	if path == "" {
		return "", "", nil
	}
	for _, sf := range repo.StageFiles {
		if sf.Path == path {
			return sf.Text, path, nil
		}
	}
	return "", "", nil
}

// groups writes one declaration per role. Several roles may take their
// prompt and source requests from the same first group.
func (e *exporter) groups() error {
	grants, err := e.st.SourceGrants(e.ctx, "")
	if err != nil {
		return err
	}
	// A group's source grants are asks in a pack, never grants. Sources
	// themselves are outside this depot export, so an import only asks when
	// its yard has the source and a credential for it.
	calls := map[string]map[string][]string{}
	for _, grant := range grants {
		// A grant as a user is that user's to give: a pack carries no
		// call as anyone, so it is left out, not written as a plain one.
		if grant.Group == "" || grant.As != "" {
			continue
		}
		if calls[grant.Group] == nil {
			calls[grant.Group] = map[string][]string{}
		}
		calls[grant.Group][grant.Source] = append(calls[grant.Group][grant.Source], grant.Calls...)
	}
	for i := range e.out.Groups {
		eg := &e.out.Groups[i]
		pn, name := eg.Name, eg.Yard
		g := e.byName[name]
		pg := Group{Name: pn}
		// What the pack carries of the group's config; the rest is listed.
		var carried []string
		switch g.Runner {
		case "herdr":
			carried, eg.Kind = []string{"prompt"}, "agent"
			prompt, _ := g.Config["prompt"].(string)
			if prompt == "" {
				return fmt.Errorf("group %s has no prompt: a line's agent group names a role file. Give it one (yardr group set %s prompt=<file>), or route its stages elsewhere", name, name)
			}
			text, from, err := e.role(prompt)
			if err != nil {
				return fmt.Errorf("group %s: its prompt %s: %w: a yard to fix (yardr depot sources %s), not a line to write", name, prompt, err, e.depot.Name)
			}
			pg.Agent, pg.Limit = "roles/"+pn+".md", g.Limit
			e.files[pg.Agent] = exportFile{text: text, mode: 0o644, from: from, filled: true}
		case "exec":
			carried, eg.Kind = []string{"cmd"}, "script"
			pg.Run, pg.Limit = "scripts/"+pn, g.Limit
			file, err := e.script(g, pg.Run)
			if err != nil {
				return err
			}
			e.files[pg.Run] = file
		case "manual":
			eg.Kind, pg = "people", peopleGroup(pn, g)
			carried = pg.peopleSwitches()
			if g.Limit != store.DefaultLimit(g.Runner) {
				pg.Limit = g.Limit
			}
		case store.PeerRunner:
			return fmt.Errorf("group %s, which a route of depot %s leads to, is worked by another yard (runner %s): a line names no yard, and its stage would be one nobody works. Route the stage to a group of this yard, or export from the yard that does the work", name, e.depot.Name, g.Runner)
		default:
			return fmt.Errorf("group %s has runner %s: a line's group is an agent with a role, a script, or people", name, g.Runner)
		}
		if eg.Kind == "people" && len(calls[name]) > 0 {
			e.left("group %s: source-call grants are not in the line: a person calls as who they are, not as a people group", name)
		} else {
			for _, source := range slices.Sorted(maps.Keys(calls[name])) {
				words := slices.Clone(calls[name][source])
				slices.Sort(words)
				pg.Calls = append(pg.Calls, CallsAsked{Source: source, Calls: words})
			}
		}
		eg.File = pg.Agent + pg.Run
		var stays []string
		for k, v := range g.Config {
			if !slices.Contains(carried, k) && !unset(v) {
				stays = append(stays, k)
			}
		}
		slices.Sort(stays)
		if len(g.Members) > 0 {
			stays = append(stays, "members")
		}
		if len(g.Subscriptions) > 0 {
			stays = append(stays, "subscriptions")
		}
		if len(stays) > 0 {
			asks := "an import asks for the agent, its model and its arguments, and anything else is set in the yard (yardr group set)"
			switch eg.Kind {
			case "script":
				asks = "they are set in the yard (yardr group set)"
			case "people":
				asks = "an import asks who is in the group, and anything else is set in the yard (yardr group set)"
			}
			e.left("group %s: %s: not in the line; %s", name, strings.Join(stays, ", "), asks)
		}
		e.p.Groups = append(e.p.Groups, pg)
	}
	return e.bindings()
}

// bindings says binds_as again where the depot's import bound a group as
// another, so the pack asks once for both: the record of the last import
// that bound it names the yard's group, and the pack names that one's own
// name in the pack. Only while the yard still runs the two with the same
// agent: a group the depot changed since is its own group, which an import
// asks about, as one is whose binding names a group outside the pack. The
// group bound as is declared first, as a pack requires.
func (e *exporter) bindings() error {
	binds := map[string]string{}
	from := map[string]store.PackImport{}
	for _, p := range e.packs {
		for _, o := range p.Objects {
			if o.Kind != "group" || o.Binds == "" {
				continue
			}
			if r, ok := from[o.Name]; ok && !p.At.After(r.At) {
				continue
			}
			binds[o.Name], from[o.Name] = o.Binds, p
		}
	}
	if len(binds) == 0 {
		return nil
	}
	atYard, atPack := map[string]int{}, map[string]int{}
	for i := range e.p.Groups {
		atYard[e.out.Groups[i].Yard] = i
		atPack[e.p.Groups[i].Name] = i
	}
	for i, eg := range e.out.Groups {
		name := eg.Yard
		if binds[name] == "" {
			continue
		}
		pg := &e.p.Groups[i]
		if pg.Agent == "" {
			continue
		}
		as := binds[name]
		j, ok := atYard[as]
		switch {
		case !ok:
			e.left("group %s: bound as %s at its import, which no exported route leads to: it is written as its own agent group, which an import asks about", name, as)
		case e.p.Groups[j].Agent == "" || !sameAgent(e.byName[name], e.byName[as]):
			e.left("group %s: bound as %s at its import, but the yard no longer runs both with the same agent: it is written as its own agent group, which an import asks about", name, as)
		default:
			pg.BindsAs = e.p.Groups[j].Name
		}
	}
	// Each group after the one it binds as; routed order otherwise stands.
	done := map[string]bool{}
	ordered := make([]Group, 0, len(e.p.Groups))
	out := make([]ExportedGroup, 0, len(e.out.Groups))
	var visit func(i int)
	visit = func(i int) {
		g := &e.p.Groups[i]
		if done[g.Name] {
			return
		}
		done[g.Name] = true
		if g.BindsAs != "" {
			visit(atPack[g.BindsAs])
		}
		ordered = append(ordered, *g)
		out = append(out, e.out.Groups[i])
	}
	for i := range e.p.Groups {
		visit(i)
	}
	e.p.Groups, e.out.Groups = ordered, out
	return nil
}

// sameAgent reports whether two groups of the yard run with the same agent
// kind, model and arguments: what a group that binds as another takes of it.
func sameAgent(a, b store.Group) bool {
	for _, k := range []string{"kind", "model", "args"} {
		if !reflect.DeepEqual(a.Config[k], b.Config[k]) {
			return false
		}
	}
	return true
}

// unset reports whether a config value is one its reader takes as not set.
func unset(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case []string:
		return len(v) == 0
	}
	return false
}

// script is the file the line carries at rel for the script group g, and lists
// what of the group's command stays in the yard. It is the file the command
// names by its full path, byte for byte; or, where the command starts with a
// file of the depot by its path there, a script of the line's that holds the
// command itself, so the depot's script stays the one copy.
func (e *exporter) script(g store.Group, rel string) (exportFile, error) {
	cmd, _ := g.Config["cmd"].(string)
	word, alone := config.ScriptOf(cmd)
	if filepath.IsAbs(word) && regular(word) {
		text, err := os.ReadFile(word)
		if err != nil {
			return exportFile{}, err
		}
		if !alone {
			e.left("group %s: the line carries its script alone: the variables set before it and the arguments after it in the group's command stay in the yard (yardr group show %s)", g.Name, g.Name)
		}
		return exportFile{text: text, mode: 0o755, from: word}, nil
	}
	vars, i, _ := config.SplitCmd(cmd)
	// SplitCmd cuts $( ) and backquotes at their blanks, so what follows a
	// variable that holds one need not be a command.
	substitutes := slices.ContainsFunc(vars, func(v string) bool { return strings.Contains(v, "$(") || strings.Contains(v, "`") })
	if substitutes || !e.depotFile(g, word) {
		return exportFile{}, fmt.Errorf("group %s runs %q, which names no script a line can carry: put the command in a script of the depot, or name a script by its full path", g.Name, cmd)
	}
	run := strings.TrimRight(cmd[i:], " \t\n")
	var stays string
	if len(vars) > 0 {
		stays = fmt.Sprintf("; the variables set before it in the group's command stay in the yard (yardr group show %s)", g.Name)
	}
	e.left("group %s: the line's %s is its command %q, which runs the depot's own script%s", g.Name, rel, run, stays)
	return exportFile{text: []byte("#!/bin/sh\n" + run + "\n"), mode: 0o755, from: filepath.Join(e.depot.Path, word)}, nil
}

// depotFile reports whether word, a command's first, is a file of the depot by
// its path there. A script group's command runs in the depot's directory
// unless the group has a dir of its own, and the shell looks a word with no
// slash up on PATH.
func (e *exporter) depotFile(g store.Group, word string) bool {
	dir, _ := g.Config["dir"].(string)
	return e.depot.Path != "" && (dir == "" || dir == e.depot.Path) && strings.Contains(word, "/") && filepath.IsLocal(word) && regular(filepath.Join(e.depot.Path, word))
}

// regular reports whether name is a file, links followed.
func regular(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// role reads a group's prompt where a brief for a bead of the depot reads
// it: the depot's own role at its base, the home's, or the file it names.
func (e *exporter) role(prompt string) (text []byte, from string, err error) {
	src, err := runner.LocatePrompt(prompt, e.depot, e.o.Home)
	if err != nil {
		return nil, "", err
	}
	if src.Kind == runner.PromptDepot {
		text, where, _, err := depotfile.ReadDepotFile(e.depot, src.Path)
		return text, where, err
	}
	text, err = os.ReadFile(src.Path)
	return text, src.Path, err
}

// names turns the role and stage files back into a pack's: the operator's
// name becomes {{operator}} again, wherever it stands as a whole word.
// Filling keeps no record of where it filled, so this goes by the text, and
// every place a name was restored is listed for the author to read. A file
// that already holds {{operator}} keeps it; every other placeholder is refused
// because no import would fill it.
//
// The crew is not exported, so a crew member's name stays as it is, and
// each place one stands is listed: the pack brings no crew member of that
// name.
func (e *exporter) names() error {
	// What an import fills {{operator}} with (planner.names): who it was
	// told, the setting, or these words in a yard that has none.
	operator := e.o.Operator
	if operator == "" {
		settings, err := e.st.Settings(e.ctx)
		if err != nil {
			return err
		}
		if operator = settings["operator"]; operator == "" {
			operator = "the operator"
		}
	}
	crew, err := e.st.Crew(e.ctx)
	if err != nil {
		return err
	}
	var rels []string
	for rel, f := range e.files {
		if f.filled {
			rels = append(rels, rel)
		}
	}
	slices.Sort(rels)
	for _, rel := range rels {
		f := e.files[rel]
		lines := strings.Split(string(f.text), "\n")
		for i, line := range lines {
			for _, m := range placeholder.FindAllString(line, -1) {
				if m != "{{"+Operator+"}}" {
					return fmt.Errorf("%s:%d: holds %s: the line would carry a placeholder that no import fills. Take the braces out of the file in the yard", f.from, i+1, m)
				}
			}
		}
		for i, line := range lines {
			for _, r := range crew {
				if r.Name != operator && len(wholeWords(line, r.Name)) > 0 {
					e.left("%s:%d: names crew member %s: the name stands in the file as plain text, and the line brings no crew member of that name", rel, i+1, r.Name)
				}
			}
			at := wholeWords(line, operator)
			if len(at) == 0 {
				continue
			}
			restored := false
			for k := len(at) - 1; k >= 0; k-- {
				if at[k] >= 2 && at[k]+len(operator)+2 <= len(line) &&
					line[at[k]-2:at[k]] == "{{" &&
					line[at[k]+len(operator):at[k]+len(operator)+2] == "}}" {
					continue
				}
				line = line[:at[k]] + "{{" + Operator + "}}" + line[at[k]+len(operator):]
				restored = true
			}
			lines[i] = line
			if restored {
				e.out.Restored = append(e.out.Restored, Place{File: rel, Line: i + 1})
			}
		}
		f.text = []byte(strings.Join(lines, "\n"))
		e.files[rel] = f
	}
	if len(e.out.Restored) > 0 {
		e.out.Operator = operator
	}
	return nil
}

// wholeWords are the offsets in line where word stands as a whole word:
// with no letter, digit, '_' or '-' right before or after it, so a name
// inside a longer one (yardmaster in web-yardmaster) is not it.
func wholeWords(line, word string) []int {
	if word == "" {
		return nil
	}
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' }
	var out []int
	for from := 0; ; {
		i := strings.Index(line[from:], word)
		if i < 0 {
			return out
		}
		i += from
		end := i + len(word)
		before, _ := utf8.DecodeLastRuneInString(line[:i])
		after, _ := utf8.DecodeRuneInString(line[end:])
		if (i == 0 || !inWord(before)) && (end == len(line) || !inWord(after)) {
			out = append(out, i)
			from = end
		} else {
			from = i + 1
		}
	}
}

// rules lists the depot's standing rules file, which no pack has a key for.
func (e *exporter) rules() error {
	if e.depot.Path == "" {
		return nil
	}
	_, _, _, err := depotfile.ReadDepotFile(e.depot, depotfile.DepotRules)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("depot %s rules: %w", e.depot.Name, err)
	}
	e.left("%s: not in the line: the depot's standing rules are the depot's own, and a line has no place for them", depotfile.DepotRules)
	return nil
}

// write makes the directory: line.yaml, then the files it names.
func (e *exporter) write(dir string) error {
	text, err := e.yaml()
	if err != nil {
		return err
	}
	e.files["line.yaml"] = exportFile{text: text, mode: 0o644}
	for rel := range e.files {
		e.out.Files = append(e.out.Files, rel)
	}
	slices.Sort(e.out.Files)
	// Before the first file: a stage's name may hold dots and slashes, and
	// its file must not lead out of the pack, nor out of its flow's
	// directory onto another file of the pack (flows/f/a/../../roles/x.md).
	for _, rel := range e.out.Files {
		if !filepath.IsLocal(filepath.FromSlash(rel)) || path.Clean(rel) != rel {
			return fmt.Errorf("%s would be written outside its flow's directory in %s: rename the stage in the yard", rel, dir)
		}
	}
	for _, rel := range e.out.Files {
		f := e.files[rel]
		to := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, f.text, f.mode); err != nil {
			return err
		}
		// WriteFile's mode is cut by the umask; a script must run.
		if err := os.Chmod(to, f.mode); err != nil {
			return err
		}
	}
	return nil
}

const exportHead = `# Written by yardr line export: one depot's way of working, as a line.
# Its role and stage files are copied as the yard has them. Read them
# through before you share the line; docs/lines.md says what each key means.

`

func scalar(tag, v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: v}
}

func str(v string) *yaml.Node {
	n := scalar("!!str", v)
	if slices.Contains(booleans, strings.ToLower(v)) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

func mapping(flow bool, pairs ...*yaml.Node) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: pairs}
	if flow {
		n.Style = yaml.FlowStyle
	}
	return n
}

func add(m *yaml.Node, key string, v *yaml.Node) { m.Content = append(m.Content, str(key), v) }

func stageRoleYAML(n *yaml.Node, role, pace string) {
	if role != "" {
		add(n, "group", str(role))
	}
	if pace != "" {
		add(n, "pace", scalar("!!str", pace))
	}
}

// yaml is the pack as line.yaml says it, in the shipped packs' layout: a
// stage and a group on one line each, in the flow's order.
func (e *exporter) yaml() ([]byte, error) {
	root := mapping(false)
	e.head(root)
	if e.p.Kind != "" {
		add(root, "kind", str(e.p.Kind))
	}
	flows := mapping(false)
	for _, f := range e.p.Flows {
		fn := mapping(false)
		if f.Type != "" {
			add(fn, "type", str(f.Type))
		}
		stages := mapping(false)
		for _, s := range f.Stages {
			sn := mapping(true)
			if s.End {
				add(sn, "end", scalar("!!bool", "true"))
			}
			stageRoleYAML(sn, s.Group, s.Pace)
			if s.Max > 0 {
				add(sn, "max", scalar("!!int", fmt.Sprint(s.Max)))
			}
			if len(s.For) > 0 {
				entries := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
				for _, entry := range s.For {
					item := mapping(true)
					add(item, "when", str(entry.When))
					stageRoleYAML(item, entry.Role, entry.Pace)
					entries.Content = append(entries.Content, item)
				}
				add(sn, "for", entries)
			}
			if s.File != "" {
				add(sn, "file", str(s.File))
			}
			if len(s.Outcomes) > 0 {
				on := mapping(true)
				for _, o := range s.Outcomes {
					if o.Max == 0 {
						add(on, o.Name, str(o.To))
						continue
					}
					limited := mapping(true)
					add(limited, "to", str(o.To))
					add(limited, "max", scalar("!!int", fmt.Sprint(o.Max)))
					add(limited, "then", str(o.Then))
					add(on, o.Name, limited)
				}
				add(sn, "outcomes", on)
			}
			if len(s.Manual) > 0 {
				mn := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
				for _, to := range s.Manual {
					mn.Content = append(mn.Content, str(to))
				}
				add(sn, "manual", mn)
			}
			add(stages, s.Name, sn)
		}
		add(fn, "stages", stages)
		add(flows, f.Name, fn)
	}
	add(root, "flows", flows)
	if len(e.p.Groups) > 0 {
		groups := mapping(false)
		for _, g := range e.p.Groups {
			gn := mapping(true)
			switch {
			case g.Agent != "":
				add(gn, "agent", str(g.Agent))
			case g.Run != "":
				add(gn, "run", str(g.Run))
			default:
				add(gn, "people", scalar("!!bool", "true"))
			}
			for _, key := range g.peopleSwitches() {
				add(gn, key, scalar("!!bool", "true"))
			}
			if len(g.Calls) > 0 {
				cn := mapping(false)
				for _, asked := range g.Calls {
					words := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
					for _, call := range asked.Calls {
						words.Content = append(words.Content, str(call))
					}
					add(cn, asked.Source, words)
				}
				add(gn, "calls", cn)
			}
			if g.Limit > 0 {
				add(gn, "limit", scalar("!!int", fmt.Sprint(g.Limit)))
			}
			if g.BindsAs != "" {
				add(gn, "binds_as", str(g.BindsAs))
			}
			add(groups, g.Name, gn)
		}
		add(root, "groups", groups)
	}
	var buf bytes.Buffer
	buf.WriteString(exportHead)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
