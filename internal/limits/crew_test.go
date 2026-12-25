package limits

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// What a crew member's sessions run on, as the operator is shown it: the
// provider a source's table names, and for each session how its login reaches it
// and the account that login names. A login is told apart by the files the
// session's start reads, in the order it reads them; no key is in the answer, no
// command runs, and what cannot be read is not known rather than guessed.
func TestCrewReader(t *testing.T) {
	const key = "not-a-key-but-stands-for-one"
	home, dir, user := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	write := func(path, text string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(filepath.Join(user, ".claude.json"), `{"oauthAccount":{"emailAddress":"jo@example.com"}}`)
	write(filepath.Join(dir, "hal", ".claude.json"), `{"oauthAccount":{"emailAddress":"hal@example.com"}}`)
	folder := write(filepath.Join(dir, "folder.env"), "CLAUDE_CONFIG_DIR="+filepath.Join(dir, "hal")+"\n")
	token := write(filepath.Join(dir, "token.env"), "ANTHROPIC_API_KEY="+key+"\n")
	plain := write(filepath.Join(dir, "plain.env"), "TZ=UTC\n")
	elsewhere := write(filepath.Join(dir, "elsewhere.env"), "HOME="+dir+"\n")
	noKey := write(filepath.Join(dir, "nokey.env"), "ANTHROPIC_API_KEY=\n")
	ran := filepath.Join(dir, "ran")

	sources := []store.Source{{Name: "quokka", Text: "name: quokka\nlimits:\n  command: [quokka, \"{provider}\"]\n  kinds: { claude: anthropic, codex: openai }\n"}}
	read := func(cfg map[string]any) (string, []store.CrewLogin) {
		t.Helper()
		provider, logins := CrewReader(home)(store.CrewMember{Name: "porter", Runner: "herdr", Config: cfg}, sources, "jo")
		raw, err := json.Marshal(logins)
		if err != nil || strings.Contains(string(raw), key) {
			t.Errorf("the answer for %v holds a key: %s, %v", cfg, raw, err)
		}
		return provider, logins
	}
	line := func(what string, cfg map[string]any, way, account string) {
		t.Helper()
		if _, got := read(cfg); !reflect.DeepEqual(got, []store.CrewLogin{{Way: way, Account: account}}) {
			t.Errorf("%s: %+v, want way %q and account %q", what, got, way, account)
		}
	}
	line("the machine's own login", map[string]any{"kind": "claude"}, store.LoginByProgram, "jo@example.com")
	line("an env file with no login in it", map[string]any{"kind": "claude", "env_file": plain}, store.LoginByProgram, "jo@example.com")
	line("another home", map[string]any{"kind": "claude", "env_file": elsewhere}, store.LoginByProgram, "")
	line("a login folder", map[string]any{"kind": "claude", "env_file": folder}, store.LoginByEnvFile, "hal@example.com")
	line("a key in the env file", map[string]any{"kind": "claude", "env_file": token}, store.LoginByEnvFile, "")
	line("an env file that is not there", map[string]any{"kind": "claude", "env_file": filepath.Join(dir, "none.env")}, "", "")
	line("a command", map[string]any{"kind": "claude", "env_file": folder, "env_command": "touch " + ran}, store.LoginByEnvCommand, "")
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Errorf("the env_command ran: %v", err)
	}
	line("a kind whose login names no address", map[string]any{"kind": "codex"}, store.LoginByProgram, "")

	// The yard's key file of the operator signs the line session in, unless the
	// session's own file holds the key empty.
	keys, err := store.HarnessKeyFile(home, "claude", "jo")
	if err != nil {
		t.Fatal(err)
	}
	write(keys, "ANTHROPIC_API_KEY="+key+"\n")
	line("the yard's key file", map[string]any{"kind": "claude"}, store.LoginByKey, "")
	line("the key taken out", map[string]any{"kind": "claude", "env_file": noKey}, store.LoginByProgram, "jo@example.com")
	blocked := t.TempDir()
	if err := os.MkdirAll(filepath.Join(blocked, store.HarnessDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, store.HarnessDir, "claude"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, logins := CrewReader(blocked)(store.CrewMember{Config: map[string]any{"kind": "claude"}}, sources, "jo"); !reflect.DeepEqual(logins, []store.CrewLogin{{}}) {
		t.Errorf("a key file path the session cannot read: %+v, want an unknown login", logins)
	}

	// A conversation session is on its user's own login, and the operator's key
	// is none of theirs.
	provider, logins := read(map[string]any{"kind": "claude", "env_for_hal": folder, "env_for_ada": plain})
	want := []store.CrewLogin{{Way: store.LoginByKey}, {User: "ada", Way: store.LoginByProgram, Account: "jo@example.com"},
		{User: "hal", Way: store.LoginByEnvFile, Account: "hal@example.com"}}
	if provider != "anthropic" || !reflect.DeepEqual(logins, want) {
		t.Errorf("two sessions: %q, %+v, want anthropic and %+v", provider, logins, want)
	}
	for _, c := range []struct {
		cfg  map[string]any
		want string
	}{
		{map[string]any{"kind": "codex"}, "openai"},
		{map[string]any{"kind": "codex", "provider": "house"}, "house"},
		{map[string]any{"kind": "pi"}, ""},
	} {
		if got, _ := read(c.cfg); got != c.want {
			t.Errorf("the provider of %v is %q, want %q", c.cfg, got, c.want)
		}
	}
}
