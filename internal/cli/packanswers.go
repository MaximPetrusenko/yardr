// The flags that answer what an import asks, the answers they and a
// terminal give the plan, and how each question and answer reads.

package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// answerFlags are the flags that answer what an import's plan asks: pack
// apply's and pack check's, registered once here.
type answerFlags struct {
	binds   []string
	members []string
	opens   []string
	calls   []string
	env     []string
}

// register registers the flags that answer what a plan asks, with pack
// apply's value shapes.
func (f *answerFlags) register(c *cobra.Command) {
	c.Flags().StringArrayVar(&f.binds, "bind", nil, "<group>=<kind>[:<model>][,<preset>]: the agent, model and permission preset of a group the yard lacks (one the line says binds_as another takes that one's unless named here); crew:<name>=… for a crew member (repeatable)")
	c.Flags().StringArrayVar(&f.members, "members", nil, "<group>=a,b: the members of a people group the yard lacks; empty for anyone (repeatable)")
	c.Flags().StringArrayVar(&f.opens, "open-threads", nil, "<line's crew member>=acme: let the crew member that takes it open threads in these of the sources the line asks for, and in no other; =none for no (repeatable)")
	c.Flags().StringArrayVar(&f.calls, "calls", nil, "<group>=<source>:read,<call>: let the group's sessions make these of the calls the line asks for of a declared source, and no other; crew:<line's crew member>=… for a crew member; <source>:none for no (repeatable)")
	c.Flags().StringArrayVar(&f.env, "env", nil, "<group>=NAME=value: the value of a variable a script group's env leaves to ask (NAME: ask), where the yard's group does not have it (repeatable)")
}

// packName is the pack's name for the yard's object: its key in names
// (pack name -> yard name).
func packName(names map[string]string, yard string) string {
	for k, v := range names {
		if v == yard {
			return k
		}
	}
	return yard
}

// flagsFor names, for each open question, the flag that answers it: one
// line per flag, to be pasted with its answer filled in.
func flagsFor(p *pack.Plan, open []pack.Question) []string {
	var out []string
	for _, q := range open {
		kind, name, _ := strings.Cut(q.Object, " ")
		var flag string
		switch {
		case q.ID == pack.FlowQuestion:
			flag = "--flow <name>"
		case q.Field == "crew":
			flag = fmt.Sprintf("--crew %s=<crew member>", packName(p.Crew, name))
		case kind == "group" && q.Field == "members":
			flag = fmt.Sprintf("--members %s=<users>", packName(p.Groups, name))
		case kind == "group" && strings.HasPrefix(q.Field, "env."):
			flag = fmt.Sprintf("--env %s=%s=<value>", packName(p.Groups, name), strings.TrimPrefix(q.Field, "env."))
		case kind == "group":
			flag = fmt.Sprintf("--bind %s=<kind>[:<model>]", packName(p.Groups, name))
		case kind == "crew":
			flag = fmt.Sprintf("--bind crew:%s=<kind>[:<model>]", packName(p.Crew, name))
		default:
			flag = q.ID + ": " + q.Ask
		}
		if !slices.Contains(out, flag) {
			out = append(out, flag)
		}
	}
	return out
}

