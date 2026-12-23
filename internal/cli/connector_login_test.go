package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
	"yardr.dev/yardr/packs"
)

const loginSource = `name: files
base: https://acme.example.com
credential:
  env: ACME_TOKEN
  header: "Authorization: Bearer {credential}"
  login: {run: [acme auth login, acme auth export], paste: Paste the export into the card.}
calls:
  ping: {kind: read, request: {method: GET, path: /me}}
`

const connectorRecipe = `login_recipe:
  verified: {from: acme-login, on: "2026-12-09"}
  argv: [acme-login, drive]
  open_url: '^(https://\S+)$'
  input: '^Paste .+:$'
  result: '^signed in: (\S+)$'
`

// A connector's name need not be its source's. Only the installed copy
// stands here, and the directory the pack was read from is gone.
func TestConnectorLogin(t *testing.T) {
	ctx := context.Background()
	st, own := storetest.NewRPCOwned(t)
	home := own.HomeDir()
	if err := st.SetSetting(ctx, store.OperatorSetting, "op", "op"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "Sign in"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	put := func(recipe string) {
		t.Helper()
		if _, err := st.PutSource(ctx, "files.yaml", loginSource+recipe, "op"); err != nil {
			t.Fatal(err)
		}
	}
	put("")
	rec := store.PackImport{Pack: "acme", Source: filepath.Join(home, "gone"), Objects: []store.PackObject{{Kind: "source", Name: "files"}}}
	if _, err := st.RecordPack(ctx, rec, true, "op"); err != nil {
		t.Fatal(err)
	}
	appForLogin := func(t *testing.T) *app {
		a := testApp(t, heldStore{st}, home)
		a.actor = "op"
		return a
	}
	for _, jsonFlag := range []bool{false, true} {
		args := []string{"connector", "login", "acme"}
		if jsonFlag {
			args = append(args, "--json")
		}
		out, code := executeOut(appForLogin(t), args...)
		if (code != 0) != jsonFlag || !strings.Contains(out, "no login recipe") || !strings.Contains(out, "acme auth login") || !strings.Contains(out, "Paste the export") {
			t.Fatalf("no recipe, json %t: status %d, %s", jsonFlag, code, out)
		}
	}
	put(connectorRecipe)
	program := filepath.Join(home, "sources", "files", "acme-login")
	install := func(t *testing.T, body string) {
		t.Helper()
		err := source.WriteCopies(home, "files", []source.FileCopy{{Program: "acme-login", Data: []byte("#!/bin/sh\nset -eu\n" + body)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	lead := func(t *testing.T) *ledLogin {
		t.Helper()
		return leadStandInAs(t, appForLogin(t), "exit 1", "connector", "login", "acme", "--account", "ada@example.com", "--json")
	}
	t.Run("two secret asks", func(t *testing.T) {
		t.Setenv("ACME_TOKEN", "no-token-for-login")
		t.Setenv("YARDR_SESSION", "no-session-for-login")
		install(t, `[ -z "${ACME_TOKEN-}${YARDR_SESSION-}" ]
[ "$YARDR_SOURCE_BASE" = https://acme.example.com ]
[ "$YARDR_LOGIN_ACCOUNT" = ada@example.com ]
[ "$*" = drive ]
[ -z "$(ls -A)" ]
echo https://acme.example.com/auth
printf 'Paste first:'
IFS= read -r first
echo
echo "Paste second after $first:"
IFS= read -r second
[ "$first $second" = "first-secret second-secret" ]
echo "signed in: $YARDR_LOGIN_ACCOUNT"
`)
		out, code := executeOut(appForLogin(t), "connector", "login", "acme", "--account", "ada@example.com")
		if code != 0 || !strings.Contains(out, "YARDR_LOGIN_ACCOUNT=ada@example.com "+program+" drive") {
			t.Fatalf("terminal steps: %d, %s", code, out)
		}
		l := lead(t)
		if page := l.need("open_url"); page["url"] != "https://acme.example.com/auth" {
			t.Fatal(page)
		}
		previous := ""
		for _, value := range []string{"first-secret", "second-secret"} {
			input := l.need("input")
			id, _ := input["login"].(string)
			if input["secret"] != true || id == "" || id == previous {
				t.Fatalf("no fresh secret wait: %v", input)
			}
			previous = id
			seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "Give the sign-in code", To: "op",
				Context: []string{"The login waits for the code."}, Secret: &store.AskSecret{Login: id}}, "yardmaster")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.GiveSecret(ctx, b.ID, seq, map[string]string{"INPUT": value}, "op", true); err != nil {
				t.Fatal(err)
			}
		}
		done := l.next()
		if len(done) != 3 || done["done"] != true || done["connector"] != "acme" || done["account"] != "ada@example.com" || l.ends() != 0 {
			t.Fatalf("done = %v", done)
		}
		if strings.Contains(l.printed.String(), "-secret") || !strings.Contains(l.printed.String(), "[redacted]") {
			t.Fatalf("echoed input: %s", l.printed.String())
		}
	})
	t.Run("Google Drive before apply with Gmail in the yard", func(t *testing.T) {
		mail, err := packs.FS.ReadFile("google-mail/google-mail.yaml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.PutSource(ctx, "google-mail.yaml", string(mail), "op"); err != nil {
			t.Fatal(err)
		}
		const scopes = "https://www.googleapis.com/auth/drive https://www.googleapis.com/auth/gmail.modify openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile"
		bin := t.TempDir()
		scripttest.Write(t, filepath.Join(bin, "curl"), `read -r form || :
case "$form" in *'code=4/sample&'*'client_secret=client-secret&'*) ;; *) exit 1 ;; esac
echo '{"refresh_token":"refresh-token","scope":"`+scopes+`"}'
echo 200
`)
		scripttest.Write(t, filepath.Join(bin, "gws"), `[ "$*" = "auth status" ] || exit 1
grep -q refresh-token "$GOOGLE_WORKSPACE_CLI_CONFIG_DIR/credentials.json" || exit 1
echo '{"storage":"plaintext","user":"ada@example.com"}'
`)
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		l := leadStandInAs(t, appForLogin(t), "exit 1", "connector", "login", "google-drive", "--account", "ada@example.com", "--json")
		answer := func(prompt, value string) {
			t.Helper()
			if need := l.need("input"); need["text"] != prompt || need["secret"] != true {
				t.Fatalf("want secret prompt %q, got %v", prompt, need)
			}
			l.answer(`{"input":"` + value + `"}`)
		}
		answer("Paste the OAuth client ID:", "example.apps.googleusercontent.com")
		answer("Paste the OAuth client secret:", "client-secret")
		// The leader redacts earlier answers. The page it actually gives
		// the browser must still identify the public client.
		page, _ := l.need("open_url")["url"].(string)
		u, err := url.Parse(page)
		if err != nil || u.Query().Get("client_id") != "example.apps.googleusercontent.com" ||
			u.Query().Get("scope") != scopes || u.Query().Get("login_hint") != "ada@example.com" {
			t.Fatalf("page = %q, %v", page, err)
		}
		q := u.Query()
		answer("Paste the address your browser could not open:", q.Get("redirect_uri")+"/?code=4%2Fsample&state="+q.Get("state"))
		if done := l.next(); done["account"] != "ada@example.com" || done["done"] != true || l.ends() != 0 {
			t.Fatalf("done = %v", done)
		}
		for _, secret := range []string{"client-secret", "refresh-token", "4%2Fsample"} {
			if strings.Contains(l.printed.String(), secret) {
				t.Errorf("login repeated %s", secret)
			}
		}
	})
	t.Run("stdout and stderr can be copied concurrently", func(t *testing.T) {
		install(t, `(
i=0
while [ "$i" -lt 400 ]; do
  printf '%s\n' 'https://acme.example.com/auth'
  i=$((i + 1))
done
) &
(
i=0
while [ "$i" -lt 400 ]; do
  printf '%s\n' 'diagnostic' >&2
  i=$((i + 1))
done
) &
wait
printf '%s\n' 'signed in: ada@example.com'
`)
		l := lead(t)
		if page := l.need("open_url"); page["url"] != "https://acme.example.com/auth" {
			t.Fatalf("page = %v", page)
		}
		if done := l.next(); done["done"] != true || done["account"] != "ada@example.com" || l.ends() != 0 {
			t.Fatalf("done = %v", done)
		}
	})
	for _, tc := range []struct{ name, body, want string }{
		{"no account", "echo finished", "without naming an account"},
		{"failed after result", "echo 'signed in: ada@example.com'; exit 1", "exit status 1"},
		{"echoed as account", "echo 'Paste code:'; read -r answer; echo \"signed in: $answer\"", "without naming an account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			install(t, tc.body)
			l := lead(t)
			if tc.name == "echoed as account" {
				l.need("input")
				l.answer(`{"input":"private-code"}`)
			}
			if msg, _ := l.next()["error"].(string); !strings.Contains(msg, tc.want) || strings.Contains(msg, "private-code") || l.ends() != 1 {
				t.Fatalf("error = %q, want %q", msg, tc.want)
			}
		})
	}
	t.Run("input echoed as a device code", func(t *testing.T) {
		put(connectorRecipe + "  code: '^Code: (\\S+)$'\n")
		defer put(connectorRecipe)
		install(t, `echo 'Paste code:'
read -r answer
echo "Code: $answer"
echo https://acme.example.com/auth
echo 'Code: ABCD-1234'
echo 'signed in: ada@example.com'
`)
		l := lead(t)
		l.need("input")
		l.answer(`{"input":"private-code"}`)
		if page := l.need("open_url"); page["code"] != "ABCD-1234" {
			t.Fatalf("page = %v", page)
		}
		if l.next()["done"] != true || l.ends() != 0 || strings.Contains(l.printed.String(), "private-code") {
			t.Fatal(l.printed.String())
		}
	})
	for _, which := range []string{"input", "login", "stdin"} {
		t.Run(which, func(t *testing.T) {
			want := "stdin was closed"
			switch which {
			case "input":
				stub(t, &loginInputTimeout, 300*time.Millisecond)
				want = "no input was given within"
			case "login":
				stub(t, &loginTimeout, 300*time.Millisecond)
				want = "did not end within"
			}
			// The overall deadline starts before exec. On a loaded machine it
			// can expire before the script writes its pid. The other cases
			// wait for a prompt after both processes have started.
			if which == "login" {
				install(t, "exec sleep 60\n")
				l := lead(t)
				if msg, _ := l.next()["error"].(string); !strings.Contains(msg, want) || l.ends() != 1 {
					t.Fatalf("refusal = %q, want %q", msg, want)
				}
				return
			}
			script := `sleep 60 &
echo "$$ $!" > "$0.pid"
echo 'Paste code:'
wait
`
			install(t, script)
			l := lead(t)
			l.need("input")
			if which == "stdin" {
				l.answers.Close()
			}
			if msg, _ := l.next()["error"].(string); !strings.Contains(msg, want) || l.ends() != 1 {
				t.Fatalf("refusal = %q, want %q", msg, want)
			}
			pids, err := os.ReadFile(program + ".pid")
			if err != nil || len(strings.Fields(string(pids))) != 2 {
				t.Fatalf("login and child: %s, %v", pids, err)
			}
			// The sleep is the script's child, so init reaps it and not the
			// login: it is still exiting for a moment after the run ended.
			// The wait ends well before its 60 s, so one that was never
			// killed fails.
			for _, word := range strings.Fields(string(pids)) {
				pid, err := strconv.Atoi(word)
				if err != nil {
					t.Errorf("process %q: %v", word, err)
					continue
				}
				for deadline := time.Now().Add(testload.Scale(5 * time.Second)); testload.Running(pid); time.Sleep(20 * time.Millisecond) {
					if time.Now().After(deadline) {
						_ = syscall.Kill(pid, syscall.SIGKILL)
						t.Errorf("process %d left behind", pid)
						break
					}
				}
			}
		})
	}
}

// Before apply, the program comes from the binary. It reports the exact
// arguments it got as its account so no file needs to survive the run.
func TestConnectorLoginServices(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "acme/pack.yaml"), "name: acme\napi: 15\nkind: source\nsources:\n  files: {declaration: src/files.yaml}\n")
	writeFile(t, filepath.Join(dir, "acme/src/files.yaml"), loginSource+strings.Replace(connectorRecipe, "(\\S+)", "(.+)", 1))
	writeFile(t, filepath.Join(dir, "acme/src/acme-login"), "#!/bin/sh\n[ -z \"${YARDR_LOGIN_ACCOUNT-}\" ] || exit 1\nprintf 'signed in: %s' \"$*\"\n")
	check := func(want string) {
		t.Helper()
		a := testApp(t, st, newHomeDir(t))
		in, answers := io.Pipe()
		defer answers.Close()
		a.stdin, a.actor, a.json = in, "op", true
		var out bytes.Buffer
		if err := a.connectorLogin(ctx, &out, "acme", "", os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
		var done map[string]any
		if err := json.Unmarshal(out.Bytes(), &done); err != nil || done["account"] != want {
			t.Fatalf("program arguments = %s, want %q: %v", out.String(), want, err)
		}
	}
	add := func(name, args string) {
		t.Helper()
		text := strings.Replace(loginSource, "name: files", "name: "+name, 1) + strings.Replace(connectorRecipe, "acme-login, drive", args, 1)
		if _, err := st.PutSource(ctx, name+".yaml", text, "op"); err != nil {
			t.Fatal(err)
		}
	}
	check("drive")
	add("mail", "acme-login, gmail")
	check("drive gmail")
	add("other", "different, private")
	add("sheets", "acme-login, drive, gmail, docs, slides, docs")
	add("calendar", "acme-login, calendar")
	check("calendar drive gmail docs slides")
}
