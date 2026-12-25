package cli

// The "No terminal" section of a crew prime: what it says, and which of its
// readings a yard gets.

import (
	"context"

	"yardr.dev/yardr/internal/store"
)

// noTerminalHosted opens the section on a hosted yard, whose people have no
// shell on the machine it runs on.
const noTerminalHosted = "This is a hosted yard. Its people have no terminal and no ssh to the machine it runs on. " +
	"They read mail and answer cards in footplate and the web view, so a command mailed for them to type has nowhere to be typed.\n\n"

// noTerminalOwn opens it on a yard its operator runs. They may well have a
// terminal there; the yard still sends them to none, so that what waits for
// them can be done from whatever they read it on (design yardr-06wz 3.1).
const noTerminalOwn = "This yard sends nobody to a terminal. " +
	"Its people read mail and answer cards in footplate, the web window and `yardr chat`, so no command is mailed for them to type.\n\n"

// noTerminalSupersedes takes back the lines of a role that say otherwise. The
// yardmaster files of yards that exist are their operators' and still say to
// mail a command in a fenced code block. The rule supersedes those lines in so
// many words instead of having them cut out: that covers every role, whoever
// wrote it and whenever.
const noTerminalSupersedes = "This section supersedes every line of your role, or of anything else you read, that has you mail, show or hand a person " +
	"a command to type, paste or run, or sends them to a terminal. That includes the fenced code block for a command no card carries, " +
	"the one for a command that is the operator's alone, the rule that what a person is to run goes in a fenced code block, " +
	"and \"hand the command to the operator\".\n\n"

// noTerminalCardsOnly heads the cards where delegation is off, and
// noTerminalCardsBeside where it is on: there the cards are for the requests
// that need the operator's approval, and the delegated run is a separate way.
const (
	noTerminalCardsOnly   = "Every command for the operator goes as a card, by what it asks of them:\n\n"
	noTerminalCardsBeside = "Requests needing the operator's approval go by card, by what they ask of them:\n\n"
)

const noTerminalCardTypes = "- to approve a yardr command that `yardr bead ask --help` names under `--run`: a run ask (`settings set <key> <value>` is one such command);\n" +
	"- to approve a yardr command that `--run` does not take: a general card, which the yardmaster files (`G:` lines, one word of the command on each);\n" +
	"- to give a credential, a harness login's code, a webhook's signing secret or values for a group's environment: a secret ask (`--secret`, `--secret-login`, `--secret-hook`, `--secret-group`);\n" +
	"- to set up a connector's source: a setup ask, the run ask `connector setup <connector> --crew <name> --preset <preset> --account <source>|new|keep`.\n\n"

// noTerminalDelegated is the paragraph a yard reads where its delegation switch
// is on: the yardmaster's own run of the operator's command is a way beside the
// cards, for a command the operator has already asked for by mail (a group's
// kind, model, effort, dir and worktrees, another crew member's kind, model
// and dir). It names the yardmaster in the third person because the section is
// every crew member's, and the store refuses a delegated run from anyone else.
// The list and its limits are users.md's and what opens a run is the role's
// brief, so the paragraph points at both and copies neither; a yard whose role
// predates the role's section still has the doc, which the binary carries. Its
// last sentence keeps the fallback from claiming a command the list covers.
const noTerminalDelegated = "Delegation is on here, so the cards are not the only way. " +
	"A command on the delegated list that the operator asked for in a local mail to the yardmaster is the yardmaster's to run, " +
	"with no card and no bead filed for one: it cites that mail (`--for <sender> --mail <seq>`), and the yard tells the operator after it ran. " +
	"The list and the limits on each run are in `yardr docs users \"The yardmaster for the operator\"`, " +
	"and what opens one is in the yardmaster's role (Run an operator's command for them). " +
	"The cards stay for what the list leaves out, and a command that neither a card nor the list carries is the case below.\n\n"

// noTerminalMachine names, on a yard that its operator runs, the steps that are
// theirs on the yard's own machine and that no card carries by design (rows 12
// to 15 of design yardr-06wz 2.3), so that nobody files a bead for a card of
// them. On a hosted yard they are the hosting service's.
const noTerminalMachine = "A few steps stay the operator's on the yard's own machine: upgrading, stopping or removing the yard, " +
	"and the settings that say who the operator is, where the yard listens and what it installs. " +
	"Where one is needed, say which step it is and why, and mail no command to type.\n\n"

// noTerminalNoCard and noTerminalNoWay open the fallback, a command nothing
// carries, where delegation is off and on: on, the commands of the delegated
// list have a way beside the cards and are not of it.
const (
	noTerminalNoCard = "A command no card carries is one the yard refuses: neither `--run` nor a general card takes it. "
	noTerminalNoWay  = "A command that neither a card nor the delegated list carries is one the list leaves out and the yard refuses: " +
		"neither `--run` nor a general card takes it. "
)

// noTerminalFallback is what to do with such a command: it is reported and a
// bead is filed, and it is never mailed as text to type, nor filed again as a
// shell line, which the yard does not check and would take.
const noTerminalFallback = "Tell whoever needed it, in plain words, that no card carries it, what it was for and what stays undone. " +
	"File a bead for the yard to grow the card (`yardr bead create`, with the command, what it does and why it is wanted) and give them its id. " +
	"The command itself is never mailed as text to type. " +
	"A command the yard refused is not filed again as a shell line; say what was refused and why."

// noTerminalText is the section for a yard, by whether it is hosted and whether
// its delegation switch reads on.
func noTerminalText(hosted, delegated bool) string {
	opening, machine := noTerminalOwn, noTerminalMachine
	if hosted {
		opening, machine = noTerminalHosted, ""
	}
	cards, delegation, nothing := noTerminalCardsOnly, "", noTerminalNoCard
	if delegated {
		cards, delegation, nothing = noTerminalCardsBeside, noTerminalDelegated, noTerminalNoWay
	}
	return opening + noTerminalSupersedes + cards + noTerminalCardTypes + delegation + machine + nothing + noTerminalFallback
}

// noTerminalSection is the text of the crew prime's No terminal section for
// this yard. The delegation switch is read as the store reads it for a run
// (delegationStep): as set, else as hosted reads, so unset it is on where the
// yard is hosted and off elsewhere. A setting that cannot be read is an error,
// as elsewhere in the prime, never a guess at which yard this is.
func noTerminalSection(ctx context.Context, st store.API) (string, error) {
	all, err := st.Settings(ctx)
	if err != nil {
		return "", err
	}
	hosted := all[store.HostedSetting]
	delegation, set := all[store.DelegationSetting]
	if !set {
		delegation = hosted
	}
	return noTerminalText(hosted == "true", store.DelegationStepOf(delegation) != store.StepOff), nil
}
