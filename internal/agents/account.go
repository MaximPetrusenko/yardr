package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// claudeFolderEnv names Claude Code's own directory in the environment: the
// folder a login lands in when it is set, the user's home otherwise (where
// the login file sits in the home itself, not in .claude).
const claudeFolderEnv = "CLAUDE_CONFIG_DIR"

// LoginFolderAccount is the account a login folder names, where the harness
// writes one: Claude Code's .claude.json holds the signed-in account's
// address (oauthAccount.emailAddress). Codex's folder names none yardr
// reads. "" when the env names no folder or the folder names no account.
func LoginFolderAccount(env []string) string {
	var dir string
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok && k == claudeFolderEnv {
			dir = v
		}
	}
	if dir == "" {
		return ""
	}
	return claudeAccountIn(dir)
}

// DefaultClaudeAccount is the account the machine's own Claude login names:
// the folder the environment names, else the user's home. "" where there
// is none or nothing of it can be read.
func DefaultClaudeAccount() string {
	if dir := os.Getenv(claudeFolderEnv); dir != "" {
		return claudeAccountIn(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	// Without the override the file sits in the home itself, not in .claude.
	return claudeAccountFile(filepath.Join(home, ".claude.json"))
}

// claudeAccountIn is the account the Claude login folder dir names, "" where
// it names none.
func claudeAccountIn(dir string) string {
	p, err := store.ExpandPath(filepath.Join(dir, ".claude.json"))
	if err != nil {
		return ""
	}
	return claudeAccountFile(p)
}

// claudeAccountFile is the address the login file at p names, "" where it
// names none: missing, unreadable, no JSON, or signed out.
func claudeAccountFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var v struct {
		OAuthAccount struct {
			Email string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(b, &v) != nil {
		return ""
	}
	return v.OAuthAccount.Email
}
