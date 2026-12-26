package rpc

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
)

// Every method the socket serves has a class in Access, and Access names
// none it does not serve: a method added to store.API cannot ship without
// someone saying who may call it.
func TestAccessClassesEveryServedMethod(t *testing.T) {
	t.Parallel()
	served := newAPI(nil, StreamWriteTimeout).methods
	// These calls are served on the socket and implemented outside store.API.
	computed := []string{"Arrivals", "Flows", "Providers", "ProviderStatus", "SourceStatus", "ProviderStep", "DepotFile", "PutBlobPart", "Limits", "Cards", "GetCard", "ActCard", "CallerKind"}
	for _, name := range computed {
		if _, ok := served[name]; !ok {
			t.Errorf("%s is not served on the socket", name)
		}
	}
	if n := reflect.TypeOf((*store.API)(nil)).Elem().NumMethod(); len(served) != n-len(notCallable)+len(computed) {
		t.Fatalf("the socket serves %d methods, store.API has %d less %d not callable plus %d computed", len(served), n, len(notCallable), len(computed))
	}
	for name := range served {
		if Access[name] == Unclassed {
			t.Errorf("%s is served on the socket with no class in Access: say who may call it", name)
		}
	}
	for name := range Access {
		if _, ok := served[name]; !ok {
			t.Errorf("Access classes %s, which the socket does not serve", name)
		}
	}
	// Anyone may ask who the socket takes them to be, the unidentified too:
	// it changes nothing, and yardr down asks it before it stops anything.
	if got := Access["CallerKind"]; got != Read {
		t.Errorf("CallerKind has class %v, want read", got)
	}
	// These calls show member-only information, make a member's claim or give
	// up a queued message to a linked yard (PeerSendDisallowed, whose name reads
	// as a question): none is for a bead's agent or an unknown peer.
	for _, name := range []string{"PlanRun", "TakeBead", "PeerSendDisallowed"} {
		if got := Access[name]; got != Admin {
			t.Errorf("%s has class %v, want admin", name, got)
		}
	}
	for _, name := range []string{"SessionScreen", "SessionAction", "InterruptSession", "ClearNudgeHold", "Line", "Providers", "ProviderStatus", "SourceStatus", "SourceChecked", "Prime", "Teammates", "TelemetryShow", "TelemetrySet", "SetSwitch", "DevicePairState", "DevicePairOpenSelf", "DevicePairCodeSelf", "DevicePairAskOwn", "LoginCode", "DepotFile"} {
		if got := Access[name]; got != Operator {
			t.Errorf("%s has class %v, want operator", name, got)
		}
	}
}

// Who each class lets through, by the kind of caller: a bead's pane only
// to what is read or marked for agents, a crew member's pane to all but
// the operator's and the daemon's, and the daemon's calls to the daemon.
func TestClassAllows(t *testing.T) {
	t.Parallel()
	kinds := []store.CallerKind{store.CallerOwner, store.CallerUnknown, store.CallerPerson, store.CallerBead, store.CallerCrew, store.CallerDaemon, store.CallerScript}
	want := map[Class][]bool{
		// owner, unknown, person, bead, crew, daemon, script
		Unclassed:        {true, false, false, false, false, false, false},
		Read:             {true, true, true, true, true, true, true},
		Agent:            {true, false, true, true, true, true, true},
		Admin:            {true, false, true, false, true, true, true},
		Operator:         {true, false, true, false, false, true, true},
		Daemon:           {true, false, false, false, false, true, false},
		DaemonOrOperator: {true, false, true, false, false, true, true},
	}
	for c, row := range want {
		for i, k := range kinds {
			if got := c.allows(k); got != row[i] {
				t.Errorf("class %v allows %s = %v, want %v", c, k, got, row[i])
			}
		}
	}
}

