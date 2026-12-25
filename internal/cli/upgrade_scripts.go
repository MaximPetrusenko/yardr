package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// upgradeScriptSources are the scripts a yard installs by hand from the
// depot's checkout into <home>/scripts (docs/line.md, "Setup"), by their path
// in the checkout. Each keeps its base name there, as install(1) leaves it.
// A pack import owns the copies under <home>/packs, so an upgrade replaces one
// of those only where nobody edited it.
var upgradeScriptSources = []string{
	"contrib/assembly/merge-local",
	"contrib/assembly/integrate-train",
	"contrib/assembly/pr-train",
	"contrib/assembly/pr-merge",
	"contrib/assembly/merge-pr",
	"contrib/assembly/open-pr",
	"contrib/assembly/post-review",
	"contrib/assembly/pr-ci",
	"contrib/assembly/push-fix",
	"contrib/deploy/deploy-dokku",
	"contrib/deploy/deploy-void",
	"contrib/peer/return-branch",
	"contrib/byhand/take-branch",
}

// upgradeScriptCheckWait bounds one sh -n. A syntax check takes milliseconds,
// and a shell that hangs must not hold the upgrade, with every yard's gate
// file, behind it.
const upgradeScriptCheckWait = 10 * time.Second

// upgradeScripts is what one upgrade did to the scripts of the covered yards.
type upgradeScripts struct {
	// replaced is each script this run replaced or added, for a rollback to
	// put back.
	replaced []upgradeScriptSwap
	// failed is whether a script of a yard's scripts directory could not be
	// refreshed, each said on warn.
	failed bool
	// fresh is each source the checkout's HEAD has, by name.
	fresh map[string][]byte
	// groups are each covered yard's, by home; unread marks a yard whose
	// groups could not be read.
	groups map[string][]store.Group
	unread map[string]bool
}

// upgradeScriptSwap is one script of one yard that the run replaced, or
// added where the yard had none: an added one has no .previous, and a
// rollback removes it.
type upgradeScriptSwap struct {
	dir, name string
	added     bool
	// Of a line's copy, under <home>/packs/<line>/scripts: the yard, the
	// line, and the commits of the checkout that brought the text it had and
	// the text it has now. All are empty for a yard's own script.
	home, line, from, to string
}

// upgradeScriptSource is one of upgradeScriptSources as the checkout's HEAD
// has it.
type upgradeScriptSource struct {
	rel, name string
	text      []byte
}

// upgradeScriptsInstall refreshes the scripts each covered yard already has
// from the depot's checkout, so a landed fix to one is live for the next
// landing as the binary is. A script missing from a yard's <home>/scripts is
// added only where one of that yard's groups runs it (groupsOf, nil reading
// as no groups; false says a yard's could not be read): adding the group is
// the operator's consent, and a yard that never set a group up has no use for
// the script. The copies a line brought, <home>/packs/<line>/scripts, are
// refreshed where nobody edited them. A script is replaced only when its bytes
// differ, and only by a file that passes sh -n. One that cannot be refreshed
// is kept as it is and said on warn; it never fails the upgrade, whose binary
// is installed and verified whatever happens here.
func upgradeScriptsInstall(ctx context.Context, checkout string, homes []string, groupsOf func(home string) ([]store.Group, bool), warn io.Writer) *upgradeScripts {
	s := &upgradeScripts{fresh: map[string][]byte{}, groups: map[string][]store.Group{}, unread: map[string]bool{}}
	if groupsOf != nil {
		for _, home := range homes {
			groups, ok := groupsOf(home)
			s.groups[home], s.unread[home] = groups, !ok
		}
	}
	sources, failed := upgradeScriptsAtHead(ctx, checkout, warn)
	s.failed = failed
	for _, src := range sources {
		name, fresh := src.name, src.text
		s.fresh[name] = fresh
		for _, home := range homes {
			dir := filepath.Join(home, "scripts")
			have, err := os.ReadFile(filepath.Join(dir, name))
			if errors.Is(err, fs.ErrNotExist) {
				if runs, _ := upgradeGroupsRun(s.groups[home], filepath.Join(dir, name)); !runs {
					continue
				}
				if err := os.MkdirAll(dir, 0o755); err != nil {
					fmt.Fprintf(warn, "warn: the script %s was not added: %v\n", filepath.Join(dir, name), err)
					s.failed = true
					continue
				}
				if err := upgradeScriptReplace(ctx, dir, name, fresh); err != nil {
					fmt.Fprintf(warn, "warn: the script %s was not added: %v\n", filepath.Join(dir, name), err)
					s.failed = true
					continue
				}
				s.replaced = append(s.replaced, upgradeScriptSwap{dir: dir, name: name, added: true})
				continue
			}
			if err != nil {
				fmt.Fprintf(warn, "warn: the script %s could not be read, so it is kept as it is: %v\n", filepath.Join(dir, name), err)
				s.failed = true
				continue
			}
			if bytes.Equal(have, fresh) {
				continue
			}
			if err := upgradeScriptReplace(ctx, dir, name, fresh); err != nil {
				fmt.Fprintf(warn, "warn: the script %s was not refreshed and is kept as it is: %v\n", filepath.Join(dir, name), err)
				s.failed = true
				continue
			}
			s.replaced = append(s.replaced, upgradeScriptSwap{dir: dir, name: name})
		}
	}
	// Every source, not only those refreshed above, so that a line's copy
	// that fell behind before catches up.
	for _, src := range sources {
		for _, home := range homes {
			s.refreshCopies(ctx, checkout, home, src, warn)
		}
	}
	return s
}

