// The env of a script group: what a line sets before its script in the
// group's cmd, and what it only names, for the apply to ask.

package pack

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// askAPI is the pack API from which a value of Asked is asked: before it,
// the value was text like any other.
const askAPI = 20

// Asked is the value of a script group's env that the line leaves to the
// apply: env: { HOST: ask } names HOST, the apply asks for its value, and the
// group keeps it.
const Asked = "ask"

// envAsk is the field of the question about one asked name, so its id is
// group.<name>.env.<NAME>.
const envAsk = "env."

// envWords are env as the assignment words of a cmd, names sorted: a map has
// no order, and a plan is the same every time it is made. A value is quoted
// as a script's path is, which config.WordEnd reads back.
func envWords(env map[string]string) []string {
	var words []string
	for _, name := range slices.Sorted(maps.Keys(env)) {
		words = append(words, name+"="+shellQuote(env[name]))
	}
	return words
}

// literal is the env whose values the line states.
func (g Group) literal() map[string]string {
	out := maps.Clone(g.Env)
	maps.DeleteFunc(out, func(_, v string) bool { return v == Asked })
	return out
}

// asked are the names the line leaves to the apply, sorted.
func (g Group) asked() []string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(g.Env)) {
		if g.Env[name] == Asked {
			names = append(names, name)
		}
	}
	return names
}

// assigned is the word of assigns that gives name its value, the last one, as
// the shell takes it, or -1.
func assigned(assigns []string, name string) int {
	for i := len(assigns) - 1; i >= 0; i-- {
		if n, _, _ := strings.Cut(assigns[i], "="); n == name {
			return i
		}
	}
	return -1
}

// gives reports whether cmd sets name before its script, to any value: an
// asked value is the yard's once it is there, an expansion as much as a word.
func gives(cmd, name string) bool {
	assigns, _, _ := config.SplitCmd(cmd)
	return assigned(assigns, name) >= 0
}

// setEnv is cmd with the variables before its script as the line sets them:
// each of set has its value, rewritten only where the cmd does not already
// give it that one, those of drop are gone, and every other word stays where
// it is.
func setEnv(cmd string, set map[string]string, drop []string) string {
	assigns, script, _ := config.SplitCmd(cmd)
	words := slices.DeleteFunc(slices.Clone(assigns), func(w string) bool {
		name, _, _ := strings.Cut(w, "=")
		return slices.Contains(drop, name)
	})
	for _, name := range slices.Sorted(maps.Keys(set)) {
		word := name + "=" + shellQuote(set[name])
		switch i := assigned(words, name); {
		case i < 0:
			words = append(words, word)
		default:
			_, value, _ := strings.Cut(words[i], "=")
			if have, ok := shellLiteral(value); !ok || have != set[name] {
				words[i] = word
			}
		}
	}
	if slices.Equal(words, assigns) {
		return cmd
	}
	return strings.TrimSpace(strings.Join(words, " ") + " " + cmd[script:])
}

// AnswerEnv reads --env words, <group>=<NAME>=<value> with the line's name of
// the group, into answers to the plan's questions of asked env values. As
// with --bind, one for a value nobody is asked, a group that has it already
// being kept, answers nothing, so the same command can be run again.
func (p *Plan) AnswerEnv(words []string, answers Answers) error {
	for _, kv := range words {
		group, set, ok := strings.Cut(kv, "=")
		name, v, ok2 := strings.Cut(set, "=")
		if !ok || !ok2 || group == "" || !envName.MatchString(name) {
			return fmt.Errorf("--env %q: want <group>=<NAME>=<value>", kv)
		}
		yard, ok := p.Groups[group]
		if !ok {
			return fmt.Errorf("--env %q: the %s has no group %s (it has: %s)", kv, p.Noun(), group, strings.Join(slices.Sorted(maps.Keys(p.Groups)), ", "))
		}
		id := "group." + yard + "." + envAsk + name
		if slices.ContainsFunc(p.Questions, func(q Question) bool { return q.ID == id }) {
			answers[id] = v
		}
	}
	return nil
}

// SetAsked writes into g's cmd the values of the env the plan asked for o that
// answers give: what Apply writes, and what a card's reading of it holds.
func SetAsked(g *store.Group, o *Object, answers Answers) {
	set := o.answeredEnv(answers)
	if len(set) == 0 {
		return
	}
	cmd, _ := g.Config["cmd"].(string)
	g.Config["cmd"] = setEnv(cmd, set, nil)
}

// AnsweredEnv are the assignment words of the env the plan asked for o that
// answers give, as a card prints them beside the line's own.
func (o *Object) AnsweredEnv(answers Answers) []string { return envWords(o.answeredEnv(answers)) }

// answeredEnv are the asked env values answers give, by name.
func (o *Object) answeredEnv(answers Answers) map[string]string {
	out := map[string]string{}
	prefix := o.Kind + "." + o.Name + "." + envAsk
	for _, id := range o.Asks {
		if name, ok := strings.CutPrefix(id, prefix); ok {
			if v, ok := answers[id]; ok {
				out[name] = v
			}
		}
	}
	return out
}

// envProblems names the answered env values that cannot be set before a
// script: a variable set there is one line of printable text, as a line's env
// is held to be.
func (p *Plan) envProblems(answers Answers) []string {
	var out []string
	for i := range p.Objects {
		set := p.Objects[i].answeredEnv(answers)
		for _, name := range slices.Sorted(maps.Keys(set)) {
			if strings.IndexFunc(set[name], func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
				out = append(out, fmt.Sprintf("%s.%s.env.%s: the value holds a character that is not printable: a variable set before a script is one line of text", p.Objects[i].Kind, p.Objects[i].Name, name))
			}
		}
	}
	return out
}