// Finding the caller is about half of what a read costs the server, and no
// answer would refuse one, so only the other classes ask for it. The daemon check
// is the first thing store.CallerOf asks, so it counts the asking.
func TestOnlyWritesAskWhoCalls(t *testing.T) {
	t.Parallel()
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	asked := 0
	st.SetDaemonChecker(func(int) bool { asked++; return true })
	ctx := store.WithCaller(context.Background(), os.Getpid())
	for name, c := range Access {
		asked = 0
		if err := allowed(ctx, st, name); err != nil {
			t.Errorf("%s refused to the daemon: %v", name, err)
		}
		want := 1
		if c == Read {
			want = 0
		}
		if asked != want {
			t.Errorf("%s (class %v) asked who calls %d times, want %d", name, c, asked, want)
		}
	}
	asked = 0
	if err := allowed(ctx, st, "NoSuchCall"); err == nil || asked != 1 {
		t.Errorf("a call with no class: %v, asked %d times, want it refused after asking once", err, asked)
	}
}

func TestEveryOperatorCallRefusesEveryHarnessCrewPane(t *testing.T) {
	t.Parallel()
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	owner := store.WithCaller(context.Background(), 0)
	for _, harness := range agents.Harnesses {
		// Herdr starts each client under the pane shell. A standalone
		// OpenCode server adds another process between the client and its
		// tool command; the other clients run tools under the client itself.
		layers := 1
		if slices.Contains(harness.Flags.Always, "--standalone") {
			layers++
		}
		shell, command, stop := paneToolProcesses(t, layers)
		ps, err := peer.Describe(shell)
		if err != nil {
			t.Fatal(err)
		}
		name := "crew-" + harness.Kind
		handle := map[string]any{"shell_pid": shell, "shell_start": ps.Start}
		if _, err = st.PutCrew(owner, store.CrewMember{Name: name, Runner: "herdr", Config: map[string]any{"kind": harness.Kind}}, "jo"); err != nil {
			t.Fatal(err)
		}
		if err = st.CrewStartedFor(owner, name, "", handle); err != nil {
			t.Fatal(err)
		}
		ctx := store.WithCaller(context.Background(), command)
		if got, err := st.CallerOf(ctx); err != nil || got != store.CallerCrew {
			t.Fatalf("harness %s caller = %v, %v; want crew", harness.Kind, got, err)
		}
		if got, err := st.PaneAuthor(ctx, "jo"); err != nil || got != name {
			t.Fatalf("harness %s pane author = %q, %v; want %q", harness.Kind, got, err, name)
		}
		for name, class := range Access {
			if class == Operator || class == DaemonOrOperator {
				if err := allowed(ctx, st, name); err == nil || !strings.Contains(err.Error(), "is the operator's alone; this is a crew member's pane") {
					t.Errorf("%s from harness %s crew pane: %v; want the operator-only refusal", name, harness.Kind, err)
				}
			}
		}
		stop()
	}
	t.Run("stray callers", testStrayCallers)
}

// paneToolProcesses runs a tool command below a pane shell with the given
// number of client or server processes in between, as a harness does.
func paneToolProcesses(t *testing.T, layers int) (shell, command int, stop func()) {
	t.Helper()
	script := "sleep 300 & echo $!; wait"
	for range layers {
		script = "sh -c " + shellQuote(script) + " & wait"
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}
	t.Cleanup(stop)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read pane tool pid: %v", err)
	}
	command, err = strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("parse pane tool pid %q: %v", line, err)
	}
	return cmd.Process.Pid, command, stop
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func TestSocketPeerWithoutCredentialsCanOnlyRead(t *testing.T) {
	t.Parallel()

	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ctx := ConnContext(context.Background(), conn)
	if kind, err := st.CallerOf(ctx); err != nil || kind != store.CallerUnknown {
		t.Fatalf("caller = %v, %v: want an unidentified socket peer", kind, err)
	}
	for _, method := range []string{"Groups", "CallerKind"} {
		if err := allowed(ctx, st, method); err != nil {
			t.Errorf("read call %s from an unidentified peer: %v", method, err)
		}
	}
	for _, method := range []string{"AddNote", "PutGroup", "Claim", "Backup", "SessionScreen", "SessionAction", "InterruptSession", "ClearNudgeHold", "Line", "Prime", "TelemetryShow", "TelemetrySet", "SetSwitch", "PlanRun", "PeerSendDisallowed"} {
		if err := allowed(ctx, st, method); err == nil {
			t.Errorf("%s from an unidentified peer was allowed", method)
		}
	}
}