// refreshCopies replaces each copy of src that home's lines brought, where it
// is behind and nobody edited it: its bytes are ones the checkout had for the
// script. An edited copy is left, for the upgrade's packscripts line and
// doctor to name.
func (s *upgradeScripts) refreshCopies(ctx context.Context, checkout, home string, src upgradeScriptSource, warn io.Writer) {
	copies, _ := upgradeLineCopies(home, src.name)
	for _, c := range copies {
		if c.err != nil || bytes.Equal(c.text, src.text) {
			continue
		}
		from, to, ok := upgradeScriptCommits(ctx, checkout, src.rel, c.text)
		if !ok {
			continue
		}
		if err := upgradeScriptReplace(ctx, c.dir, src.name, src.text); err != nil {
			fmt.Fprintf(warn, "warn: the script %s was not refreshed and is kept as it is: %v\n", filepath.Join(c.dir, src.name), err)
			continue
		}
		s.replaced = append(s.replaced, upgradeScriptSwap{dir: c.dir, name: src.name, home: home, line: c.line, from: from, to: to})
	}
}

// upgradeScriptsAtHead reads the sources from the checkout's HEAD, never from
// its working tree: an edit nobody committed reaches no yard. A source HEAD
// does not have gives nothing and is left out. One that cannot be read, or
// that HEAD holds as something other than a file, is said on warn, and failed
// is true.
func upgradeScriptsAtHead(ctx context.Context, checkout string, warn io.Writer) (sources []upgradeScriptSource, failed bool) {
	out, err := gitBytes(ctx, checkout, nil, append([]string{"ls-tree", "-z", "HEAD", "--"}, upgradeScriptSources...)...)
	if err != nil {
		fmt.Fprintf(warn, "warn: the scripts in %s could not be read at its HEAD, so the yards' copies are kept as they are: %v\n", checkout, err)
		return nil, true
	}
	// Each entry is "<mode> <type> <object>\t<path>", ended by a NUL.
	held := map[string][]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		if meta, path, ok := strings.Cut(entry, "\t"); ok {
			held[path] = strings.Fields(meta)
		}
	}
	for _, rel := range upgradeScriptSources {
		meta, ok := held[rel]
		if !ok {
			// A checkout without it has nothing to give.
			continue
		}
		var text []byte
		err := errors.New("it is no file there")
		// A link's text is its target, and a directory has none.
		if len(meta) == 3 && (meta[0] == "100644" || meta[0] == "100755") {
			text, err = gitBytes(ctx, checkout, nil, "cat-file", "blob", meta[2])
		}
		if err != nil {
			fmt.Fprintf(warn, "warn: %s in %s could not be read, so the yards' %s is kept as it is: %v\n", rel, checkout, filepath.Base(rel), err)
			failed = true
			continue
		}
		sources = append(sources, upgradeScriptSource{rel: rel, name: filepath.Base(rel), text: text})
	}
	return sources, failed
}

