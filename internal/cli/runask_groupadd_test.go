package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// yardPromptFile is the file the approval of a prompt writes the text of
// name's prompt to: the yard's roles directory, by the name and the SHA-256
// of the text. It is built here from the home as its symlinks resolve it, so
// a test does not take the path from the code it holds.
func yardPromptFile(t *testing.T, home, name, text string) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	return filepath.Join(home, "roles", name+"."+hex.EncodeToString(sum[:])+".md")
}

// bead ask --run "group add ..." carries the text of the file its --set
// prompt= names beside the ask: prime shows the weighty card whole, the
// approval is refused while the file holds other text, and the weighed
// approval adds the group with the file the yard writes from that text.
func TestBeadAskRunGroupAdd(t *testing.T) {
	t.Parallel()
	key := airyKey(t)
	y, b := runYardCLI(t, "groupadd", key)
	ctx := context.Background()
	// The store's home, as its blobs say: the prompt stands under it.
	home := filepath.Dir(filepath.Dir(y.own.BlobPath("x")))
	if err := os.MkdirAll(filepath.Join(home, "roles"), 0o700); err != nil {
		t.Fatal(err)
	}
	const prompt = "You are a reviewer.\n\nRead the diff and say what is wrong with it.\nBring decisions to the operator.\n"
	file := filepath.Join(home, "roles", "reviewer.md")
	if err := os.WriteFile(file, []byte(prompt), 0o600); err != nil {
		t.Fatal(err)
	}
	yardFile := yardPromptFile(t, home, "reviewers", prompt)
	command := "group add reviewers --runner herdr --limit 2 --set kind=claude --set args=--auto --set prompt=" + file
	out, err := y.as(t, "yardmaster", "ask", b.ID, "Add the reviewers?", "--context", "the yard needs reviewers", "--run", command)
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + b.ID + " for jo: to approve, yardr group add reviewers --runner herdr --limit 2 --set kind=claude --set args=--auto --set prompt=" + file + "\n"; out != want {
		t.Fatalf("bead ask --run group add printed %q, want %q", out, want)
	}
	shown, err := run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"WEIGHTY · code:",
		"adds the group reviewers on the herdr runner, with limit 2.",
		`It starts them with "--auto".`,
		"On approval the yard writes the text below to the file " + yardFile + ", read-only.",
		"Read the diff and say what is wrong with it.",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("prime lacks %q:\n%s", want, shown)
		}
	}
	// A file that holds other text by the approval is refused, and nothing
	// is made.
	if err := os.WriteFile(file, []byte("changed after the ask\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, "1", "--approve"); err == nil || !strings.Contains(err.Error(), "holds other text than the ask carries") {
		t.Fatalf("approval over a changed prompt = %v, want it refused", err)
	}
	if _, err := y.st.GetGroup(ctx, "reviewers"); err == nil {
		t.Fatal("a refused approval made the group")
	}
	if err := os.WriteFile(file, []byte(prompt), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "jo", "answer", b.ID, "1", "--approve")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "group reviewers (herdr · claude · limit 2)") {
		t.Fatalf("the approval printed:\n%s", out)
	}
	g, err := y.st.GetGroup(ctx, "reviewers")
	if err != nil {
		t.Fatal(err)
	}
	if g.Runner != "herdr" || g.Limit != 2 || g.Config["kind"] != "claude" || g.Config["args"] != "--auto" || g.Config["prompt"] != yardFile {
		t.Fatalf("the group holds %+v", g)
	}
	// The yard wrote the prompt itself: a write to the file the ask named
	// reaches no session.
	if err := os.WriteFile(file, []byte("changed after the approval\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(yardFile); err != nil || string(got) != prompt {
		t.Fatalf("the yard's prompt file holds %q, %v", got, err)
	}
	if info, err := os.Stat(yardFile); err != nil || info.Mode().Perm() != 0o400 {
		t.Fatalf("the yard's prompt file is %v, %v, want mode 0400", info, err)
	}

	// A file that cannot be read, or is no text, is refused before anything
	// is stored, and --run-role is a crew add's.
	invalid := filepath.Join(home, "roles", "invalid.md")
	if err := os.WriteFile(invalid, []byte{0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ command, want string }{
		{"group add cooks --runner herdr --set kind=claude --set prompt=" + filepath.Join(home, "roles", "gone.md"), "no such file"},
		{"group add cooks --runner herdr --set kind=claude --set prompt=" + invalid, "not valid UTF-8"},
		{"group add cooks --runner herdr --set kind=claude --set prompt=" + filepath.Join(home, "roles"), "not a regular file"},
		{"group add cooks --runner herdr --set kind=claude --set prompt=notes/x.md", "carries no prompt text"},
	} {
		if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add the cooks?", "--context", "the yard needs cooks", "--run", c.command); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s = %v, want it refused saying %q", c.command, err, c.want)
		}
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add the cooks?", "--context", "the yard needs cooks",
		"--run", "group add cooks --runner herdr --set kind=claude --set prompt="+file, "--run-role", file); err == nil || !strings.Contains(err.Error(), "--run-role is the role file the run ask crew add") {
		t.Errorf("group add with --run-role = %v, want it refused", err)
	}
	// An exec group carries no file: the command rides argv whole.
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add the poster?", "--context", "the yard needs a poster",
		"--run", "group add poster --runner exec --set cmd=/srv/bin/post"); err != nil {
		t.Errorf("group add of an exec group = %v", err)
	}
	// A role prompt carries no file text: prime names the role lookup, and
	// approving saves the role path without writing a prompt file.
	rolesDir := filepath.Join(home, "roles")
	beforeRoles, err := os.ReadDir(rolesDir)
	if err != nil {
		t.Fatal(err)
	}
	out, err = y.as(t, "yardmaster", "ask", b.ID, "Add the role builders?", "--context", "the yard needs role builders",
		"--run", "group add role-builders --runner herdr --set kind=claude --set prompt=roles/builder.md")
	if err != nil {
		t.Fatalf("group add with a role prompt = %v", err)
	}
	var roleSeq int
	if _, err := fmt.Sscanf(out, "ask %d", &roleSeq); err != nil {
		t.Fatalf("role prompt ask printed %q: %v", out, err)
	}
	shown, err = run(t, y.a.primeCmd(), "--bead", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Its prompt is the role builder.md: each bead's depot's .yardr/roles/builder.md, else the yard's roles/builder.md, as other groups that name it run."; !strings.Contains(shown, want) {
		t.Errorf("prime lacks %q:\n%s", want, shown)
	}
	if _, err := y.as(t, "jo", "answer", b.ID, fmt.Sprint(roleSeq), "--approve"); err != nil {
		t.Fatal(err)
	}
	if rg, err := y.st.GetGroup(ctx, "role-builders"); err != nil || rg.Config["prompt"] != "roles/builder.md" {
		t.Fatalf("role-builders holds %+v, %v", rg, err)
	}
	if afterRoles, err := os.ReadDir(rolesDir); err != nil || len(afterRoles) != len(beforeRoles) {
		t.Errorf("approving a role prompt changed %s entries (%d -> %d, %v)", rolesDir, len(beforeRoles), len(afterRoles), err)
	}
	// A prompt file past the card bound is refused with its real size, naming
	// the role form and the terminal command; one of exactly the bound is still
	// carried.
	bigPrompt := filepath.Join(home, "roles", "big.md")
	if err := os.WriteFile(bigPrompt, []byte(strings.Repeat("x", 16405)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add big?", "--context", "why",
		"--run", "group add big --runner herdr --set kind=claude --set prompt="+bigPrompt); err == nil ||
		!strings.Contains(err.Error(), "is 16405 bytes, past the 8192") ||
		!strings.Contains(err.Error(), "name a role as --set prompt=roles/<name>.md, or carry a shorter one, in plain text, that names a file for the rest") {
		t.Errorf("group add with 16405-byte prompt = %v, want real size, role form and terminal hint", err)
	}
	exactPrompt := filepath.Join(home, "roles", "exact.md")
	if err := os.WriteFile(exactPrompt, []byte(strings.Repeat("x", store.MaxRunCrewRole)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Add exact?", "--context", "why",
		"--run", "group add exact --runner herdr --set kind=claude --set prompt="+exactPrompt); err != nil {
		t.Errorf("group add with %d-byte prompt = %v, want it carried", store.MaxRunCrewRole, err)
	}
}
