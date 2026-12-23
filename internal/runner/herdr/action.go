package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

const (
	// actionTail is how far back from its end a session file is read for the
	// latest call. A working session's calls stand a few KB apart, and one
	// with none in this much answers nothing rather than an older call.
	actionTail = 1 << 20
	// actionLimit is the most characters of the line a person is shown.
	actionLimit = 120
)

// Action is the latest tool call of the agent of handle's session, in the words
// of actionWords, and the time of the line that holds it. It reads the session
// file alone, found from the handle's kind and session id as Usage finds it:
// herdr is not asked and nothing is remembered. A kind with no action, a handle
// with no id, a file that is not there and a last megabyte with no call are an
// empty text and no error. The time is zero when the line names none that reads.
func (h *Herdr) Action(ctx context.Context, handle map[string]any) (text string, at time.Time, err error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	name, _ := handle[harnessKind].(string)
	kind, _ := agents.Lookup(name)
	id, _ := handle[agentSession].(string)
	if kind.Action == nil || kind.Model == nil || !plainSessionID(id) {
		return "", time.Time{}, nil
	}
	path, err := sessionFile(kind.Model.Pattern(h.agentHome(kind, handle), id))
	if path == "" || err != nil {
		return "", time.Time{}, err
	}
	tail, err := readTail(path, actionTail)
	if err != nil {
		return "", time.Time{}, err
	}
	for end := len(tail); end > 0; {
		start := bytes.LastIndexByte(tail[:end], '\n') + 1
		if text, at, ok := actionIn(*kind.Action, tail[start:end]); ok {
			return text, at, nil
		}
		end = start - 1
	}
	return "", time.Time{}, nil
}

// readTail is the last limit bytes of the file at path from the start of the
// first whole line among them: a line cut at the front is dropped, one that
// starts just there is kept.
func readTail(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	from := max(0, info.Size()-limit)
	if from > 0 {
		from-- // the byte before says whether a line starts at the cut
	}
	tail, err := io.ReadAll(io.NewSectionReader(f, from, info.Size()-from))
	if err != nil || from == 0 {
		return tail, err
	}
	_, tail, _ = bytes.Cut(tail, []byte("\n"))
	return tail, nil
}

// actionIn is what a line of a session file says of the latest call in it. ok
// is false for a line of another type, one that does not read (a half-written
// last line) and one whose calls all say nothing of the work.
func actionIn(src store.ActionSource, line []byte) (text string, at time.Time, ok bool) {
	var v map[string]any
	if json.Unmarshal(line, &v) != nil {
		return "", time.Time{}, false
	}
	typeField := src.TypeField
	if typeField == "" {
		typeField = "type"
	}
	if t, _ := pathValue(v, typeField).(string); !slices.Contains(src.Types, t) {
		return "", time.Time{}, false
	}
	calls, many := pathValue(v, src.Calls).([]any)
	if !many {
		calls = []any{pathValue(v, src.Calls)}
	}
	for _, c := range slices.Backward(calls) {
		// What has no tool's name is no call: the text beside one, or nothing.
		call, _ := c.(map[string]any)
		name, _ := pathValue(call, src.Name).(string)
		if name == "" {
			continue
		}
		if words, ok := actionWords(src, name, pathValue(call, src.Input)); ok {
			return oneLine(words), timeAt(v, src.At), true
		}
	}
	return "", time.Time{}, false
}

// actionWords is what a person is told of one call of the tool name, by the
// first of these it has: the agent's own words, a verb and the base name of the
// file, "Running" and the program's base name, or the tool's own phrase. A tool
// the file does not name is "Working", and nothing of its input is shown. ok is
// false for a call the file passes over.
func actionWords(src store.ActionSource, name string, input any) (words string, ok bool) {
	tool, named := src.Tools[name]
	switch {
	case !named:
		return "Working", true
	case tool.Skip:
		return "", false
	}
	if text, isText := input.(string); isText {
		return textWords(tool, text)
	}
	object, _ := input.(map[string]any)
	for _, k := range src.Words {
		if w := inputString(object, k); oneLine(w) != "" {
			return w, true
		}
	}
	if tool.File != "" {
		if base := baseName(inputString(object, tool.File)); base != "" {
			return tool.Say + " " + base, true
		}
	}
	for _, k := range src.Command {
		if p := program(inputString(object, k)); p != "" {
			return "Running " + p, true
		}
	}
	return tool.Say, true
}

// textWords is what a call whose input is text says, a script or a patch: by
// the first of the tool's patterns that matches, else the tool's own phrase.
func textWords(tool store.ActionTool, text string) (words string, ok bool) {
	for _, m := range tool.Match {
		re, err := regexp.Compile(m.Pattern)
		if err != nil {
			continue // the loader refuses a file with such a pattern
		}
		found := re.FindStringSubmatch(text)
		switch {
		case found == nil:
			continue
		case m.Skip:
			return "", false
		}
		if i := re.SubexpIndex("file"); i >= 0 {
			if base := baseName(found[i]); base != "" {
				return m.Say + " " + base, true
			}
		}
		if i := re.SubexpIndex("command"); i >= 0 {
			if p := program(unescape.Replace(found[i])); p != "" {
				return "Running " + p, true
			}
		}
		return m.Say, true
	}
	return tool.Say, true
}

