package packs_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
)

const (
	googleScope    = "https://www.googleapis.com/auth/"
	identityScopes = "openid " + googleScope + "userinfo.email " + googleScope + "userinfo.profile"
	addressPrompt  = "Paste the address your browser could not open:"
	loginCode      = "4/private-code"
)

// Like gws, read the encrypted login first. A plain login names nobody
// until its refresh token identifies it, even in a staging directory.
const loginGWS = `set -eu
[ "$*" = "auth status" ]
dir=${GOOGLE_WORKSPACE_CLI_CONFIG_DIR:-$HOME/.config/gws}
case $dir in
  */.signin.*)
    case $(ls -ld "$dir") in drwx------*) ;; *) exit 1 ;; esac
    [ -z "${BLOCK_STATUS:-}" ] || "$CURL" -q -s "$BLOCK_STATUS" >/dev/null
    [ -z "${FAIL_STATUS:-}" ] || { echo '` + fakeClientSecret + `' >&2; exit 1; } ;;
esac
if [ -f "$dir/credentials.enc" ]; then
  printf '{"storage":"encrypted","user":"%s"}\n' "$(cat "$dir/credentials.enc")"
  exit
fi
file=$dir/credentials.json
[ -f "$file" ] || { echo '{"storage":"none"}'; exit; }
case $(cat "$file") in
  *'` + adaRefresh + `'*) user=` + adaAccount + ` ;;
  *'` + bobRefresh + `'*) user=` + bobAccount + ` ;;
  *'` + plainDefaultRefresh + `'*) user=` + adaAccount + ` ;;
  *'unnamed'*) echo '{"storage":"plaintext"}'; exit ;;
  *) echo '{"token_valid":false,"token_error":"revoked"}'; exit ;;
esac
printf '{"storage":"plaintext","plain_credentials":"%s","user":"%s"}\n' "$file" "$user"
`

// Save only argv. Two requests model someone who has the code but
// lacks the verifier. The real curl still carries the form on stdin.
const loginCurl = `printf '%s\n' "$@" >> "$ARGV"
sed -e '/code=4\/missing&/s/&code_verifier=[^&]*//' \
    -e '/code=4\/wrong&/s/code_verifier=[^&]*/code_verifier=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/' |
  "$CURL" "$@"
`

type googleLogin struct {
	t              *testing.T
	home, bin      string
	cmd            *exec.Cmd
	in             io.WriteCloser
	out            *bufio.Reader
	stdout, stderr bytes.Buffer

	mu            sync.Mutex
	page          url.Values
	forms         []url.Values
	statusReady   chan struct{}
	statusRelease chan struct{}
	statusOnce    sync.Once
}

func (l *googleLogin) releaseStatus() {
	l.statusOnce.Do(func() { close(l.statusRelease) })
}

