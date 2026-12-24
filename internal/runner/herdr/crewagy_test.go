package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/chat"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// An agy crew session pins the conversation its own launch started: the
// index may name another pane's conversation in the same directory, but
// the pin needs this launch's first prompt. The reading follows the
// pinned transcript through model changes and compactions, and a handoff
// is asked at the threshold once idle.
// Its empty input draws a placeholder, and with pre_nudge_gate unset nothing
// reads the input before a send, so the placeholder holds no nudge back.
func TestCrewAgyPinsItsOwnConversation(t *testing.T) {
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir())
	home, dir := t.TempDir(), t.TempDir()
	rule := "────────────────────────────────────────────────────────────\n"
	empty := rule + "\x1b[94m>\x1b[m \x1b[90mAuto mode: edits & safe commands auto-approved (shift+tab to cycle)\x1b[m\n" + rule
	h, calls, _ := inputHerdr(t, ">", empty)
	h.YardHome, h.YardBin = t.TempDir(), "/bin/yardr"
	h.AgentHomes = map[string]string{"agy": home}
	status := filepath.Join(t.TempDir(), "status")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(status, "idle")
	h.Bin = deafHerdrBin(t, `case "$1 $2" in
  "pane process-info") echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":`+fmt.Sprint(os.Getpid())+`}}}' ;;
  "agent get") printf '{"result":{"agent":{"agent":"agy","agent_status":"%s"}}}\n' "$(cat '`+status+`')" ;;
  *) exec '`+h.Bin+`' "$@" ;;
esac`)
	st := storetest.New(t)
	h.Store = st
	def := store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: dir,
		Config: map[string]any{"kind": "agy", "model": "gemini-4-hydrogen-high", "trust": false}}
	if _, err := st.PutCrew(ctx, def, "me"); err != nil {
		t.Fatal(err)
	}
	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: -1, PromptWait: -1}
	pass := func() *store.CrewMember {
		t.Helper()
		if err := d.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		r, err := st.GetCrew(ctx, def.Name)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := pass()
	if !r.Live() || r.Handle["dir"] != dir || r.Handle["worktree"] != nil {
		t.Fatalf("want live crew dir handle, got %+v", r)
	}
	prompt, _ := r.Handle[firstPrompt].(string)
	if prompt == "" || !strings.Contains(calls(), prompt) {
		t.Fatal("the first prompt did not reach the crew pane")
	}
	launch, _ := r.Handle[launchReference].(string)
	if launch == "" || !strings.Contains(prompt, crewSessionReference(launch)) {
		t.Fatalf("the first prompt carries no launch reference: %+v", r.Handle)
	}
	competingPrompt := strings.Replace(prompt, launch, "a-different-launch", 1)
	at := r.StartedAt.Add(time.Second).UTC().Format(time.RFC3339Nano)
	first := func(prompt string) string {
		return fmt.Sprintf(`{"type":"USER_INPUT","created_at":%q,"content":%q}`+"\n", at,
			"<USER_REQUEST>\n"+prompt+"\n</USER_REQUEST>\n<metadata/>")
	}
	response := func(model string, input int) string {
		return fmt.Sprintf(`{"type":"PLANNER_RESPONSE","model":%q,"input_tokens":%d,"cache_read_tokens":900}`+"\n", model, input)
	}
	index := filepath.Join(home, "cache", "last_conversations.json")
	pointAt := func(id string) { write(index, fmt.Sprintf(`{%q:%q}`, dir, id)) }
	transcript := func(id string) string {
		return filepath.Join(home, "brain", id, ".system_generated", "logs", "transcript.jsonl")
	}
	own := first(prompt) + response("gemini-4-hydrogen-high", 100)
	// Even the same crew prompt in the same directory may be from another launch.
	write(transcript("other"), first(competingPrompt)+response("gemini-4-hydrogen-high", 659100)+first(prompt))
	pointAt("other")
	r = pass()
	if r.Handle[store.HandleAgentSession] != nil || r.ContextAt != nil || strings.Contains(calls(), "Your context is") {
		t.Fatalf("unverified conversation produced a pin or reading: %+v", r)
	}
	write(transcript("own"), own)
	pointAt("own")
	r = pass()
	if r.Handle[store.HandleAgentSession] != "own" || r.ContextWindow != 1048576 || r.ContextPct != 0 || r.ContextAt == nil {
		t.Fatalf("own conversation was not pinned and read: %+v", r)
	}
	pointAt("other")
	r = pass()
	if r.Handle[store.HandleAgentSession] != "own" || r.ContextPct != 0 || strings.Contains(calls(), "Your context is") {
		t.Fatalf("changed index moved a live pin or reading: %+v", r)
	}
	own += response("gemini-4-neon-medium", 159100)
	write(transcript("own"), own)
	r = pass()
	if r.ContextPct != 30 || r.ContextWindow != 524288 || r.ContextAskedAt != nil || strings.Contains(calls(), "Your context is") {
		t.Fatalf("Neon reading at 160k should be below the handoff threshold: %+v", r)
	}
	write(status, "working")
	own += response("gemini-4-neon-medium", 319100)
	write(transcript("own"), own)
	r = pass()
	if r.ContextPct != 61 || r.ContextWindow != 524288 || r.ContextAskedAt != nil || strings.Contains(calls(), "Your context is") {
		t.Fatalf("Neon working reading should record its use and wait for idle: %+v", r)
	}
	own += `{"type":"CHECKPOINT","input_tokens":319100,"cache_read_tokens":900}` + "\n"
	write(transcript("own"), own)
	write(status, "idle")
	r = pass()
	if r.ContextAskedAt != nil || strings.Contains(calls(), "Your context is") {
		t.Fatalf("compaction left a stale handoff eligible at idle: %+v", r)
	}
	own += response("gemini-4-neon-medium", 100)
	write(transcript("own"), own)
	r = pass()
	if r.ContextPct != 0 || r.ContextAskedAt != nil {
		t.Fatalf("post-compaction response did not refresh the reading: %+v", r)
	}
	write(transcript("own"), own+response("gemini-4-neon-medium", 319100))
	r = pass()
	if r.ContextAskedAt == nil || r.ContextPct != 61 || r.ContextWindow != 524288 ||
		strings.Count(calls(), "Your context is 61% of the window.") != 1 {
		t.Fatalf("own conversation did not get its idle handoff: %+v", r)
	}
}

