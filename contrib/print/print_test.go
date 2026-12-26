package print

// These tests run the print script against pages of their own, an httptest
// server on loopback. The browsers, and the tools that count a PDF's pages, are
// stand-ins on a PATH of their own (standins), so the refusals and the
// arguments are checked on Linux and macOS alike, with no browser. One test
// runs the real engines, on a page of its own, where the machine has them.

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/testload"
)

// suiteTmp is the TMPDIR a run of the script gets unless a test gives it one of
// its own: a run killed outright leaves its work directory behind, and this is
// removed with the suite.
var suiteTmp string

func TestMain(m *testing.M) {
	var err error
	if suiteTmp, err = os.MkdirTemp("", "yardr-print-"); err != nil {
		panic(err)
	}
	code := m.Run()
	scripttest.Remove()
	os.RemoveAll(suiteTmp)
	os.Exit(code)
}

// fuse is how long a test waits on the script before it gives up on it: a guard
// against a hang, not a measure, written for an idle box (testload.Scale). A run
// of the real engines compiles webkit.swift first, which is slow where the
// module cache is cold.
func fuse() time.Duration { return testload.Scale(2 * time.Minute) }

// scriptEnv is the script's environment: the test's own without the proxy
// variables, which curl honours for every host, and without any PRINT_ setting
// of the caller's, then the suite's TMPDIR, then env, a later entry of a name
// being the one that counts.
func scriptEnv(env ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToLower(name) {
		case "http_proxy", "https_proxy", "all_proxy", "no_proxy":
			continue
		}
		if !strings.HasPrefix(name, "PRINT_") {
			out = append(out, kv)
		}
	}
	return append(append(out, "TMPDIR="+suiteTmp), env...)
}

// command is a run of the script in a process group of its own, killed whole if
// ctx ends first.
func command(ctx context.Context, args []string, env ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "./print", args...)
	cmd.Env = scriptEnv(env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	return cmd
}

type result struct {
	rc             int
	stdout, stderr string
}

// run runs the script and returns how it ended, or fails the test where it did
// not end inside the fuse.
func run(t *testing.T, args []string, env ...string) result {
	t.Helper()
	return runUnder(t, nil, args, env...)
}

// signalsIgnored starts a command with TERM and USR1 ignored, which it and
// everything it forks inherit: a shell cannot trap a signal it started with
// ignored.
var signalsIgnored = []string{"/bin/sh", "-c", `trap '' TERM USR1; exec "$@"`, "sh"}

// runUnder is run with the script started by the command under, where there is
// one.
func runUnder(t *testing.T, under, args []string, env ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fuse())
	defer cancel()
	cmd := command(ctx, args, env...)
	if len(under) > 0 {
		cmd.Path, cmd.Args = under[0], slices.Concat(under, cmd.Args)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		return result{0, stdout.String(), stderr.String()}
	case ctx.Err() == nil && errors.As(err, &exit):
		return result{exit.ExitCode(), stdout.String(), stderr.String()}
	}
	t.Fatalf("print %q did not end: %v\n%s%s", args, err, stdout.String(), stderr.String())
	return result{}
}

// standins is the PATH the script gets in a test: stand-ins for the browsers and
// for the tools that count pages, each appending its name and arguments to log,
// beside links to the system's tools the script needs. What has no stand-in is
// not there, so a machine's own swiftc or pdfinfo cannot answer for a test.
type standins struct {
	t        *testing.T
	dir, log string
}

