package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/runner/herdr"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// loginTimeout is how long a login a program leads may take, from the start
// of the harness's login command to its end: a person signs in on a web
// page meanwhile. A login nobody finishes ends then, and with it the port
// the command listens on. Tests shorten it.
var loginTimeout = 15 * time.Minute

// loginInputTimeout is how long one input of a led login waits for its
// answer through a secret ask: a person reads the ask and types where
// nothing shows it meanwhile. An input nobody answers ends the login then,
// with a JSON error. Tests shorten it.
var loginInputTimeout = 10 * time.Minute

// The needs of a login a program leads (loginNeed.Need).
const (
	needChoose  = "choose"
	needOpenURL = "open_url"
	needInput   = "input"
	needConfirm = "confirm"
)

// loginNeed is one line of a led login: what the login needs
// of the person next, for the program that leads it to show.
type loginNeed struct {
	Need string `json:"need"` // choose open_url input confirm
	// Text is the question, for choose and confirm, and the line the
	// command waits on, for input.
	Text string `json:"text,omitempty"`
	// Options are the methods to choose from, by their labels.
	Options []string `json:"options,omitempty"`
	// URL is the page to sign in on: always an https address.
	URL string `json:"url,omitempty"`
	// Code is a one-time code shown by a device-code login for the person
	// to enter on the page on a paired device.
	Code string `json:"code,omitempty"`
	// Note is what the person has to do before signing in on the page, as the
	// method chosen says it.
	Note string `json:"note,omitempty"`
	// Secret says of an input that it is kept nowhere: yardr passes it to
	// the command and writes it down in no place, and so must its asker.
	Secret bool `json:"secret,omitempty"`
	// Login is the reference the input waits under in the yard: a secret
	// ask naming it (`yardr bead ask --secret-login`) answers this input,
	// and the value is handed to the login and kept nowhere. Absent where
	// the yard has none to wait in: the input is answered on stdin alone.
	Login string `json:"login,omitempty"`
}

// loginAnswer is one line a program answers with: the one field of the need
// it answers.
type loginAnswer struct {
	Choose  *string `json:"choose"`
	Input   *string `json:"input"`
	Confirm *bool   `json:"confirm"`
	// err is a line that is no answer.
	err error
}

// loginSecrets are values private to a led login: inputs yardr passed to the
// command and device codes it relays. A program may echo one in a prompt or
// an error; neither is a line yardr should repeat.
type loginSecrets struct {
	mu     sync.RWMutex
	values []string
}

func (s *loginSecrets) add(value string) {
	if value == "" {
		return
	}
	s.mu.Lock()
	s.values = append(s.values, value)
	s.mu.Unlock()
}

func (s *loginSecrets) redact(text string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, value := range s.values {
		text = strings.ReplaceAll(text, value, "[redacted]")
	}
	return text
}

// loginDone is the last line of a login that was made.
type loginDone struct {
	Done bool   `json:"done"`
	Kind string `json:"kind"`
	// Proved is whether one real call to the harness answered: the
	// harness's own login command ending well is not that (see
	// tryHarnessCall).
	Proved bool `json:"proved"`
	// Try is what the call came to, or why it was not made.
	Try tryCheck `json:"try"`
}