// An agy crew pane whose env_file sets HOME apart from the daemon's keeps
// the pane's HOME on its handle, and the pin lookup and context read
// resolve it there: the daemon's home holds no index, so a lookup under
// it finds nothing.
func TestCrewAgyPinsWithSeparatePaneHome(t *testing.T) {
	ctx := context.Background()
	t.Setenv("HOME", t.TempDir()) // the daemon's home holds no index
	pane, dir := t.TempDir(), t.TempDir()
	home := filepath.Join(pane, ".gemini/antigravity-cli")
	rule := "────────────────────────────────────────────────────────────\n"
	empty := rule + "\x1b[94m>\x1b[m \x1b[90mAuto mode: edits & safe commands auto-approved (shift+tab to cycle)\x1b[m\n" + rule
	h, calls, _ := inputHerdr(t, ">", empty)
	h.YardHome, h.YardBin = t.TempDir(), "/bin/yardr"
	status := filepath.Join(t.TempDir(), "status")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(status, "idle")
	h.Bin = deafHerdrBin(t, `case "$1 $2" in
  "pane process-info") echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":`+fmt.Sprint(os.Getpid())+`}}}' ;;
  "agent get") printf '{"result":{"agent":{"agent":"agy","agent_status":"%s"}}}\n' "$(cat '`+status+`')" ;;
  *) exec '`+h.Bin+`' "$@" ;;
esac`)
	envFile := filepath.Join(t.TempDir(), "pane.env")
	write(envFile, "HOME="+pane+"\n")
	st := storetest.New(t)
	h.Store = st
	def := store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: dir,
		Config: map[string]any{"kind": "agy", "model": "gemini-4-hydrogen-high", "trust": false, "env_file": envFile}}
	if _, err := st.PutCrew(ctx, def, "me"); err != nil {
		t.Fatal(err)
	}
	d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: -1, PromptWait: -1}
	pass := func() *store.CrewMember {
		t.Helper()
		if err := d.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		r, err := st.GetCrew(ctx, def.Name)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := pass()
	if !r.Live() || r.Handle[paneHome] != pane {
		t.Fatalf("want live crew with the pane's home on the handle, got %+v", r)
	}
	prompt, _ := r.Handle[firstPrompt].(string)
	if prompt == "" || !strings.Contains(calls(), prompt) {
		t.Fatal("the first prompt did not reach the crew pane")
	}
	at := r.StartedAt.Add(time.Second).UTC().Format(time.RFC3339Nano)
	own := fmt.Sprintf(`{"type":"USER_INPUT","created_at":%q,"content":%q}`+"\n", at,
		"<USER_REQUEST>\n"+prompt+"\n</USER_REQUEST>\n<metadata/>") +
		`{"type":"PLANNER_RESPONSE","model":"gemini-4-hydrogen-high","input_tokens":100,"cache_read_tokens":900}` + "\n"
	write(filepath.Join(home, "brain", "own", ".system_generated", "logs", "transcript.jsonl"), own)
	write(filepath.Join(home, "cache", "last_conversations.json"), fmt.Sprintf(`{%q:%q}`, dir, "own"))
	r = pass()
	if r.Handle[store.HandleAgentSession] != "own" || r.ContextWindow != 1048576 || r.ContextPct != 0 || r.ContextAt == nil {
		t.Fatalf("own conversation was not pinned and read from the pane's home: %+v", r)
	}
}

