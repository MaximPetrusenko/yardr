package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// LoginFolderAccount reads the account a folder's login names: Claude's
// folder writes its address, and anything else — no folder, no login, no
// file — reads as none.
func TestLoginFolderAccount(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.Dir(p)
	}
	in := write("in/.claude.json", `{"oauthAccount":{"emailAddress":"hal@example.com"}}`)
	write("out/.claude.json", `{"oauthAccount":{"emailAddress":""}}`)
	write("signedout/.claude.json", `{"numStartups":3}`)
	write("broken/.claude.json", `{"oauthAccount":`)
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"the folder's account", []string{"CLAUDE_CONFIG_DIR=" + in}, "hal@example.com"},
		{"the last folder wins, as the harness reads it", []string{"CLAUDE_CONFIG_DIR=" + in, "CLAUDE_CONFIG_DIR=" + dir + "/missing"}, ""},
		{"no folder in the env", []string{"CODEX_HOME=" + in}, ""},
		{"no env at all", nil, ""},
		{"an empty address is none", []string{"CLAUDE_CONFIG_DIR=" + dir + "/out"}, ""},
		{"signed out is none", []string{"CLAUDE_CONFIG_DIR=" + dir + "/signedout"}, ""},
		{"a broken file is none", []string{"CLAUDE_CONFIG_DIR=" + dir + "/broken"}, ""},
		{"a missing folder is none", []string{"CLAUDE_CONFIG_DIR=" + dir + "/missing"}, ""},
	} {
		if got := LoginFolderAccount(tc.env); got != tc.want {
			t.Errorf("%s: account %q, want %q", tc.name, got, tc.want)
		}
	}
}

// DefaultClaudeAccount is the machine's own login: the folder the
// environment names, else the file in the user's home.
func TestDefaultClaudeAccount(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got := DefaultClaudeAccount(); got != "" {
		t.Fatalf("no login anywhere: account %q, want none", got)
	}
	if err := os.WriteFile(filepath.Join(user, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"me@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := DefaultClaudeAccount(); got != "me@example.com" {
		t.Errorf("the home's login: account %q, want me@example.com", got)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, ".claude.json"),
		[]byte(`{"oauthAccount":{"emailAddress":"other@example.com"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	if got := DefaultClaudeAccount(); got != "other@example.com" {
		t.Errorf("the environment's folder: account %q, want other@example.com", got)
	}
}