func (a *app) harnessLoginCmd() *cobra.Command {
	var group string
	cmd := &cobra.Command{
		Use: "login <kind>", Short: "Lead a harness's login for a program, as JSON lines (--json)", Args: cobra.ExactArgs(1),
		Long: `A person logs a harness in on a card: a program (the yardmaster, or a
window such as footplate) leads the login with --json, and asks for what the
sign-in page shows with yardr bead ask --secret-login. A user's own login is
a card of its own, yardr user login. A person in a terminal can run the
harness's own login instead.

With --json yardr runs the harness's own login command, as the kind's file
has it (login_recipe; yardr harness show <kind>), on pipes it holds, and
prints what the login needs next, one JSON object a line:

  {"need":"choose","text":"...","options":["...","..."]}   answered {"choose":"<an option>"}
  {"need":"open_url","url":"https://..."}                  the page to sign in on; no answer
  {"need":"input","text":"...","secret":true}              answered {"input":"<what the page gave>"}
  {"need":"confirm","text":"..."}                          answered {"confirm":true} or false
  {"done":true,"kind":"claude","proved":true,"try":{...}}  the end

The answers are read from stdin, one JSON object a line. Where the yard
runs, an input also waits under the reference its need names as login: a
secret ask naming it (yardr bead ask --secret-login) answers the input the
same way, for a person with no stdin to the leader, and the value is handed
to the login and kept nowhere. The wait is the login of the user the
--group carries (its login_for), or the operator's without one, and an ask
for another user's login is refused when it is given (--as <user> asks for
a person's own). The harness opens
the sign-in page itself where it can, and a login made there ends the run
with no input given. Once the login command has ended well, confirm asks
whether to make the one real call yardr doctor --try makes, for this kind
only: it costs a model call, so it is made on a true only, and "proved" says
whether it answered. A login that fails ends with {"error":"..."} and
status 1; so does stdin closing before the login has ended, which stops the
login command. What is put in is passed to the harness and kept nowhere.

Without --json it names the card and what to run in a terminal. Only a kind
whose file has a recipe is led: the recipe is read from what one version of the harness
printed, and may stop matching when the harness prints something else.

With --group the login is led with that group's env: its env_file is read
as the runner reads it for the group's sessions, and the login command and
the proving call run with its entries joined, so the login lands in the
folder the group's env names (CLAUDE_CONFIG_DIR for Claude Code). A kind
with no recipe is logged in in a terminal with the group's env set
instead. A login made for a group sits in a folder on this machine, which
whoever runs the machine can read: bringing a subscription trusts the
operator the way the machine's own login does.`,
		Example: `  yardr harness login claude          # what to run in a terminal
  yardr harness login claude --json   # for a program: needs on stdout, answers on stdin
  yardr harness login claude --group hal-builders --json   # into that group's folder`,
		RunE: func(c *cobra.Command, args []string) error {
			h, ok := agents.Lookup(args[0])
			if !ok {
				if !agents.IsKind(args[0]) {
					return fmt.Errorf("%s is no harness kind; herdr starts: %s", args[0], strings.Join(agents.Kinds(), ", "))
				}
				h.Kind, h.Label = args[0], args[0]
			}
			var env []string
			var file string
			if group != "" {
				st, err := a.store(c.Context())
				if err != nil {
					return err
				}
				if env, file, err = groupLoginEnv(c.Context(), st, group); err != nil {
					return err
				}
			}
			exe := agents.Executable(h.Kind)
			if !a.json {
				if r := h.LoginRecipe; r == nil {
					if group != "" {
						fmt.Fprintf(c.OutOrStdout(), "yardr knows no login command of %s: log it in in a terminal with group %s's env set (%s).\n", h.Label, group, file)
					} else {
						fmt.Fprintf(c.OutOrStdout(), "yardr knows no login command of %s: start %s in a terminal and log in on its own screen.\n", h.Label, exe)
					}
				} else {
					fmt.Fprintf(c.OutOrStdout(), "Ask the yardmaster to lead the login of %s: it runs yardr harness login %s --json and asks for what the page shows on a card (--secret-login). A user's own login is a user login card.\n", h.Label, h.Kind)
					fmt.Fprintf(c.OutOrStdout(), "Or log it in with its own command, in a terminal:\n  %s %s\n", exe, strings.Join(r.Argv, " "))
					if group != "" {
						fmt.Fprintf(c.OutOrStdout(), "With --group %s the same login is led with that group's env, so it lands in the folder its env names.\n", group)
					}
				}
				return nil
			}
			if h.LoginRecipe == nil {
				if group != "" {
					return fmt.Errorf("yardr has no login recipe for %s: log it in in a terminal with group %s's env set (%s)", h.Kind, group, file)
				}
				return fmt.Errorf("yardr has no login recipe for %s: it is logged in in a terminal, on its own screen", h.Kind)
			}
			path, err := lookPath(exe)
			if err != nil {
				return fmt.Errorf("%s is not on PATH, so there is nothing to log in: %s", exe, agents.InstallHint(h.Kind))
			}
			// The yard an input waits in, for a person with no stdin to the
			// leader: the store looked up for the group, or handed in. A
			// login led with none waits on stdin alone, and leading one
			// makes none: without a store file there is nothing to connect
			// to, and a server that does not answer leaves stdin to lead.
			loginSt := a.st
			if loginSt == nil {
				if cfg, err := a.config(); err == nil {
					if _, err := os.Stat(cfg.DBPath()); err == nil {
						loginSt, _ = a.store(c.Context())
					}
				}
			}
			return leadLogin(c.Context(), h, path, a.stdin, c.OutOrStdout(), env, group, loginSt)
		},
	}
	cmd.Flags().StringVar(&group, "group", "", "lead the login with the group's env, so it lands in that group's folder")
	return cmd
}