// An agy session can draw a startup notice after it starts. The dispatcher
// dismisses the notice once and waits for the notice to clear and the agent
// to be idle before it types the pending first prompt.
func TestAgyNoticeIsDismissedBeforeTheFirstPrompt(t *testing.T) {
	for _, tc := range []struct {
		name            string
		blockedAtNotice bool
	}{
		{"idle", false},
		{"blocked", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			t.Setenv("HOME", t.TempDir())
			h, calls, screen := inputHerdr(t, ">", "$ agy\r\n")
			h.YardHome, h.YardBin = t.TempDir(), "/bin/yardr"
			h.AgentHomes = map[string]string{"agy": t.TempDir()}
			status := filepath.Join(t.TempDir(), "status")
			setStatus := func(value string) {
				t.Helper()
				if err := os.WriteFile(status, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			setStatus("idle")
			h.Bin = deafHerdrBin(t, `case "$1 $2" in
  "pane process-info") echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":`+fmt.Sprint(os.Getpid())+`}}}' ;;
  "agent get") printf '{"result":{"agent":{"agent":"agy","agent_status":"%s"}}}\n' "$(cat '`+status+`')" ;;
  *) exec '`+h.Bin+`' "$@" ;;
esac`)
			st := storetest.New(t)
			h.Store = st
			def := store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir(),
				Config: map[string]any{"kind": "agy", "model": "gemini-4-neon-high", "trust": false}}
			if _, err := st.PutCrew(ctx, def, "me"); err != nil {
				t.Fatal(err)
			}
			d := &dispatch.Dispatcher{Store: st, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: -1, PromptWait: -1}
			pass := func() *store.CrewMember {
				t.Helper()
				if err := d.Reconcile(ctx); err != nil {
					t.Fatal(err)
				}
				r, err := st.GetCrew(ctx, def.Name)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			r := pass()
			if !r.Live() || r.Handle[store.PendingPrompt] == nil || r.Handle[dispatch.PromptLook] != PromptNotTyped {
				t.Fatalf("a start that found only the shell should leave its prompt to the dispatcher: %+v", r.Handle)
			}
			pane, _ := r.Handle["pane"].(string)
			escapes := func() int { return strings.Count(calls(), "pane send-keys "+pane+" escape") }
			prompts := func() int { return strings.Count(calls(), "agent prompt ") }
			held := func() (n int, last store.Event) {
				t.Helper()
				evs, err := st.Events(ctx, r.Journal, 200)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range evs {
					if e.Kind == "nudge_held" {
						n, last = n+1, e
					}
				}
				return n, last
			}

			if tc.blockedAtNotice {
				setStatus("blocked")
			}
			screen(agyNotice)
			r = pass()
			n, ev := held()
			if escapes() != 1 || prompts() != 0 || r.Handle[store.PendingPrompt] == nil {
				t.Fatalf("at the notice: %d escapes, %d prompts; want one Esc and nothing typed\n%s", escapes(), prompts(), calls())
			}
			if n != 1 || ev.Data["reason"] != "dialog" || ev.Data["dialog"] != "notice" || ev.Data["text"] != "┃ esc to dismiss" {
				t.Fatalf("at the notice: nudge_held %d times, want once naming the notice: %+v", n, ev.Data)
			}
			// The pane may take a pass to redraw after the key.
			r = pass()
			if n, _ := held(); escapes() != 1 || prompts() != 0 || n != 1 || r.Handle[store.PendingPrompt] == nil {
				t.Fatalf("with the notice still drawn: %d escapes, %d prompts, nudge_held %d times; want 1, 0, 1\n%s", escapes(), prompts(), n, calls())
			}

			screen(agyNarrowEmpty)
			if tc.blockedAtNotice {
				r = pass()
				if escapes() != 1 || prompts() != 0 || r.Handle[store.PendingPrompt] == nil {
					t.Fatalf("with the notice gone but the agent blocked: %d escapes, %d prompts; want one Esc and no prompt\n%s", escapes(), prompts(), calls())
				}
				setStatus("idle")
			}
			r = pass()
			prompt, _ := r.Handle[firstPrompt].(string)
			if escapes() != 1 || prompts() != 1 || prompt == "" || !strings.Contains(calls(), prompt) {
				t.Fatalf("with the notice gone and agent idle: %d escapes, %d prompts; want the one Esc and the prompt typed\n%s", escapes(), prompts(), calls())
			}
			// A notice yardr dismisses waits on nobody: the member is recorded
			// blocked only where the runtime says it is.
			statuses, err := st.EventsOfKind(ctx, "crew_status", 20)
			if err != nil {
				t.Fatal(err)
			}
			blocked := slices.ContainsFunc(statuses, func(e store.Event) bool { return e.Data["status"] == "blocked" })
			if blocked != tc.blockedAtNotice {
				t.Fatalf("recorded blocked = %v; want it only where the runtime says blocked: %v", blocked, statuses)
			}
		})
	}
}

// agyFirstRun164 is the screens agy 1.6.4 draws on its first start, by name,
// as a pty read them at width columns (61 or 100) with a made-up API key, the
// logo and the empty rows left out: the colour scheme, the data-use screen with
// its focus on the box, on Previous and on Done, the folder question and the
// input.
func agyFirstRun164(width int) map[string]string {
	colors := `Welcome to Antigravity CLI!

Choose your color scheme:

  > terminal
    light
    solarized light
    colorblind-friendly light
    dark
    solarized dark
    colorblind-friendly dark
    tokyo night
  (widen the terminal to see a preview)

    [Next]

  ↑/↓ Navigate · enter Confirm
`
	warning := `AI coding agents are known to have certain security risks,
including autonomous code execution, data exfiltration,
prompt injection and supply chain risks. Ensure that you
monitor and verify all actions taken by the agent.`
	box := `Yes, I agree to help improve Antigravity CLI by
      allowing Google to collect and use my Interactions
      data, subject to the Google Antigravity CLI Terms of
      Service and Google Privacy Policy. I understand I can
      choose to opt out later whenever I want via my
      settings.`
	needs := "Antigravity CLI requires permission to read, edit, and\nexecute files here."
	if width == 100 {
		colors = `Welcome to Antigravity CLI!

Choose your color scheme:        ╭─────────────────────────────────────────────────────────────╮
                                 │ > you: add a greeting function                              │
  > terminal                     │                                                             │
    light                        │   Here's the change:                                        │
    solarized light              │                                                             │
    colorblind-friendly light    │   3     import "fmt"                                        │
    dark                         │   4                                                         │
    solarized dark               │   5  -  func main() {                                       │
    colorblind-friendly dark     │   5  +  func greet(name string) {                           │
    tokyo night                  │   6  +      fmt.Printf("Hello, %s!\n", name)                │
                                 │   7     }                                                   │
                                 ╰─────────────────────────────────────────────────────────────╯

    [Next]

  ↑/↓ Navigate · enter Confirm
`
		warning = `AI coding agents are known to have certain security risks, including autonomous code execution, data
exfiltration, prompt injection and supply chain risks. Ensure that you monitor and verify all
actions taken by the agent.`
		box = `Yes, I agree to help improve Antigravity CLI by allowing
      Google to collect and use my Interactions data,
      subject to the Google Antigravity CLI Terms of Service
      and Google Privacy Policy. I understand I can
      choose to opt out later whenever I want via my
      settings.`
		needs = "Antigravity CLI requires permission to read, edit, and execute files here."
	}
	consent := func(box, buttons, enter string) string {
		return "Terms of Service & Data Use\n\n" + warning + "\n\n" + strings.Repeat("-", width) + "\n\n" + box + `

      Links:
      - Terms of Service: https://antigravity.google/terms
      - Privacy Policy: https://policies.google.com/privacy

` + buttons + "\n\n\n  ↑/↓ Navigate · enter " + enter + "\n"
	}
	rule := strings.Repeat("─", width) + "\n"
	return map[string]string{
		"colors":   colors,
		"box":      consent("  > [ ] "+box, "    [Previous]      [Done]", "Toggle"),
		"previous": consent("    [ ] "+box, "  >  Previous       [Done]", "Confirm"),
		"done":     consent("    [ ] "+box, "    [Previous]    >  Done", "Confirm"),
		"trust": "Accessing workspace:\n\n/\n\nDo you trust the contents of this project?\n\n" + needs +
			"\n\n> Yes, I trust this folder\n  No, exit\n\n  ↑/↓ Navigate · enter Confirm\n",
		"input": rule + ">\n" + rule + "? for shortcuts                          Gemini 4 Neon · high\n",
	}
}

// agyFirstRunHerdr is a fake herdr whose idle agent draws screens, those of
// agyFirstRun164 from the colour scheme on, and moves between them on the keys
// agy takes there: Enter on the colour scheme, on Done and on the folder
// question, and Tab from the box to Previous to Done and round. With still, Tab
// moves nothing, as a key agy no longer takes would. typed is what was typed
// into the pane, a line a key or prompt, each with the screen it was typed at,
// and draw puts a screen there, as a person's answer at the pane does.
func agyFirstRunHerdr(t *testing.T, screens map[string]string, still bool) (h *Herdr, typed func() string, draw func(string)) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "typed")
	for name, text := range screens {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tab := "echo previous > at"
	if still {
		tab = ":"
	}
	h, _, _ = inputHerdr(t, ">", "")
	h.Bin = deafHerdrBin(t, `cd `+dir+`
[ -e at ] || echo colors > at
at=$(cat at)
case "$1 $2" in
  "pane process-info") echo '{"result":{"process_info":{"pane_id":"p1","shell_pid":`+fmt.Sprint(os.Getpid())+`}}}' ;;
  "agent get") echo '{"result":{"agent":{"agent":"agy","agent_status":"idle"}}}' ;;
  "pane read") cat taken 2>/dev/null; cat "$at" ;;
  "pane send-keys") echo "$at $4" >> typed
    case "$at $4" in
      "colors enter"|"done tab") echo box > at ;;
      "box tab") `+tab+` ;;
      "previous tab") echo done > at ;;
      "done enter") echo trust > at ;;
      "trust enter") echo input > at ;;
    esac ;;
  "agent prompt") echo "$at prompt" >> typed; echo "> $4" >> taken; answer working ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`)
	typed = func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
	return h, typed, func(screen string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "at"), []byte(screen+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// agy's data-use screen draws its cursor with the input's mark, and herdr reads
// agy idle there, so the pass that would type the first prompt has to answer it
// (yardr-8q8g): Tab to Done and Enter there alone, which leaves the box as agy
// drew it, unticked. Where Tab moves nothing no Enter is sent and nothing is
// typed, by that pass or by a nudge, and the member is recorded blocked, not
// idle (yardr-b5mv): past the limit the operator is told once, by mail and by
// a card. Once a person has answered the screen at the pane, the prompt is
// typed, the status follows the runtime again and the card is taken back.
func TestAgyFirstPromptWaitsOutTheDataUseScreen(t *testing.T) {
	for _, c := range []struct {
		width int
		still bool
	}{{61, false}, {100, false}, {61, true}, {100, true}} {
		t.Run(fmt.Sprintf("%d columns, still=%v", c.width, c.still), func(t *testing.T) {
			ctx := context.Background()
			t.Setenv("HOME", t.TempDir())
			old := trustRedrawWait
			trustRedrawWait = 100 * time.Millisecond // a still screen is waited out on each pass
			t.Cleanup(func() { trustRedrawWait = old })
			h, typed, draw := agyFirstRunHerdr(t, agyFirstRun164(c.width), c.still)
			h.YardHome, h.YardBin = t.TempDir(), "/bin/yardr"
			h.AgentHomes = map[string]string{"agy": t.TempDir()}
			st := storetest.New(t)
			h.Store = st
			if err := st.SetSetting(ctx, store.OperatorSetting, "me", "me"); err != nil {
				t.Fatal(err)
			}
			def := store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir(),
				Config: map[string]any{"kind": "agy", "model": "gemini-helium-high"}}
			if _, err := st.PutCrew(ctx, def, "me"); err != nil {
				t.Fatal(err)
			}
			aged := &agedStore{API: st}
			d := &dispatch.Dispatcher{Store: aged, Runners: map[string]dispatch.Runner{"herdr": h}, PromptSettle: -1, PromptWait: -1}
			var r *store.CrewMember
			pass := func(n int) {
				t.Helper()
				for range n {
					if err := d.Reconcile(ctx); err != nil {
						t.Fatal(err)
					}
					var err error
					if r, err = st.GetCrew(ctx, def.Name); err != nil {
						t.Fatal(err)
					}
				}
			}
			journal := func(kind string) (found []store.Event) {
				t.Helper()
				evs, err := st.Events(ctx, r.Journal, 200)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range evs {
					if e.Kind == kind {
						found = append(found, e)
					}
				}
				return found
			}
			mail := func() []store.Event {
				t.Helper()
				evs, err := st.EventsOfKind(ctx, "mail", 10)
				if err != nil {
					t.Fatal(err)
				}
				return evs
			}
			recorded := func() (statuses []any) {
				t.Helper()
				evs, err := st.EventsOfKind(ctx, "crew_status", 100)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range evs {
					statuses = append(statuses, e.Data["status"])
				}
				return statuses
			}
			cards := func() (open int) {
				t.Helper()
				notes, err := st.Notes(ctx, r.Journal)
				if err != nil {
					t.Fatal(err)
				}
				for _, a := range store.ResolveAsks(notes, time.Now()) {
					if a.State == store.AskOpen && strings.HasSuffix(a.Ask.Question, store.BlockedDialogQuestion) {
						open++
					}
				}
				return open
			}
			pass(6)
			got := typed()

			if !c.still {
				want := "colors enter\nbox tab\nprevious tab\ndone enter\ntrust enter\ninput prompt\n"
				if got != want || r.Handle[store.PendingPrompt] != nil || len(journal("session_prompted")) != 1 {
					t.Fatalf("typed %q, want %q; prompted %d times, handle %v", got, want, len(journal("session_prompted")), r.Handle)
				}
				if len(journal("nudge_held"))+len(mail()) != 0 || slices.Contains(recorded(), "blocked") {
					t.Fatalf("a screen yardr answered was told or recorded blocked: %v %v %v", journal("nudge_held"), mail(), recorded())
				}
				return
			}
			rest, ok := strings.CutPrefix(got, "colors enter\n")
			if !ok || rest == "" || strings.ReplaceAll(rest, "box tab\n", "") != "" || r.Handle[store.PendingPrompt] == nil {
				t.Fatalf("typed %q, want the colour scheme's Enter and then Tab alone; handle %v", got, r.Handle)
			}
			if held := journal("nudge_held"); len(held) != 1 || held[0].Data["text"] != "Terms of Service & Data Use" {
				t.Fatalf("want one nudge_held for the screen, got %v", held)
			}
			if r.Status != "blocked" || chat.StateOf(*r) != chat.Blocked {
				t.Fatalf("held at the screen, status %q and state %q; want blocked (recorded %v)", r.Status, chat.StateOf(*r), recorded())
			}
			if len(mail())+cards() != 0 {
				t.Fatalf("told before the block stood past its limit: %v, %d cards", mail(), cards())
			}
			// What yardr down, a note and a stalled send type goes here too.
			for name, err := range map[string]error{
				"Nudge":        h.Nudge(ctx, r.Handle, "write your handoff"),
				"NudgeDirect":  h.NudgeDirect(ctx, r.Handle, "a note was added"),
				"SubmitPrompt": h.SubmitPrompt(ctx, r.Handle),
			} {
				if !errors.Is(err, dispatch.ErrAgentBlocked) {
					t.Errorf("%s at the screen = %v, want it refused", name, err)
				}
			}
			if after := typed(); after != got {
				t.Errorf("typed into the screen: %q", strings.TrimPrefix(after, got))
			}

			aged.age = 6 * time.Minute // the block is past its limit
			pass(2)
			text, _ := mailText(mail(), "me")
			if len(mail()) != 1 || cards() != 1 || !strings.HasPrefix(text, "yardmaster's line session has been blocked for ") {
				t.Fatalf("past the limit: mail %q of %d, %d cards; want one of each", text, len(mail()), cards())
			}
			if stalled := journal("session_stalled"); len(stalled) != 0 {
				t.Errorf("session_stalled for a block that is told already: %v", stalled)
			}

			draw("input")
			pass(3)
			after := strings.ReplaceAll(strings.TrimPrefix(typed(), got), "box tab\n", "")
			if after != "input prompt\n" || r.Handle[store.PendingPrompt] != nil || r.Status != "idle" || chat.StateOf(*r) != chat.Idle {
				t.Fatalf("screen gone: typed %q after it, status %q, state %q, handle %v; want the prompt typed and idle again",
					after, r.Status, chat.StateOf(*r), r.Handle)
			}
			if len(mail()) != 1 || cards() != 0 {
				t.Errorf("screen gone: %d mails and %d open cards; want the card taken back and nothing told again", len(mail()), cards())
			}
		})
	}
}

// agedStore reads every crew_status as age old, so that a block stands past
// its limit with no wait: this package cannot set the daemon's clock.
type agedStore struct {
	store.API
	age time.Duration
}

func (s *agedStore) EventsOfKind(ctx context.Context, kind string, limit int) ([]store.Event, error) {
	evs, err := s.API.EventsOfKind(ctx, kind, limit)
	if kind == "crew_status" {
		for i := range evs {
			evs[i].At = evs[i].At.Add(-s.age)
		}
	}
	return evs, err
}

// mailText is the text of the first of mail sent to to.
func mailText(mail []store.Event, to string) (string, bool) {
	for _, e := range mail {
		if e.Data["to"] == to {
			text, _ := e.Data["text"].(string)
			return text, true
		}
	}
	return "", false
}
