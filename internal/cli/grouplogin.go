package cli

import (
	"context"
	"fmt"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// groupLoginEnv loads the env_file the group name declares: the same file
// the runner reads for the group's sessions, read under the same rule. It
// returns its entries and the file as the group names it. A group that
// names none, or that there is none of, is refused naming why: a login led
// for it would land in the default folder instead.
func groupLoginEnv(ctx context.Context, st store.API, name string) ([]string, string, error) {
	g, err := st.GetGroup(ctx, name)
	if err != nil {
		return nil, "", err
	}
	file, _ := g.Config["env_file"].(string)
	if file == "" {
		return nil, "", fmt.Errorf("group %s names no env_file, so a login has no folder to land in: carry its login first (yardr group set %s env_file=<file>)", name, name)
	}
	f, err := store.ReadEnvFile(file)
	if err != nil {
		return nil, "", fmt.Errorf("group %s: %w", name, err)
	}
	return f.Env, file, nil
}

// groupReadEnv is the entries of the env_file of the group name that carry the
// login its sessions burn under (agents.LoginEntries of its kind: its own, else
// the yard's default_kind, else the runner's), for a limits read of that login,
// as the daemon reads it. A group that names no file, or whose file sets no
// login, reads as nil: the machine's login is its login too. A group there is
// none of, or one whose file cannot be read, is refused naming why: what the
// group burns cannot be known then.
func groupReadEnv(ctx context.Context, st store.API, name string) ([]string, store.Group, error) {
	g, err := st.GetGroup(ctx, name)
	if err != nil {
		return nil, store.Group{}, err
	}
	file, _ := g.Config["env_file"].(string)
	if file == "" {
		return nil, *g, nil
	}
	f, err := store.ReadEnvFile(file)
	if err != nil {
		return nil, store.Group{}, fmt.Errorf("group %s: %w", name, err)
	}
	kind := g.Kind(defaultKind(ctx, st))
	if kind == "" {
		kind = agents.DefaultKind
	}
	return agents.LoginEntries(kind, f.Env), *g, nil
}

// groupLoginNotes are what yardr doctor notes of the login a group's
// sessions carry: a login_for that no env_file carries, and a folder whose
// login names another account than the operator's, for a group that is the
// operator's for routing. operator is the operator's name and mine the
// account the machine's own Claude login names. Notes, not faults.
func groupLoginNotes(g store.Group, operator, mine, yardr string) []string {
	var notes []string
	if who := g.LoginFor(); who != "" && who != operator {
		if file, _ := g.Config["env_file"].(string); file == "" {
			notes = append(notes, fmt.Sprintf("group %s declares login_for=%s and names no env_file, so nothing carries the login it declares. Carry it: %s group set %s env_file=<file>", g.Name, who, yardr, g.Name))
		}
	}
	// Absence of login_for declares routing attribution only: a file
	// already pointing at another login keeps burning it. The folder
	// is what burns, so a group the operator's for routing whose
	// folder's login names another account is said, for the eye that
	// group show's folder login is for.
	if operator != "" && g.EffectiveLogin(operator) == operator && mine != "" {
		if theirs := groupFolderAccount(g); theirs != "" && theirs != mine {
			notes = append(notes, fmt.Sprintf("group %s is the operator's for routing and its folder's login names %s, not the operator's (%s): its sessions burn that account. Declare whose: %s group set %s login_for=<user>", g.Name, theirs, mine, yardr, g.Name))
		}
	}
	return notes
}

// groupFolderAccount is the account the folder a group's env_file names
// holds a login for, "" where none can be read: no env_file, one that
// cannot be read, an env that names no folder, or a folder with no login
// in it. Callers show nothing then: a group not yet logged in is no fault.
func groupFolderAccount(g store.Group) string {
	file, _ := g.Config["env_file"].(string)
	if file == "" {
		return ""
	}
	f, err := store.ReadEnvFile(file)
	if err != nil {
		return ""
	}
	return agents.LoginFolderAccount(f.Env)
}
