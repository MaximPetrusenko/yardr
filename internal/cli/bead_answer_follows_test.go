package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// yardr bead ask --follows files a run ask under its lead, and yardr bead
// answer --approve shows the lead's command and each follow-on whole and
// numbered before it approves: at a terminal, with the ask's number typed
// back, it runs the three in order; without one it approves nothing.
func beadAnswerApprovesFollowOns(t *testing.T) {
	y, b := runYardCLI(t, "mac", airyKey(t))
	ask := func(command string, more ...string) uint64 {
		t.Helper()
		out, err := y.as(t, "yardmaster", append([]string{"ask", b.ID, "Change it?", "--context", "the work needs it.", "--run", command}, more...)...)
		if err != nil {
			t.Fatal(err)
		}
		var seq uint64
		if _, err := fmt.Sscanf(out, "ask %d on", &seq); err != nil {
			t.Fatalf("bead ask printed %q: %v", out, err)
		}
		return seq
	}
	lead := ask("settings set max_sessions 30")
	ask("settings set backup_keep 9", "--follows", fmt.Sprint(lead))
	ask("user add jan", "--follows", fmt.Sprint(lead))
	for _, c := range []struct{ arg, want string }{
		{"x", `--follows "x": want <ask>[:<option>]`},
		{fmt.Sprint(lead) + ":0", "want <ask>[:<option>]"},
		{fmt.Sprint(lead) + ":1", "is a command and has no options"},
	} {
		if _, err := y.as(t, "yardmaster", "ask", b.ID, "Change it?", "--context", "the work needs it.", "--run", "settings set name other", "--follows", c.arg); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--follows %s = %v, want %q", c.arg, err, c.want)
		}
	}
	if _, err := y.as(t, "yardmaster", "ask", b.ID, "Change it?", "--context", "the work needs it.", "--follows", fmt.Sprint(lead)); err == nil || !strings.Contains(err.Error(), "it goes with --run") {
		t.Fatalf("--follows without --run = %v", err)
	}

	in := strings.NewReader(typed(fmt.Sprint(lead)))
	if _, _, err := gated(t, y, false, in, b.ID, fmt.Sprint(lead), "--approve"); err == nil || !strings.Contains(err.Error(), "carries 2 more commands that run after its own") {
		t.Fatalf("approving with no terminal = %v", err)
	}
	out, errOut, err := gated(t, y, true, strings.NewReader(typed(fmt.Sprint(lead))), b.ID, fmt.Sprint(lead), "--approve")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ask " + fmt.Sprint(lead) + " runs: yardr settings set max_sessions 30\n",
		"WEIGHTY · trust:",
		"then, on approval:\n",
		"  1. yardr settings set backup_keep 9\n",
		"  2. yardr user add jan\n",
		"ask " + fmt.Sprint(lead) + " runs 3 commands: type " + fmt.Sprint(lead) + " to approve it",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("the gate printed %q, want %q", errOut, want)
		}
	}
	weightAt := strings.Index(errOut, "WEIGHTY · trust:")
	leadAt := strings.Index(errOut, "ask "+fmt.Sprint(lead)+" runs:")
	followsAt := strings.Index(errOut, "then, on approval:")
	if weightAt < 0 || leadAt < 0 || followsAt < 0 || weightAt > leadAt || leadAt > followsAt {
		t.Fatalf("the card did not put its strongest weight before its commands:\n%s", errOut)
	}
	if !strings.Contains(out, "then ask "+fmt.Sprint(lead+1)+" ran: yardr settings set backup_keep 9") || !strings.Contains(out, "then ask "+fmt.Sprint(lead+2)+" ran: yardr user add jan") {
		t.Fatalf("the approval printed:\n%s", out)
	}
	got, err := y.st.Settings(context.Background())
	if err != nil || got["max_sessions"] != "30" || got["backup_keep"] != "9" {
		t.Fatalf("the settings after the approval = %v, %v", got, err)
	}
	if _, err := y.st.GetUser(context.Background(), "jan"); err != nil {
		t.Fatalf("the weighted follow-on did not run: %v", err)
	}
}
