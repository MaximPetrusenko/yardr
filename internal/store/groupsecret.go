package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// GroupEnvDir separates group files from user files, since a group may share a user's name.
const GroupEnvDir = "group-env"

// A runner without env_file support has no session to receive the values.
func (w *wtx) groupEnv(name string) (g Group, file string, own bool, err error) {
	ok, err := get(w.Tx, bGroups, name, &g)
	file, _ = g.Config["env_file"].(string)
	switch {
	case err != nil:
		return g, "", false, err
	case !ok:
		return g, "", false, fmt.Errorf("group %s: %w", name, ErrNotFound)
	case !slices.ContainsFunc(ConfigKeys, func(k ConfigKey) bool { return k.Key == "env_file" && slices.Contains(k.Runners, g.Runner) }):
		return g, "", false, fmt.Errorf("group %s is a %s group: the yard starts no session of it, so there is no environment to give values to", name, g.Runner)
	case file != "":
		return g, file, false, nil
	case strings.ContainsAny(name, `/\`):
		return g, "", false, fmt.Errorf("group %s has no env_file, and the yard chooses no file for a name with a path separator in it", name)
	}
	return g, filepath.Join(w.home, GroupEnvDir, name+".env"), true, nil
}

// envFileSum stands for one file's path, links resolved, without naming it.
func envFileSum(path string) (string, error) {
	file, err := loginPathIdentity(path)
	sum := sha256.Sum256([]byte(file))
	return hex.EncodeToString(sum[:]), err
}

// It refuses names that say which programs a session runs or whose it is.
func groupSecretNames(env []string) (names []string, err error) {
	for _, n := range env {
		n = strings.TrimSpace(n)
		starts := func(prefix string) bool { return strings.HasPrefix(n, prefix) }
		switch {
		case !envKey.MatchString(n):
			return nil, fmt.Errorf("%q is no name of a variable: letters, digits and _, and no digit first", n)
		case n == "PATH" || n == "HOME" || slices.ContainsFunc([]string{"LD_", "DYLD_", "GIT_", "YARDR_"}, starts):
			return nil, fmt.Errorf("no card sets %s for a group: PATH, HOME and names that start with LD_, DYLD_, GIT_ or YARDR_ say what a session runs and whose it is", n)
		case !slices.Contains(names, n):
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("a secret ask for a group names its variables: --env NAME,NAME")
	}
	return names, nil
}

func (w *wtx) askedGroupSecret(sec AskSecret, to string) (*AskSecret, error) {
	if strings.TrimSpace(sec.Source+sec.User+sec.Crew+sec.As+sec.Hook+sec.Login+sec.Harness) != "" {
		return nil, fmt.Errorf("a secret ask for a group names the group and its variables alone: it takes no source, user, crew member, hook, login or harness")
	}
	names, err := groupSecretNames(sec.Env)
	if err != nil {
		return nil, err
	}
	g, file, own, err := w.groupEnv(strings.TrimSpace(sec.Group))
	if err != nil {
		return nil, err
	}
	if err := w.operatorGives(to, "giving a group's environment"); err != nil {
		return nil, err
	}
	sum, err := envFileSum(file)
	reach, rerr := w.groupReach(g, names, file, sum, own)
	return &AskSecret{Group: g.Name, Env: names, GroupFile: sum, GroupReach: reach}, errors.Join(err, rerr)
}

// groupReach names the values' readers and existing keys without exposing values or operator paths.
func (w *wtx) groupReach(g Group, names []string, file, fileSum string, own bool) ([]string, error) {
	out := []string{"lands in: the group's env_file",
		fmt.Sprintf("read by: each session of the group %s as it starts; an agent or a script of the group can read the values", g.Name),
		"not reached: a session already running"}
	if own {
		out[0] = fmt.Sprintf("lands in: %s/%s.env in the yard's home, mode 0600, which the yard sets as the group's env_file", GroupEnvDir, g.Name)
	}
	f, err := ReadEnvFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("group %s: %w", g.Name, err)
	} else if err == nil {
		old := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !slices.Contains(f.Keys(), n) })
		rest := slices.DeleteFunc(slices.Clone(f.Keys()), func(n string) bool { return slices.Contains(names, n) })
		if len(old) > 0 {
			out = append(out, "replaces: "+andList(old)+", which the file has already")
		}
		if len(rest) > 0 { // These names stay when the card writes.
			out = append(out, "comes with: "+andList(rest)+", which the file has from before")
		}
	}
	var also []string
	shares := func(who string, cfg map[string]any) {
		for key, v := range cfg {
			if path, _ := v.(string); path != "" && (key == "env_file" || IsEnvForKey(key)) && !slices.Contains(also, who) {
				if other, err := envFileSum(path); err == nil && other == fileSum {
					also = append(also, who)
				}
			}
		}
	}
	err = errors.Join(each(w.Tx, bGroups, "", func(_ []byte, o *Group) error {
		if o.Name != g.Name {
			shares("the group "+o.Name, o.Config)
		}
		return nil
	}), each(w.Tx, bCrew, "", func(_ []byte, r *CrewMember) error {
		shares("the crew member "+r.Name, r.Config)
		return nil
	}))
	if len(also) > 0 {
		out = append(out, "also given to: "+andList(also)+", whose env file is the same file")
	}
	return out, err
}

func groupReachUnchanged(reach, card []string) bool {
	read := func(lines []string) (other, replaced []string) {
		for _, line := range lines {
			switch {
			case strings.HasPrefix(line, "lands in: "):
			case strings.HasPrefix(line, "replaces: "):
				replaced = strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "replaces: "), ", which the file has already"), " and ")
			default:
				other = append(other, line)
			}
		}
		return
	}
	current, currentNames := read(reach)
	before, beforeNames := read(card)
	return slices.Equal(current, before) && !slices.ContainsFunc(beforeNames, func(n string) bool { return !slices.Contains(currentNames, n) })
}

// A group with no env_file gets the yard's own, as group set would set it.
func (w *wtx) giveGroupSecret(ctx context.Context, row *beadRow, ask uint64, sec *AskSecret, values map[string]string, actor string, k *sourceKey) error {
	const again = "nothing was given, and the ask is to be asked again"
	g, file, own, err := w.groupEnv(sec.Group)
	if err != nil {
		return fmt.Errorf("ask %d: %w; %s", ask, err, again)
	}
	if sum, err := envFileSum(file); err != nil {
		return err
	} else if sum != sec.GroupFile {
		return fmt.Errorf("ask %d: the group %s has another env_file than when the ask was written; %s", ask, g.Name, again)
	} else if reach, err := w.groupReach(g, sec.Env, file, sum, own); err != nil {
		return err
	} else if !groupReachUnchanged(reach, sec.GroupReach) {
		return fmt.Errorf("ask %d: the group's env_file, its existing names or who reads it changed since the card was written; %s", ask, again)
	}
	if err := w.addGiven(row, ask, sec.Env, actor); err != nil {
		return err
	}
	if own {
		if g.Config == nil {
			g.Config = map[string]any{}
		}
		g.Config["env_file"] = file
		if err := putGroup(ctx, w, &g, actor, false); err != nil {
			return err
		}
	}
	k.group, k.names = g.Name, sec.Env
	return k.write(file, "group "+g.Name, values)
}
