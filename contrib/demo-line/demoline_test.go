// Package demoline tests the files of contrib/demo-line (see README.md): the
// toy project a demo works in, and the beads that are put through it.
package demoline

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/testload"
)

// The project's test command is what a yard runs on every change to it, so
// the project must pass it as it is made, in a copy with none of this
// repository around it, which is how a demo gets it. Where Go cannot be
// found, as in an isolated yard whose PATH is only its own bin and the
// system's directories, the command must say that it could not run, with the
// status that says so (2), and not fail as a test does (1): the landing holds
// work for the first and sends it back to be fixed for the second.
func TestSeedTestCommand(t *testing.T) {
	t.Parallel()
	// A yard runs it as ./test, so the mode that git keeps must be
	// executable.
	info, err := os.Stat(filepath.Join("seed", "test"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("seed/test has mode %v: a yard cannot run it as ./test", info.Mode())
	}

	dir := t.TempDir()
	// seed/. and not seed: filepath.Join would clean the dot away, and cp
	// would then copy the directory itself into dir.
	if out, err := exec.Command("cp", "-R", "seed/.", dir).CombinedOutput(); err != nil {
		t.Fatalf("copying seed/: %v\n%s", err, out)
	}
	// The fuse is against a hang: the project is a few small files to compile.
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(time.Minute))
	defer cancel()
	cmd := exec.CommandContext(ctx, "./test")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("./test in a copy of seed/: %v\n%s", err, out)
	}

	// The landing runs the base's copy of the command, which it writes to a
	// temporary directory and runs with sh in the worktree. The project is
	// then the directory it is run in, whatever else the directory of the
	// copy holds (the shared temporary directory of a machine holds anything,
	// as a Go file that gofmt cannot read).
	other := t.TempDir()
	write(t, filepath.Join(other, "junk.go"), "")
	copied, err := os.ReadFile(filepath.Join("seed", "test"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(other, "copy"), string(copied))
	cmd = exec.CommandContext(ctx, "sh", filepath.Join(other, "copy"))
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("a copy of ./test run in the project from another directory: %v\n%s", err, out)
	}
	// Run by its own path from another directory, the project is where the
	// file is.
	cmd = exec.CommandContext(ctx, filepath.Join(dir, "test"))
	cmd.Dir = other
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("./test run by its own path from another directory: %v\n%s", err, out)
	}

	// An empty directory for a PATH finds neither go nor gofmt, nor anything
	// else the script would run once it had looked for them.
	cmd = exec.CommandContext(ctx, "./test")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(out), "go is not on PATH") {
		t.Errorf("./test with no Go on PATH: %v\n%s\nwant exit status 2 and a line saying that go is not on PATH", err, out)
	}
}

// A bead file is what `yardr bead create - -b -` reads from standard input:
// the first line is the title, and the lines after it are the body.
func TestBeadFilesHaveATitleAndABody(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join("beads", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The demo is four beads, and they are made in the order of their names,
	// so each name starts with its place.
	if len(files) != 4 {
		t.Fatalf("beads/ holds %d files, want 4: %v", len(files), files)
	}
	for i, file := range files {
		if want := strconv.Itoa(i+1) + "-"; !strings.HasPrefix(filepath.Base(file), want) {
			t.Errorf("%s: the name does not start with %q", file, want)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		title, rest, _ := strings.Cut(text, "\n")
		body, hasBody := strings.CutPrefix(rest, "\n")
		switch {
		case strings.TrimSpace(title) == "" || title != strings.TrimSpace(title):
			t.Errorf("%s: the first line is %q, want a title with no space around it", file, title)
		case strings.HasPrefix(title, "#"):
			t.Errorf("%s: the title %q is a Markdown heading, and would be shown with its #", file, title)
		case !hasBody || strings.TrimSpace(body) == "":
			t.Errorf("%s: want a blank line after the title and then a body", file)
		case !strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\n\n"):
			t.Errorf("%s: want the file to end in one newline", file)
		}
	}
}

// What is written on a demo bead is public on signalbox or may become so, and
// so are the line's roles and stage files, which a viewer reads of the work,
// the acts of a replayed run, whose notes a viewer reads as a builder's and a
// reviewer's, and the project is what a viewer reads the work of. None of them
// names the yard that runs the demo: its people, its depots, its beads or its
// memories.
// The words are the likeliest slips, the yard's own name among them, and not
// every name there is, so a reviewer still reads the files. The beads and the
// project do not name the tool either, since a bead says what to change and
// not how the yard works; the roles and stage files name it, for they tell an
// agent and a person which command to run, so the tool's name is no slip
// there, and a bead id of the yard is.
func TestNothingOfTheYardIsNamed(t *testing.T) {
	t.Parallel()
	yard := `yardmaster|signalbox|footplate|herdr|mckean|\bmem-[0-9a-z]{4}\b`
	for _, set := range []struct {
		paths []string
		names *regexp.Regexp
		// Not for want of looking: git lists at least these many files.
		least int
	}{
		// The four beads and the project.
		{[]string{"beads", "seed"}, regexp.MustCompile(`(?i)yardr|` + yard), 5},
		// The pack's file, its three roles and its five stage files.
		{[]string{"pack.yaml", "roles", "flows"}, regexp.MustCompile(`(?i)\byardr-[0-9a-z]{4}\b|` + yard), 9},
		// The acts, whose notes are written on the beads: the patches are the
		// project's, and the scripts say which command to run, as the roles
		// do. No model is named, since what a replay plays is no model's.
		{[]string{"acts"}, regexp.MustCompile(`(?i)\byardr-[0-9a-z]{4}\b|\b(claude|haiku|sonnet|opus|fable)\b|` + yard), 17},
	} {
		var read int
		// What git lists and not what is on disk: a binary built in the
		// project's directory (its .gitignore leaves it out) holds the path
		// it was built in.
		args := append([]string{"ls-files", "-z", "--cached", "--others", "--exclude-standard", "--"}, set.paths...)
		listed, err := exec.Command("git", args...).Output()
		if err != nil {
			t.Fatalf("git ls-files: %v", err)
		}
		for path := range strings.SplitSeq(strings.TrimSuffix(string(listed), "\x00"), "\x00") {
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			read++
			for n, line := range strings.Split(string(body), "\n") {
				if name := set.names.FindString(line); name != "" {
					t.Errorf("%s:%d names %q, which belongs to the yard that runs the demo", path, n+1, name)
				}
			}
		}
		if read < set.least {
			t.Fatalf("%d files read of %v, want at least %d", read, set.paths, set.least)
		}
	}
}
