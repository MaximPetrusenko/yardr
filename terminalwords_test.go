package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// No person of a yard needs a terminal on its machine (the design named by
// terminalWordsAdvice): a message says which card takes a step, that the
// yardmaster does it, or whose it is. This test holds the messages to it: it
// counts, in each non-test Go file under internal/, the string literals that
// say "in a terminal", and fails a file with more of them than its row of
// terminalWords allows. A file with fewer fails too, so that the table only
// gets shorter. It reads literals and not comments, and one literal at a
// time: words split over two literals pass it. It reads files and starts no
// process.
func TestMessagesNameNoTerminal(t *testing.T) {
	t.Parallel()
	// The test runs in the repository root, the root package's directory.
	counts, read, err := terminalLiterals("internal")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range terminalWordsProblems(counts, terminalWords) {
		t.Error(problem)
	}
	// Not for want of looking: internal/ has hundreds of files.
	if read < 200 {
		t.Fatalf("%d Go files read under internal/", read)
	}
}

// terminalWordsAdvice is what a message that sends a person to a terminal
// does instead.
const terminalWordsAdvice = "name the card that takes it (docs/design/2026-12-20-yardr-06wz-no-shell.md, 3.2)"

// terminalRow allows a file its string literals that say "in a terminal".
type terminalRow struct {
	file   string
	count  int
	reason string
}

// terminalLiterals counts, for each non-test Go file under root, the string
// literals that say "in a terminal" in any letter case, and says how many
// files it read. Files are named by their path with slashes.
func terminalLiterals(root string) (counts map[string]int, read int, err error) {
	counts = map[string]int{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		read++
		if n := terminalWordsIn(file); n > 0 {
			counts[filepath.ToSlash(path)] = n
		}
		return nil
	})
	return counts, read, err
}

// terminalWordsIn counts the string literals of a parsed file that say "in a
// terminal". A line break inside a raw literal is read as the space it wraps.
func terminalWordsIn(file *ast.File) (n int) {
	ast.Inspect(file, func(node ast.Node) bool {
		lit, ok := node.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		text, err := strconv.Unquote(lit.Value)
		if err != nil {
			text = lit.Value
		}
		if strings.Contains(strings.ToLower(strings.Join(strings.Fields(text), " ")), "in a terminal") {
			n++
		}
		return true
	})
	return n
}

// terminalWordsProblems says what is wrong between the counts of the files
// and the rows that allow them, one sentence for each fault, in the order of
// the rows and then of the files' names. It is a function of its arguments so
// that the refusals can be tried against made-up files.
func terminalWordsProblems(counts map[string]int, rows []terminalRow) (problems []string) {
	allowed := map[string]bool{}
	for _, row := range rows {
		n := counts[row.file]
		switch {
		case allowed[row.file]:
			problems = append(problems, row.file+" has two rows in terminalWords: keep one")
		case row.reason == "":
			problems = append(problems, row.file+" has a row in terminalWords with no reason")
		case n > row.count:
			problems = append(problems, fmt.Sprintf("%s says \"in a terminal\" in %d string literals, and its row in terminalWords allows %d: %s", row.file, n, row.count, terminalWordsAdvice))
		case n == 0:
			problems = append(problems, row.file+" says \"in a terminal\" in no string literal now: delete its row in terminalWords")
		case n < row.count:
			problems = append(problems, fmt.Sprintf("%s says \"in a terminal\" in %d string literals now: lower its row in terminalWords from %d to %d", row.file, n, row.count, n))
		}
		allowed[row.file] = true
	}
	for _, file := range slices.Sorted(maps.Keys(counts)) {
		if !allowed[file] {
			problems = append(problems, fmt.Sprintf("%s says \"in a terminal\" in %d string literals: %s", file, counts[file], terminalWordsAdvice))
		}
	}
	return problems
}

