package dispatch

import (
	"context"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// A session whose agent sits at its harness's folder-trust dialog with
// answers yardr does not know: the harness renamed them, and the kind's
// file still names the old ones. The runner answers only the dialog the
// file names, so it types nothing, and the session waits there from its
// start: Kimi 2.2.0 renamed 'Trust this folder' to 'Trust and continue'
// and the drift showed only as a plain session_idle, found by the
// yardmaster reading the pane (yardr-k9ew). For a bead the end of the
// session's pane is read anyway, at the start of each idle spell
// (harness.go) and as it turns blocked (reap.go); a crew member's is read
// for this while it is idle or blocked with its first prompt pending
// (crew.go). So a known dialog with none of its known answers raises
// session_harness_dialog at once, with the kind, the installed harness's
// version, and the dialog's lines. Only a session with its first prompt
// still pending is told of: the dialog stands only at a start, and an
// agent's own words about trust later are its own.

// HarnessDialogKey is a handle key: the kind of the session_harness_dialog
// raised in the session's current idle spell, which for a crew member's
// session lasts through blocked too. It is kept on the handle, so a daemon
// that replaces itself does not tell the yardmaster again, and it is taken
// off when the agent is seen doing something.
const HarnessDialogKey = "harness_dialog"

// Versioner is implemented by runners that can say which version of kind's
// harness is installed (the herdr runner, as the kind's file says to ask):
// what a session_harness_dialog names beside the dialog. "" says nothing
// is known.
type Versioner interface {
	HarnessVersion(ctx context.Context, kind string) string
}

// HarnessDialog finds, in the end of a pane, the folder-trust dialog a
// harness of kind drew with none of the answers its file names: the
// dialog's lines, from its mark to the pane's end. ok is false for a kind
// whose file names no dialog, and where one of its answers shows.
func HarnessDialog(kind, tail string) (dialog string, ok bool) {
	h, _ := agents.Lookup(kind)
	if h.Trust == nil {
		return "", false
	}
	t := h.Trust
	lines := strings.Split(tail, "\n")
	mark, answer := -1, false
	for i, l := range lines {
		if mark < 0 && t.ShowsDialog(l) {
			mark = i
		}
		if !answer {
			if a, _ := t.ShowsAnswer(l); a != "" {
				answer = true
			}
		}
	}
	if mark < 0 || answer {
		return "", false
	}
	return strings.TrimSpace(strings.Join(lines[mark:], "\n")), true
}

// harnessDialog raises session_harness_dialog for the session s, found idle or
// blocked, of the harness kind and with data beside what is said of the
// dialog, when tail, the end of its pane, shows its harness's folder-trust
// dialog with none of the answers its file names, once per spell (see
// HarnessDialogKey): the harness renamed its answers and yardr types
// nothing. Only a session with its first prompt still pending is told of.
// Its handle keeps the mark.
func (d *Dispatcher) harnessDialog(ctx context.Context, r Runner, s supervised, kind, tail string, data map[string]any) {
	h := s.handle()
	if h[HarnessDialogKey] != nil || h[store.PendingPrompt] == nil {
		return
	}
	dialog, ok := HarnessDialog(kind, tail)
	if !ok {
		return
	}
	version := ""
	if v, ok := r.(Versioner); ok {
		version = v.HarnessVersion(ctx, kind)
	}
	d.Log.Warn("session's harness drew a dialog yardr does not know", s.logged("kind", kind, "version", version)...)
	data["kind"], data["dialog"], data["tail"], data["hint"] = kind, dialog, tail, dialogHint(kind)
	if version != "" {
		data["version"] = version
	}
	if look := h[PromptLook]; look != nil {
		data[PromptLook] = look
	}
	d.raise(ctx, s, "session_harness_dialog", data)
	d.setHandle(ctx, s, withHandle(h, HarnessDialogKey, kind))
}

// dialogHint is the hint of a session_harness_dialog for kind: what the
// session sits at, and that the kind's file wants the dialog's answers.
func dialogHint(kind string) string {
	known := ""
	if h, _ := agents.Lookup(kind); h.Trust != nil {
		known = " (this yardr answers: '" + strings.Join(h.Trust.Answers, "', '") + "')"
	}
	return "the agent's harness sits at its folder-trust dialog at its start, with answers this yardr " +
		"does not know; yardr typed nothing. The dialog is in dialog, its pane's last lines in tail. " +
		"The harness renamed its answers since harnesses/" + kind + ".yaml was written" + known +
		": add what the dialog shows to its trust.answers. Answer it in its pane meanwhile; " +
		"the session carries on once its prompt arrives"
}

// crewHarnessDialogOver ends the spell a session_harness_dialog was raised
// in: the session's agent is doing something again, so its next dialog is
// told again.
func (d *Dispatcher) crewHarnessDialogOver(ctx context.Context, s *memberSession) {
	if s.st.Handle[HarnessDialogKey] == nil {
		return
	}
	d.setHandle(ctx, s, withoutHandle(s.st.Handle, HarnessDialogKey))
}
