package herdr

import (
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/runner"
)

// modelFlagRefused is the start backstop for a model no agent is started
// with, refused here, before anything is made. One that starts with a dash
// is refused whatever the kind, since it reads as a flag. Any model is
// refused for a kind whose harness file names neither a model flag nor a
// model environment, instead of appending a --model the program does not
// take and timing out at the pane (issue 41). subject owns the session
// ("group g", "crew member r") and whose names its kind ("the group's
// kind"); cfg is its config, override the bead's metadata.model for a bead
// session and "" for a crew member's, bead the bead's id. A kind with no
// file keeps the runner's --model default, as agentArgs does: only a file
// that names neither refuses. The remedies are the write-time refusals'
// (checkModelName and modelProblems in internal/store): the bead's own
// model, a grandfathered config and a whole write can still reach past
// those.
func modelFlagRefused(subject, whose string, cfg map[string]any, override, bead string) error {
	if model := runner.ModelFor(cfg, override); strings.HasPrefix(model, "-") {
		if override != "" {
			return dispatch.Blocked(fmt.Errorf("%s: bead %s carries model=%s, which is no model name: a word that starts with a dash reads as a flag. Take model off the bead",
				subject, bead, model))
		}
		return dispatch.Blocked(fmt.Errorf("%s: model=%s is no model name: a word that starts with a dash reads as a flag. Change or unset it in its config",
			subject, model))
	}
	kind := agents.Kind(cfg)
	h, ok := agents.Lookup(kind)
	if !ok || h.Flags.Model != "" || h.Flags.ModelEnv != nil {
		return nil
	}
	if runner.ModelFor(cfg, override) == "" {
		return nil
	}
	if override != "" {
		return dispatch.Blocked(fmt.Errorf("%s: bead %s carries model=%s, but %s names no model flag or model environment: its harness file names neither, so the model reaches nowhere. Take model off the bead, or set %s to one that takes it",
			subject, bead, override, kind, whose))
	}
	return dispatch.Blocked(fmt.Errorf("%s: model is for the kinds whose harness file names a model flag or a model environment, and %s is not: its file names neither. Unset model, or set %s to one that takes it",
		subject, kind, whose))
}

// modelEnv is the environment entry that gives an agent of cfg's kind
// its model, where the kind's file names a model environment for it:
// the variable its file names, rendered with the model the bead's
// override or the config names. nil where the kind takes a model by
// flag (or not at all), and where no model is set, as no flag is passed
// then either.
func modelEnv(cfg map[string]any, override string) []string {
	h, ok := agents.Lookup(agents.Kind(cfg))
	if !ok || h.Flags.ModelEnv == nil {
		return nil
	}
	model := runner.ModelFor(cfg, override)
	if model == "" {
		return nil
	}
	return []string{h.Flags.ModelEnv.Entry(model)}
}