// terminalWords are the files whose messages still say it, in the order of
// their names, each with how many of its literals do and why. A row whose
// reason is a bead goes when that bead lands.
var terminalWords = []terminalRow{
	{"internal/chat/answer.go", 3, "yardr-cje4 rewords it"},
	{"internal/chat/secret.go", 2, "yardr-cje4 rewords it"},
	{"internal/cli/bead_answer.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/bead_answer_follows.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/bead_ask.go", 2, "yardr-cje4 rewords it"},
	{"internal/cli/bead_ask_run.go", 9, "yardr-cje4 rewords it"},
	{"internal/cli/bead_ask_runlist.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/connector_login.go", 3, "yardr-cje4 rewords it"},
	{"internal/cli/crew.go", 2, "yardr-cje4 rewords it"},
	{"internal/cli/crewset.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/doctor.go", 3, "doctor checks a yard that may not run, and is read in a terminal"},
	{"internal/cli/harnesslogin.go", 7, "yardr-cje4 rewords it"},
	{"internal/cli/hooks.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/init.go", 7, "it runs before there is a yard to send a card"},
	{"internal/cli/longrunning.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/mcp.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/needs.go", 2, "yardr-cje4 rewords it"},
	{"internal/cli/ops.go", 2, "yardr-cje4 rewords it"},
	{"internal/cli/pack.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/pack_delegated.go", 3, "yardr-cje4 rewords it"},
	{"internal/cli/packcheck.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/packfamily.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/pair.go", 1, "yardr-cje4 rewords it"},
	{"internal/cli/peers.go", 3, "yardr-cje4 rewords it"},
	{"internal/cli/service.go", 1, "it runs before there is a yard to send a card"},
	{"internal/cli/start.go", 3, "it runs before there is a yard to send a card"},
	{"internal/cli/updown.go", 2, "it starts the yard's own processes, before there is a yard to send a card"},
	{"internal/cli/web.go", 2, "yardr-cje4 rewords it"},
	{"internal/cli/weighed.go", 1, "yardr-cje4 rewords it"},
	{"internal/mcp/mcp.go", 1, "yardr-cje4 rewords it"},
	{"internal/mcp/tools.go", 1, "yardr-cje4 rewords it"},
	{"internal/pack/apply_delegated.go", 1, "yardr-cje4 rewords it"},
	{"internal/pack/preset.go", 5, "yardr-cje4 rewords it"},
	{"internal/server/appliedpack.go", 11, "yardr-cje4 rewords it"},
	{"internal/server/carry.go", 2, "yardr-cje4 rewords it"},
	{"internal/server/carrysetup.go", 5, "yardr-cje4 rewords it"},
	{"internal/server/carrysetup_signin.go", 2, "yardr-cje4 rewords it"},
	{"internal/server/packreader.go", 2, "yardr-cje4 rewords it"},
	{"internal/store/askdefault.go", 1, "yardr-cje4 rewords it"},
	{"internal/store/delegation.go", 7, "yardr-cje4 rewords it"},
	{"internal/store/delegation_pack.go", 5, "yardr-cje4 rewords it"},
	{"internal/store/delegation_pack_target.go", 30, "yardr-cje4 rewords it"},
	{"internal/store/mailreply.go", 1, "yardr-cje4 rewords it"},
	{"internal/store/packmappings.go", 2, "yardr-cje4 rewords it"},
	{"internal/store/pairing_card.go", 1, "yardr-cje4 rewords it"},
	{"internal/store/runask_devicepair.go", 1, "an approval that came through a peer is given again at this yard, and the sentence names footplate beside the terminal"},
	{"internal/store/runask_packinstall.go", 1, "the program is at an absolute path: whether a card takes one is yardr-7xx2's question"},
	{"internal/store/runask_source.go", 1, "the program is at an absolute path: whether a card takes one is yardr-7xx2's question"},
	{"internal/store/secretask.go", 1, "yardr-cje4 rewords it"},
	{"internal/store/secretgive.go", 1, "yardr-cje4 rewords it"},
	{"internal/store/stagewrite.go", 1, "yardr-cje4 rewords it"},
	{"internal/store/via.go", 1, "yardr-cje4 rewords it"},
}

// The test above can say no: a literal more than a row allows, in any letter
// case and over a line break, one in a file with no row, one fewer, and a row
// that is not needed, doubled or without a reason each fail in their words.
func TestTerminalWordsProblems(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "a.go", "package a\n// in a terminal\nvar a, b, c, d = \"type it In A Terminal\", `in a\nterminal`, \"at a terminal\", 'x'\n", parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if n := terminalWordsIn(file); n != 2 {
		t.Errorf("%d literals say it, want 2", n)
	}
	row := func(count int, reason string) terminalRow { return terminalRow{"a.go", count, reason} }
	for _, c := range []struct {
		name string
		n    int
		rows []terminalRow
		want string
	}{
		{"as the row allows", 2, []terminalRow{row(2, "why")}, ""},
		{"more than the row", 3, []terminalRow{row(2, "why")}, "allows 2: " + terminalWordsAdvice},
		{"no row", 1, nil, "in 1 string literals: " + terminalWordsAdvice},
		{"fewer than the row", 1, []terminalRow{row(2, "why")}, "lower its row in terminalWords from 2 to 1"},
		{"none left", 0, []terminalRow{row(2, "why")}, "delete its row in terminalWords"},
		{"no reason", 2, []terminalRow{row(2, "")}, "with no reason"},
		{"two rows", 2, []terminalRow{row(2, "why"), row(2, "why")}, "two rows in terminalWords"},
	} {
		counts := map[string]int{}
		if c.n > 0 {
			counts["a.go"] = c.n
		}
		got := strings.Join(terminalWordsProblems(counts, c.rows), "\n")
		if got != "" != (c.want != "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
