package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// bead ask --secret-group <group> --env NAME,NAME asks the operator for values
// of the group's environment, and bead answer --secret gives them into the
// group's env file and says when they take effect.
func TestBeadAskAndAnswerAGroupsEnvironment(t *testing.T) {
	t.Parallel()
	st, id, crmFile := secretYard(t)
	ctx := context.Background()
	for _, g := range []store.Group{
		{Name: "release", Runner: "exec", Config: map[string]any{"cmd": "make release"}},
		{Name: "deciders", Runner: "manual"},
	} {
		if err := st.PutGroup(ctx, g, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(filepath.Dir(filepath.Dir(crmFile)), store.GroupEnvDir, "release.env")
	yard := &app{st: st, actor: "yardmaster"}
	me := &app{st: st, actor: "mckean"}
	const value = "tok-0f-s3cret"

	ask := []string{"ask", id, "The token the release is signed with", "--context", "Create one at https://signing.example.com/tokens."}
	const alone = "goes with --env alone: not with --"
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no names":         {[]string{"--secret-group", "release"}, "--secret-group needs --env NAME,NAME"},
		"names alone":      {[]string{"--env", "SIGN_TOKEN"}, "it goes with --secret <source> or --secret-group <group>"},
		"no such group":    {[]string{"--secret-group", "nobody", "--env", "SIGN_TOKEN"}, "group nobody: not found"},
		"an empty group":   {[]string{"--secret-group", "", "--env", "SIGN_TOKEN"}, "--secret-group names no group"},
		"people":           {[]string{"--secret-group", "deciders", "--env", "SIGN_TOKEN"}, "is a manual group"},
		"a reserved name":  {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN,PATH"}, "no card sets PATH for a group"},
		"not operator":     {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--to", "ada"}, "so ada cannot be asked for one"},
		"a source beside":  {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--secret", "crm"}, alone + "secret"},
		"a login beside":   {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--secret-login", "claude-x"}, alone + "secret-login"},
		"a hook beside":    {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--secret-hook", "h"}, alone + "secret-hook"},
		"a user beside":    {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--for-user", "ada"}, alone + "for-user"},
		"a crew beside":    {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--for-crew", "yardmaster"}, alone + "for-crew"},
		"as a user":        {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--as", "ada"}, alone + "as"},
		"a command beside": {[]string{"--secret-group", "release", "--env", "SIGN_TOKEN", "--run", "user add bob"}, alone + "run"},
	} {
		if _, err := run(t, yard.beadCmd(), append(append([]string{}, ask...), c.args...)...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	if notes, _ := st.Notes(ctx, id); len(notes) != 0 {
		t.Fatalf("refused asks left %d notes", len(notes))
	}

	out, err := run(t, yard.beadCmd(), append(append([]string{}, ask...), "--secret-group", "release", "--env", "SIGN_TOKEN,SIGN_USER")...)
	if err != nil {
		t.Fatal(err)
	}
	if want := "ask 1 on " + id + " for mckean: a secret, SIGN_TOKEN and SIGN_USER, for the group release\n"; out != want {
		t.Fatalf("ask printed %q\nwant        %q", out, want)
	}
	if _, err := answerFrom(t, me, "SIGN_TOKEN="+value+"\n", id, "1", "--secret"); err == nil ||
		!strings.Contains(err.Error(), "the group release: standard input has no line SIGN_USER=<value>") || strings.Contains(err.Error(), value) {
		t.Fatalf("a giving without one of the names: %v", err)
	}
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		t.Fatalf("a refused answer wrote the file: %v", err)
	}
	out, err = answerFrom(t, me, "SIGN_TOKEN="+value+"\nSIGN_USER=ada\n", id, "1", "--secret")
	if err != nil {
		t.Fatal(err)
	}
	if want := "mckean gave SIGN_TOKEN and SIGN_USER · it is set in " + file + "\nnext: each session of the group release reads it from its next start\n" +
		"read by: each session of the group release as it starts; an agent or a script of the group can read the values\n" +
		"not reached: a session already running\n"; out != want {
		t.Fatalf("answer printed %q\nwant           %q", out, want)
	}
	if b, _ := os.ReadFile(file); string(b) != "SIGN_TOKEN="+value+"\nSIGN_USER=ada\n" {
		t.Fatalf("the file holds %q", b)
	}
	out, err = run(t, me.primeCmd(), "--bead", id)
	if err != nil || !strings.Contains(out, "ask 1 · answered") || !strings.Contains(out, "mckean gave SIGN_TOKEN and SIGN_USER") || strings.Contains(out, value) {
		t.Fatalf("prime after the giving, %v:\n%s", err, out)
	}

	// Typed at a terminal, each name is asked for with the group it is for.
	var prompts []string
	got, err := readHarnessKeys(&store.AskSecret{Group: "release", Env: []string{"SIGN_TOKEN"}}, nil, func(p string) (string, error) {
		prompts = append(prompts, p)
		return " " + value + " ", nil
	})
	if err != nil || got["SIGN_TOKEN"] != value || strings.Join(prompts, "|") != "SIGN_TOKEN for the group release (nothing is shown as you type): " {
		t.Fatalf("typed: %d values, %v, prompts %q", len(got), err, prompts)
	}
}