// upgradeScriptCommits are the commit of the checkout that first gave rel the
// text have, the oldest git finds, and the last commit of rel at HEAD. ok is
// false where no commit of rel had that text, so somebody edited it, and on
// any error of git: a copy is replaced only on what git could show.
func upgradeScriptCommits(ctx context.Context, checkout, rel string, have []byte) (from, to string, ok bool) {
	blob, err := gitBytes(ctx, checkout, have, "hash-object", "--no-filters", "--stdin")
	if err != nil {
		return "", "", false
	}
	found, err := gitBytes(ctx, checkout, nil, "log", "--no-show-signature", "--format=%h",
		"--find-object="+strings.TrimSpace(string(blob)), "HEAD", "--", rel)
	commits := strings.Fields(string(found))
	if err != nil || len(commits) == 0 {
		return "", "", false
	}
	last, err := gitBytes(ctx, checkout, nil, "log", "-1", "--no-show-signature", "--format=%h", "HEAD", "--", rel)
	if err != nil {
		return "", "", false
	}
	// The log lists the newest first.
	return commits[len(commits)-1], strings.TrimSpace(string(last)), true
}

// gitBytes is git's standard output in dir byte for byte, with stdin as its
// input: a script's text must not be trimmed, as git() trims. A failure
// carries git's first line of why.
func gitBytes(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if why, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n"); why != "" {
			err = errors.New(why)
		}
	}
	return out, err
}

// upgradeGroupsRun says whether one of groups runs the script at path (runs):
// an exec group whose cmd's script, found past its variable assignments
// (config.ScriptOf) and with a leading ~/ taken as the user's home, which the
// shell expands when the exec runner runs the line, is that file. maybe is
// that one might: its script is named by a variable or a command
// substitution, which only that shell can read.
func upgradeGroupsRun(groups []store.Group, path string) (runs, maybe bool) {
	for _, g := range groups {
		if g.Runner != "exec" {
			continue
		}
		cmd, _ := g.Config["cmd"].(string)
		script, _ := config.ScriptOf(cmd)
		if strings.ContainsAny(script, "$`") {
			maybe = true
			continue
		}
		if rest, ok := strings.CutPrefix(script, "~/"); ok {
			user, err := os.UserHomeDir()
			if err != nil {
				continue
			}
			script = filepath.Join(user, rest)
		}
		if upgradeSameScript(script, path) {
			runs = true
		}
	}
	return runs, maybe
}

// upgradeSameScript is whether script names the file at path: by that path, or
// by another that leads to the same file, such as through a linked directory.
func upgradeSameScript(script, path string) bool {
	if filepath.Clean(script) == filepath.Clean(path) {
		return true
	}
	if !filepath.IsAbs(script) {
		return false
	}
	a, aerr := os.Stat(script)
	b, berr := os.Stat(path)
	return aerr == nil && berr == nil && os.SameFile(a, b)
}

// upgradeScriptNamed is whether a line's copy at path is worth naming to
// somebody: a group of the yard runs it or might, or the yard's groups could
// not be read, so that nobody can say none does.
func upgradeScriptNamed(groups []store.Group, read bool, path string) bool {
	runs, maybe := upgradeGroupsRun(groups, path)
	return !read || runs || maybe
}

// named is upgradeScriptNamed of the copy at path in the yard at home.
func (s *upgradeScripts) named(home, path string) bool {
	return upgradeScriptNamed(s.groups[home], !s.unread[home], path)
}

// upgradeScriptReplace puts fresh in dir/name as a new file, keeping the old
// bytes as name.previous, one generation, overwritten each time; where there
// is no old file, there is nothing to keep and no .previous. It never
// writes in place. sh reads a script as it runs, so overwriting one would
// change what a landing that is running reads next. A rename leaves that
// landing its old file, and the next landing starts on the new one.
func upgradeScriptReplace(ctx context.Context, dir, name string, fresh []byte) (err error) {
	live := filepath.Join(dir, name)
	next := filepath.Join(dir, "."+name+".new")
	// A leftover of a run that died is replaced, not written through: it
	// could be a link to somewhere else.
	_ = os.Remove(next)
	f, err := os.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(next)
		}
	}()
	_, err = f.Write(fresh)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// The umask has had its say in OpenFile; the script runs by its name.
	if err = os.Chmod(next, 0o755); err != nil {
		return err
	}
	if err = upgradeScriptSyntax(ctx, next); err != nil {
		return err
	}
	// The recovery is kept before the replacement, so no script is ever
	// replaced without one, and after the new file is known good, so a
	// refused one costs the last generation nothing.
	if _, serr := os.Lstat(live); !errors.Is(serr, fs.ErrNotExist) {
		if err = copyFile(live, live+".previous"); err != nil {
			return fmt.Errorf("the old one could not be kept as %s.previous: %w", name, err)
		}
	}
	return os.Rename(next, live)
}