// unescape reads the escapes of a command held in a script's string literal, so
// that its lines and quotes are the command's own.
var unescape = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t", `\"`, `"`, `\'`, `'`, "\\`", "`")

// inputString is the string at key of a call's input. Antigravity writes each
// value as JSON inside a string, quotes included, so one that is itself a JSON
// string is decoded once.
func inputString(input map[string]any, key string) string {
	s, _ := input[key].(string)
	var inner string
	if strings.HasPrefix(s, `"`) && json.Unmarshal([]byte(s), &inner) == nil {
		return inner
	}
	return s
}

// baseName is the last element of a file's path and never its directory, ""
// for a path that names none.
func baseName(path string) string {
	switch base := filepath.Base(strings.TrimSpace(path)); base {
	case ".", "..", "/":
		return ""
	default:
		return base
	}
}

var (
	// setting is a word that sets a variable for the command after it, which
	// is where a secret would stand.
	setting = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	// programName is a base name shown as a program. What holds a variable, a
	// space or an equals sign is none, so no part of a setting or of an
	// argument can stand for one.
	programName = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.+-]*$`)
	// shellKeywords are the words that start a command of the shell's own, a loop
	// or a test, and name no program.
	shellKeywords = []string{"for", "if", "while", "until", "case", "select", "function", "then", "do", "else", "elif", "fi", "done", "esac", "coproc", "."}
)

// program is the base name of the program a command line runs: the first word
// that sets no variable, past comments, a subshell's opening and time and !.
// "" where the command names no program plainly, a loop or a redirection first,
// say, or a quoting this does not follow. No argument is ever answered.
func program(command string) string {
	// $'...' escapes its own quote, which shellWord does not follow.
	if strings.Contains(command, "$'") {
		return ""
	}
	command = strings.ReplaceAll(command, "\\\n", " ")
	for i := 0; i < len(command); {
		switch c := command[i]; {
		case strings.IndexByte(" \t\r\n;({", c) >= 0:
			i++
		case c == '#':
			if end := strings.IndexByte(command[i:], '\n'); end >= 0 {
				i += end
			} else {
				i = len(command)
			}
		default:
			end := shellWord(command, i)
			if end == i {
				return ""
			}
			word := command[i:end]
			i = end
			// A here-document or a comment in a word's $( ) may hold a bracket
			// or a quote of its own, which would end the word early and put a
			// word of that text where the program stands.
			if strings.Contains(word, "<<") || strings.Contains(word, "#") {
				return ""
			}
			if setting.MatchString(word) || word == "!" || word == "time" {
				continue
			}
			base := filepath.Base(strings.NewReplacer(`"`, "", `'`, "").Replace(word))
			if !programName.MatchString(base) || !strings.ContainsFunc(base, unicode.IsLetter) || slices.Contains(shellKeywords, base) {
				return ""
			}
			return base
		}
	}
	return ""
}

// shellWord is the end of the word of command that starts at i. Quotes,
// $( ), ${ }, backticks and an array's parentheses hold a word together, so no
// part of a setting's value is read as a word of its own.
func shellWord(command string, i int) int {
	var closers []byte
	for start := i; i < len(command); i++ {
		c := command[i]
		var top byte
		if len(closers) > 0 {
			top = closers[len(closers)-1]
		}
		switch {
		case c == '\\' && top != '\'':
			i++
		case len(closers) > 0 && c == top:
			closers = closers[:len(closers)-1]
		case top == '\'':
		case c == '"' || c == '`' || c == '\'' && top != '"':
			closers = append(closers, c)
		case c == '$' && i+1 < len(command) && (command[i+1] == '(' || command[i+1] == '{'):
			i++
			if command[i] == '(' {
				closers = append(closers, ')')
			} else {
				closers = append(closers, '}')
			}
		case c == '(' && (top == ')' || i > start && command[i-1] == '='):
			closers = append(closers, ')')
		case top == 0 && strings.IndexByte(" \t\r\n;&|<>()", c) >= 0:
			return i
		}
	}
	return len(command)
}

// oneLine is s as the one line a person is shown: no control character or mark
// that turns the direction of text, and at most actionLimit characters.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > actionLimit {
		s = strings.TrimSpace(string(r[:actionLimit-1])) + "…"
	}
	return s
}

// pathValue is the value at path, a path of keys joined by dots, in v; nil
// when a step is missing or is not an object.
func pathValue(v map[string]any, path string) any {
	var at any = v
	for _, k := range strings.Split(path, ".") {
		m, ok := at.(map[string]any)
		if !ok {
			return nil
		}
		at = m[k]
	}
	return at
}

// timeAt is the time v holds at path: an RFC 3339 string or a number of Unix
// seconds, in UTC; zero when it holds none that reads.
func timeAt(v map[string]any, path string) time.Time {
	switch at := pathValue(v, path).(type) {
	case string:
		t, _ := time.Parse(time.RFC3339, at)
		return t.UTC()
	case float64:
		return time.Unix(int64(at), 0).UTC()
	}
	return time.Time{}
}
