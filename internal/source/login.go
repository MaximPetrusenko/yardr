package source

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Verified is where a recipe or fetch was verified from and on which day.
type Verified struct {
	From string `yaml:"from" json:"from"`
	On   string `yaml:"on" json:"on"` // 2006-01-02
}

// LoginRecipe describes a login command that runs on pipes for someone
// without a terminal. Its patterns come from one version of the command.
// If its output changes, a prompt may go unanswered, so Verified records
// where to check the patterns again.
type LoginRecipe struct {
	// Verified is the command the recipe was read from, with the harness's
	// version, and the day it was run.
	Verified Verified `yaml:"verified" json:"verified"`
	// Argv are a harness's login arguments or a connector's program and services.
	Argv []string `yaml:"argv" json:"argv"`
	// Methods are the ways to log in, each the arguments added to Argv for
	// it: what a harness that asks for the method in a menu on its login
	// screen takes as a flag on its login command. With none the command is
	// run as Argv has it.
	Methods []LoginMethod `yaml:"methods" json:"methods,omitempty"`
	// OpenURL is a regular expression a whole line the command prints
	// matches, without the white space around it, when it names the page to
	// sign in on: its one group is the address.
	OpenURL string `yaml:"open_url" json:"open_url"`
	// Code matches, as OpenURL does, the line naming the code to type on that
	// page (a device-code sign-in): its one group is the code. "" for none.
	Code string `yaml:"code" json:"code,omitempty"`
	// Input is a regular expression the line the command waits on matches,
	// which need not have ended: what the page gave the person is typed
	// there, as one line. "" for a login that takes nothing back.
	Input string `yaml:"input" json:"input,omitempty"`

	// Result names the account on a connector's success line. Only the
	// declaration reader sets it. A harness proves its login by a call.
	Result string `yaml:"-" json:"result,omitempty"`

	openURL, code, input, result *regexp.Regexp
}

// LoginMethod is one way to log in: what a person is offered, and the
// arguments the login command takes for it.
type LoginMethod struct {
	Label string   `yaml:"label" json:"label"`
	Args  []string `yaml:"args" json:"args"`
	// Note is what a person has to do before signing in this way, said with
	// the page to sign in on; "" for nothing.
	Note string `yaml:"note" json:"note,omitempty"`
}

// Check finds what r says that a login could not be led by, and compiles
// its patterns.
func (r *LoginRecipe) Check() error {
	if r.Verified.From == "" {
		return fmt.Errorf("verified.from: the command and version this was read from")
	}
	if _, err := time.Parse(time.DateOnly, r.Verified.On); err != nil {
		return fmt.Errorf("verified.on %q is no day (2006-01-02)", r.Verified.On)
	}
	if len(r.Argv) == 0 {
		return fmt.Errorf("no argv: the harness's own interface is no login command")
	}
	seen := map[string]bool{}
	for _, m := range r.Methods {
		if m.Label == "" || len(m.Args) == 0 || seen[m.Label] {
			return fmt.Errorf("methods: one without label or args, or a label twice (%q)", m.Label)
		}
		seen[m.Label] = true
	}
	re, err := regexp.Compile(r.OpenURL)
	if err != nil || r.OpenURL == "" || re.NumSubexp() != 1 {
		return fmt.Errorf("open_url: pattern %q needs one group, the address: %v", r.OpenURL, err)
	}
	r.openURL = re
	if r.Code != "" {
		if r.code, err = regexp.Compile(r.Code); err != nil || r.code.NumSubexp() != 1 {
			return fmt.Errorf("code: pattern %q needs one group, the code: %v", r.Code, err)
		}
	}
	if r.Input != "" {
		if r.input, err = regexp.Compile(r.Input); err != nil {
			return fmt.Errorf("input: pattern %q: %v", r.Input, err)
		}
	}
	if r.Result != "" {
		if r.result, err = regexp.Compile(r.Result); err != nil || r.result.NumSubexp() != 1 {
			return fmt.Errorf("result: pattern %q needs one group, the account: %v", r.Result, err)
		}
	}
	return nil
}

// Method is the method of label, if r has it.
func (r *LoginRecipe) Method(label string) (LoginMethod, bool) {
	for _, m := range r.Methods {
		if m.Label == label {
			return m, true
		}
	}
	return LoginMethod{}, false
}

// Page is the address to sign in on that line names, "" when it names
// none. Only an https address is one: what a program opens for a person is
// never anything else a harness printed.
func (r *LoginRecipe) Page(line string) string {
	m := r.openURL.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return ""
	}
	if u, err := url.Parse(m[1]); err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return m[1]
}

// CodeValue is the code to type on the sign-in page that line names, or "".
func (r *LoginRecipe) CodeValue(line string) string {
	return loginValue(r.code, line)
}

// Account is the account a connector's login names on its result line.
func (r *LoginRecipe) Account(line string) string {
	return loginValue(r.result, line)
}

func loginValue(pattern *regexp.Regexp, line string) string {
	if pattern == nil {
		return ""
	}
	if m := pattern.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
		return m[1]
	}
	return ""
}

// Waits reports whether line is the one the login command takes its input
// on.
func (r *LoginRecipe) Waits(line string) bool {
	return r.input != nil && r.input.MatchString(strings.TrimSpace(line))
}
