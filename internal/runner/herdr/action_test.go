package herdr

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// Action reads the latest tool call of a session's own file by the rule of the
// design (yardr-ywx2, "The words") and the action of the kind's harness file.
// Every line here is made up.
func TestHerdrActionReadsTheLatestCall(t *testing.T) {
	t.Parallel()
	const at = "2026-12-23T08:00:00Z"
	type m = map[string]any
	line := func(v m) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	claude := func(tool string, input m) string {
		return line(m{"type": "assistant", "timestamp": at, "message": m{"content": []any{m{"type": "tool_use", "name": tool, "input": input}}}})
	}
	bash := func(command string) string { return claude("Bash", m{"command": command}) }
	said := line(m{"type": "assistant", "timestamp": at, "message": m{"content": []any{m{"type": "text", "text": "Looking."}}}})
	codex := func(kind, name string, input string) string {
		return line(m{"type": "response_item", "timestamp": at, "payload": m{"type": kind, "name": name, "input": input}})
	}
	exec := func(script string) string { return codex("custom_tool_call", "exec", script) }
	patch := func(word, file string) string {
		return exec("const p = " + strconv.Quote("*** Begin Patch\n*** "+word+" File: "+file+"\n@@\n-a\n+b\n*** End Patch") + ";\nawait tools.apply_patch(p)")
	}
	filler := strings.Repeat("x", 1000)
	text := line(m{"type": "user", "message": m{"content": filler}})
	// A call followed by more than a megabyte of other lines.
	buried := []string{claude("Read", m{"file_path": "/w/old.go"})}
	for size := 0; size <= actionTail; size += len(text) {
		buried = append(buried, text)
	}
	// A call whose line starts exactly a megabyte from the end of the file, or
	// one byte before that, so that the cut takes its front off: the bytes from
	// it on are its line, a filler's and their two newlines.
	first := claude("Read", m{"file_path": "/w/edge.go"})
	frame := line(m{"type": "user", "message": m{"content": ""}})
	edge := func(over int) []string {
		pad := strings.Repeat("y", actionTail-len(first)-len(frame)-2+over)
		return []string{said, first, line(m{"type": "user", "message": m{"content": pad}})}
	}

	for name, c := range map[string]struct {
		kind  string
		lines []string
		// tail is written after the lines, with no newline: a line the harness
		// has not finished writing.
		tail string
		want string
	}{
		"own words before the command": {kind: "claude",
			lines: []string{claude("Bash", m{"command": "go test ./...", "description": "Run the quota tests"})}, want: "Run the quota tests"},
		"blank words are none": {kind: "claude",
			lines: []string{claude("Bash", m{"command": "go test ./...", "description": " \n\t "})}, want: "Running go"},
		"words are one line with no control character": {kind: "claude",
			lines: []string{claude("Bash", m{"description": "Run\nthe\tquota \x1b\u202etests\x00"})}, want: "Run the quota tests"},
		"words are cut at the limit": {kind: "claude",
			lines: []string{claude("Bash", m{"description": strings.Repeat("é", 300)})}, want: strings.Repeat("é", actionLimit-1) + "…"},
		"a file read is its base name":     {kind: "claude", lines: []string{claude("Read", m{"file_path": "/home/ada/w/internal/quota.go"})}, want: "Reading quota.go"},
		"a file edited":                    {kind: "claude", lines: []string{claude("Edit", m{"file_path": "internal/quota.go"})}, want: "Editing quota.go"},
		"a file written":                   {kind: "claude", lines: []string{claude("Write", m{"file_path": "/w/quota.go"})}, want: "Writing quota.go"},
		"a file tool that names no file":   {kind: "claude", lines: []string{claude("Read", m{})}, want: "Reading"},
		"a command with no words":          {kind: "claude", lines: []string{bash("go test ./internal/quota")}, want: "Running go"},
		"a setting before the program":     {kind: "claude", lines: []string{bash("TOKEN=s3cret GOFLAGS=-trimpath go test ./...")}, want: "Running go"},
		"a quoted setting":                 {kind: "claude", lines: []string{bash(`KEY="a b c" OTHER='d e' ./bin/yardr list`)}, want: "Running yardr"},
		"a setting from a substitution":    {kind: "claude", lines: []string{bash("X=$(cat ~/key file) Y=${Z:-a b} W=`id -u` go build")}, want: "Running go"},
		"a here-document in a setting":     {kind: "claude", lines: []string{bash("MSG=$(cat <<'EOF'\n1) first\nEOF\n) git commit")}, want: "Running a command"},
		"a comment in a setting":           {kind: "claude", lines: []string{bash("MSG=$(date # a) second\n) git commit")}, want: "Running a command"},
		"an array setting":                 {kind: "claude", lines: []string{bash("A=(one two) ls")}, want: "Running ls"},
		"a setting and nothing after it":   {kind: "claude", lines: []string{bash("TOKEN=s3cret")}, want: "Running a command"},
		"a setting left open":              {kind: "claude", lines: []string{bash(`TOKEN="s3cret go test`)}, want: "Running a command"},
		"a setting in the quoting of $'":   {kind: "claude", lines: []string{bash(`K=$'a\' secret' ls`)}, want: "Running a command"},
		"a program's path is its name":     {kind: "claude", lines: []string{bash("/usr/local/go/bin/go vet ./...")}, want: "Running go"},
		"a quoted program path":            {kind: "claude", lines: []string{bash(`"$HOME/go/bin/yardr" bead list`)}, want: "Running yardr"},
		"a comment before the command":     {kind: "claude", lines: []string{bash("# look around\n\nls -la")}, want: "Running ls"},
		"time and not":                     {kind: "claude", lines: []string{bash("! time grep -q x f")}, want: "Running grep"},
		"a broken line":                    {kind: "claude", lines: []string{bash("GOFLAGS=x \\\n  go test ./...")}, want: "Running go"},
		"a loop names no program":          {kind: "claude", lines: []string{bash("for f in a b; do echo $f; done")}, want: "Running a command"},
		"a variable names no program":      {kind: "claude", lines: []string{bash("$EDITOR notes")}, want: "Running a command"},
		"a zero byte closes nothing":       {kind: "claude", lines: []string{bash("A=\x00b ls\x00")}, want: "Running a command"},
		"a redirection names no program":   {kind: "claude", lines: []string{bash("2>&1 go test")}, want: "Running a command"},
		"a tool the file does not name":    {kind: "claude", lines: []string{claude("mcp__tracker__create_issue", m{"description": "The body of an issue"})}, want: "Working"},
		"a call that says nothing":         {kind: "claude", lines: []string{claude("Edit", m{"file_path": "quota.go"}), claude("ToolSearch", m{"query": "x"}), claude("TodoWrite", m{})}, want: "Editing quota.go"},
		"text after a call":                {kind: "claude", lines: []string{claude("Edit", m{"file_path": "quota.go"}), said}, want: "Editing quota.go"},
		"the latest of two":                {kind: "claude", lines: []string{claude("Edit", m{"file_path": "a.go"}), claude("Edit", m{"file_path": "b.go"})}, want: "Editing b.go"},
		"a half-written last line":         {kind: "claude", lines: []string{claude("Read", m{"file_path": "a.go"})}, tail: claude("Edit", m{"file_path": "b.go"})[:80], want: "Reading a.go"},
		"a whole line with no newline":     {kind: "claude", tail: claude("Edit", m{"file_path": "b.go"}), want: "Editing b.go"},
		"no call":                          {kind: "claude", lines: []string{said}},
		"no call in the last megabyte":     {kind: "claude", lines: buried},
		"a call where the megabyte starts": {kind: "claude", lines: edge(0), want: "Reading edge.go"},
		"a call cut by the megabyte":       {kind: "claude", lines: edge(1)},

		"codex patch":                   {kind: "codex", lines: []string{patch("Update", "internal/flows/flows.go")}, want: "Editing flows.go"},
		"codex new file":                {kind: "codex", lines: []string{patch("Add", "files.go")}, want: "Writing files.go"},
		"codex deleted file":            {kind: "codex", lines: []string{patch("Delete", "old/files.go")}, want: "Deleting files.go"},
		"codex command":                 {kind: "codex", lines: []string{exec(`const r = await tools.exec_command({cmd: "rg -n \"quota\" .", workdir: "/w"}); text(r.output)`)}, want: "Running rg"},
		"codex command with setting":    {kind: "codex", lines: []string{exec(`await tools.exec_command({"cmd":"TOKEN=\"a b\" go test"})`)}, want: "Running go"},
		"codex single quotes":           {kind: "codex", lines: []string{exec(`await tools.exec_command({cmd: 'FOO=1 make'})`)}, want: "Running make"},
		"codex template literal":        {kind: "codex", lines: []string{exec("await tools.exec_command({cmd: `# x\nnpm test`})")}, want: "Running npm"},
		"codex command in a variable":   {kind: "codex", lines: []string{exec("const cmd = build();\nawait tools.exec_command({cmd})")}, want: "Running a command"},
		"codex waits for a command":     {kind: "codex", lines: []string{exec(`await tools.write_stdin({session_id: 1, chars: ""})`)}, want: "Waiting for a command"},
		"codex script of its own":       {kind: "codex", lines: []string{exec("await run(helpers)")}, want: "Running a script"},
		"codex function call":           {kind: "codex", lines: []string{codex("function_call", "wait", `{"cell_id":"1"}`)}, want: "Waiting for a command"},
		"codex tool not named":          {kind: "codex", lines: []string{codex("function_call", "new_tool", `{}`)}, want: "Working"},
		"codex plan passed over":        {kind: "codex", lines: []string{patch("Update", "a.go"), exec(`await tools.update_plan({plan: []})`)}, want: "Editing a.go"},
		"codex tool search passed over": {kind: "codex", lines: []string{patch("Update", "a.go"), exec(`text(ALL_TOOLS.filter(x => x.name))`)}, want: "Editing a.go"},
		"codex output is no call":       {kind: "codex", lines: []string{patch("Update", "a.go"), codex("custom_tool_call_output", "", "ok")}, want: "Editing a.go"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			path := map[string]string{
				"claude": filepath.Join(home, "projects", "-w", "s1.jsonl"),
				"codex":  filepath.Join(home, "sessions", "2026", "12", "23", "rollout-2026-12-23T08-00-00-s1.jsonl"),
			}[c.kind]
			body := strings.Join(c.lines, "\n")
			if len(c.lines) > 0 {
				body += "\n"
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body+c.tail), 0o600); err != nil {
				t.Fatal(err)
			}
			h := &Herdr{AgentHomes: map[string]string{c.kind: home}}
			got, when, err := h.Action(context.Background(), map[string]any{harnessKind: c.kind, agentSession: "s1"})
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("Action = %q, want %q", got, c.want)
			}
			wantAt := at
			if c.want == "" {
				wantAt = "0001-01-01T00:00:00Z"
			}
			if when.Format(time.RFC3339) != wantAt {
				t.Errorf("Action's time = %s, want %s", when.Format(time.RFC3339), wantAt)
			}
		})
	}

	t.Run("nothing to read", func(t *testing.T) {
		t.Parallel()
		h := &Herdr{AgentHomes: map[string]string{"claude": t.TempDir(), "kimi": t.TempDir()}}
		for name, handle := range map[string]map[string]any{
			"a kind with no action": {harnessKind: "kimi", agentSession: "s1"},
			"no kind":               {agentSession: "s1"},
			"no id":                 {harnessKind: "claude"},
			"an id that is a glob":  {harnessKind: "claude", agentSession: "*"},
			"no file":               {harnessKind: "claude", agentSession: "s1"},
		} {
			got, when, err := h.Action(context.Background(), handle)
			if got != "" || !when.IsZero() || err != nil {
				t.Errorf("%s: Action = %q, %v, %v", name, got, when, err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, err := h.Action(ctx, map[string]any{harnessKind: "claude", agentSession: "s1"}); err == nil {
			t.Error("a cancelled read answered no error")
		}
	})

}

// A line may hold a list of calls, and a harness may write each value of a
// call's input as JSON inside a string: the last call that says something of
// the work is the line's, and a value is decoded once.
func TestActionInReadsAListOfCalls(t *testing.T) {
	t.Parallel()
	src := store.ActionSource{Types: []string{"PLANNER_RESPONSE"}, Calls: "tool_calls", Name: "name", Input: "args", At: "created_at",
		Words: []string{"toolSummary"}, Command: []string{"CommandLine"},
		Tools: map[string]store.ActionTool{"run_command": {Say: "Running a command"}, "read_file": {Say: "Reading", File: "Path"}, "update_steps": {Skip: true}}}
	line := func(calls string) []byte {
		return []byte(`{"type":"PLANNER_RESPONSE","created_at":"2026-12-23T08:00:00Z","tool_calls":[` + calls + `]}`)
	}
	read := `{"name":"read_file","args":{"Path":"\"/w/quota.go\""}}`
	plan := `{"name":"update_steps","args":{}}`
	for name, c := range map[string]struct {
		line []byte
		want string
	}{
		"the last call":        {line(plan + "," + read), "Reading quota.go"},
		"past a plan":          {line(read + "," + plan), "Reading quota.go"},
		"words in a string":    {line(`{"name":"run_command","args":{"toolSummary":"\"Check the quota\"","CommandLine":"\"ls\""}}`), "Check the quota"},
		"command in a string":  {line(`{"name":"run_command","args":{"CommandLine":"\"A=1 ls\""}}`), "Running ls"},
		"a string that is one": {line(`{"name":"run_command","args":{"toolSummary":"\"unclosed"}}`), "\"unclosed"},
		"only a plan":          {line(plan), ""},
		"another type":         {[]byte(`{"type":"USER_INPUT","tool_calls":[` + read + `]}`), ""},
	} {
		text, at, ok := actionIn(src, c.line)
		if text != c.want || ok != (c.want != "") || ok && at.IsZero() {
			t.Errorf("%s: actionIn = %q, %v, %t, want %q", name, text, at, ok, c.want)
		}
	}
}