func newStandins(t *testing.T) standins {
	t.Helper()
	s := standins{t: t, dir: t.TempDir()}
	s.log = filepath.Join(s.dir, "log")
	for _, tool := range []string{"awk", "cat", "curl", "ln", "mkfifo", "mktemp", "mv", "ps", "rm", "sleep", "touch", "uname"} {
		found, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s: the script needs it", tool)
		}
		if err := os.Symlink(found, filepath.Join(s.dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// add writes the stand-in name, over a tool of that name, which logs its
// arguments and then runs body.
func (s standins) add(name, body string) string {
	path := filepath.Join(s.dir, name)
	scripttest.Write(s.t, path, "#!/bin/sh\necho \""+name+" $*\" >>"+s.log+"\n"+body)
	return path
}

func (s standins) path() string { return "PATH=" + s.dir }

// linux and macOS say which system the stand-in uname says this is.
func (s standins) linux() { s.add("uname", "echo Linux\n") }
func (s standins) macOS() { s.add("uname", "echo Darwin\n") }

// chrome is a stand-in browser for PRINT_CHROME: it writes a PDF to the file it
// is told to print to, then runs after, with its profile in $prof.
func (s standins) chrome(after string) string {
	return "PRINT_CHROME=" + s.add("chrome", `for a; do case $a in --print-to-pdf=*) out=${a#*=} ;; --user-data-dir=*) prof=${a#*=} ;; esac; done
printf '%%PDF stand-in' >"$out"
`+after)
}

// swift is a macOS whose swiftc compiles webkit.swift to a stand-in program,
// which prints to the file it is given and counts three A4 pages in any.
func (s standins) swift() {
	s.macOS()
	program := s.add("program", `case $1 in
  print) printf '%%PDF stand-in' >"$3" ;;
  count) echo '3 pages 595x842 pt' ;;
esac
`)
	s.add("swiftc", `while [ $# -gt 1 ]; do [ "$1" = -o ] && out=$2; shift; done
ln -s `+program+` "$out" && ln -s `+program+`.sh "$out.sh"
`)
}

// pdfinfo is poppler's, saying a PDF has pages pages of size, turned by rot.
func (s standins) pdfinfo(pages int, size string, rot int) {
	s.add("pdfinfo", "printf 'Title:          x\\nPages:          "+strconv.Itoa(pages)+"\\nPage size:      "+size+" pts\\nPage rot:       "+strconv.Itoa(rot)+"\\n'\n")
}

// ran is the logged command lines of the stand-in name.
func (s standins) ran(name string) []string {
	s.t.Helper()
	raw, err := os.ReadFile(s.log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(line, name+" "); ok {
			lines = append(lines, rest)
		}
	}
	return lines
}

// profile is the --user-data-dir the stand-in Chrome was last given.
func (s standins) profile() string {
	s.t.Helper()
	calls := s.ran("chrome")
	if len(calls) > 0 {
		for _, field := range strings.Fields(calls[len(calls)-1]) {
			if dir, ok := strings.CutPrefix(field, "--user-data-dir="); ok {
				return dir
			}
		}
	}
	s.t.Fatalf("Chrome was not given a --user-data-dir: %q", calls)
	return ""
}

// page is a server with a page at /page; every other path is missing.
func page(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body><h1>print</h1></body></html>"))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// closedAddr is the address of a port nothing listens on: listened on and
// closed.
func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// dead waits for every PID in the file pids to be gone, and fails the test
// where one stays. A killed process nobody has waited for counts as gone
// (testload.Running).
func dead(t *testing.T, pids string) {
	t.Helper()
	raw, err := os.ReadFile(pids)
	if err != nil {
		t.Fatal(err)
	}
	giveUp := time.Now().Add(testload.Scale(10 * time.Second))
	for _, field := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 0 {
			t.Fatalf("the stand-in recorded %q, not a PID", field)
		}
		for testload.Running(pid) {
			if time.Now().After(giveUp) {
				t.Fatalf("process %d is still alive", pid)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func realSleep(t *testing.T) string {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep: the watchdog uses it")
	}
	return sleep
}

// loop is shell that runs for a minute, so that a stand-in process the script
// failed to stop does not outlive the suite for long.
func loop(sleep string) string {
	return "i=0; while [ $i -lt 300 ]; do " + sleep + " 0.2; i=$((i+1)); done"
}

// helper is a stand-in browser's line that starts a process naming the profile
// ($prof), as Chrome's helpers do, and leaves it running; $! is its PID.
func helper(sleep string) string {
	return "/bin/sh -c '" + loop(sleep) + "' helper \"$prof\" >/dev/null 2>&1 &\n"
}

// reap kills every PID in the file pids when the test ends, whatever it found:
// what the script under test failed to stop must not be left running.
func reap(t *testing.T, pids string) {
	t.Cleanup(func() {
		raw, err := os.ReadFile(pids)
		if err != nil {
			return
		}
		for _, field := range strings.Fields(string(raw)) {
			if pid, err := strconv.Atoi(field); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
}

func TestPrintIsExecutable(t *testing.T) {
	info, err := os.Stat("print")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Error("contrib/print/print must be executable")
	}
}

// What is wrong with the arguments, the file, the settings, the page or the
// machine is refused with its reason, and no browser or compiler runs.
func TestPrintRefusesBeforeABrowserStarts(t *testing.T) {
	s := page(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out.pdf")
	sub := filepath.Join(dir, "sub")
	nowrite := filepath.Join(dir, "nowrite")
	for d, mode := range map[string]os.FileMode{sub: 0o755, nowrite: 0o555} {
		if err := os.Mkdir(d, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { os.Chmod(nowrite, 0o755) })
	readonly := filepath.Join(dir, "readonly.pdf")
	if err := os.WriteFile(readonly, []byte("old"), 0o444); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.pdf")
	if err := os.Symlink(filepath.Join(dir, "target"), link); err != nil {
		t.Fatal(err)
	}
	url := s.URL + "/page"
	shut := "http://" + closedAddr(t) + "/page"
	for _, c := range []struct {
		name    string
		args    []string
		env     []string
		machine func(standins)
		rc      int
		want    []string
	}{
		{name: "no arguments", rc: 2, want: []string{"print <chrome|webkit> <url> <file>"}},
		{name: "no file", args: []string{"chrome", url}, rc: 2, want: []string{"print <chrome|webkit> <url> <file>"}},
		{name: "a fourth argument", args: []string{"chrome", url, out, "x"}, rc: 2, want: []string{"print <chrome|webkit> <url> <file>"}},
		{name: "an unknown engine", args: []string{"firefox", url, out}, rc: 2, want: []string{"firefox: no such engine"}},
		{name: "a file of this machine", args: []string{"chrome", "file:///etc/hosts", out}, rc: 2, want: []string{"http:// or https://"}},
		{name: "an option to curl", args: []string{"chrome", "-o" + out, out}, rc: 2, want: []string{"http:// or https://"}},
		{name: "an empty file name", args: []string{"chrome", url, ""}, rc: 2, want: []string{"must not be empty"}},
		{name: "a missing directory", args: []string{"chrome", url, filepath.Join(dir, "gone", "out.pdf")}, rc: 1, want: []string{"does not exist"}},
		{name: "a directory", args: []string{"chrome", url, sub}, rc: 1, want: []string{"not a regular file"}},
		{name: "a directory not writable", args: []string{"chrome", url, filepath.Join(nowrite, "out.pdf")}, rc: 1, want: []string{"not writable"}},
		{name: "a file not writable", args: []string{"chrome", url, readonly}, rc: 1, want: []string{"not writable"}},
		{name: "a symbolic link", args: []string{"chrome", url, link}, rc: 1, want: []string{"symbolic link"}},
		{name: "a closed port", args: []string{"chrome", shut, out}, rc: 1, want: []string{shut, "curl"}},
		{name: "a missing page", args: []string{"webkit", s.URL + "/missing", out}, rc: 1, want: []string{"/missing", "404"}},
		{name: "a timeout that is no number", args: []string{"chrome", url, out}, env: []string{"PRINT_TIMEOUT=1m"}, rc: 1, want: []string{"PRINT_TIMEOUT=1m is not a positive number of seconds"}},
		{name: "a timeout of nothing", args: []string{"chrome", url, out}, env: []string{"PRINT_TIMEOUT=0"}, rc: 1, want: []string{"PRINT_TIMEOUT=0 is not"}},
		{name: "an unknown paper", args: []string{"webkit", url, out}, env: []string{"PRINT_PAPER=legal"}, rc: 1, want: []string{"PRINT_PAPER=legal is not a4 or letter"}},
		{name: "an orientation that is neither", args: []string{"webkit", url, out}, env: []string{"PRINT_LANDSCAPE=yes"}, rc: 1, want: []string{"PRINT_LANDSCAPE=yes is not 1"}},
		{name: "a negative margin", args: []string{"webkit", url, out}, env: []string{"PRINT_MARGIN=-1"}, rc: 1, want: []string{"PRINT_MARGIN=-1 is not"}},
		{name: "a margin with two points", args: []string{"webkit", url, out}, env: []string{"PRINT_MARGIN=1.2.3"}, rc: 1, want: []string{"PRINT_MARGIN=1.2.3 is not"}},
		{name: "a paper for Chrome", args: []string{"chrome", url, out}, env: []string{"PRINT_PAPER=a4"}, rc: 1, want: []string{"PRINT_PAPER is webkit's"}},
		{name: "a margin for Chrome", args: []string{"chrome", url, out}, env: []string{"PRINT_MARGIN=36"}, rc: 1, want: []string{"PRINT_MARGIN is webkit's"}},
		{name: "a Chrome that is not there", args: []string{"chrome", url, out}, env: []string{"PRINT_CHROME=" + filepath.Join(dir, "gone")}, rc: 1, want: []string{"PRINT_CHROME=", "not executable"}},
		{name: "webkit on Linux", args: []string{"webkit", url, out}, machine: standins.linux, rc: 1, want: []string{"webkit needs macOS", "Linux"}},
		{name: "webkit without swift", args: []string{"webkit", url, out}, machine: func(s standins) {
			s.macOS()
			os.Remove(filepath.Join(s.dir, "swiftc"))
		}, rc: 1, want: []string{"webkit needs swift"}},
		{name: "webkit with a swiftc that has no developer tools", args: []string{"webkit", url, out}, machine: func(s standins) {
			s.add("xcode-select", "exit 2\n")
		}, rc: 1, want: []string{"webkit needs swift"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := newStandins(t)
			chrome := k.chrome("")
			k.swift()
			if c.machine != nil {
				c.machine(k)
			}
			if (c.name == "a file not writable" || c.name == "a directory not writable") && os.Geteuid() == 0 {
				t.Skip("root writes anywhere")
			}
			r := run(t, c.args, append([]string{k.path(), chrome}, c.env...)...)
			if r.rc != c.rc {
				t.Errorf("print %q: exit %d, %q, want exit %d", c.args, r.rc, r.stderr, c.rc)
			}
			for _, want := range c.want {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("print %q: %q, which lacks %q", c.args, r.stderr, want)
				}
			}
			for _, name := range []string{"chrome", "swiftc", "program"} {
				if calls := k.ran(name); len(calls) > 0 {
					t.Errorf("print %q ran %s: %q", c.args, name, calls)
				}
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("print %q left a PDF at %s: %v", c.args, out, err)
			}
		})
	}
	if raw, err := os.ReadFile(readonly); err != nil || string(raw) != "old" {
		t.Errorf("the refused file is now %q, %v", raw, err)
	}
}

// Chrome is given its flags, the file and a throwaway profile, which is gone
// after the run with any helper that named it. stdout is the one line, and what
// Chrome says goes to stderr. A loopback page prints past a proxy that answers
// nothing.
func TestPrintPassesChromeItsFlags(t *testing.T) {
	s := page(t)
	k := newStandins(t)
	k.linux()
	k.pdfinfo(3, "612 x 792", 0)
	pids := filepath.Join(k.dir, "pids")
	reap(t, pids)
	chrome := k.chrome("echo 'chrome speaks'\n" + helper(realSleep(t)) + "echo $! >" + pids + "\n")
	out := filepath.Join(t.TempDir(), "out.pdf")
	proxy := "http://" + closedAddr(t) // answers nothing
	r := run(t, []string{"chrome", s.URL + "/page", out}, k.path(), chrome, "http_proxy="+proxy, "HTTP_PROXY="+proxy, "no_proxy=example.invalid")
	if r.rc != 0 || r.stdout != "3 pages 612x792 pt\n" || !strings.Contains(r.stderr, "chrome speaks") {
		t.Fatalf("print: exit %d, stdout %q, stderr %q, want the one line, and Chrome's words on stderr", r.rc, r.stdout, r.stderr)
	}
	if raw, err := os.ReadFile(out); err != nil || string(raw) != "%PDF stand-in" {
		t.Errorf("the PDF is %q, %v, want what Chrome wrote", raw, err)
	}
	calls := k.ran("chrome")
	if len(calls) != 1 {
		t.Fatalf("Chrome ran %d times: %q", len(calls), calls)
	}
	args := strings.Fields(calls[0])
	for _, want := range []string{"--headless", "--no-pdf-header-footer", "--print-to-pdf=" + out} {
		if !slices.Contains(args, want) {
			t.Errorf("Chrome was passed %q, which lacks %s", calls[0], want)
		}
	}
	if slices.Contains(args, "--disable-gpu") {
		t.Errorf("Chrome was passed %q, which disables WebGL while printing", calls[0])
	}
	if args[len(args)-1] != s.URL+"/page" {
		t.Errorf("Chrome was passed %q, which does not end in the page", calls[0])
	}
	prof := k.profile()
	if filepath.Dir(prof) != suiteTmp {
		t.Errorf("the profile %s is not in the script's TMPDIR %s", prof, suiteTmp)
	}
	if _, err := os.Stat(prof); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the profile %s is still there: %v", prof, err)
	}
	dead(t, pids)
}

// The page check goes past the proxy for a loopback page alone.
func TestPrintBypassesTheProxyOnlyForLoopback(t *testing.T) {
	for _, c := range []struct{ name, url, host string }{
		{"127.0.0.1", "http://127.0.0.1:9/page", "127.0.0.1"},
		{"behind userinfo", "http://ada@127.1.2.3/page", "127.1.2.3"},
		{"localhost in capitals", "http://LOCALHOST?x=1", "localhost"},
		{"::1", "http://[::1]:9/page", "::1"},
		{"a name that starts as one", "http://127.0.0.1.example/page", ""},
		{"a remote name", "http://example.com/page", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := newStandins(t)
			k.linux()
			k.pdfinfo(1, "612 x 792", 0)
			k.add("curl", "")
			r := run(t, []string{"chrome", c.url, filepath.Join(t.TempDir(), "out.pdf")}, k.path(), k.chrome(""))
			if r.rc != 0 {
				t.Fatalf("print %s: exit %d: %s", c.url, r.rc, r.stderr)
			}
			calls := k.ran("curl")
			if len(calls) != 1 {
				t.Fatalf("curl ran %d times: %q", len(calls), calls)
			}
			host := ""
			fields := strings.Fields(calls[0])
			for i, f := range fields {
				if f == "--noproxy" && i+1 < len(fields) {
					host = fields[i+1]
				}
			}
			if host != c.host {
				t.Errorf("print %s: curl got --noproxy %q, want %q", c.url, host, c.host)
			}
		})
	}
}

// WebKit's program is compiled into the work directory and given the page, the
// file and the settings, and then counts the pages.
func TestPrintPassesWebKitItsSettings(t *testing.T) {
	s := page(t)
	for _, c := range []struct {
		name string
		env  []string
		want string // the paper, the orientation and the margin
	}{
		{"unset", nil, "a4 0 0"},
		{"empty", []string{"PRINT_PAPER=", "PRINT_LANDSCAPE=", "PRINT_MARGIN="}, "a4 0 0"},
		{"set", []string{"PRINT_PAPER=letter", "PRINT_LANDSCAPE=1", "PRINT_MARGIN=36.5"}, "letter 1 36.5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := newStandins(t)
			k.swift()
			out := filepath.Join(t.TempDir(), "out.pdf")
			r := run(t, []string{"webkit", s.URL + "/page", out}, append([]string{k.path()}, c.env...)...)
			if r.rc != 0 || r.stdout != "3 pages 595x842 pt\n" {
				t.Fatalf("print: exit %d, stdout %q, stderr %q", r.rc, r.stdout, r.stderr)
			}
			want := []string{"print " + s.URL + "/page " + out + " " + c.want, "count " + out}
			if calls := k.ran("program"); !slices.Equal(calls, want) {
				t.Errorf("the program was run with %q, want %q", calls, want)
			}
			compiles := k.ran("swiftc")
			if len(compiles) != 1 || !strings.HasSuffix(compiles[0], "/webkit.swift") {
				t.Errorf("swiftc ran with %q, want webkit.swift compiled once", compiles)
			}
		})
	}
}

// PDFKit counts where there is swift, pdfinfo where there is not; with neither
// the PDF is written and the count is refused.
func TestPrintCountsThePages(t *testing.T) {
	s := page(t)
	for _, c := range []struct {
		name    string
		machine func(standins)
		rc      int
		stdout  string
		stderr  string
	}{
		{name: "PDFKit, for Chrome on macOS", machine: standins.swift, stdout: "3 pages 595x842 pt\n"},
		{name: "pdfinfo, on a macOS without swift", machine: func(k standins) {
			k.macOS()
			k.pdfinfo(2, "595.28 x 841.89", 0)
		}, stdout: "2 pages 595x842 pt\n"},
		{name: "pdfinfo, where swiftc cannot compile", machine: func(k standins) {
			k.macOS()
			k.add("swiftc", "echo 'error: no such module'\nexit 1\n")
			k.pdfinfo(2, "612 x 792", 0)
		}, stdout: "2 pages 612x792 pt\n", stderr: "no such module"},
		{name: "pdfinfo, a page turned", machine: func(k standins) {
			k.linux()
			k.pdfinfo(4, "595 x 842", 90)
		}, stdout: "4 pages 842x595 pt\n"},
		{name: "a pdfinfo that says nothing", machine: func(k standins) {
			k.linux()
			k.add("pdfinfo", "exit 1\n")
		}, rc: 1, stderr: "does not say how many pages"},
		{name: "nothing that counts", machine: standins.linux, rc: 1, stderr: "not counted"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := newStandins(t)
			c.machine(k)
			out := filepath.Join(t.TempDir(), "out.pdf")
			r := run(t, []string{"chrome", s.URL + "/page", out}, k.path(), k.chrome(""))
			if r.rc != c.rc || r.stdout != c.stdout || !strings.Contains(r.stderr, c.stderr) {
				t.Errorf("print: exit %d, stdout %q, stderr %q, want exit %d, %q and %q", r.rc, r.stdout, r.stderr, c.rc, c.stdout, c.stderr)
			}
			if raw, err := os.ReadFile(out); err != nil || string(raw) != "%PDF stand-in" {
				t.Errorf("the PDF is %q, %v, want it written however the count goes", raw, err)
			}
		})
	}
}

// A browser that fails or writes nothing is a failed print, and a PDF from an
// earlier run at the file does not make it look otherwise. The watchdog's shell
// can miss a stop signal, or act on it only once its timer has ended; a script
// started with the signals ignored misses them on every run, and still has to say
// what the browser did and not that it ran out of time.
func TestPrintReportsAFailedBrowser(t *testing.T) {
	s := page(t)
	for _, c := range []struct {
		name    string
		browser func(standins) string // the PRINT_CHROME setting
		under   []string              // what starts the script, if not the test itself
		rc      int
		want    string
	}{
		{"an exit status", func(k standins) string { return k.chrome("exit 7\n") }, nil, 7, "chrome failed with exit 7"},
		{"an exit status, its signals ignored", func(k standins) string { return k.chrome("exit 7\n") }, signalsIgnored, 7, "chrome failed with exit 7"},
		{"nothing printed", func(k standins) string { return "PRINT_CHROME=" + k.add("chrome", "") }, nil, 1, "printed nothing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			k := newStandins(t)
			k.linux()
			k.pdfinfo(1, "612 x 792", 0)
			out := filepath.Join(t.TempDir(), "out.pdf")
			if err := os.WriteFile(out, []byte("%PDF stale"), 0o644); err != nil {
				t.Fatal(err)
			}
			r := runUnder(t, c.under, []string{"chrome", s.URL + "/page", out}, k.path(), c.browser(k))
			if r.rc != c.rc || r.stdout != "" || !strings.Contains(r.stderr, c.want) {
				t.Errorf("print: exit %d, stdout %q, stderr %q, want exit %d with %q", r.rc, r.stdout, r.stderr, c.rc, c.want)
			}
		})
	}
}

// A browser past PRINT_TIMEOUT is stopped, and so is a helper that names its
// profile, whether it dies of TERM or, as headless Chrome does, ends with 0 on
// it. The watchdog's clock waits for the stand-in to be ready, so that a loaded
// machine does not stop it before it has started.
func TestPrintStopsABrowserPastItsTimeout(t *testing.T) {
	t.Parallel()
	s := page(t)
	sleep := realSleep(t)
	for _, c := range []struct{ name, top, end string }{
		{"a browser that dies on TERM", "", "exec " + sleep + " 30\n"},
		{"a browser that ends with 0 on TERM", "trap 'exit 0' TERM\n", loop(sleep) + "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			k := newStandins(t)
			k.linux()
			pids := filepath.Join(k.dir, "pids")
			reap(t, pids)
			chrome := k.chrome(c.top + helper(sleep) +
				"echo \"$! $$\" >" + pids + ".new\n" +
				"mv " + pids + ".new " + pids + "\n" +
				"echo 'chrome is warming up'\n" + c.end)
			k.add("sleep", "i=0\nwhile [ ! -e "+pids+" ] && [ \"$i\" -lt 600 ]; do "+sleep+" 0.1; i=$((i+1)); done\nexec "+sleep+" \"$@\"\n")
			r := run(t, []string{"chrome", s.URL + "/page", filepath.Join(t.TempDir(), "out.pdf")}, k.path(), chrome, "PRINT_TIMEOUT=1")
			if r.rc != 1 || !strings.Contains(r.stderr, "chrome did not finish within 1s") || !strings.Contains(r.stderr, "chrome is warming up") {
				t.Errorf("print: exit %d, %q, want the deadline named after what Chrome said", r.rc, r.stderr)
			}
			dead(t, pids)
			if _, err := os.Stat(k.profile()); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the profile is still there: %v", err)
			}
		})
	}
}

// A stop of the script stops the browser with it, even one that ignores TERM,
// and removes the profile. ps says nothing here, so that the sweep finds
// nothing and the stop's own KILL is what ends the browser.
func TestPrintStopsTheBrowserWhenItIsStopped(t *testing.T) {
	t.Parallel()
	s := page(t)
	sleep := realSleep(t)
	k := newStandins(t)
	k.linux()
	k.add("ps", "exit 1\n")
	pids := filepath.Join(k.dir, "pids")
	reap(t, pids)
	chrome := k.chrome("trap '' TERM\necho $$ >" + pids + "\n" + loop(sleep) + "\n")
	ctx, cancel := context.WithTimeout(context.Background(), fuse())
	defer cancel()
	cmd := command(ctx, []string{"chrome", s.URL + "/page", filepath.Join(t.TempDir(), "out.pdf")}, k.path(), chrome)
	said, err := os.Create(filepath.Join(t.TempDir(), "said"))
	if err != nil {
		t.Fatal(err)
	}
	// A file, not a buffer: a buffer's pipe would stay open in the stand-in,
	// and Wait would wait it out instead of returning when the script exits.
	cmd.Stdout, cmd.Stderr = said, said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for giveUp := time.Now().Add(testload.Scale(30 * time.Second)); ; time.Sleep(10 * time.Millisecond) {
		if raw, err := os.ReadFile(pids); err == nil && len(raw) > 0 {
			break
		}
		if time.Now().After(giveUp) {
			t.Fatal("the stand-in Chrome did not start")
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	err = cmd.Wait()
	raw, readErr := os.ReadFile(said.Name())
	if !errors.As(err, &exit) || exit.ExitCode() != 143 || readErr != nil || !strings.Contains(string(raw), "print: stopped by SIGTERM") {
		t.Errorf("a stopped script: %v, %q, want exit 143 and the stopped line", err, raw)
	}
	dead(t, pids)
	if _, err := os.Stat(k.profile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the profile is still there: %v", err)
	}
}

// A stop once the browser has ended signals no browser: its PID is reaped, and
// may be another process's by then. Here the stop finds the script compiling the
// program that counts, and a sleep of 5 would be the grace given a browser.
func TestPrintStoppedAfterTheBrowserSignalsNothing(t *testing.T) {
	t.Parallel()
	s := page(t)
	sleep := realSleep(t)
	k := newStandins(t)
	k.macOS()
	k.add("sleep", "exec "+sleep+" \"$@\"\n")
	compiling, release := filepath.Join(k.dir, "compiling"), filepath.Join(k.dir, "release")
	k.add("swiftc", "touch "+compiling+"\ni=0\nwhile [ ! -e "+release+" ] && [ $i -lt 600 ]; do "+sleep+" 0.1; i=$((i+1)); done\nexit 1\n")
	ctx, cancel := context.WithTimeout(context.Background(), fuse())
	defer cancel()
	cmd := command(ctx, []string{"chrome", s.URL + "/page", filepath.Join(t.TempDir(), "out.pdf")}, k.path(), k.chrome(""))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for giveUp := time.Now().Add(testload.Scale(30 * time.Second)); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(compiling); err == nil {
			break
		}
		if time.Now().After(giveUp) {
			t.Fatal("the script did not come to compile")
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	// The shell runs its trap when the compiler it waits for has ended.
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 143 {
		t.Errorf("a stopped script: %v, want exit 143", err)
	}
	if slept := k.ran("sleep"); slices.Contains(slept, "5") {
		t.Errorf("the stop waited on a browser that had ended: sleep ran with %q", slept)
	}
}

// underLoad reports whether a slow browser is the machine's fault: on a landing
// and on a machine past its cores (testload.Loaded).
func underLoad() bool {
	return os.Getenv("YARDR_LANDING") != "" || testload.Loaded()
}

// The real engines, on a page of their own: Chrome prints at the page's @page
// size and WebKit on the paper given, each counted, and Chrome leaves no
// process behind. Omitted under -short, as contrib/shot's real Chrome is; a
// machine without an engine skips it, and one too loaded, or whose Chrome
// cannot make a display link, skips a print that does not finish in time.
func TestPrintWithTheRealEngines(t *testing.T) {
	if testing.Short() {
		t.Skip("short: the real engines")
	}
	t.Parallel()
	mux := http.NewServeMux()
	for path, body := range map[string]string{
		"/page":  "<style>@page{size:400px 300px;margin:0}p{margin:0}p+p{break-before:page}</style><p>one</p><p>two</p><p>three</p>",
		"/moved": `<meta http-equiv="refresh" content="0; url=/page"><p>moved</p>`,
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!DOCTYPE html>" + body))
		})
	}
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	timeout := "PRINT_TIMEOUT=60"
	if underLoad() {
		timeout = "PRINT_TIMEOUT=10"
	}
	for _, c := range []struct {
		name, engine string
		env          []string
		want         string
	}{
		{"chrome", "chrome", nil, "3 pages 300x225 pt\n"},
		{"webkit on A4", "webkit", nil, "3 pages 595x842 pt\n"},
		{"webkit on landscape Letter", "webkit", []string{"PRINT_PAPER=letter", "PRINT_LANDSCAPE=1"}, "3 pages 792x612 pt\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// A TMPDIR of its own, short enough for Chrome's socket, so that
			// what is left running after it can be told by name.
			tmp, err := os.MkdirTemp(suiteTmp, "real-")
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out.pdf")
			r := run(t, []string{c.engine, s.URL + "/page", out}, append([]string{timeout, "TMPDIR=" + tmp}, c.env...)...)
			switch {
			case strings.Contains(r.stderr, "no headless Chrome") || strings.Contains(r.stderr, "webkit needs"):
				t.Skip(strings.TrimSpace(r.stderr))
			case strings.Contains(r.stderr, "did not finish within") && (underLoad() || strings.Contains(r.stderr, "CVDisplayLinkCreateWithCGDisplay failed")):
				t.Skip("the machine did not let the print finish: " + strings.TrimSpace(r.stderr))
			case c.engine == "chrome" && strings.Contains(r.stderr, "not counted"):
				// Linux without pdfinfo: the PDF is written all the same.
				if raw, err := os.ReadFile(out); err != nil || !bytes.HasPrefix(raw, []byte("%PDF")) {
					t.Errorf("the PDF is %d bytes, %v", len(raw), err)
				}
			case r.rc != 0 || r.stdout != c.want:
				t.Errorf("print %s: exit %d, stdout %q, stderr %q, want %q", c.engine, r.rc, r.stdout, r.stderr, c.want)
			}
			for giveUp := time.Now().Add(testload.Scale(10 * time.Second)); ; time.Sleep(50 * time.Millisecond) {
				list, err := exec.Command("ps", "-A", "-ww", "-o", "args=").Output()
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(list), tmp) {
					break
				}
				if time.Now().After(giveUp) {
					t.Fatalf("processes still name %s:\n%s", tmp, list)
				}
			}
		})
	}
	// What the program does past the script's checks: a port WebKit blocks fails
	// to load (seen on macOS 27) or loads as a blank page with no error (seen on a
	// version not recorded), a margin can leave no page, and a page that moves on
	// is printed once, as it first loaded.
	t.Run("webkit's own program", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath("swiftc"); err != nil {
			t.Skip("no swiftc")
		}
		dir := t.TempDir()
		program, out := filepath.Join(dir, "webkit"), filepath.Join(dir, "out.pdf")
		if said, err := exec.Command("swiftc", "-o", program, "webkit.swift").CombinedOutput(); err != nil {
			t.Skipf("swiftc cannot compile webkit.swift here: %v: %s", err, said)
		}
		webkit := func(args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), fuse())
			defer cancel()
			said, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
			return string(said), err
		}
		for _, c := range []struct{ name, url, margin, want string }{
			{"a blocked port", "http://127.0.0.1:1/x", "0", "WebKit did not load it"},
			{"a margin of the whole page", s.URL + "/page", "400", "leaves nothing of the page"},
		} {
			if said, err := webkit("print", c.url, out, "a4", "0", c.margin); err == nil || !strings.Contains(said, c.want) {
				t.Errorf("%s: %v, %q, want a refusal with %q", c.name, err, said, c.want)
			}
		}
		if said, err := webkit("print", s.URL+"/moved", out, "a4", "0", "0"); err != nil {
			t.Fatalf("a page that moves on: %v: %s", err, said)
		}
		if said, err := webkit("count", out); err != nil || said != "1 pages 595x842 pt\n" {
			t.Errorf("a page that moves on: %v, %q, want the one page it first loaded", err, said)
		}
	})
}