// Only a verifier whose S256 matches the page buys a token. An error
// deliberately echoes the form so a repeated error body leaks secrets.
func (l *googleLogin) exchange(w http.ResponseWriter, r *http.Request, refresh, grant string) {
	if err := r.ParseForm(); err != nil {
		l.t.Error(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f := r.PostForm
	l.forms = append(l.forms, f)
	if r.Method != "POST" || r.URL.RequestURI() != "/" || f.Get("grant_type") != "authorization_code" ||
		f.Get("client_id") != fakeClientID || f.Get("client_secret") != fakeClientSecret ||
		f.Get("redirect_uri") != l.page.Get("redirect_uri") || f.Get("code") == "" {
		l.t.Errorf("unexpected token request: %s %s %v", r.Method, r.URL, f)
	}
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	if f.Get("code_verifier") == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != l.page.Get("code_challenge") {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": f.Encode()})
		return
	}
	if len(f) != 6 || f.Get("code") != loginCode {
		l.t.Errorf("unexpected fields or code: %v", f)
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"refresh_token": refresh, "scope": grant, "access_token": fakeAccess})
}

// The test plays the browser, reading the page before giving the script
// its address. Each prompt has to arrive without waiting for a newline.
func startGoogleLogin(t *testing.T, home, account, services, scopes, refresh, grant string, env ...string) *googleLogin {
	t.Helper()
	l := &googleLogin{t: t, home: home, bin: t.TempDir(), statusReady: make(chan struct{}), statusRelease: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			close(l.statusReady)
			<-l.statusRelease
			return
		}
		l.exchange(w, r, refresh, grant)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(l.releaseStatus)
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal(err)
	}
	scripttest.Write(t, filepath.Join(l.bin, "curl"), loginCurl)
	scripttest.Write(t, filepath.Join(l.bin, "gws"), loginGWS)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	l.cmd = exec.CommandContext(ctx, "./google-mail/google-login", strings.Fields(services)...)
	childEnv := []string{"HOME=" + home, "PATH=" + l.bin + ":" + os.Getenv("PATH"), "CURL=" + curl,
		"ARGV=" + filepath.Join(l.bin, "argv"), "GOOGLE_TOKEN_ENDPOINT=" + server.URL, "YARDR_LOGIN_ACCOUNT=" + account}
	// The signal test blocks in staged status so the cleanup trap has something to remove.
	for _, value := range env {
		if value == "BLOCK_STATUS" {
			value = "BLOCK_STATUS=" + server.URL + "/status"
		}
		childEnv = append(childEnv, value)
	}
	l.cmd.Env = childEnv
	l.in, err = l.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	l.cmd.Stderr = &l.stderr
	l.out = bufio.NewReader(io.TeeReader(out, &l.stdout))
	if err := l.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if l.cmd.ProcessState == nil {
			l.in.Close()
			cancel()
			_ = l.cmd.Wait()
		}
	})
	if _, err := os.Stat(filepath.Join(home, ".config/gws/client_secret.json")); os.IsNotExist(err) {
		l.read("Paste the OAuth client ID:")
		l.send(fakeClientID)
		l.read("\nPaste the OAuth client secret:")
		l.send(fakeClientSecret)
		l.read("\n")
	}
	line, err := l.out.ReadString('\n')
	if err != nil {
		t.Fatalf("page: %v, stdout %q", err, l.stdout.String())
	}
	u, err := url.Parse(strings.TrimSuffix(line, "\n"))
	if err != nil || u.Scheme != "https" || u.Host != "accounts.google.com" || u.Path != "/o/oauth2/v2/auth" {
		t.Fatalf("page = %q: %v", line, err)
	}
	q := u.Query()
	for key, want := range map[string]string{"client_id": fakeClientID, "response_type": "code", "prompt": "select_account consent",
		"access_type": "offline", "login_hint": account, "scope": scopes, "code_challenge_method": "S256"} {
		if q.Get(key) != want {
			t.Errorf("page %s = %q, want %q", key, q.Get(key), want)
		}
	}
	for key, size := range map[string]int{"state": 24, "code_challenge": 43} {
		if _, err := base64.RawURLEncoding.DecodeString(q.Get(key)); err != nil || len(q.Get(key)) != size {
			t.Errorf("%s = %q, want %d base64url characters", key, q.Get(key), size)
		}
	}
	port, err := strconv.Atoi(strings.TrimPrefix(q.Get("redirect_uri"), "http://127.0.0.1:"))
	if err != nil || port < 49152 || port > 65535 {
		t.Fatalf("redirect = %q", q.Get("redirect_uri"))
	}
	l.mu.Lock()
	l.page = q
	l.mu.Unlock()
	l.read(addressPrompt)
	return l
}

func (l *googleLogin) read(want string) {
	l.t.Helper()
	buf := make([]byte, len(want))
	if _, err := io.ReadFull(l.out, buf); err != nil || string(buf) != want {
		l.t.Fatalf("read %q, want %q: %v", buf, want, err)
	}
}

func (l *googleLogin) send(line string) {
	l.t.Helper()
	if _, err := fmt.Fprintln(l.in, line); err != nil {
		l.t.Fatal(err)
	}
}

func (l *googleLogin) callback() string {
	return l.page.Get("redirect_uri") + "/?state=" + l.page.Get("state") + "&code=4%2Fprivate-code&scope=ignored"
}

func (l *googleLogin) retry(line string) {
	l.t.Helper()
	l.send(line)
	l.read("\n" + addressPrompt)
}