// loginSecretResult is what one input's wait in the yard came to: the value
// a secret ask gave it, or why there is none.
type loginSecretResult struct {
	id    string
	value string
	err   error
}

// newLoginID is the reference one input waits under: the kind, and enough
// of the random to never meet another wait's.
func newLoginID(kind string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return kind + "-" + hex.EncodeToString(b[:])
}

// leadLogin keeps the harness's environment and proving call together. A
// connector gets only its declaration's command environment and names the
// account itself when it succeeds.
//
// With no group's env the login lands in this process's own home, so once it
// is made the harness's first start is marked done there, as the daemon
// marks it for a login it leads (herdr.MarkOnboarded): a person, or a
// program for them, may lead this one before a daemon runs, and the sessions
// that start on it would draw the first-start screens. With a group's env it
// lands in the folder that env names, which MarkOnboarded does not write.
func leadLogin(ctx context.Context, h store.Harness, path string, in io.Reader, out io.Writer, env []string, group string, st store.API) error {
	p := loginProgram{name: h.Kind, label: h.Label, recipe: h.LoginRecipe,
		path: path, program: agents.Executable(h.Kind), args: h.LoginRecipe.Argv,
		prove: func() tryCheck { return tryHarnessCall(ctx, h.Kind, path, env) }}
	if env != nil {
		p.env = append(os.Environ(), env...)
	} else {
		p.made = func() { (&herdr.Herdr{}).MarkOnboarded(ctx, h.Kind) }
	}
	return p.lead(ctx, in, out, group, st)
}

type loginProgram struct {
	name, label   string
	recipe        *source.LoginRecipe
	path, program string // executable path and the name shown on failure
	args, env     []string
	made          func()          // called once the login command has ended well, when set
	prove         func() tryCheck // only a harness asks to prove its login
}

