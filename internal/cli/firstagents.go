package cli

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"yardr.dev/yardr/internal/agents"
)

// firstAgents are the first agents (the kinds with a known_as) that have no
// need in have, each as missingHarness gives it: not installed, and listed so
// that a setup can ask which of them a person has, with nothing wrong.
func firstAgents(have []need) []need {
	var out []need
	for _, h := range agents.Harnesses {
		if h.KnownAs != "" && !slices.ContainsFunc(have, func(n need) bool { return n.Harness == h.Kind }) {
			n := missingHarness(h.Kind, forNewYard)
			n.Optional, n.listed = true, true
			out = append(out, n)
		}
	}
	return out
}

// missingTag is the tag of the line of a program that is not on PATH: a
// fault, except for a first agent that is only listed to be asked about.
func (n need) missingTag() string {
	if n.listed {
		return tagNote
	}
	return tagFault
}

// unavailableLine is the line under a harness's own that says why it cannot
// be used on this machine.
func (n need) unavailableLine() []docLine {
	if n.Unavailable == "" {
		return nil
	}
	return []docLine{{tagNote, n.Program, n.Unavailable}}
}

// passwordStoreMark is what marks a need whose harness cannot keep its sign-in
// on this machine: one that keeps it in a password store, where there is none,
// is not fetched either. Only a Linux box can be without one (a Mac has its
// keychain), and only a home with no yard (noYard) is told, where a person is
// about to sign in. The session bus is asked once, and only about such a
// harness.
func passwordStoreMark(ctx context.Context, noYard bool) func(*need) {
	hasStore := sync.OnceValue(func() bool { return secretService(ctx) })
	return func(n *need) {
		if h, _ := agents.Lookup(n.Harness); noYard && goos == "linux" && h.NeedsPasswordStore && !hasStore() {
			n.Unavailable = fmt.Sprintf("%s keeps its sign-in in the computer's password store, and this computer has none.", or(n.KnownAs, n.Label))
			n.Fetch = nil
		}
	}
}

// secretsName is the bus name of the Secret Service, the password store of a
// Linux desktop (GNOME Keyring, KWallet) that programs ask for their secrets.
const secretsName = "org.freedesktop.secrets"

// secretService is whether anything on the session bus provides the Secret
// Service, running now or started when it is asked for; tests replace it. It
// is given the time a harness gets for its version. A machine with no session
// bus, or no busctl to ask it with, has none that yardr can name.
var secretService = func(ctx context.Context) bool {
	path, err := lookPath("busctl")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--user", "--no-legend", "list", "--acquired", "--activatable")
	ownGroup(cmd)
	out, err := cmd.Output()
	// A name a line, first on it.
	return err == nil && slices.ContainsFunc(strings.Split(string(out), "\n"), func(l string) bool {
		f := strings.Fields(l)
		return len(f) > 0 && f[0] == secretsName
	})
}