func (l *googleLogin) finish(want, diagnostic string, exchanges int) {
	l.t.Helper()
	t := l.t
	l.in.Close()
	last, err := io.ReadAll(l.out)
	if err != nil {
		t.Fatal(err)
	}
	err = l.cmd.Wait()
	if (err == nil) != strings.HasPrefix(want, "\nsigned in: ") || string(last) != want || !strings.Contains(l.stderr.String(), diagnostic) {
		t.Fatalf("login = %v, last %q, stderr %q, want last %q, diagnostic %q", err, last, l.stderr.String(), want, diagnostic)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.forms) != exchanges {
		t.Fatalf("%d exchanges, want %d: %v", len(l.forms), exchanges, l.forms)
	}
	argv, err := os.ReadFile(filepath.Join(l.bin, "argv"))
	if exchanges > 0 && (err != nil || !bytes.Contains(argv, []byte("@-"))) {
		t.Fatalf("curl arguments = %q, %v", argv, err)
	}
	if exchanges == 0 && !os.IsNotExist(err) {
		t.Errorf("unexpected curl: %s", argv)
	}
	visible := l.stdout.String() + l.stderr.String() + string(argv)
	for _, secret := range []string{fakeClientSecret, loginCode, "4%2Fprivate-code", adaRefresh, bobRefresh, plainDefaultRefresh, fakeAccess} {
		if strings.Contains(visible, secret) {
			t.Errorf("login exposed %q", secret)
		}
	}
	if stages, err := filepath.Glob(filepath.Join(l.home, ".config/gws-accounts/.signin.*")); err != nil || len(stages) > 0 {
		t.Fatalf("staging directories left: %v, %v", stages, err)
	}
	for _, file := range filesUnder(t, l.home) {
		path := filepath.Join(l.home, file)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		visible += string(b)
	}
	for _, form := range l.forms {
		if v := form.Get("code_verifier"); v != "" && strings.Contains(visible, v) {
			t.Error("verifier reached stdout, stderr, argv or disk")
		}
	}
}

func (l *googleLogin) kept(account, dir, refresh string) {
	l.t.Helper()
	t := l.t
	l.finish("\nsigned in: "+account+" ("+dir+")\n", "", 1)
	for _, name := range []string{"credentials.json", "client_secret.json"} {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: want mode 0600, got %v, %v", path, info, err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var object map[string]any
		if err := json.Unmarshal(b, &object); err != nil {
			t.Fatal(err)
		}
		if name == "client_secret.json" {
			object, _ = object["installed"].(map[string]any)
			if fmt.Sprint(object["redirect_uris"]) != "[http://localhost]" {
				t.Errorf("Desktop client: %s", b)
			}
		} else if object["refresh_token"] != refresh || object["type"] != "authorized_user" || len(object) != 4 {
			t.Errorf("plain credentials: %s", b)
		}
		if object["client_id"] != fakeClientID || object["client_secret"] != fakeClientSecret {
			t.Errorf("wrong client: %s", b)
		}
	}
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	out, stderr, err := mintHome(t, l.home, stdinFor(account, ""), srv.URL, "GWS_BIN="+filepath.Join(l.bin, "gws"))
	if err != nil || !strings.Contains(out, tokenFor(refresh)) || stderr != "" {
		t.Fatalf("mint for %s: %v, %s, %s", account, err, out, stderr)
	}
}