// lead runs the login on pipes and says each need as one JSON line. An
// answer can come too late, since a login may end in the browser while
// the person types.
//
// With st, each input also waits in the yard under the reference its need
// names: a secret ask naming it answers the input as a stdin answer does,
// for a person with no stdin to the leader. The wait is registered for group
// ("" for the machine's own login), and the yard says whose login that is: an
// ask of any other user is refused when it is given. An input answered on
// stdin leaves its wait, and one answered through the yard leaves stdin's; an
// input neither answers within loginInputTimeout ends the login. With none
// the login is led on stdin alone.
func (p loginProgram) lead(ctx context.Context, in io.Reader, out io.Writer, group string, st store.API) error {
	r := p.recipe
	enc := json.NewEncoder(out)
	// An address is printed as it is, not with its & written as \u0026.
	enc.SetEscapeHTML(false)
	// A page from the stdout reader can arrive while the loop is
	// announcing an input. Each need must still be one whole line.
	var mu sync.Mutex
	say := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(v)
	}

	over := make(chan struct{})
	defer close(over)
	answers := make(chan loginAnswer)
	go func() {
		defer close(answers)
		lines := bufio.NewScanner(in)
		for lines.Scan() {
			var ans loginAnswer
			if strings.TrimSpace(lines.Text()) == "" {
				continue
			}
			// The line is not repeated in the error: it may be the code.
			if err := json.Unmarshal(lines.Bytes(), &ans); err != nil {
				ans = loginAnswer{err: fmt.Errorf("an answer is one JSON object a line, and a line on stdin was none")}
			}
			select {
			case answers <- ans:
			case <-over:
				return
			}
		}
	}()

	args := slices.Clone(p.args)
	// note is what the method chosen asks of the person first.
	note := ""
	if len(r.Methods) > 0 {
		var labels []string
		for _, m := range r.Methods {
			labels = append(labels, m.Label)
		}
		say(loginNeed{Need: needChoose, Text: "How do you log in to " + p.label + "?", Options: labels})
		var label string
		for chosen := false; !chosen; {
			ans, ok := <-answers
			switch {
			case !ok:
				return fmt.Errorf("stdin was closed before a login method was chosen: the login is led by answers on stdin, a JSON object a line, and nothing was started")
			case ans.err != nil:
				return ans.err
			case ans.Choose != nil:
				label, chosen = *ans.Choose, true
			}
		}
		m, ok := r.Method(label)
		if !ok {
			return fmt.Errorf("%q is no login method of %s: %s", label, p.name, strings.Join(labels, ", "))
		}
		args, note = append(args, m.Args...), m.Note
	}

	// In an empty directory of its own, as the one real call is: a login
	// is nobody's project's.
	dir, err := os.MkdirTemp("", "yardr-login")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	loginCtx, stop := context.WithTimeout(ctx, loginTimeout)
	defer stop()
	cmd := exec.CommandContext(loginCtx, p.path, args...)
	cmd.Dir = dir
	cmd.Env = p.env
	ownGroup(cmd)
	typed, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// Why a login failed is on stderr; a harness that says it on stdout is
	// read there.
	var printed, errs lockedBuffer
	secrets := &loginSecrets{}
	// prompts are the lines the login command waits on, as its screen
	// reads them: the loop below says each as the input need, with the
	// reference it waits under where the yard has one.
	prompts := make(chan string, 4)
	screen := &loginScreen{recipe: r, note: note, say: say, secrets: secrets, prompts: prompts, over: loginCtx.Done()}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(screen, &printed), &errs
	command := strings.Join(append([]string{p.program}, args...), " ")
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", command, err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	// halt stops the login command, its whole process group, and waits for
	// it: nothing of it is left listening. It returns how the command
	// ended, nil for one that had ended well by itself.
	halt := func() error { stop(); return <-ended }
	given := make(chan loginSecretResult, 4)
	waiting, leave := "", func() {}
	for running := true; running; {
		select {
		case err = <-ended:
			running = false
		case ans, ok := <-answers:
			switch {
			case !ok:
				if halt() != nil {
					return fmt.Errorf("stdin was closed before %s ended: the login was stopped", command)
				}
				running = false
			case ans.err != nil:
				_ = halt()
				return ans.err
			case ans.Input != nil:
				line := strings.TrimSpace(*ans.Input)
				if strings.ContainsAny(line, "\r\n") {
					_ = halt()
					return fmt.Errorf("an input is one line, and the one given had several: the login was stopped")
				}
				// Answered on stdin: its wait, if it still waits, is left,
				// and what it may still hand over is passed by as a wait
				// that is over.
				leave()
				waiting, leave = "", func() {}
				// A command that ended meanwhile takes nothing: its end is
				// read next.
				secrets.add(line)
				_, _ = io.WriteString(typed, line+"\n")
			}
		case text := <-prompts:
			if st == nil {
				say(loginNeed{Need: needInput, Text: text, Secret: true})
				break
			}
			// A prompt past one still waiting supersedes it: the command
			// waits on this line now.
			leave()
			id := newLoginID(p.name)
			waitCtx, stopWait := context.WithTimeout(loginCtx, loginInputTimeout)
			readyCtx, stopReady := context.WithCancel(waitCtx)
			waiting, leave = id, func() { stopReady(); stopWait() }
			go func() {
				value, err := st.LoginWait(waitCtx, id, group)
				select {
				case given <- loginSecretResult{id: id, value: value, err: err}:
				case <-over:
				}
				if err != nil {
					stopReady()
				}
			}()
			if err := st.LoginWaitReady(readyCtx, id); err != nil {
				stopWait()
				stopReady()
				_ = halt()
				select {
				case res := <-given:
					if res.id == id && res.err != nil && !errors.Is(res.err, context.Canceled) {
						err = res.err
					}
				default:
				}
				if errors.Is(err, context.DeadlineExceeded) {
					return fmt.Errorf("no input was given within %s: the login was stopped", loginInputTimeout)
				}
				return fmt.Errorf("registering the login's input wait: %v: the login was stopped", err)
			}
			say(loginNeed{Need: needInput, Text: text, Secret: true, Login: id})
		case res := <-given:
			if res.id != waiting {
				// A wait that is over: answered on stdin, or superseded.
				break
			}
			switch {
			case errors.Is(res.err, context.Canceled):
				// The login as a whole ended first: its end is read next.
				break
			case res.err != nil:
				_ = halt()
				if errors.Is(res.err, context.DeadlineExceeded) {
					return fmt.Errorf("no input was given within %s: the login was stopped", loginInputTimeout)
				}
				return fmt.Errorf("waiting for the login's input: %v: the login was stopped", res.err)
			default:
				line := strings.TrimSpace(res.value)
				if strings.ContainsAny(line, "\r\n") {
					_ = halt()
					return fmt.Errorf("an input is one line, and the one given had several: the login was stopped")
				}
				leave()
				waiting, leave = "", func() {}
				// As a stdin answer: to the command, and nowhere printed.
				secrets.add(line)
				_, _ = io.WriteString(typed, line+"\n")
			}
		}
	}
	leave()
	// The command's output was all read before Wait returned, so a prompt it
	// printed just before it ended is queued on prompts by now. The loop may
	// have taken the end first, since select picks at random between two
	// ready cases. Say the queued prompts here, in the order printed and
	// ahead of the end. They get no wait in the yard, because the command
	// that asked is gone and nothing can take an input.
	for queued := true; queued; {
		select {
		case text := <-prompts:
			say(loginNeed{Need: needInput, Text: text, Secret: true})
		default:
			queued = false
		}
	}
	switch {
	case err == nil:
	case errors.Is(loginCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return fmt.Errorf("%s did not end within %s: the login was stopped", command, loginTimeout)
	default:
		said := lastLines(secrets.redact(errs.String()), 3)
		if said == "" {
			said = lastLines(secrets.redact(printed.String()), 3)
		}
		return fmt.Errorf("%s: %v: %s", command, err, said)
	}

	// Before anything more is said: whatever the answer to the check is, and
	// before a program that leads reads done and starts the yard.
	if p.made != nil {
		p.made()
	}

	if p.prove == nil {
		// Wait has joined the stdout reader. Its last line may have
		// ended at EOF instead of a newline.
		screen.readAccount()
		if screen.account == "" || secrets.redact(screen.account) != screen.account {
			return fmt.Errorf("%s ended without naming an account", command)
		}
		say(map[string]any{"done": true, "connector": p.name, "account": screen.account})
		return nil
	}

	say(loginNeed{Need: needConfirm, Text: fmt.Sprintf("Check that %s answers? That makes one real call to it, which costs a model call on your account with it.", p.label)})
	try := tryCheck{State: tryNotTried, Output: "stdin was closed before the check was answered"}
	for ans := range answers {
		if ans.err != nil {
			return ans.err
		}
		if ans.Confirm == nil {
			continue
		}
		if try.Output = "the check was declined"; *ans.Confirm {
			try = p.prove()
		}
		break
	}
	say(loginDone{Done: true, Kind: p.name, Proved: try.State == tryOK, Try: try})
	if try.State != tryOK && try.State != tryNotTried {
		return errCheckFailed
	}
	return nil
}

