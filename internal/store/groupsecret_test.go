package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func groupSecretAsk(group, to string, env ...string) Ask {
	return Ask{Question: "The token the release is signed with", To: to,
		Context: []string{"Create one at https://signing.example.com/tokens."},
		Secret:  &AskSecret{Group: group, Env: env}}
}

// groupSecretYard is secretYard with groups to give an environment to:
// builders and release have no env_file, signers and post read the one file
// answered (which sets SIGN_USER and REGION), and deciders is people.
func groupSecretYard(t *testing.T) (y *askYard, shared string) {
	t.Helper()
	y, _ = secretYard(t)
	shared = filepath.Join(t.TempDir(), "signing.env")
	if err := os.WriteFile(shared, []byte("# signing\nSIGN_USER=ada\nREGION=eu\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, g := range []Group{
		{Name: "builders", Runner: "herdr", Limit: 2, Config: map[string]any{"kind": "claude"}},
		{Name: "release", Runner: "exec", Config: map[string]any{"cmd": "make release"}},
		{Name: "signers", Runner: "exec", Config: map[string]any{"cmd": "make sign", "env_file": shared}},
		{Name: "post", Runner: "exec", Config: map[string]any{"cmd": "make post", "env_file": shared}},
		{Name: "deciders", Runner: "manual"},
	} {
		y.putGroup(t, g)
	}
	return y, shared
}

func (y *askYard) putGroup(t *testing.T, g Group) {
	t.Helper()
	if err := y.PutGroup(y.ctx, g, "mckean"); err != nil {
		t.Fatal(err)
	}
}

func groupEnvFile(t *testing.T, y *askYard, group string) string {
	t.Helper()
	g, err := y.GetGroup(y.ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	file, _ := g.Config["env_file"].(string)
	return file
}

// An ask for a group's environment is stored with the names and what they
// reach. Its card says so in the yard's words: where the values land, which
// names the file has already and who else reads it, by name, and no path of
// the operator's. It weighs as a credential and as code.
func TestGroupSecretAskSaysWhatItReaches(t *testing.T) {
	t.Parallel()
	y, shared := groupSecretYard(t)
	// A crew member reads the file for one user's conversations, by a link.
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(filepath.Dir(shared), link); err != nil {
		t.Fatal(err)
	}
	if _, err := y.PutCrew(y.ctx, CrewMember{Name: "clerk", Runner: "herdr", Config: map[string]any{EnvForPrefix + "ada": filepath.Join(link, "signing.env")}}, "mckean"); err != nil {
		t.Fatal(err)
	}
	const readers = "read by: each session of the group %s as it starts; an agent or a script of the group can read the values"
	for _, c := range []struct {
		group string
		env   []string
		line  string
		reach []string
	}{
		{"builders", []string{"SIGN_TOKEN", " SIGN_USER", "SIGN_TOKEN"},
			"a secret: SIGN_TOKEN and SIGN_USER, for the group builders; each of its sessions gets them from its next start",
			[]string{"lands in: group-env/builders.env in the yard's home, mode 0600, which the yard sets as the group's env_file",
				strings.Replace(readers, "%s", "builders", 1), "not reached: a session already running"}},
		{"signers", []string{"SIGN_TOKEN", "SIGN_USER"},
			"a secret: SIGN_TOKEN and SIGN_USER, for the group signers; each of its sessions gets them from its next start",
			[]string{"lands in: the group's env_file",
				strings.Replace(readers, "%s", "signers", 1), "not reached: a session already running",
				"replaces: SIGN_USER, which the file has already",
				"comes with: REGION, which the file has from before",
				"also given to: the group post and the crew member clerk, whose env file is the same file"}},
	} {
		seq := y.ask(t, groupSecretAsk(c.group, "mckean", c.env...), "yardmaster")
		notes := mustNotes(t, y)
		if text := notes[len(notes)-1].Text; strings.Contains(text, filepath.Dir(shared)) || strings.Contains(text, y.home) {
			t.Errorf("%s: the note names a path of the machine: %s", c.group, text)
		}
		rs := y.resolved(t)
		lines := strings.Join(rs[len(rs)-1].Lines(testCatalogue()), "\n")
		block := "  " + c.line + "\n  the value is kept out of notes, events and logs; each such session receives it in its environment\n  " +
			strings.Join(c.reach, "\n  ") + "\n"
		if !strings.Contains(lines, block) || strings.Contains(lines, "only the yard's server reads") {
			t.Errorf("%s: the card:\n%s\nwant:\n%s", c.group, lines, block)
		}
		q, err := y.UserAsks(y.ctx, "mckean", "mckean")
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(q.Open, func(o OpenAsk) bool { return o.Ask == seq })
		if i < 0 {
			t.Fatalf("%s: ask %d is not in mckean's queue: %+v", c.group, seq, q.Open)
		}
		got := q.Open[i]
		if s := got.Secret; s == nil || s.Group != c.group || s.Line != c.line || s.Source != "" ||
			!slices.Equal(s.Env, []string{"SIGN_TOKEN", "SIGN_USER"}) || !slices.Equal(s.Reach, c.reach) {
			t.Errorf("%s: as a client shows it: %+v", c.group, got.Secret)
		}
		if w := got.Weight; len(w) != 2 || w[0].Class != WeightCredential || w[1].Class != WeightCode || !StrongWeight(w) {
			t.Errorf("%s: weight = %+v, want credential and code", c.group, w)
		}
		if raw, _ := json.MarshalIndent(got, "", "  "); c.group == "signers" {
			t.Logf("UserAsks: %s", raw)
		}
	}
}

// It is refused, and nothing is stored: for a group that is not there or has
// no sessions, a name that is none or that says what a session runs, anyone
// asked but the operator, another yard, and beside any other kind of secret.
func TestGroupSecretAskRefusals(t *testing.T) {
	t.Parallel()
	y, _ := groupSecretYard(t)
	y.putGroup(t, Group{Name: "web/release", Runner: "exec", Config: map[string]any{"cmd": "make"}})
	open := filepath.Join(t.TempDir(), "open.env")
	if err := os.WriteFile(open, []byte("A=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	y.putGroup(t, Group{Name: "open", Runner: "exec", Config: map[string]any{"cmd": "make", "env_file": open}})
	with := func(change func(*Ask)) Ask {
		a := groupSecretAsk("builders", "mckean", "SIGN_TOKEN")
		change(&a)
		return a
	}
	named := func(names ...string) Ask { return groupSecretAsk("builders", "mckean", names...) }
	const alone = "names the group and its variables alone"
	cases := []struct {
		name string
		ask  Ask
		want string
	}{
		{"no such group", groupSecretAsk("nobody", "mckean", "A"), "group nobody: not found"},
		{"people", groupSecretAsk("deciders", "mckean", "A"), "group deciders is a manual group: the yard starts no session of it"},
		{"a path separator", groupSecretAsk("web/release", "mckean", "A"), "the yard chooses no file for a name with a path separator in it"},
		{"a file open to others", groupSecretAsk("open", "mckean", "A"), "is open to others"},
		{"no name", named(), "names its variables: --env NAME,NAME"},
		{"no variable", named("SIGN-TOKEN"), "is no name of a variable"},
		{"a digit first", named("1TOKEN"), "is no name of a variable"},
		{"empty", named("A", ""), "is no name of a variable"},
		{"ada", with(func(a *Ask) { a.To = "ada" }), "giving a group's environment is theirs alone, so ada cannot be asked for one"},
		{"a crew member", with(func(a *Ask) { a.To = "yardmaster" }), "so yardmaster cannot be asked for one"},
		{"another yard", with(func(a *Ask) { a.To = "mckean@north" }), "nothing of a secret crosses a link"},
		{"options", with(func(a *Ask) { a.Options = []AskOption{{Label: "Yes", Consequence: "it is given"}} }), "takes no --option"},
		{"a source", with(func(a *Ask) { a.Secret.Source = "crm" }), alone},
		{"a user", with(func(a *Ask) { a.Secret.User = "ada" }), alone},
		{"a crew member beside it", with(func(a *Ask) { a.Secret.Crew = "yardmaster" }), alone},
		{"a user's own", with(func(a *Ask) { a.Secret.As = "ada" }), alone},
		{"a hook", with(func(a *Ask) { a.Secret.Hook = "bot" }), alone},
		{"a login", with(func(a *Ask) { a.Secret.Login = "claude-x" }), alone},
		{"a harness", with(func(a *Ask) { a.Secret.Harness = "claude" }), alone},
	}
	for _, n := range []string{"PATH", "HOME", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "GIT_SSH_COMMAND", "YARDR_ACTOR"} {
		cases = append(cases, struct {
			name string
			ask  Ask
			want string
		}{n, named("SIGN_TOKEN", n), "no card sets " + n + " for a group"})
	}
	for _, c := range cases {
		if _, err := y.AddAsk(y.ctx, y.bead, c.ask, "yardmaster"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if notes := mustNotes(t, y); len(notes) != 0 {
		t.Fatalf("refused asks left %d notes", len(notes))
	}
	// A name that only begins like one of them is a name like any other.
	y.ask(t, named("PATHS", "GITHUB_TOKEN", "HOMEPAGE"), "yardmaster")
}

// Giving to a group with no env_file makes the yard's own for it, private to
// its owner, and sets it on the group in the same write, with every other
// setting kept. The answer holds the names, and the value is in the file and
// in nothing else the yard has or says.
func TestGiveSecretGivesAGroupItsEnvironment(t *testing.T) {
	t.Parallel()
	y, _ := groupSecretYard(t)
	var logged bytes.Buffer
	y.SetLogger(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	seq := y.ask(t, groupSecretAsk("builders", "mckean", "SIGN_TOKEN", "SIGN_USER"), "yardmaster")
	const value, second = "tok-0f-s3cret", "typed-again"
	file := filepath.Join(y.home, GroupEnvDir, "builders.env")
	keyed, err := y.GiveSecret(y.ctx, y.bead, seq, map[string]string{"SIGN_TOKEN": value, "SIGN_USER": "ada-signs"}, "mckean", true)
	if err != nil {
		t.Fatal(err)
	}
	if keyed.Source != nil || keyed.File != file || keyed.Group != "builders" || strings.Join(keyed.Given, ",") != "SIGN_TOKEN,SIGN_USER" ||
		keyed.State != "SIGN_TOKEN and SIGN_USER is set in "+file || keyed.Next != "each session of the group builders reads it from its next start" {
		t.Fatalf("keyed = %+v", keyed)
	}
	if b, _ := os.ReadFile(file); string(b) != "SIGN_TOKEN="+value+"\nSIGN_USER=ada-signs\n" {
		t.Fatalf("the file holds %q", b)
	}
	for path, want := range map[string]os.FileMode{file: 0o600, filepath.Dir(file): 0o700} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
			t.Fatalf("%s: mode %v, %v, want %o", path, st, err, want)
		}
	}
	g, err := y.GetGroup(y.ctx, "builders")
	if err != nil || g.Config["env_file"] != file || g.Config["kind"] != "claude" || g.Limit != 2 {
		t.Fatalf("builders = %+v, %v", g, err)
	}
	answers := answerNotes(t, y)
	if len(answers) != 1 || answers[0].Text != `{"ask":`+itoa(seq)+`,"given":["SIGN_TOKEN","SIGN_USER"]}` {
		t.Fatalf("the answer notes = %+v", answers)
	}
	if line, _ := lastAnswer(t, y).Data["answer"].(string); line != "mckean gave SIGN_TOKEN and SIGN_USER for the group builders (ask "+itoa(seq)+" on "+y.bead+")" {
		t.Fatalf("the sentence = %q", line)
	}

	// The same card takes a second giving: the file is the one it named.
	if keyed, err = y.GiveSecret(y.ctx, y.bead, seq, map[string]string{"SIGN_TOKEN": second, "SIGN_USER": "ada-signs"}, "mckean", true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "SIGN_TOKEN="+second+"\nSIGN_USER=ada-signs\n" {
		t.Fatalf("the file holds %q after the second giving", b)
	}

	notes, _ := json.Marshal(mustNotes(t, y))
	evs, err := y.EventsSince(y.ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	events, _ := json.Marshal(evs)
	db, err := os.ReadFile(y.db.Path())
	if err != nil {
		t.Fatal(err)
	}
	words, _ := json.Marshal(keyed)
	for where, kept := range map[string][]byte{"the notes": notes, "the events": events, "the store's file": db, "the words": words, "the log": logged.Bytes()} {
		for _, v := range []string{value, second, "ada-signs"} {
			if bytes.Contains(kept, []byte(v)) {
				t.Errorf("%s hold a value", where)
			}
		}
	}
}

// Giving to a group with an env_file sets the names in it and keeps its other
// lines, and a file left by a removed group of the same name is told on the
// card before it is taken up again.
func TestGiveSecretKeepsAGroupsOtherLines(t *testing.T) {
	t.Parallel()
	y, shared := groupSecretYard(t)
	seq := y.ask(t, groupSecretAsk("signers", "mckean", "SIGN_TOKEN", "SIGN_USER"), "yardmaster")
	if _, err := y.GiveSecret(y.ctx, y.bead, seq, map[string]string{"SIGN_TOKEN": "t1", "SIGN_USER": "hal"}, "mckean", true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(shared); string(b) != "# signing\nSIGN_USER=hal\nREGION=eu\nSIGN_TOKEN=t1\n" {
		t.Fatalf("the file holds %q", b)
	}
	if got := groupEnvFile(t, y, "signers"); got != shared {
		t.Fatalf("signers' env_file = %q, want it as it was", got)
	}

	seq = y.ask(t, groupSecretAsk("release", "mckean", "OLD_TOKEN"), "yardmaster")
	if _, err := y.GiveSecret(y.ctx, y.bead, seq, map[string]string{"OLD_TOKEN": "t0"}, "mckean", true); err != nil {
		t.Fatal(err)
	}
	if _, err := y.DeleteGroup(y.ctx, "release", "mckean"); err != nil {
		t.Fatal(err)
	}
	y.putGroup(t, Group{Name: "release", Runner: "exec", Config: map[string]any{"cmd": "make other"}})
	y.ask(t, groupSecretAsk("release", "mckean", "NEW_TOKEN"), "yardmaster")
	rs := y.resolved(t)
	if reach := rs[len(rs)-1].Ask.Secret.Reach(); !slices.Contains(reach, "comes with: OLD_TOKEN, which the file has from before") {
		t.Fatalf("the reach says nothing of what the file has from before: %q", reach)
	}
}

// The values are given by the operator alone, and only where the card still
// says where they go: a group that is gone, runs no sessions now or has
// another env_file refuses, and says to ask again. No refusal says a value
// back, writes a file or notes an answer.
func TestGiveSecretRefusesAGroupsEnvironment(t *testing.T) {
	t.Parallel()
	const value = "tok-0f-s3cret"
	for _, c := range []struct {
		name, actor string
		weighed     bool
		values      map[string]string
		fileAfter   string
		fileAfterAt string
		before      func(t *testing.T, y *askYard)
		change      func(t *testing.T, y *askYard)
		want        string
	}{
		{name: "ada", actor: "ada", weighed: true, want: "only the operator (mckean) may give the group builders its environment; this is ada"},
		{name: "the yardmaster", actor: "yardmaster", weighed: true, want: "this is yardmaster"},
		{name: "unweighed", actor: "mckean", want: "ask 1 is weighty (credential, code)"},
		{name: "another name", actor: "mckean", weighed: true, values: map[string]string{"OTHER": value}, want: "a name it did not ask for"},
		{name: "a line break", actor: "mckean", weighed: true, values: map[string]string{"SIGN_TOKEN": value + "\nPATH=/tmp"}, want: "has a line break in it"},
		{name: "gone", actor: "mckean", weighed: true, want: "group builders: not found; nothing was given, and the ask is to be asked again",
			change: func(t *testing.T, y *askYard) {
				if _, err := y.DeleteGroup(y.ctx, "builders", "mckean"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "people now", actor: "mckean", weighed: true, want: "group builders is a manual group: the yard starts no session of it, so there is no environment to give values to; nothing was given, and the ask is to be asked again",
			change: func(t *testing.T, y *askYard) { y.putGroup(t, Group{Name: "builders", Runner: "manual"}) }},
		{name: "another file", actor: "mckean", weighed: true, want: "the group builders has another env_file than when the ask was written; nothing was given, and the ask is to be asked again",
			change: func(t *testing.T, y *askYard) {
				y.putGroup(t, Group{Name: "builders", Runner: "herdr", Config: map[string]any{"env_file": filepath.Join(y.home, "other.env")}})
			}},
		{name: "new reader", actor: "mckean", weighed: true, want: "the group's env_file, its existing names or who reads it changed since the card was written; nothing was given, and the ask is to be asked again",
			change: func(t *testing.T, y *askYard) {
				file := filepath.Join(y.home, GroupEnvDir, "builders.env")
				y.putGroup(t, Group{Name: "late", Runner: "exec", Config: map[string]any{"cmd": "make", "env_file": file}})
			}},
		{name: "new name in the file", actor: "mckean", weighed: true, fileAfter: "OTHER=present\n",
			want: "the group's env_file, its existing names or who reads it changed since the card was written; nothing was given, and the ask is to be asked again",
			change: func(t *testing.T, y *askYard) {
				file := filepath.Join(y.home, GroupEnvDir, "builders.env")
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("OTHER=present\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "name the card replaces is gone", actor: "mckean", weighed: true, fileAfter: "OTHER=present\n",
			want: "the group's env_file, its existing names or who reads it changed since the card was written; nothing was given, and the ask is to be asked again",
			before: func(t *testing.T, y *askYard) {
				file := filepath.Join(y.home, GroupEnvDir, "builders.env")
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte("SIGN_TOKEN=before\nOTHER=present\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			change: func(t *testing.T, y *askYard) {
				file := filepath.Join(y.home, GroupEnvDir, "builders.env")
				if err := os.WriteFile(file, []byte("OTHER=present\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "new name in configured file", actor: "mckean", weighed: true, fileAfter: "OTHER=present\n", fileAfterAt: "other",
			want: "the group's env_file, its existing names or who reads it changed since the card was written; nothing was given, and the ask is to be asked again",
			before: func(t *testing.T, y *askYard) {
				y.putGroup(t, Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude", "env_file": filepath.Join(y.home, "other.env")}})
			},
			change: func(t *testing.T, y *askYard) {
				if err := os.WriteFile(filepath.Join(y.home, "other.env"), []byte("OTHER=present\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y, _ := groupSecretYard(t)
			other := filepath.Join(y.home, "other.env")
			if c.before != nil {
				c.before(t, y)
			}
			seq := y.ask(t, groupSecretAsk("builders", "mckean", "SIGN_TOKEN"), "yardmaster")
			if c.change != nil {
				c.change(t, y)
			}
			values := c.values
			if values == nil {
				values = map[string]string{"SIGN_TOKEN": value}
			}
			want := strings.Replace(c.want, "ask 1 ", "ask "+itoa(seq)+" ", 1)
			_, err := y.GiveSecret(y.ctx, y.bead, seq, values, c.actor, c.weighed)
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), value) {
				t.Errorf("err = %v, want %q and no value", err, want)
			}
			for _, file := range []string{filepath.Join(y.home, GroupEnvDir, "builders.env"), other} {
				keep := c.fileAfterAt
				if keep == "other" {
					keep = other
				}
				if keep == "" {
					keep = filepath.Join(y.home, GroupEnvDir, "builders.env")
				}
				if c.fileAfter != "" && file == keep {
					if b, err := os.ReadFile(file); err != nil || string(b) != c.fileAfter {
						t.Errorf("a refused giving changed %s: %q, %v", file, b, err)
					}
				} else if _, err := os.Lstat(file); !os.IsNotExist(err) {
					t.Errorf("a refused giving wrote %s: %v", file, err)
				}
			}
			if n := len(answerNotes(t, y)); n != 0 {
				t.Errorf("%d answer notes after a refused giving", n)
			}
		})
	}
}

// A giving whose write fails after the file's rename says so, leaves the
// value in the file, the ask open and the group with no env_file, and giving
// again answers it. A fresh sign-in is judged and recorded as any giving's.
func TestGiveSecretToAGroupNotRecorded(t *testing.T) {
	// Sequential: overrides afterKeyRename.
	y, _ := groupSecretYard(t)
	seq := y.ask(t, groupSecretAsk("builders", "mckean", "SIGN_TOKEN"), "yardmaster")
	full := errors.New("no space left on device")
	afterKeyRename = func() error { return full }
	t.Cleanup(func() { afterKeyRename = nil })

	file := filepath.Join(y.home, GroupEnvDir, "builders.env")
	give := map[string]string{"SIGN_TOKEN": "s3cret"}
	_, err := y.GiveSecret(y.ctx, y.bead, seq, give, "mckean", true)
	var half *KeyNotRecorded
	if !errors.As(err, &half) || !errors.Is(err, full) || half.File != file || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err = %v, want a KeyNotRecorded of %s around the store's error", err, file)
	}
	if b, _ := os.ReadFile(file); string(b) != "SIGN_TOKEN=s3cret\n" {
		t.Fatalf("the file holds %q, want the value: the rename is not undone", b)
	}
	if r := y.resolved(t)[0]; r.State != AskOpen || len(answerNotes(t, y)) != 0 {
		t.Fatalf("the ask is %s with %d answers, want open with none", r.State, len(answerNotes(t, y)))
	}
	if got := groupEnvFile(t, y, "builders"); got != "" {
		t.Fatalf("builders' env_file = %q, want none", got)
	}

	afterKeyRename = nil
	if err := y.SetSetting(y.ctx, WebJWTPrivilegedSessionMaxAgeSetting, "15m", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.GiveSecret(WithFreshWitness(y.ctx, "mckean", time.Now().Add(-time.Hour)), y.bead, seq, give, "mckean", true); err == nil ||
		!strings.Contains(err.Error(), "fresh sign-in is outside the gateway's window") {
		t.Fatalf("a giving under a stale sign-in = %v", err)
	}
	if _, err := y.GiveSecret(WithFreshWitness(y.ctx, "mckean", time.Now()), y.bead, seq, give, "mckean", true); err != nil {
		t.Fatal(err)
	}
	if r := y.resolved(t)[0]; r.State != AskAnswered || groupEnvFile(t, y, "builders") != file || Witness(lastAnswer(t, y)) != WitnessFreshSignIn {
		t.Fatalf("the ask is %s, the env_file %q, the witness %q", r.State, groupEnvFile(t, y, "builders"), Witness(lastAnswer(t, y)))
	}
}
