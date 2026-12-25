package limits

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// heldSources are the yard's sources as a write of the store read them, for
// Answerers to read without asking the store, which that write holds.
type heldSources []store.Source

func (h heldSources) Sources(context.Context) ([]store.Source, error) { return h, nil }

// CrewReader is the store's reading of what a crew member's sessions run on
// (store.SetCrewReader), for the yard whose home is home. It says how each
// session's login reaches it as the runner makes the session's environment
// (herdr's crewSessionEnv), from the files alone: it reads no store, starts no
// command and asks no provider. No value it reads is in what it answers but the
// address an account goes by.
func CrewReader(home string) store.CrewReader {
	return func(m store.CrewMember, sources []store.Source, operator string) (string, []store.CrewLogin) {
		kind := agents.Kind(m.Config)
		setting, _ := m.Config["provider"].(string)
		provider := ""
		if as, err := Answerers(context.Background(), heldSources(sources), home); err == nil {
			_, provider, _ = Resolve(as, kind, setting)
		}
		file, _ := m.Config["env_file"].(string)
		line := crewLogin(home, kind, operator, file)
		if m.Config["env_command"] != nil {
			// What the command prints wins over the file, and only running it
			// says what that is: the login may be its, and is not known.
			line = store.CrewLogin{Way: store.LoginByEnvCommand}
		}
		logins := []store.CrewLogin{line}
		for _, user := range m.ConversationUsers() {
			l := crewLogin(home, kind, user, m.EnvFor(user))
			l.User = user
			logins = append(logins, l)
		}
		return provider, logins
	}
}

// crewLogin is the login of a session of kind whose own env file is file, ""
// for none, on the login of the yard's user. A key signs an agent in before the
// login its folder holds does, and an entry of the session's own file stands
// over the one of the yard's key file, an empty one too.
func crewLogin(home, kind, user, file string) store.CrewLogin {
	var own []string
	if file != "" {
		f, err := store.ReadEnvFile(file)
		if err != nil {
			return store.CrewLogin{} // the session's start will say why
		}
		own = f.Env
	}
	h, _ := agents.Lookup(kind)
	for _, name := range h.LoginEnv {
		if envValue(own, name) != "" {
			return store.CrewLogin{Way: store.LoginByEnvFile}
		}
	}
	if path, err := store.HarnessKeyFile(home, kind, user); err == nil && len(h.LoginEnv) > 0 {
		if _, err := os.Lstat(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return store.CrewLogin{} // the session's start will say why
		} else if err == nil {
			key, err := store.ReadEnvFile(path)
			if err != nil {
				return store.CrewLogin{}
			}
			if slices.ContainsFunc(h.LoginEnv, func(name string) bool { return !envSets(own, name) && envValue(key.Env, name) != "" }) {
				return store.CrewLogin{Way: store.LoginByKey}
			}
		}
	}
	login := store.CrewLogin{Way: store.LoginByProgram}
	if slices.ContainsFunc(agents.LoginEntries(kind, own), func(entry string) bool { return !strings.HasSuffix(entry, "=") }) {
		login.Way = store.LoginByEnvFile
	}
	switch {
	case kind != "claude": // no other harness's login names an address yardr reads
	case login.Way == store.LoginByEnvFile:
		login.Account = agents.LoginFolderAccount(own)
	case !envSets(own, "HOME"): // in another home the machine's own login is not the one it finds
		login.Account = agents.DefaultClaudeAccount()
	}
	return login
}

// envSets reports whether env has an entry for name, and envValue is the value
// of the last one, which is the one a process gets.
func envSets(env []string, name string) bool {
	return slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
}

func envValue(env []string, name string) string {
	value := ""
	for _, entry := range env {
		if k, v, _ := strings.Cut(entry, "="); k == name {
			value = v
		}
	}
	return value
}