// upgradeScriptSyntax is why the shell refuses the script at path, nil when
// it parses. -n reads the script and runs none of it.
func upgradeScriptSyntax(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, upgradeScriptCheckWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sh", "-n", path).CombinedOutput()
	if err == nil {
		return nil
	}
	if why, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); why != "" {
		return fmt.Errorf("the new file fails sh -n: %s", why)
	}
	return fmt.Errorf("the new file could not be checked with sh -n: %w", err)
}

// upgradeLineCopy is one line's copy of a script in a yard's home.
type upgradeLineCopy struct {
	line, dir string
	text      []byte
	// err is why the copy could not be read.
	err error
}

// upgradeLineCopies are the copies of the script name that the lines
// installed in home carry, in the order of the lines; listed is false where
// the lines could not be listed.
func upgradeLineCopies(home, name string) (copies []upgradeLineCopy, listed bool) {
	entries, err := os.ReadDir(filepath.Join(home, "packs"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	for _, e := range entries {
		dir := filepath.Join(home, "packs", e.Name(), "scripts")
		text, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		copies = append(copies, upgradeLineCopy{line: e.Name(), dir: dir, text: text, err: err})
	}
	return copies, true
}

// upgradeImports is what the upgrade's lines about line copies say of one
// covered yard: its name, and the imports it has recorded where they could be
// read.
type upgradeImports struct {
	yard     string
	recs     []store.PackImport
	readable bool
}

// upgradeImportsOf reads each covered yard's, by home. Yards that share a
// name are numbered, so that a line never has to show a home's path.
func upgradeImportsOf(homes []string, packsOf func(home string) ([]store.PackImport, string, bool)) map[string]upgradeImports {
	out := make(map[string]upgradeImports, len(homes))
	used := map[string]int{}
	for _, home := range homes {
		recs, yard, ok := packsOf(home)
		if yard == "" {
			yard = "unnamed yard"
		}
		used[yard]++
		if used[yard] > 1 {
			yard = fmt.Sprintf("%s (%d)", yard, used[yard])
		}
		out[home] = upgradeImports{yard: yard, recs: recs, readable: ok}
	}
	return out
}

// lineScripts is the upgrade's line about the lines' copies the run replaced,
// each with the commit that brought the text it had and the last commit of
// its source, "" where it replaced none. Nothing else tells anybody that code
// a group runs has changed; merge-local reads it into the landing note.
func (s *upgradeScripts) lineScripts(homes []string, imports map[string]upgradeImports) string {
	var out []string
	for _, r := range s.replaced {
		if r.line == "" {
			continue
		}
		where := "packs/" + r.line + "/scripts/" + r.name
		if len(homes) > 1 {
			where = "yard " + imports[r.home].yard + ": " + where
		}
		out = append(out, where+" "+r.from+" to "+r.to)
	}
	return strings.Join(out, "; ")
}

// upgradeStalePackScript is an installed pack copy of a script the run
// refreshed whose bytes differ from the fresh ones: the import that owns
// it has not been re-applied since. Depot is a depot the pack is imported
// into, for the re-apply command, "" for a yard-wide import; recorded is
// whether any import of the pack is recorded at all.
type upgradeStalePackScript struct {
	pack, name string
	depot      string
	command    string
	recorded   bool
	readable   bool
}

// upgradeStalePackLine is the upgrade's line about the installed pack
// copies of the scripts it refreshed that are still behind, as an edited one
// is: each with the exact command that re-applies its pack, joined, or ""
// when there is none to name. Only the run's refreshed scripts are compared,
// each against the <home>/packs/<pack>/scripts/<name> copies, the tree not
// being scanned, and fresh is each script's text at the checkout's HEAD. A
// copy that named says no group of its yard runs is left out: nobody is asked
// about it. One installed copy serves every scope of a yard, so the re-apply
// names the pack's first recorded depot, whatever scope runs the copy. A
// copy with no recorded import is named with no command. Where several yards
// are covered, the line names each yard without exposing its home path.
func upgradeStalePackLine(fresh map[string][]byte, homes, names []string, imports map[string]upgradeImports, named func(home, path string) bool) string {
	var out []string
	for _, name := range names {
		text, ok := fresh[name]
		if !ok {
			continue
		}
		for _, home := range homes {
			yard := imports[home]
			copies, listed := upgradeStalePackCopies(home, name, text, yard.recs)
			if !listed {
				out = append(out, "installed copies of "+name+" in "+yard.yard+" could not be listed, so staleness is unknown")
				continue
			}
			for _, stale := range copies {
				where := "packs/" + stale.pack + "/scripts/" + stale.name
				if !named(home, filepath.Join(home, filepath.FromSlash(where))) {
					continue
				}
				if len(homes) > 1 {
					where = "yard " + yard.yard + ": " + where
				}
				if !stale.readable {
					out = append(out, where+" could not be read, so its staleness is unknown")
					continue
				}
				if !yard.readable {
					out = append(out, where+" is stale; imports for "+yard.yard+" could not be read, so the re-apply command is unknown")
					continue
				}
				if !stale.recorded {
					out = append(out, where+" is stale; "+stale.pack+" has no recorded import, so re-apply it by hand")
					continue
				}
				command := stale.command
				if command == "" {
					command = "line"
				}
				cmd := "yardr " + command + " apply " + stale.pack
				if stale.depot != "" {
					cmd += " --depot " + stale.depot
				}
				cmd += " --replace scripts/" + stale.name
				out = append(out, where+" is stale until replaced: "+cmd)
			}
		}
	}
	return strings.Join(out, "; ")
}

// upgradeStalePackCopies are the installed pack copies of the refreshed
// script name under home whose bytes differ from fresh, each with its
// re-apply depot from the home's import records, in pack order. A copy
// that matches, and a pack without one, are no entry.
func upgradeStalePackCopies(home, name string, fresh []byte, recs []store.PackImport) ([]upgradeStalePackScript, bool) {
	copies, listed := upgradeLineCopies(home, name)
	var out []upgradeStalePackScript
	for _, c := range copies {
		stale := upgradeStalePackScript{pack: c.line, name: name, readable: c.err == nil}
		if c.err != nil {
			out = append(out, stale)
			continue
		}
		if bytes.Equal(c.text, fresh) {
			continue
		}
		for _, r := range recs {
			if r.Pack == c.line {
				stale.depot, stale.recorded = r.Depot, true
				stale.command = recordCommandNoun(r)
				break
			}
		}
		out = append(out, stale)
	}
	return out, listed
}

// names are the yard's own scripts the run replaced, once each, in the order
// of the sources; a script added to a yard that had none is not among them.
func (s *upgradeScripts) names() []string {
	return s.swapNames(false)
}

// staleNames are the refreshed scripts, including a line's copy refreshed by
// itself: another line's edited copy of one still needs its command named.
func (s *upgradeScripts) staleNames() []string {
	var out []string
	for _, r := range s.replaced {
		if r.line == "" && r.added {
			continue
		}
		if !slices.Contains(out, r.name) {
			out = append(out, r.name)
		}
	}
	return out
}

// swapNames are the yard's own scripts the run added (added) or replaced,
// once each, in the order of the sources.
func (s *upgradeScripts) swapNames(added bool) []string {
	var out []string
	for _, r := range s.replaced {
		if r.line == "" && r.added == added && !slices.Contains(out, r.name) {
			out = append(out, r.name)
		}
	}
	return out
}

// summary is the upgrade's one line about the yards' own scripts: the names
// it added and those it refreshed, else "current", else that they were kept
// (the warnings say why). The added names come first, so that a line with
// refreshed names still ends in "refreshed", which is what merge-local reads
// the names by.
func (s *upgradeScripts) summary() string {
	var parts []string
	if added := s.swapNames(true); len(added) > 0 {
		parts = append(parts, strings.Join(added, ", ")+" added")
	}
	if names := s.names(); len(names) > 0 {
		parts = append(parts, strings.Join(names, ", ")+" refreshed")
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, ", ")
	case s.failed:
		return "kept as they were, see the warnings above"
	default:
		return "current"
	}
}

// putBack undoes the run's replacements, each from its name.previous, when
// the upgrade rolls back: the scripts belong with the binary they were
// refreshed for. A script the run added had nothing before it, so it is
// removed. It returns the names it put back, a line's copy by its path under
// the home; one it cannot is said on warn with where its old bytes are.
func (s *upgradeScripts) putBack(warn io.Writer) []string {
	var out []string
	for _, r := range s.replaced {
		live := filepath.Join(r.dir, r.name)
		if r.added {
			if err := os.Remove(live); err != nil && !errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(warn, "warn: the script %s, added by this upgrade, could not be removed: %v\n", live, err)
				continue
			}
		} else if err := os.Rename(live+".previous", live); err != nil {
			fmt.Fprintf(warn, "warn: the script %s could not be put back: %v; the one it replaced is %s.previous\n", live, err, live)
			continue
		}
		name := r.name
		if r.line != "" {
			name = "packs/" + r.line + "/scripts/" + r.name
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
