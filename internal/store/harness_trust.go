package store

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Trust is one dialog yardr answers itself from a harness file: the text
// that marks it on the pane's screen, the answers that accept it, and the
// mark of the selected answer, as the harness prints them. Folder trust,
// a use-this-API-key confirmation and an onboarding screen share this
// shape. The dialog is answered only when the mark shows, one answer
// shows exactly, and the cursor is seen on that answer
// (internal/runner/herdr/trust.go). An entry with no cursor, an onboarding
// screen with nothing to choose, is answered with Enter alone when its
// mark and one answer show. Move is the key that moves the cursor, "" for
// down: agy's consent screen needs tab. There is one answer per harness
// version that renamed it, as Kimi 2.2.0 did, so its file names both, and one
// mark per wording of the question, since Claude Code has more than one.
// Answers arrive as one string or a list, and the file's old `answer` still
// reads as one. The marks arrive as `dialog`, one string or a list too:
// Dialog is the first, a string as a reader of the JSON has it, and Dialogs
// the rest. Env are entries that let a harness skip folder trust; the runner
// sets their active values only when it is allowed to answer that dialog.
// EnvNames exposes their names without values in JSON. The cursor is the
// dialog's own mark: Kimi's is ❯ though its input mark is ">".
type Trust struct {
	Dialog   string   `yaml:"dialog" json:"dialog"`
	Dialogs  []string `yaml:"-" json:"dialogs,omitempty"`
	Answers  []string `yaml:"answers" json:"answers"`
	Cursor   string   `yaml:"cursor" json:"cursor"`
	Move     string   `yaml:"move" json:"move,omitempty"`
	Env      []string `yaml:"env" json:"-"`
	EnvNames []string `yaml:"-" json:"env,omitempty"`
}

// UnmarshalYAML reads a trust dialog: dialog and answers arrive as one
// string or a list (a question in other words, or a renamed answer, is one
// added line), and the file's old `answer` still reads as one. Both answer
// keys at once is refused, and so is any other key, as the loader's
// KnownFields would.
func (t *Trust) UnmarshalYAML(value *yaml.Node) error {
	var keys map[string]any
	if err := value.Decode(&keys); err != nil {
		return err
	}
	for k := range keys {
		switch k {
		case "dialog", "answer", "answers", "cursor", "move", "env":
		default:
			return fmt.Errorf("field %s not found in type store.Trust", k)
		}
	}
	var raw struct {
		Dialog  any      `yaml:"dialog"`
		Answer  any      `yaml:"answer"`
		Answers any      `yaml:"answers"`
		Cursor  string   `yaml:"cursor"`
		Move    string   `yaml:"move"`
		Env     []string `yaml:"env"`
	}
	if err := value.Decode(&raw); err != nil {
		return err
	}
	marks, err := trustStrings("dialog", raw.Dialog)
	if err != nil {
		return err
	}
	if len(marks) > 0 {
		t.Dialog = marks[0]
	}
	if len(marks) > 1 {
		t.Dialogs = marks[1:]
	}
	answers, err := trustAnswers(raw.Answer, raw.Answers)
	if err != nil {
		return err
	}
	t.Answers, t.Cursor, t.Move, t.Env = answers, raw.Cursor, raw.Move, raw.Env
	return nil
}

// trustAnswers is what a dialog's answer and answers name: one string or a
// list of strings each, the two never together.
func trustAnswers(answer, answers any) ([]string, error) {
	a, err := trustStrings("answers", answer)
	if err != nil {
		return nil, err
	}
	b, err := trustStrings("answers", answers)
	if err != nil {
		return nil, err
	}
	if a != nil && b != nil {
		return nil, fmt.Errorf("trust: answer and answers are the same answers under two names; keep one")
	}
	return append(a, b...), nil
}

// trustStrings is what a key of a trust dialog names: one string or a list of
// strings, nil when the key is not there.
func trustStrings(key string, v any) ([]string, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case string:
		return []string{v}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("trust: %s wants a string or a list of strings", key)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("trust: %s wants a string or a list of strings", key)
	}
}

// ShowsDialog reports whether line, one line of a pane, shows one of t's
// dialog marks: the start of a question, matched at either edge, since what
// follows it wraps wherever the pane wraps. A box's edges are taken off.
func (t Trust) ShowsDialog(line string) bool {
	l := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│"))
	shows := func(mark string) bool { return strings.HasPrefix(l, mark) || strings.HasSuffix(l, mark) }
	return shows(t.Dialog) || slices.ContainsFunc(t.Dialogs, shows)
}

// ShowsAnswer reports whether line is one of t's accepting answers: the
// box's edges and the cursor taken off, the rest exact. selected says the
// cursor is on it: never so for an entry with none, which Enter answers.
func (t Trust) ShowsAnswer(line string) (answer string, selected bool) {
	l := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│"))
	answer = strings.TrimSpace(strings.TrimPrefix(l, t.Cursor))
	if !slices.Contains(t.Answers, answer) {
		return "", false
	}
	return answer, t.Cursor != "" && strings.HasPrefix(l, t.Cursor)
}
