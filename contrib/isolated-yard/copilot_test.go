package isolatedyard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/testload"
)

// The real CLI draws both footers. A failed model call also returns to
// idle, so require the provider's answer and a round trip through the tool.
func TestCopilot(t *testing.T) {
	t.Parallel()
	env := append(os.Environ(), "MOCK_WAIT=2", "MOCK_TEXT=1", "MOCK_NAP=1", "MOCK_TOOLS=1")
	out, err := scriptEnv(t, env, "up", "--copilot")
	if err != nil {
		for _, missing := range []string{"copilot not found", "no cached copilot package", "herdr not found"} {
			if strings.HasPrefix(out, "isolated-yard: "+missing) {
				t.Skip(out)
			}
		}
		t.Fatalf("isolated-yard up --copilot: %v\n%s", err, out)
	}
	d := provedYard(t, out)
	provider := pidIn(t, filepath.Join(d, "provider.pid"))
	term := exec.Command(filepath.Join(d, "e"), "term", d, "600")
	term.Stderr = os.Stderr
	if err := term.Start(); err != nil {
		t.Fatal(err)
	}
	go term.Wait()
	// Until the client connects, new panes have no terminal colours.
	if !waitFor(30*time.Second, func() bool {
		b, _ := os.ReadFile(filepath.Join(d, "c/herdr/herdr-server.log"))
		return strings.Contains(string(b), "client connected")
	}) {
		t.Fatal("herdr client did not attach")
	}

	workspace := in(t, d, "herdr", "workspace", "create", "--cwd", filepath.Join(d, "work"), "--label", "copilot", "--no-focus")
	var created struct {
		Result struct {
			Root struct {
				ID string `json:"pane_id"`
			} `json:"root_pane"`
		}
	}
	if err := json.Unmarshal([]byte(workspace), &created); err != nil || created.Result.Root.ID == "" {
		t.Fatalf("no pane in %s", workspace)
	}
	pane := func(action string, args ...string) string {
		t.Helper()
		return in(t, d, append([]string{"herdr", "pane", action, created.Result.Root.ID}, args...)...)
	}
	sgr := regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	wait := func(want, last string) {
		t.Helper()
		var screen string
		if !waitFor(45*time.Second, func() bool {
			raw := pane("read", "--source", "recent-unwrapped", "--lines", "120", "--format", "ansi")
			screen = strings.TrimSpace(sgr.ReplaceAllString(raw, ""))
			return strings.Contains(screen, want) && strings.Contains(screen[strings.LastIndexByte(screen, '\n')+1:], last)
		}) {
			b, _ := os.ReadFile(filepath.Join(d, "provider.log"))
			t.Fatalf("waiting for %q with %q on last line:\n%s\nprovider:\n%s", want, last, screen, b)
		}
	}
	pane("run", "command -v copilot")
	wait(d+"/bin/copilot", "")
	pane("run", d+"/e copilot --allow-tool='shell(sleep:*)'")
	wait("Do you trust the files", "")
	pane("send-keys", "Enter")
	wait("", "/ commands")
	pane("run", "LONG")
	wait("", "ctrl+c interrupt")
	wait("All done.", "/ commands")
	log, err := os.ReadFile(filepath.Join(d, "provider.log"))
	if err != nil || !strings.Contains(string(log), "results=1") {
		t.Errorf("no tool result: %v\n%s", err, log)
	}
	if !testload.Running(term.Process.Pid) {
		t.Error("terminal exited before down")
	}
	down(t, d, provider, term.Process.Pid)
}
