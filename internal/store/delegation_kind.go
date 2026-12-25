package store

import (
	"encoding/json"
	"fmt"
)

// ownLogin says whether a definition's agents run on the machine's own login:
// each of the three keys names another place a login may come from.
func ownLogin(config map[string]any) bool {
	for _, key := range []string{"env_file", "env_command", "login_for"} {
		if _, set := config[key]; set {
			return false
		}
	}
	return true
}

// runsKind says whether the yard runs kind already, on the machine's own
// login: a group of agents, a paused one too, or a crew member, the yardmaster
// among them. except is the one being changed, as a record names it ("group
// builders", "crew member clerk"), which proves nothing of itself.
func (w *wtx) runsKind(kind, except string) (bool, error) {
	runs := false
	look := func(subject, runner string, config map[string]any) error {
		if runs || subject == except || runner != "herdr" || !ownLogin(config) {
			return nil
		}
		has, err := w.kindOf(config)
		runs = has == kind
		return err
	}
	if err := each(w.Tx, bGroups, "", func(_ []byte, g *Group) error { return look("group "+g.Name, g.Runner, g.Config) }); err != nil {
		return false, err
	}
	err := each(w.Tx, bCrew, "", func(_ []byte, r *CrewMember) error { return look("crew member "+r.Name, r.Runner, r.Config) })
	return runs, err
}

// agentDef is what heldKind reads of a group or a crew member: the runner it
// has and its config. A name that stands for nothing has neither.
type agentDef struct {
	Runner string         `json:"runner"`
	Config map[string]any `json:"config"`
}

// heldKind refuses a delegated run that has subject start agents of a kind the
// yard does not run already (runsKind), or start another kind on a login of its
// own, which was given for the kind it had. That yardr knows a kind says
// nothing of whether this yard ever ran it: the first use is the operator's.
// The kind is the one the agents start as, so a default is read on both sides.
func (w *wtx) heldKind(subject string, was, is agentDef) error {
	if is.Runner != "herdr" {
		return nil
	}
	kind, err := w.kindOf(is.Config)
	if err != nil {
		return err
	}
	if was.Runner == "herdr" {
		if had, err := w.kindOf(was.Config); err != nil || had == kind {
			return err
		}
	}
	if !ownLogin(is.Config) {
		return fmt.Errorf("%s: a delegated run gives no kind (%s) to agents with an env_file, env_command or login_for of their own: propose it on a card", subject, kind)
	}
	if runs, err := w.runsKind(kind, subject); err != nil || runs {
		return err
	}
	return fmt.Errorf("%s: no other group or crew member of this yard runs %s on the machine's own login, and a delegated run never starts a kind for the first time: propose it on a card", subject, kind)
}

// packHeldKind is heldKind for one object of a delegated pack's reading: a
// group or a crew member, by the kind its target has against the one that
// stands, so that the run is refused before a file or a record of it is
// written. The writes under the record are held to the same (packGroupWrite,
// packCrewWrite), since a target may leave a new object's kind to its answer.
func (w *wtx) packHeldKind(kind, name, target string) error {
	subject, bucket := "group "+name, bGroups
	switch {
	case target == "":
		return nil
	case kind == "crew":
		subject, bucket = "crew member "+name, bCrew
	case kind != "group":
		return nil
	}
	var was, is agentDef
	if _, err := get(w.Tx, bucket, name, &was); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(target), &is); err != nil {
		return err
	}
	return w.heldKind(subject, was, is)
}