// Only a callback matching this page or a bare code reaches the endpoint.
// A fresh code can still succeed after a refused exchange.
func TestGoogleLogin(t *testing.T) {
	const drive = googleScope + "drive " + identityScopes
	const both = googleScope + "drive " + googleScope + "gmail.modify " + identityScopes
	t.Run("PKCE", func(t *testing.T) {
		t.Parallel()
		l := startGoogleLogin(t, t.TempDir(), adaAccount, "drive gmail", both, adaRefresh, both)
		l.retry("4/missing")
		l.retry("4/wrong")
		l.send(l.callback())
		l.finish("\nsigned in: "+adaAccount+" ("+filepath.Join(l.home, ".config/gws")+")\n", "Google refused the code", 3)
		if l.forms[0].Has("code_verifier") || l.forms[1].Get("code_verifier") != strings.Repeat("a", 64) ||
			strings.Count(l.stderr.String(), "Google refused the code") != 2 || len(l.forms[2].Get("code_verifier")) != 64 {
			t.Fatalf("verifier checks: %v, %s", l.forms, l.stderr.String())
		}
	})
	t.Run("state and bare code", func(t *testing.T) {
		t.Parallel()
		l := startGoogleLogin(t, t.TempDir(), "", "drive", drive, adaRefresh, drive)
		l.retry(strings.Replace(l.callback(), l.page.Get("state"), "wrong", 1))
		l.retry(l.page.Get("redirect_uri") + "/?code=4/ignored")
		l.retry(l.callback() + "&state=another")
		l.send(loginCode)
		l.kept(adaAccount, filepath.Join(l.home, ".config/gws"), adaRefresh)
	})
	t.Run("redirect and declined page", func(t *testing.T) {
		t.Parallel()
		l := startGoogleLogin(t, t.TempDir(), adaAccount, "drive", drive, adaRefresh, drive)
		l.retry(strings.Replace(l.callback(), "127.0.0.1", "example.com", 1))
		l.retry(strings.Replace(l.callback(), l.page.Get("redirect_uri"), "http://127.0.0.1:1234", 1))
		l.retry(strings.Replace(l.callback(), "http:", "https:", 1))
		l.send(l.callback() + "&error=access_denied")
		l.finish("\n", "access_denied", 0)
		if got := filesUnder(t, l.home); len(got) != 0 {
			t.Fatal(got)
		}
	})
	t.Run("all services", func(t *testing.T) {
		t.Parallel()
		const scopes = googleScope + "documents " + googleScope + "presentations " + googleScope + "calendar " + googleScope + "spreadsheets " + both
		l := startGoogleLogin(t, t.TempDir(), adaAccount, "docs slides calendar sheets drive gmail drive", scopes, adaRefresh, scopes)
		l.send(l.callback())
		l.kept(adaAccount, filepath.Join(l.home, ".config/gws"), adaRefresh)
	})
	t.Run("default and own logins", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		cfg := filepath.Join(home, ".config/gws")
		accounts := filepath.Join(home, ".config/gws-accounts")
		first := startGoogleLogin(t, home, adaAccount, "drive", drive, adaRefresh, drive)
		first.send(first.callback())
		first.kept(adaAccount, cfg, adaRefresh)
		// A client as gws writes it, with a project to keep in each copy.
		client := `{
  "installed": {
    "client_id": "` + fakeClientID + `",
    "client_secret": "` + fakeClientSecret + `",
    "project_id": "example-project",
    "auth_uri": "https://accounts.google.com/o/oauth2/auth",
    "token_uri": "https://oauth2.googleapis.com/token",
    "auth_provider_x509_cert_url": "https://www.googleapis.com/oauth2/v1/certs",
    "redirect_uris": ["http://localhost"]
  }
}`
		put := func(dir, file, value string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		put(cfg, "client_secret.json", client)
		bob := filepath.Join(accounts, bobAccount)
		if err := os.Symlink(cfg, bob); err != nil {
			t.Fatal(err)
		}
		linked := startGoogleLogin(t, home, bobAccount, "drive", drive, bobRefresh, drive)
		linked.send(linked.callback())
		linked.finish("\n", "symbolic link", 1)
		if err := os.Remove(bob); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(cfg, "credentials.json")); err != nil || !bytes.Contains(b, []byte(adaRefresh)) {
			t.Fatalf("replaced the default through a link: %s, %v", b, err)
		}
		for i := 0; i < 2; i++ {
			if i == 1 {
				put(bob, "credentials.enc", bobAccount)
			}
			second := startGoogleLogin(t, home, bobAccount, "drive gmail", both, bobRefresh, both)
			if first.page.Get("state") == second.page.Get("state") || first.page.Get("code_challenge") == second.page.Get("code_challenge") {
				t.Fatal("reused state or challenge")
			}
			second.send(second.callback())
			second.kept(bobAccount, bob, bobRefresh)
			b, err := os.ReadFile(filepath.Join(bob, "client_secret.json"))
			if err != nil || !bytes.Contains(b, []byte("example-project")) {
				t.Fatalf("lost the held client: %s, %v", b, err)
			}
		}
		put(cfg, "credentials.enc", adaAccount)
		put(cfg, "token_cache.json", "old")
		put(cfg, ".encryption_key", "key")
		again := startGoogleLogin(t, home, adaAccount, "drive gmail", both, plainDefaultRefresh, both)
		again.send(again.callback())
		again.kept(adaAccount, cfg, plainDefaultRefresh)
		if got := filesUnder(t, cfg); !slices.Equal(got, []string{".encryption_key", "client_secret.json", "credentials.json"}) {
			t.Fatal(got)
		}
		writePlainCreds(t, filepath.Join(cfg, "credentials.json"), "revoked")
		renew := startGoogleLogin(t, home, adaAccount, "drive gmail", both, adaRefresh, both)
		renew.send(renew.callback())
		renew.kept(adaAccount, filepath.Join(accounts, adaAccount), adaRefresh)
		b, err := os.ReadFile(filepath.Join(cfg, "credentials.json"))
		if err != nil || !bytes.Contains(b, []byte("revoked")) {
			t.Fatalf("replaced lapsed default: %s, %v", b, err)
		}
	})

	for _, tc := range []struct{ name, refresh, grant, want string }{
		{"wrong account", bobRefresh, both, "you signed in as " + bobAccount},
		{"missing scope", adaRefresh, drive + " " + googleScope + "gmail.modify.extra", "you did not grant " + googleScope + "gmail.modify:"},
		{"no refresh", "", both, "no usable refresh token"},
		{"not plaintext", "revoked", both, "gws does not read"},
		{"no user", "unnamed", both, "gws named no account"},
		{"failed status", adaRefresh, both, "gws auth status failed"},
		{"closed stdin", adaRefresh, both, "stdin closed"},
		{"signal", adaRefresh, both, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var env []string
			if tc.name == "failed status" {
				env = []string{"FAIL_STATUS=1"}
			} else if tc.name == "signal" {
				env = []string{"BLOCK_STATUS"}
			}
			l := startGoogleLogin(t, t.TempDir(), adaAccount, "drive gmail", both, tc.refresh, tc.grant, env...)
			switch tc.name {
			case "signal":
				l.send(l.callback())
				select {
				case <-l.statusReady:
				case <-time.After(time.Minute):
					t.Fatal("gws status did not reach the staging directory")
				}
				if stages, err := filepath.Glob(filepath.Join(l.home, ".config/gws-accounts/.signin.*")); err != nil || len(stages) != 1 {
					t.Fatalf("signal setup has no staging directory: %v, %v", stages, err)
				}
				if err := l.cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
				l.releaseStatus()
				l.finish("\n", "", 1)
			case "closed stdin":
				l.finish("", tc.want, 0)
			default:
				l.send(l.callback())
				l.finish("\n", tc.want, 1)
			}
			if got := filesUnder(t, l.home); len(got) != 0 {
				t.Fatalf("kept %v", got)
			}
		})
	}
	// No prompt, staging directory or exchange before the preflight
	// checks. Name a missing GWS_BIN even on a host with a global gws.
	for _, tc := range []struct{ name, services, env, want string }{
		{"unknown service", "drive other", "", "unknown service"},
		{"no service", "", "", "at least one service"},
		{"openssl", "drive", "", "needs openssl"},
		{"curl", "drive", "", "needs curl"},
		{"gws", "drive", "GWS_BIN=~/absent", "GWS_BIN="},
		{"remote", "drive", "GOOGLE_TOKEN_ENDPOINT=https://example.com", "loopback"},
		{"userinfo", "drive", "GOOGLE_TOKEN_ENDPOINT=http://127.0.0.1:1@example.com", "loopback"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin, home := t.TempDir(), t.TempDir()
			for _, tool := range []string{"openssl", "curl"} {
				if tc.name != tool {
					scripttest.Write(t, filepath.Join(bin, tool), "exit 1")
				}
			}
			cmd := exec.Command("./google-mail/google-login", strings.Fields(tc.services)...)
			cmd.Env = []string{"HOME=" + home, "PATH=" + bin}
			if tc.env != "" {
				cmd.Env = append(cmd.Env, tc.env)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			msg := stderr.String()
			if err == nil || len(out) != 0 || !strings.HasPrefix(msg, "google-login: ") || strings.Count(msg, "\n") != 1 || !strings.Contains(msg, tc.want) {
				t.Fatalf("login: %v, stdout %q, stderr %q", err, out, msg)
			}
			if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
				t.Fatalf("home = %v, %v", entries, err)
			}
		})
	}
}