// loginScreen reads what a login command prints, as it comes, for the lines
// its recipe names: an address is said as a need, and the line the command
// waits on is handed to the loop on prompts, which says it as the input
// need once the wait is registered. Only the command's stdout is written
// here, by one goroutine, and Wait joins it before the result is read.
type loginScreen struct {
	recipe *source.LoginRecipe
	// note goes with each page said: what to do before signing in on it.
	note    string
	say     func(any)
	secrets *loginSecrets
	// prompts carries the lines the command waits on to the loop; over ends
	// the handing when the run is over.
	prompts chan<- string
	over    <-chan struct{}
	// account is the last result the program reported.
	account string
	// line is the line being printed, which has not ended.
	line []byte
	// waits is whether line was said as the one the command waits on.
	waits bool
	// pages are the addresses that were said.
	pages []string
	// codes are the paired-device codes that were said.
	codes []string
	// opened are the pages said with their code together.
	opened []string
}

// loginLineMax is as much of one line as is read: an address is far
// shorter.
const loginLineMax = 16 << 10

func (s *loginScreen) Write(p []byte) (int, error) {
	for _, b := range p {
		if b != '\n' {
			if len(s.line) < loginLineMax {
				s.line = append(s.line, b)
			}
			continue
		}
		// An address is read from a whole line only: a line still being
		// printed may hold half of it.
		s.readAccount()
		line := s.text()
		if page := s.recipe.Page(line); page != "" && !slices.Contains(s.pages, page) {
			s.pages = append(s.pages, page)
		}
		// A device code is passed on in the clear. Never take an echo
		// of a previous input for the code to show.
		if code := s.recipe.CodeValue(line); code != "" && !slices.Contains(s.codes, code) && s.secrets.redact(code) == code {
			s.codes = append(s.codes, code)
			s.secrets.add(code)
		}
		for _, page := range s.pages {
			if slices.Contains(s.opened, page) {
				continue
			}
			code := ""
			if s.recipe.Code != "" {
				if len(s.codes) == 0 {
					continue
				}
				code = s.codes[0]
			}
			s.opened = append(s.opened, page)
			s.say(loginNeed{Need: needOpenURL, URL: s.secrets.redact(page), Code: code, Note: s.note})
		}
		s.wait()
		s.line, s.waits = s.line[:0], false
	}
	// The line the command waits on does not end: it is a prompt.
	s.wait()
	return len(p), nil
}

// text is the line being printed, as a person reads it: a program may colour
// its lines on a pipe too, and a recipe's patterns match what is seen. It is
// the collected line that is stripped and not the bytes as they come, since a
// write may cut an escape sequence in two.
func (s *loginScreen) text() string { return ansi.Strip(string(s.line)) }

func (s *loginScreen) readAccount() {
	if len(s.line) > 0 {
		if account := s.recipe.Account(s.text()); account != "" {
			s.account = account
		}
	}
}

// wait hands the line being printed, once, to the loop as the one the
// command waits on.
func (s *loginScreen) wait() {
	if line := s.text(); !s.waits && s.recipe.Waits(line) {
		s.waits = true
		text := s.secrets.redact(lastLines(line, 1))
		select {
		case s.prompts <- text:
		case <-s.over:
		}
	}
}