// packAnswers reads --bind, --members and --env into answers to the plan's
// questions, and answers for a group still asked about that it is new. A
// flag must name a group or crew member of the pack; one for an
// object the yard already has answers nothing, since the yard's binding is
// kept, and is not an error, so the same command can be run again. A new
// crew member works in the yard's home, as one made by crew add does.
// With unattended, a new agent whose kind is answered and whose --bind names
// no preset gets its kind's unattended arguments, as yardr init gives them,
// or the yard preset's arguments for its kind where the yard was made with
// one (preset, its permissions_preset): a --bind preset for the one agent
// still wins, since it answers the question first.
func packAnswers(p *pack.Plan, binds, members, env []string, home string, unattended bool, preset string) (pack.Answers, error) {
	answers := pack.Answers{}
	asked := map[string]bool{}
	for _, q := range p.Questions {
		asked[q.ID] = true
		if strings.HasPrefix(q.ID, "crew.") && q.Field == "dir" {
			answers[q.ID] = home
		}
		// Still in the plan, so no group of the yard was named to take it
		// (planImport): the group is new, under the name the plan gives it.
		if _, name, _ := strings.Cut(q.Object, " "); q.Field == "group" {
			answers[q.ID] = name
		}
	}
	set := func(id, v string) {
		if asked[id] {
			answers[id] = v
		}
	}
	for _, kv := range binds {
		name, v, ok := strings.Cut(kv, "=")
		// The preset goes after a comma, not a second colon: a model may
		// have colons of its own (openrouter/…:free).
		v, preset, hasPreset := strings.Cut(v, ",")
		kind, model, _ := strings.Cut(v, ":")
		if !ok || name == "" || kind == "" {
			return nil, fmt.Errorf("--bind %q: want <group>=<kind>[:<model>][,<preset>]", kv)
		}
		obj, names := "group", p.Groups
		rest, is := strings.CutPrefix(name, "crew:")
		if is {
			obj, names, name = "crew", p.Crew, rest
		}
		yard, ok := names[name]
		if !ok {
			return nil, fmt.Errorf("--bind %q: the %s has no %s %s (it has: %s)", kv, p.Noun(), obj, name, strings.Join(sortedKeys(names), ", "))
		}
		set(obj+"."+yard+".kind", kind)
		set(obj+"."+yard+".model", model)
		if hasPreset {
			args, err := presetArgs(kind, preset)
			if err != nil {
				return nil, fmt.Errorf("--bind %q: %w", kv, err)
			}
			set(obj+"."+yard+".args", strings.Join(args, " "))
		}
	}
	for _, kv := range members {
		name, v, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("--members %q: want <group>=a,b", kv)
		}
		yard, ok := p.Groups[name]
		if !ok {
			return nil, fmt.Errorf("--members %q: the %s has no group %s (it has: %s)", kv, p.Noun(), name, strings.Join(sortedKeys(p.Groups), ", "))
		}
		set("group."+yard+".members", v)
	}
	if err := p.AnswerEnv(env, answers); err != nil {
		return nil, err
	}
	if unattended {
		for _, q := range p.Questions {
			kind, bound := answers[strings.TrimSuffix(q.ID, "args")+"kind"]
			if _, done := answers[q.ID]; q.Field == "args" && bound && !done {
				answers[q.ID] = strings.Join(yardArgs(kind, preset), " ")
			}
		}
	}
	return answers, nil
}

// askAnswers asks the plan's open questions, object by object: the agent,
// model and permissions from the lists the group form uses, the members of
// a people group, and the env values a script group asks. The permissions
// start at the yard's preset for the kind (yardArgs), as they start at its
// unattended flags on a yard made without one; what is picked is the agent's
// own and wins for it.
func (a *app) askAnswers(ctx context.Context, st store.API, plan *pack.Plan, answers pack.Answers) error {
	preset, err := yardPreset(ctx, st)
	if err != nil {
		return err
	}
	for _, o := range plan.Objects {
		id := func(field string) string { return o.Kind + "." + o.Name + "." + field }
		open := func(field string) bool {
			_, done := answers[id(field)]
			return slices.Contains(o.Asks, id(field)) && !done
		}
		if open("kind") || open("model") {
			ans := groupAnswers{Kind: or(defaultKind(ctx, st), agents.DefaultKind), For: " for " + kindWord(o.Kind) + " " + o.Name}
			if err := a.agentKindModel(ctx, &ans); err != nil {
				return err
			}
			answers[id("kind")], answers[id("model")] = ans.Kind, ans.Model
		}
		if open("args") {
			ans := groupAnswers{Kind: answers[id("kind")], For: " for " + kindWord(o.Kind) + " " + o.Name}
			ans.PermArgs = yardArgs(ans.Kind, preset)
			if err := a.agentPermissions(&ans); err != nil {
				return err
			}
			answers[id("args")] = strings.Join(ans.PermArgs, " ")
		}
		if open("members") {
			var v string
			if err := ask(huh.NewInput().Title("Members of group " + o.Name).Placeholder("mckean, yardmaster").
				Description("Optional, comma-separated actors (YARDR_ACTOR). If set, only they may advance beads out of this group's stages.").
				Value(&v)); err != nil {
				return err
			}
			answers[id("members")] = v
		}
		for _, q := range o.Asks {
			name, ok := strings.CutPrefix(q, id("env."))
			if _, done := answers[q]; !ok || done {
				continue
			}
			var v string
			if err := ask(huh.NewInput().Title(name + " of group " + o.Name + "'s script").
				Description("The line names this variable and leaves its value to the yard. The group keeps it.").
				Value(&v)); err != nil {
				return err
			}
			answers[q] = v
		}
	}
	return nil
}

// answered prints the answer v to question id as what its object gets, ""
// for an answer that gives it nothing.
func answered(id, v string) string {
	if i := strings.LastIndex(id, ".env."); i >= 0 {
		return "env " + id[i+len(".env."):] + "=" + v
	}
	v = strings.TrimSpace(v)
	switch field := id[strings.LastIndex(id, ".")+1:]; field {
	case "kind":
		return "agent: " + v
	case "model":
		return "model: " + or(v, "the agent's own default")
	case "args":
		return "arguments: " + or(v, "none; its agent stops at every permission prompt")
	case "members":
		return "members: " + or(v, "anyone")
	case "dir":
		return "directory: " + v
	case "group":
		// That no group of the yard takes it is what "create" says.
		return ""
	default:
		return field + ": " + v
	}
}
