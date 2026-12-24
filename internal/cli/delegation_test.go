package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/pflag"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/version"
	"yardr.dev/yardr/packs"
)

// The yardmaster runs a delegated command from its CLI with --for and
// --mail, naming a preset where args would go; the store keeps the record,
// and yardr delegation show reads it for an operator alone.
func TestDelegatedRunFromTheCLI(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	ctx := context.Background()
	mustAs(t, st, "jo", "user", "add", "ada")
	mustAs(t, st, "jo", "settings", "set", store.DelegationSetting, "true")
	mustAs(t, st, "jo", "group", "add", "builders", "--runner", "herdr", "--set", "kind=claude")
	mustAs(t, st, "jo", "mail", "yardmaster", "give the builders the accept-edits preset")
	head, err := st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mail := strconv.FormatUint(head, 10)

	// A yard with no record lists none to an operator, in words and as an
	// empty JSON list, never as null.
	if out := mustAs(t, st, "jo", "delegation", "list"); out != "no delegated records\n" {
		t.Errorf("delegation list of an empty yard: %q", out)
	}
	if out := mustAs(t, st, "jo", "delegation", "list", "--json"); strings.TrimSpace(out) != "[]" {
		t.Errorf("delegation list --json of an empty yard: %q", out)
	}

	if _, err := as(t, st, "yardmaster", "group", "set", "builders", "preset=accept-edits"); err == nil {
		t.Fatal("the yardmaster set a group's args with no delegation")
	}
	if _, err := as(t, st, "yardmaster", "group", "set", "builders", "preset=accept-edits", "--mail", mail); err == nil || !strings.Contains(err.Error(), "goes with --for") {
		t.Errorf("--mail alone: %v", err)
	}
	if _, err := as(t, st, "yardmaster", "group", "set", "builders", `args=["--yolo"]`, "--for", "jo", "--mail", mail); err == nil || !strings.Contains(err.Error(), "never carries free args") {
		t.Errorf("free args on a delegated run: %v", err)
	}
	mustAs(t, st, "yardmaster", "group", "set", "builders", "preset=accept-edits", "--for", "jo", "--mail", mail)
	accept, _ := agents.Preset("claude", "accept edits")
	g, err := st.GetGroup(ctx, "builders")
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	for _, a := range g.Config["args"].([]any) {
		args = append(args, a.(string))
	}
	if !reflect.DeepEqual(args, accept.Args) {
		t.Errorf("builders' args = %v, want the accept-edits preset's %v", args, accept.Args)
	}

	show := mustAs(t, st, "jo", "delegation", "show", "1")
	for _, want := range []string{"record 1: yardmaster for jo", "on mail " + mail + " from jo", "ran: yardr group set builders preset=accept-edits", "args: (unset) -> ", "taken back by: yardr group set builders --unset args"} {
		if !strings.Contains(show, want) {
			t.Errorf("delegation show lacks %q:\n%s", want, show)
		}
	}
	for _, reader := range []string{"ada", "yardmaster"} {
		if out, err := as(t, st, reader, "delegation", "show", "1"); err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%s reads record 1: %q, %v", reader, out, err)
		}
	}

	// depot test and depot base change one field each, for the operator at
	// a terminal and for the yardmaster's delegated run alike.
	mustAs(t, st, "jo", "depot", "add", "docs", t.TempDir(), "--kind", "dir")
	mustAs(t, st, "jo", "depot", "test", "docs", "make test")
	mustAs(t, st, "yardmaster", "depot", "test", "docs", "sh .yardr/test", "--for", "jo", "--mail", mail)
	if d, err := st.GetDepot(ctx, "docs"); err != nil || d.Test != "sh .yardr/test" {
		t.Errorf("docs = %+v, %v", d, err)
	}
	if show := mustAs(t, st, "jo", "delegation", "show", "2"); !strings.Contains(show, "taken back by: yardr depot test docs 'make test'") {
		t.Errorf("the depot test's record:\n%s", show)
	}
	if err := st.PutGroup(ctx, store.Group{Name: "inherited", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	mustAs(t, st, "yardmaster", "group", "set", "inherited", "preset=accept-edits", "--for", "jo", "--mail", mail)
	mustAs(t, st, "yardmaster", "group", "add", "reviewers", "--runner", "herdr", "--set", "preset=accept-edits", "--for", "jo", "--mail", mail)
	// The record's words keep the flags the command was given, as typed
	// (preset= is read after the words are kept), and not --for, --mail or the
	// --actor the helper adds.
	if show := mustAs(t, st, "jo", "delegation", "show", "4"); !strings.Contains(show, "\nran: yardr group add reviewers --runner herdr --set preset=accept-edits\n") {
		t.Errorf("the delegated group add's record:\n%s", show)
	}

	// The list is the records newest first, a line each: its id, its time,
	// the operator, the mail it ran on and what it changed. --limit cuts it
	// to the newest, --json prints the records, and a member and a crew member
	// are told there are none, as show tells them.
	row := func(id uint64) string {
		t.Helper()
		rec, err := st.Delegation(ctx, id, "jo")
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%d  %s  for jo  mail %s  %s\n", id, rec.At.Local().Format("2006-01-02 15:04"), mail, rec.Of)
	}
	if got, want := mustAs(t, st, "jo", "delegation", "list"), row(4)+row(3)+row(2)+row(1); got != want || !strings.Contains(row(4), "  group reviewers\n") {
		t.Errorf("delegation list:\n%s\nwant\n%s", got, want)
	}
	if got, want := mustAs(t, st, "jo", "delegation", "list", "--limit", "2"), row(4)+row(3); got != want {
		t.Errorf("delegation list --limit 2:\n%s\nwant\n%s", got, want)
	}
	var listed []store.Delegation
	if err := json.Unmarshal([]byte(mustAs(t, st, "jo", "delegation", "list", "--json", "-n", "3")), &listed); err != nil ||
		len(listed) != 3 || listed[0].ID != 4 || listed[1].ID != 3 || listed[2].ID != 2 || listed[0].Of != "group reviewers" || listed[0].Mail != head {
		t.Errorf("delegation list --json -n 3 = %+v, %v; want records 4, 3 and 2", listed, err)
	}
	for _, reader := range []string{"ada", "yardmaster"} {
		if out, err := as(t, st, reader, "delegation", "list"); err == nil || !strings.Contains(err.Error(), "not found") || out != "" {
			t.Errorf("%s lists the records: %q, %v", reader, out, err)
		}
	}
	for _, n := range []string{"0", "-1"} {
		refusedAs(t, st, "jo", "--limit is how many records to list", "delegation", "list", "--limit", n)
	}
	if _, err := as(t, st, "yardmaster", "hook", "add", "delegated", "--source", "token", "--secret-file", t.TempDir(), "--for", "jo", "--mail", mail); err == nil || !strings.Contains(err.Error(), "give the secret on the hook's own secret card (--secret-hook)") {
		t.Errorf("explicit secret file in a delegated hook add: %v", err)
	}
	// A group's effort is the operator's, and so is the word that returns it
	// to the harness's own: a terminal reads it as --unset effort, which the
	// leg carries no more than it carries a level (yardr-ewns).
	if err := st.PutGroup(ctx, store.Group{Name: "heavy", Runner: "herdr", Config: map[string]any{"kind": "claude", "effort": "max"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	refusedAs(t, st, "yardmaster", "change effort on group heavy", "group", "set", "heavy", "effort=default", "--for", "jo", "--mail", mail)
	if g, err := st.GetGroup(ctx, "heavy"); err != nil || g.Config["effort"] != "max" {
		t.Errorf("a refused delegated effort=default changed the group: %+v, %v", g, err)
	}

	// The operator at a terminal learns preset=<label> from the help of the
	// three commands that read it, in the same words and with an example
	// each, and the help of no other delegable command speaks of it.
	for _, c := range []struct {
		path           []string
		typed, example string
	}{
		{[]string{"group", "set"}, "preset=<label>", "yardr group set reviewers preset=read-only"},
		{[]string{"group", "add"}, "--set preset=<label>", "yardr group add reviewers --runner herdr --set kind=claude --set preset=read-only"},
		{[]string{"crew", "set"}, "preset=<label>", "yardr crew set yardmaster preset=auto"},
	} {
		// The text is read with its line breaks undone, which are the
		// wrapper's to place.
		help := strings.Join(strings.Fields(mustAs(t, st, "jo", append(c.path, "--help")...)), " ")
		for _, want := range []string{
			c.typed + " sets args to the flags of one of the kind's permission presets, replacing whatever args held.",
			"yardr harness show <kind> lists the labels.",
			c.example,
		} {
			if !strings.Contains(help, want) {
				t.Errorf("yardr %s --help lacks %q:\n%s", strings.Join(c.path, " "), want, help)
			}
		}
	}
	for _, path := range [][]string{{"depot", "test"}, {"depot", "base"}, {"user", "set"}, {"hook", "add"}, {"pack", "apply"}} {
		if help := mustAs(t, st, "jo", append(path, "--help")...); strings.Contains(help, "preset=<label>") {
			t.Errorf("yardr %s --help speaks of preset=<label>, which that command does not read:\n%s", strings.Join(path, " "), help)
		}
	}
	for name, use := range presetCommands {
		for _, line := range strings.Split(use.help(), "\n") {
			if len(line) > 78 {
				t.Errorf("the preset paragraph of %s has a line of %d bytes, past the 78 of the other helps: %q", name, len(line), line)
			}
		}
	}
	// effort=default is group set's alone, the one command whose card carries
	// an effort, and its help says what it is in the same way (yardr-ewns).
	for _, path := range delegable {
		help := strings.Join(strings.Fields(mustAs(t, st, "jo", append(slices.Clone(path), "--help")...)), " ")
		if got := strings.Contains(help, "effort=default returns the group to its harness's own effort, as --unset effort does."); got != readsEffortDefault(path) {
			t.Errorf("yardr %s --help says effort=default = %v, but reading it is %v:\n%s", strings.Join(path, " "), got, readsEffortDefault(path), help)
		}
	}
	for _, line := range strings.Split(effortHelp, "\n") {
		if len(line) > 78 {
			t.Errorf("the effort paragraph has a line of %d bytes, past the 78 of the other helps: %q", len(line), line)
		}
	}

	// depot base refuses a base that does not resolve in the depot's checkout,
	// at a terminal and delegated alike, naming what would, and changes
	// nothing. A base that resolves is stored; an empty one and a directory
	// depot go on to the store as before.
	repo := originRepo(t)
	mustAs(t, st, "jo", "depot", "add", "web", repo, "--base", "origin/main")
	refused := `base "origin/mian" does not resolve in ` + repo + " (found: main, origin/main)"
	refusedAs(t, st, "jo", refused, "depot", "base", "web", "origin/mian")
	refusedAs(t, st, "yardmaster", refused, "depot", "base", "web", "origin/mian", "--for", "jo", "--mail", mail)
	if d, err := st.GetDepot(ctx, "web"); err != nil || d.Base != "origin/main" {
		t.Errorf("a refused depot base left %+v, %v", d, err)
	}
	mustAs(t, st, "yardmaster", "depot", "base", "web", "origin/trunk", "--for", "jo", "--mail", mail)
	if show := mustAs(t, st, "jo", "delegation", "show", "5"); !strings.Contains(show, "taken back by: yardr depot base web origin/main") {
		t.Errorf("the delegated depot base's record:\n%s", show)
	}
	mustAs(t, st, "jo", "depot", "base", "web", "")
	if d, err := st.GetDepot(ctx, "web"); err != nil || d.Base != "" {
		t.Errorf("an empty base left %+v, %v", d, err)
	}
	refusedAs(t, st, "jo", "depot docs is a directory depot: it has no base", "depot", "base", "docs", "origin/main")
}

// A delegated run's record keeps the command as typed: its path, its words and
// each flag it was given, quoted as a terminal reads them, the flags by name
// and a repeated flag's values in the order given. A flag it was not given
// stays out though it has a default. So do --for and --mail, which the record
// keeps apart, and the root's --actor, --json and --home, which say who ran the
// command and how it printed.
func TestDelegatedCommandWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		path []string // the command, under yardr
		args []string // what follows it, as the shell hands it over
		want string
	}{
		{"two flags", []string{"pack", "apply"}, []string{"starter", "--depot", "web", "--bind", "designers=claude"},
			"yardr pack apply starter --bind designers=claude --depot web"},
		{"a repeated flag keeps each value in the order given", []string{"group", "add"},
			[]string{"reviewers", "--runner", "herdr", "--set", "kind=claude", "--set", "model=opus"},
			"yardr group add reviewers --runner herdr --set kind=claude --set model=opus"},
		{"a list flag given as one list is a pair for each value", []string{"group", "add"},
			[]string{"reviewers", "--members", "ada,hal"},
			"yardr group add reviewers --members ada --members hal"},
		{"a value that needs quoting, an empty one among them", []string{"group", "add"},
			[]string{"reviewers", "--runner", "", "--set", "prompt=it's a prompt", "--set", "worktrees=~/my work"},
			`yardr group add reviewers --runner '' --set 'prompt=it'\''s a prompt' --set 'worktrees=~/my work'`},
		{"a word that needs quoting", []string{"depot", "test"}, []string{"shed", "make test"},
			"yardr depot test shed 'make test'"},
		{"a flag not given stays out", []string{"group", "add"}, []string{"reviewers"},
			"yardr group add reviewers"},
		{"--for, --mail and the root's flags stay out", []string{"depot", "test"},
			[]string{"shed", "make test", "--for", "jo", "--mail", "7", "--actor", "yardmaster", "--json", "--home", "/yard"},
			"yardr depot test shed 'make test'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd, _, err := (&app{}).rootCmd().Find(c.path)
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.ParseFlags(c.args); err != nil {
				t.Fatal(err)
			}
			if got := commandWords(cmd, cmd.Flags().Args()); got != c.want {
				t.Errorf("commandWords = %q, want %q", got, c.want)
			}
		})
	}
}

// delegatedFlagRow says what a delegated pack apply does with one flag the
// command registers: the road takes --depot and the mappings, which it hands
// to the import, and refuses every other flag, naming it.
type delegatedFlagRow struct {
	name  string
	words []string // the flag and a value for it
	// taken is, for a flag the road takes, what the step that reads the flag
	// says of this value, which that step refuses: its word comes back, and
	// no refusal of the flag could say it. It is empty for a flag the road
	// refuses.
	taken string
}

// says is what a run that gives the flag alone is answered with.
func (f delegatedFlagRow) says() string {
	if f.taken != "" {
		return f.taken
	}
	return "no other flag, not --" + f.name
}

// delegatedFlagRows classify every flag pack apply registers besides the
// run's own (delegatedRunFlags), taken or refused. A flag pack apply gains
// has no row until someone adds one: the test fails on it, and the road
// refuses it meanwhile.
var delegatedFlagRows = []delegatedFlagRow{
	{"depot", []string{"--depot", "web"}, "imported into the yard, not into a depot"},
	{"flow", []string{"--flow", "main"}, "it has no flow (--flow main)"},
	{"crew", []string{"--crew", "ada"}, `--crew "ada": want`},
	{"group", []string{"--group", "ada"}, `--group "ada": want`},
	{"max", []string{"--max", "approved=1"}, ""},
	{"pace", []string{"--pace", "new=off"}, ""},
	{"bind", []string{"--bind", "ada"}, `--bind "ada": want`},
	{"members", []string{"--members", "ada"}, `--members "ada": want`},
	{"env", []string{"--env", "ada"}, `--env "ada": want`},
	{"open-threads", []string{"--open-threads", "ada"}, `--open-threads "ada": want`},
	{"calls", []string{"--calls", "ada"}, `--calls "ada": want`},
	{"auth", []string{"--auth", "packs"}, ""},
	{"depot-roles", []string{"--depot-roles"}, ""},
	{"pack-roles", []string{"--pack-roles"}, ""},
	{"source-env", []string{"--source-env", "telegram=telegram.env"}, ""},
	{"source-base", []string{"--source-base", "telegram=eu"}, ""},
	{"notify", []string{"--notify", "jo=telegram"}, ""},
	{"yes", []string{"--yes"}, ""},
	{"replace", []string{"--replace", "scripts/merge-local"}, ""},
	{"sha256", []string{"--sha256", strings.Repeat("a", 64)}, ""},
	{"prune", []string{"--prune"}, ""},
}

// A delegated pack apply from the CLI takes a pack yardr embeds with its
// mappings alone: the yardmaster applies telegram for jo on her mail and
// the record stands done; a directory, another flag, an unknown name and
// a plan that asks each refuse, and a record left started reads as
// unfinished. Every flag the command registers is taken or refused as
// delegatedFlagRows say, on both roads, and one it gains is refused until
// the road names it.
func TestDelegatedPackApplyFromTheCLI(t *testing.T) {
	t.Parallel()
	// Every flag pack apply has, as the road meets it in c.Flags() with the
	// root's persistent flags merged in, is a row or one of the run's own, and
	// the rows and the road's lists name the same flags.
	apply, _, err := (&app{}).rootCmd().Find([]string{"pack", "apply"})
	if err != nil {
		t.Fatal(err)
	}
	if err := apply.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	runFlags := []string{"for", "mail", "home", "json", "actor"}
	classes := map[string]string{}
	for _, name := range runFlags {
		classes[name] = "run"
	}
	var takenNames []string
	for _, f := range delegatedFlagRows {
		classes[f.name] = "refused"
		if f.taken != "" {
			classes[f.name] = "taken"
			takenNames = append(takenNames, f.name)
		}
	}
	apply.Flags().VisitAll(func(f *pflag.Flag) {
		if classes[f.Name] == "" {
			t.Errorf("pack apply has the flag --%s, which no row of delegatedFlagRows says a delegated run takes or refuses: add its row, and name it in delegatedPackFlags if the road takes it", f.Name)
		}
		delete(classes, f.Name)
	})
	for name := range classes {
		t.Errorf("delegatedFlagRows or the run's flags name --%s, which pack apply no longer has", name)
	}
	if got, want := slices.Sorted(slices.Values(takenNames)), slices.Sorted(slices.Values(delegatedPackFlags)); !slices.Equal(got, want) {
		t.Errorf("the rows say a delegated run takes %v, and delegatedPackFlags names %v", got, want)
	}
	if got, want := slices.Sorted(slices.Values(runFlags)), slices.Sorted(slices.Values(delegatedRunFlags)); !slices.Equal(got, want) {
		t.Errorf("the run's own flags are %v, and delegatedRunFlags names %v", got, want)
	}

	// The delegated pack record id must cross the socket with each write,
	// so exercise this command through the same RPC client the CLI uses.
	// The store behind it stands with the reading of the packs yardr
	// embeds the server registers: telegram's declaration whole, and
	// starter with the digest the started-record case below names.
	rpcAPI, own := storetest.NewRPCOwned(t)
	// The build the server's reading names: the command's own, until a step
	// stands the server on another.
	var serverBuild atomic.Value
	serverBuild.Store(version.Describe())
	reader := func(ctx context.Context, name string, depot string, _ store.Mappings, yard store.API) (*store.PackReading, error) {
		build := serverBuild.Load().(string)
		switch name {
		case "telegram", "pushover":
			// Each is applied once here, so no file of it stands in a home.
			return embeddedSourceReading(ctx, name, build, "", yard)
		case "starter":
			return &store.PackReading{Name: "starter", Kind: "git", Depot: depot, Digest: "abc", Plan: &store.AskPlan{Objects: []store.AskPlanObject{
				{Kind: "group", Name: "web-builders", Action: "change"},
				{Kind: "file", Name: "roles/builder.md", Action: "create"},
			}}}, nil
		}
		return nil, store.ErrNotFound
	}
	own.SetPackReader(reader)
	// The packs repository is a stand-in serving pushover and starter: the
	// store's fetching holds a pack to its URL and its pin as the server's
	// does (pack.LoadRepository), and reads it as the double above reads
	// them.
	origin := serveRepositoryPacks(t, "pushover", "starter")
	own.SetPackFetcher(func(_ context.Context, from, digest string) (store.PackReader, error) {
		if _, err := pack.LoadRepository(origin, from, digest); err != nil {
			return nil, err
		}
		return reader, nil
	})
	st := userYardOn(t, rpcAPI)
	ctx := context.Background()
	mustAs(t, st, "jo", "settings", "set", store.DelegationSetting, "true")
	mustAs(t, st, "jo", "mail", "yardmaster", "apply telegram for me")
	head, err := st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mail := strconv.FormatUint(head, 10)

	// As the yardmaster types it, the import does the rest and adds no
	// source, and is left unrecorded: only the delegated run applies the
	// pack whole, and only the operator records.
	if out, err := as(t, st, "yardmaster", "pack", "apply", "telegram"); err == nil ||
		!strings.Contains(err.Error(), "only the operator (jo) may record the import of telegram; this is yardmaster") ||
		!strings.Contains(err.Error(), "applying again records nothing") || !strings.Contains(out, "was not added") {
		t.Errorf("pack apply as typed: %q, %v", out, err)
	}
	if _, err := st.GetSource(ctx, "telegram"); err == nil {
		t.Fatal("telegram was applied without a delegation")
	}
	// Each flag of the command, given alone: the road reads one it takes, so
	// the step that reads it answers, and names one it refuses. A long flag
	// typed with one dash, as -take, is read as shorthands, which none has.
	embedded := map[string]string{
		"pack apply nosuchpack":                            "embeds none of that name",
		"pack apply " + t.TempDir():                        "a directory goes on an apply card",
		"pack apply telegram -replace scripts/merge-local": "unknown shorthand flag: 'r' in -replace",
	}
	for _, f := range delegatedFlagRows {
		embedded["pack apply telegram "+strings.Join(f.words, " ")] = f.says()
	}
	for words, want := range embedded {
		args := append(strings.Fields(words), "--for", "jo", "--mail", mail)
		if out, err := as(t, st, "yardmaster", args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v; want %q", words, out, err, want)
		}
	}
	// A refusal names what the road takes, from its list, so that what the
	// yardmaster reads cannot fall behind it.
	_, err = as(t, st, "yardmaster", "pack", "apply", "telegram", "--yes", "--for", "jo", "--mail", mail)
	for _, name := range delegatedPackFlags {
		if err == nil || !strings.Contains(err.Error(), "--"+name) {
			t.Errorf("the refusal of --yes does not name --%s: %v", name, err)
		}
	}
	// It names the command as it was typed, and for yardr pack, which is typed
	// no more, both the words that took its place.
	for family, want := range map[string]string{
		"pack":      "a delegated run takes yardr line|connector apply <name> --depot <depot>",
		"line":      "a delegated run takes yardr line apply <name> --depot <depot>",
		"connector": "a delegated run takes yardr connector apply <name> --depot <depot>",
	} {
		if _, err := as(t, st, "yardmaster", family, "apply", "telegram", "--yes", "--for", "jo", "--mail", mail); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("yardr %s apply telegram --yes, delegated: %v, want %q", family, err, want)
		}
	}
	// A flag pack apply gains later is refused until the road names it, in
	// whichever spelling it is typed: the road reads the parsed flag, so the
	// shorthand, the single-dash spelling, is the flag it stands for. The
	// flags are added to the command as built, one root for each run, since
	// a flag keeps what it was given.
	for _, row := range []struct {
		words []string
		want  string
	}{
		{[]string{"--later", "x"}, "no other flag, not --later"},
		{[]string{"--later=x"}, "no other flag, not --later"},
		{[]string{"-s"}, "no other flag, not --sooner"},
	} {
		root := appOn(st).rootCmd()
		gained, _, err := root.Find([]string{"pack", "apply"})
		if err != nil {
			t.Fatal(err)
		}
		gained.Flags().String("later", "", "a flag pack apply gains")
		gained.Flags().BoolP("sooner", "s", false, "another, with a shorthand")
		args := append(append([]string{"pack", "apply", "telegram"}, row.words...), "--for", "jo", "--mail", mail, "--actor", "yardmaster")
		if out, err := run(t, root, args...); err == nil || !strings.Contains(err.Error(), row.want) {
			t.Errorf("a gained flag %v: %q, %v; want %q", row.words, out, err, row.want)
		}
		if _, err := st.GetSource(ctx, "telegram"); err == nil {
			t.Fatalf("telegram was applied with a flag the road has no word on (%v)", row.words)
		}
	}
	// The command applies a pack of the build it is, which the server's
	// reading names: where the server runs another, as in the seconds between
	// an install and its restart, the start refuses naming both builds, with
	// nothing written, and the apply goes through once they are one.
	serverBuild.Store("other")
	if out, err := as(t, st, "yardmaster", "pack", "apply", "telegram", "--for", "jo", "--mail", mail); err == nil || !strings.Contains(err.Error(), "two builds") ||
		!strings.Contains(err.Error(), "embedded in yardr "+version.Describe()) || !strings.Contains(err.Error(), "embedded in yardr other") {
		t.Errorf("pack apply against a server of another build: %q, %v", out, err)
	}
	serverBuild.Store(version.Describe())
	if _, err := st.GetSource(ctx, "telegram"); err == nil {
		t.Fatal("telegram was applied against a server of another build")
	}
	if _, err := st.Delegation(ctx, 1, "jo"); err == nil {
		t.Fatal("a refused delegated pack apply left a record")
	}

	mustAs(t, st, "yardmaster", "pack", "apply", "telegram", "--for", "jo", "--mail", mail)
	if _, err := st.GetSource(ctx, "telegram"); err != nil {
		t.Fatalf("telegram was not applied: %v", err)
	}
	rec, err := st.Delegation(ctx, 1, "jo")
	if err != nil || rec.State != "done" || rec.Blob == nil {
		t.Fatalf("record 1 = %+v, %v; want it done with its body in the blob", rec, err)
	}
	if body, err := st.DelegationBlob(ctx, 1, "jo"); err != nil || body.Pack != "telegram" || body.Digest == "" {
		t.Fatalf("record 1's body = %+v, %v; want telegram with its digest", body, err)
	}
	if show := mustAs(t, st, "jo", "delegation", "show", "1"); !strings.Contains(show, "state: done") || !strings.Contains(show, "telegram, digest ") {
		t.Errorf("delegation show 1:\n%s", show)
	}
	if list := mustAs(t, st, "jo", "delegation", "list"); !strings.HasPrefix(list, "1  ") || !strings.HasSuffix(list, "  [done]\n") || strings.Count(list, "\n") != 1 {
		t.Errorf("delegation list after a pack apply:\n%s", list)
	}

	// A record left started reads as unfinished, never done, and a small
	// one lists its objects with their diffs and before-states as a large
	// one does.
	mustAs(t, st, "jo", "mail", "yardmaster", "and starter in web")
	head, err = st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dctx := store.WithDelegation(ctx, store.DelegatedCall{For: "jo", Mail: head, Command: "yardr pack apply starter --depot web"})
	id, err := st.StartDelegatedPack(dctx, store.DelegatedPackStart{Pack: "starter", Depot: "web", Digest: "abc", Objects: []store.DelegatedPackObject{
		{Kind: "group", Name: "web-builders", Action: "change", Diff: "model: sonnet -> opus", Before: `{"model":"sonnet"}`, Had: true},
		{Kind: "file", Name: "roles/builder.md", Action: "create", Diff: "+the role the pack installs"},
	}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if list := strings.Split(mustAs(t, st, "jo", "delegation", "list"), "\n"); len(list) != 3 || !strings.HasSuffix(list[0], "  [started]") || !strings.HasSuffix(list[1], "  [done]") {
		t.Errorf("delegation list with a pack apply left started: %q", list)
	}
	show := mustAs(t, st, "jo", "delegation", "show", strconv.FormatUint(id, 10))
	for _, want := range []string{
		"state: started (unfinished)",
		"  group web-builders: change\n    diff: model: sonnet -> opus\n    before: {\"model\":\"sonnet\"}\n",
		"  file roles/builder.md: create\n    diff: +the role the pack installs\n",
	} {
		if !strings.Contains(show, want) {
			t.Errorf("a started record's show lacks %q:\n%s", want, show)
		}
	}
	objectsShown(t, st, id)

	// A plan that asks refuses whole and leaves no record.
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Path: t.TempDir(), Base: "main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	mail = strconv.FormatUint(head, 10)
	if out, err := as(t, st, "yardmaster", "pack", "apply", "starter", "--depot", "web", "--for", "jo", "--mail", mail); err == nil || !strings.Contains(err.Error(), "its plan asks") {
		t.Errorf("starter with no mappings: %q, %v", out, err)
	}
	if _, err := st.Delegation(ctx, id+1, "jo"); err == nil {
		t.Error("an asking plan left a record")
	}

	// A pack of the packs repository is named by its URL and pinned. An
	// apply with no pin, with a URL of another origin, with another digest
	// or with another flag refuses, and leaves no record; the pinned apply
	// of the repository's own pack runs and the record names where it came
	// from.
	sub, err := fs.Sub(packs.FS, "pushover")
	if err != nil {
		t.Fatal(err)
	}
	pushover, err := pack.Load(sub, packs.Embedded)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pack.Build(ctx, st, pushover, pack.Options{})
	if err != nil {
		t.Fatal(err)
	}
	from := origin + "pushover/"
	pin := "sha256:" + plan.Digest
	starterSub, err := fs.Sub(packs.FS, "starter")
	if err != nil {
		t.Fatal(err)
	}
	starterPack, err := pack.Load(starterSub, packs.Embedded)
	if err != nil {
		t.Fatal(err)
	}
	starterPlan, err := pack.Build(ctx, st, starterPack, pack.Options{Depot: "web", Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	mustAs(t, st, "jo", "mail", "yardmaster", "and pushover, from the packs repository")
	if head, err = st.Head(ctx); err != nil {
		t.Fatal(err)
	}
	mail = strconv.FormatUint(head, 10)
	asRepository := func(args ...string) (string, error) {
		a := appOn(st)
		a.packsOrigin = origin
		return run(t, a.rootCmd(), append(args, "--for", "jo", "--mail", mail, "--actor", "yardmaster")...)
	}
	repository := map[string]string{
		// With no pin it says how to read the digest, in the command as typed.
		"pack apply " + from:      "applied pinned: add --sha256 <digest>, as yardr line|connector check " + from + " prints it",
		"line apply " + from:      "applied pinned: add --sha256 <digest>, as yardr line check " + from + " prints it",
		"connector apply " + from: "applied pinned: add --sha256 <digest>, as yardr connector check " + from + " prints it",
		"pack apply " + strings.Replace(from, "yardr-packs", "other", 1) + " --sha256 " + pin: "is not in the yardr-packs repository",
		"pack apply " + from + " --sha256 " + strings.Repeat("a", 64):                         "is not the one pinned",
		"pack apply " + origin + "pushover/roles/ --sha256 " + pin:                            "want one name and a slash",
		// A plan that still asks refuses whole, as an embedded one does.
		"pack apply " + origin + "starter/ --sha256 sha256:" + starterPlan.Digest + " --depot web": "its plan asks",
	}
	// Each flag of the command beside the pin, which this road takes and the
	// rows above give: the pin is the one flag it takes more than an embedded
	// pack's.
	for _, f := range delegatedFlagRows {
		if f.name != "sha256" {
			repository["pack apply "+from+" --sha256 "+pin+" "+strings.Join(f.words, " ")] = f.says()
		}
	}
	for words, want := range repository {
		if out, err := asRepository(strings.Fields(words)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v; want %q", words, out, err, want)
		}
	}
	if _, err := st.GetSource(ctx, "pushover"); err == nil {
		t.Fatal("a refused repository apply added the source")
	}
	if _, err := st.Delegation(ctx, id+1, "jo"); err == nil {
		t.Fatal("a refused repository apply left a record")
	}
	if out, err := asRepository("pack", "apply", strings.TrimSuffix(from, "/"), "--sha256", plan.Digest); err != nil || !strings.Contains(out, "pushover") {
		t.Fatalf("pushover from the repository: %q, %v", out, err)
	}
	if _, err := st.GetSource(ctx, "pushover"); err != nil {
		t.Fatalf("pushover was not applied: %v", err)
	}
	rec, err = st.Delegation(ctx, id+1, "jo")
	if err != nil || rec.State != "done" {
		t.Fatalf("record %d = %+v, %v; want it done", id+1, rec, err)
	}
	if body, err := st.DelegationBlob(ctx, id+1, "jo"); err != nil || body.From != from || body.Digest != plan.Digest || body.Prior != "" {
		t.Fatalf("record %d's body = %+v, %v; want pushover from %s", id+1, body, err, from)
	}
	for _, want := range []string{"from: " + from, "prior digest: none known", "pushover, digest " + pin, "state: done"} {
		if show := mustAs(t, st, "jo", "delegation", "show", strconv.FormatUint(id+1, 10)); !strings.Contains(show, want) {
			t.Errorf("delegation show lacks %q:\n%s", want, show)
		}
	}

	// A record whose before-state passes what a record could keep inline
	// says the same of its objects in both forms as a small one does.
	large, err := st.StartDelegatedPack(dctx, store.DelegatedPackStart{Pack: "starter", Depot: "web", Digest: "abc", Objects: []store.DelegatedPackObject{
		{Kind: "group", Name: "web-builders", Action: "change", Diff: "model: sonnet -> opus", Before: strings.Repeat("what stood ", 500), Had: true},
		{Kind: "file", Name: "roles/builder.md", Action: "create", Diff: "+the role the pack installs\n+on two lines"},
	}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	objectsShown(t, st, large)
}

// embeddedSourcePlan is the plan of the connector yardr embeds under name for
// the yard whose home is home, where the command files of an earlier apply of
// it stand.
func embeddedSourcePlan(ctx context.Context, name, home string, yard store.API) (*pack.Plan, error) {
	sub, err := fs.Sub(packs.FS, name)
	if err != nil {
		return nil, err
	}
	p, err := pack.Load(sub, packs.Embedded)
	if err != nil {
		return nil, err
	}
	return pack.Build(ctx, yard, p, pack.Options{Home: home})
}

// embeddedSourceReading is the server's reading of the connector yardr embeds
// under name, as the delegated tests register it with SetPackReader: its
// declaration whole, and the record its plan leaves of the import, which is
// the plan's own as the server derives it, under the label the command loads
// a pack yardr embeds with. The command plans against the yard's home, so
// the reading does too (home): where an earlier apply left the connector's
// command files, a reading that looks for none lists its source as changing
// where the command's plan lists it unchanged, and the run is refused at its
// start for the difference.
func embeddedSourceReading(ctx context.Context, name, build, home string, yard store.API) (*store.PackReading, error) {
	plan, err := embeddedSourcePlan(ctx, name, home, yard)
	if err != nil {
		return nil, err
	}
	text, err := fs.ReadFile(packs.FS, name+"/"+name+".yaml")
	if err != nil {
		return nil, err
	}
	askPlan := &store.AskPlan{}
	for _, o := range plan.Objects {
		askPlan.Objects = append(askPlan.Objects, store.AskPlanObject{Kind: o.Kind, Name: o.Name, Action: o.Action})
	}
	imp := plan.ImportRecord(pack.ApplyOptions{})
	return &store.PackReading{Name: name, Kind: "source", Digest: plan.Digest, Plan: askPlan, Import: &imp,
		Label: packs.Embedded + " in yardr " + build, Build: build,
		Sources: []store.AskSource{{Name: name, Text: string(text)}}}, nil
}

// linearDeclared is a link source on linear.app a yard declared itself, under
// the name the linear connector's apply folds into its own.
const linearDeclared = `name: linear-declared
base: https://api.linear.app
link:
  host: linear.app
  issue: '^/([^/]+)/issue/([A-Z][A-Z0-9]*-[0-9]+)'
  fixed: "https://linear.app/{1}/issue/{2}"
  thread: "{2}"
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`

// A delegated connector apply run from the yardmaster's own pane folds what
// the yard recorded under <source>-declared into the connector's source and
// ends done. Every call of a pane meets the socket's class before the store
// reads it (rpc.Access), which the calls of TestDelegatedPackApplyFromTheCLI
// never do: storetest's socket takes the test process for the daemon, which no
// class refuses. A started record for the connector lets the pane fold no
// pair but that source's own, and the same pane with no record is refused both
// moves, the command's link move among them: each in the store's words, and
// what was recorded stays where it is. A second run of the connector, its
// source unchanged, opens no fold: it ends done and leaves what stands under
// <source>-declared to the operator's own apply, which folds it as any apply
// of an unchanged source does.
func TestDelegatedConnectorApplyFoldsFromTheYardmastersPane(t *testing.T) {
	t.Parallel()
	rpcAPI, own := storetest.NewRPCOwned(t)
	st := userYardOn(t, rpcAPI)
	home := yardEnv(t, st)["YARDR_HOME"]
	own.SetPackReader(func(ctx context.Context, name string, _ string, _ store.Mappings, yard store.API) (*store.PackReading, error) {
		if name != "linear" {
			return nil, store.ErrNotFound
		}
		return embeddedSourceReading(ctx, name, version.Describe(), home, yard)
	})
	ctx := context.Background()
	mustAs(t, st, "jo", "settings", "set", store.DelegationSetting, "true")
	mustAs(t, st, "jo", "mail", "yardmaster", "apply linear for me")
	head, err := st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mail := strconv.FormatUint(head, 10)

	// What the yard recorded of linear under the name it declared it by: a
	// link to an issue and the yardmaster's identity there. Written through
	// the store itself, which the pane below leaves as it is, so that it can
	// be put again after the run to be refused a move with no record.
	mustAs(t, st, "jo", "depot", "add", "docs", t.TempDir(), "--kind", "dir")
	bead, err := own.CreateBead(ctx, store.NewBead{Title: "track the issue", Depot: "docs"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := own.PutSource(ctx, "linear-declared.yaml", linearDeclared, "jo"); err != nil {
		t.Fatal(err)
	}
	const issue, other = "https://linear.app/acme/issue/YRD-1", "https://linear.app/acme/issue/YRD-2"
	recorded := func(link store.NewLink) {
		t.Helper()
		link.Source = "linear-declared"
		if _, err := own.AddLink(ctx, bead.ID, link, "jo"); err != nil {
			t.Fatal(err)
		}
		if err := own.SetIdentity(ctx, "yardmaster", "linear-declared", store.Identity{ID: "u-one"}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	recorded(store.NewLink{Kind: store.LinkTracks, URL: issue})

	// From here this process is the yardmaster's pane: the store reads the
	// actor of each call from it, whatever --actor says, so the operator's
	// reads go to the store itself. This process holds the daemon lock, as the
	// daemon does, and the daemon is asked for before any pane, so the store
	// is told that no process holds it.
	own.SetDaemonChecker(func(int) bool { return false })
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	if err := own.CrewStarted(ctx, "yardmaster", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	if kind, err := own.CallerOf(store.WithCaller(ctx, me)); err != nil || kind != store.CallerCrew {
		t.Fatalf("this process is %v, %v: want a crew member's pane", kind, err)
	}
	operatorOnly := func(does string) string {
		return "only the operator (jo) may " + does + "; this is yardmaster"
	}

	// A started record for linear binds the fold, not the class: the socket
	// serves the pane both calls, and the store lets through the one pair the
	// record's source names, as the run below shows, so no other is folded
	// under it.
	reading, err := embeddedSourceReading(ctx, "linear", version.Describe(), home, own)
	if err != nil {
		t.Fatal(err)
	}
	var objects []store.DelegatedPackObject
	for _, o := range reading.Plan.Objects {
		objects = append(objects, store.DelegatedPackObject{Kind: o.Kind, Name: o.Name, Action: o.Action})
	}
	dctx := store.WithDelegation(ctx, store.DelegatedCall{For: "jo", Mail: head, Command: "yardr connector apply linear"})
	started, err := st.StartDelegatedPack(dctx, store.DelegatedPackStart{Pack: "linear", Source: reading.Label, Digest: reading.Digest, Objects: objects}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	rctx := store.WithDelegatedPack(dctx, started)
	for _, pair := range [][2]string{{"other-declared", "other"}, {"linear", "linear-declared"}, {"linear-declared", "other"}} {
		if _, err := st.MoveLinkSource(rctx, pair[0], pair[1], "yardmaster"); err == nil || !strings.Contains(err.Error(), operatorOnly("move links from one source to another")) {
			t.Errorf("MoveLinkSource of %s into %s under a record for linear: %v; want the store's operator-only refusal", pair[0], pair[1], err)
		}
		if _, err := st.MoveSourceRecords(rctx, pair[0], pair[1], "yardmaster"); err == nil || !strings.Contains(err.Error(), operatorOnly("move a source's records")) {
			t.Errorf("MoveSourceRecords of %s into %s under a record for linear: %v; want the store's operator-only refusal", pair[0], pair[1], err)
		}
	}
	if err := st.FinishDelegatedPack(dctx, started, false, nil, "left for the run below", "yardmaster"); err != nil {
		t.Fatal(err)
	}

	if out, err := as(t, st, "yardmaster", "connector", "apply", "linear", "--for", "jo", "--mail", mail); err != nil {
		t.Fatalf("connector apply from the yardmaster's pane: %v\n%s", err, out)
	}
	if rec, err := own.Delegation(ctx, started+1, "jo"); err != nil || rec.State != "done" {
		t.Fatalf("record %d = %+v, %v; want it done", started+1, rec, err)
	}
	links, err := own.Links(ctx, bead.ID)
	if err != nil || len(links) != 1 || links[0].Source != "linear" || links[0].URL != issue {
		t.Fatalf("links after the apply = %+v, %v; want the issue's link folded into linear", links, err)
	}
	identities := func() map[string]store.Identity {
		t.Helper()
		member, err := own.GetCrew(ctx, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return member.Identities
	}
	if got := identities(); len(got) != 1 || got["linear"].ID != "u-one" {
		t.Errorf("identities after the apply = %+v; want u-one under linear alone", got)
	}

	// With no delegated record the same pane is refused both moves, as the
	// operator's, and nothing moves.
	recorded(store.NewLink{Kind: store.LinkRelates, URL: other})
	for _, c := range []struct {
		name string
		move func() error
		want string
	}{
		{"link move", func() error {
			_, err := as(t, st, "yardmaster", "link", "move", "--from-source", "linear-declared", "--to-source", "linear")
			return err
		}, operatorOnly("move links from one source to another")},
		{"MoveLinkSource", func() error {
			_, err := st.MoveLinkSource(ctx, "linear-declared", "linear", "yardmaster")
			return err
		}, operatorOnly("move links from one source to another")},
		{"MoveSourceRecords", func() error {
			_, err := st.MoveSourceRecords(ctx, "linear-declared", "linear", "yardmaster")
			return err
		}, operatorOnly("move a source's records")},
	} {
		if err := c.move(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s from the yardmaster's pane, with no delegated record: %v; want %q", c.name, err, c.want)
		}
	}
	if links, err := own.Links(ctx, bead.ID); err != nil || len(links) != 2 || links[0].Source == links[1].Source {
		t.Errorf("links after the refused moves = %+v, %v; want the folded one and the one recorded again, each in its source", links, err)
	}
	if got := identities(); len(got) != 2 || got["linear"].ID != "u-one" || got["linear-declared"].ID != "u-one" {
		t.Errorf("identities after the refused moves = %+v; want u-one under both names", got)
	}

	// The operator asks again, on a mail of its own (sent to the store itself,
	// since a call through the socket is the pane's). Every object of the plan
	// is unchanged, and the store opens the fold for a source its record
	// creates or changes alone, so the run folds none and ends done, where a
	// fold it attempted would end it failed at the links. What stands under
	// linear-declared stays for the operator's apply.
	if err := own.Mail(ctx, "yardmaster", "apply linear again for me", "jo"); err != nil {
		t.Fatal(err)
	}
	again, err := own.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := as(t, st, "yardmaster", "connector", "apply", "linear", "--for", "jo", "--mail", strconv.FormatUint(again, 10)); err != nil {
		t.Fatalf("second connector apply from the yardmaster's pane: %v\n%s", err, out)
	}
	if rec, err := own.Delegation(ctx, started+2, "jo"); err != nil || rec.State != "done" || rec.Mail != again {
		t.Fatalf("record %d = %+v, %v; want it done, on mail %d", started+2, rec, err, again)
	}
	if links, err := own.Links(ctx, bead.ID); err != nil || len(links) != 2 || links[0].Source == links[1].Source {
		t.Errorf("links after the second run = %+v, %v; want each left in its source", links, err)
	}
	if got := identities(); len(got) != 2 || got["linear"].ID != "u-one" || got["linear-declared"].ID != "u-one" {
		t.Errorf("identities after the second run = %+v; want u-one under both names", got)
	}

	// The operator's own apply of the same connector folds them: its source
	// is unchanged too, and an ordinary apply folds every source it declares.
	plan, err := embeddedSourcePlan(ctx, "linear", home, own)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pack.Apply(ctx, own, plan, pack.ApplyOptions{Actor: "jo"})
	if err != nil {
		t.Fatalf("the operator's apply of linear: %v", err)
	}
	want := []pack.Fold{{From: "linear-declared", To: "linear", Links: 1, SourceMove: store.SourceMove{Identities: 1}}}
	if !reflect.DeepEqual(res.Folds, want) {
		t.Errorf("folds of the operator's apply = %+v; want %+v", res.Folds, want)
	}
	if links, err := own.Links(ctx, bead.ID); err != nil || len(links) != 2 || links[0].Source != "linear" || links[1].Source != "linear" {
		t.Errorf("links after the operator's apply = %+v, %v; want both in linear", links, err)
	}
	if got := identities(); len(got) != 1 || got["linear"].ID != "u-one" {
		t.Errorf("identities after the operator's apply = %+v; want u-one under linear alone", got)
	}
}

// objectsShown reads the delegated pack record id in both forms of yardr
// delegation show and holds what each says of its objects to the other and
// to the body the record keeps in its blob: the text prints each object with
// its diff and before-state, and the JSON carries the same objects whole
// under plan, beside their names under objects.
func objectsShown(t *testing.T, st store.API, id uint64) {
	t.Helper()
	n := strconv.FormatUint(id, 10)
	text := mustAs(t, st, "jo", "delegation", "show", n)
	var rec struct {
		Objects []string                    `json:"objects"`
		Plan    []store.DelegatedPackObject `json:"plan"`
	}
	if err := json.Unmarshal([]byte(mustAs(t, st, "jo", "delegation", "show", n, "--json")), &rec); err != nil {
		t.Fatal(err)
	}
	body, err := st.DelegationBlob(context.Background(), id, "jo")
	if err != nil || len(body.Objects) == 0 {
		t.Fatalf("record %d's body = %+v, %v; want its objects", id, body, err)
	}
	if !reflect.DeepEqual(rec.Plan, body.Objects) {
		// Each field is cut short: a before-state runs to the blob cap.
		t.Errorf("record %d: show --json plan = %+.60v, want the body's objects %+.60v", id, rec.Plan, body.Objects)
	}
	var names []string
	for _, o := range body.Objects {
		names = append(names, o.Kind+" "+o.Name)
	}
	if !reflect.DeepEqual(rec.Objects, names) {
		t.Errorf("record %d: show --json objects = %v, want the body's names %v", id, rec.Objects, names)
	}
	var printed strings.Builder
	for _, o := range rec.Plan {
		fmt.Fprintf(&printed, "  %s %s: %s\n", o.Kind, o.Name, o.Action)
		if o.Diff != "" {
			fmt.Fprintf(&printed, "    diff: %s\n", o.Diff)
		}
		if o.Had {
			fmt.Fprintf(&printed, "    before: %s\n", o.Before)
		}
	}
	if !strings.Contains(text, printed.String()) {
		t.Errorf("record %d: show prints the objects as\n%s\nwant the JSON's plan\n%s", id, text, printed.String())
	}
}

// serveRepositoryPacks serves the packs yardr embeds under names as packs of
// a stand-in packs repository, at <origin><name>/, and answers the origin.
func serveRepositoryPacks(t *testing.T, names ...string) string {
	t.Helper()
	mux := http.NewServeMux()
	for _, name := range names {
		dir := t.TempDir()
		sub, err := fs.Sub(packs.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(dir, sub); err != nil {
			t.Fatal(err)
		}
		prefix := "/yardr-packs/main/" + name + "/"
		mux.Handle(prefix, http.StripPrefix(prefix, http.FileServer(http.Dir(dir))))
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/yardr-packs/main/"
}
