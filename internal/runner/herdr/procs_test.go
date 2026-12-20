package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/runner"
	"yardr.dev/yardr/internal/scripttest"
)

func TestParseProcessTable(t *testing.T) {
	t.Parallel()
	raw := []byte("    1     0\n  100    50\n\n  bad line\n  200   100\n  -1 1\n  300 -2\n  400 100 extra\n")
	got := parseProcessTable(raw)
	want := []procEntry{
		{pid: 1, ppid: 0},
		{pid: 100, ppid: 50},
		{pid: 200, ppid: 100},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("parseProcessTable = %v, want %v", got, want)
	}
}

type fakeProc struct {
	ppid       int
	start      uint64
	state      byte
	ignoreTerm bool
	onTerm     func(*fakeProcTable)
}

type sentSignal struct {
	pid int
	sig syscall.Signal
}

// fakeProcTable is an in-memory process table for driving Stop's descendant
// walk and TERM-then-KILL sequence without touching real processes.
type fakeProcTable struct {
	mu      sync.Mutex
	procs   map[int]*fakeProc
	signals []sentSignal
}

func newFakeProcTable(initial map[int]*fakeProc) *fakeProcTable {
	m := make(map[int]*fakeProc, len(initial))
	for pid, p := range initial {
		cp := *p
		if cp.state == 0 {
			cp.state = 'S'
		}
		m[pid] = &cp
	}
	return &fakeProcTable{procs: m}
}

func (f *fakeProcTable) list(_ context.Context) ([]procEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]procEntry, 0, len(f.procs))
	for pid, p := range f.procs {
		out = append(out, procEntry{pid: pid, ppid: p.ppid})
	}
	return out, nil
}

func (f *fakeProcTable) describe(pid int) (peer.Stat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.procs[pid]
	if !ok {
		return peer.Stat{}, fs.ErrNotExist
	}
	return peer.Stat{State: p.state, Start: p.start, PPID: p.ppid}, nil
}

func (f *fakeProcTable) kill(pid int, sig syscall.Signal) error {
	f.mu.Lock()
	f.signals = append(f.signals, sentSignal{pid: pid, sig: sig})
	p, ok := f.procs[pid]
	if !ok {
		f.mu.Unlock()
		return syscall.ESRCH
	}
	var hook func(*fakeProcTable)
	switch sig {
	case syscall.SIGTERM:
		hook = p.onTerm
		if !p.ignoreTerm {
			delete(f.procs, pid)
		}
	case syscall.SIGKILL:
		delete(f.procs, pid)
	}
	f.mu.Unlock()
	if hook != nil {
		hook(f)
	}
	return nil
}

func (f *fakeProcTable) recordedSignals() []sentSignal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.signals)
}

func (f *fakeProcTable) signalsFor(pid int) []syscall.Signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []syscall.Signal
	for _, s := range f.signals {
		if s.pid == pid {
			out = append(out, s.sig)
		}
	}
	return out
}

func (f *fakeProcTable) ops(done chan struct{}, grace time.Duration) *procOps {
	return &procOps{
		list:     f.list,
		describe: f.describe,
		kill:     f.kill,
		grace:    grace,
		poll:     5 * time.Millisecond,
		onDone: func() {
			if done != nil {
				close(done)
			}
		},
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop cleanup goroutine did not finish")
	}
}

// Stop snapshots descendants before closing the tab, returns without waiting
// for the grace period, TERMs every surviving descendant (including one
// reparented to pid 1 when the tab closes), and KILLs one that ignores TERM
// after the grace while leaving unrelated processes and the shell untouched.
func TestHerdrStopTerminatesDescendants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("TERMs descendants, reparented children included, and KILLs TERM-ignoring survivor", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			50:  {ppid: 1, start: 500},
			100: {ppid: 50, start: 1000},                    // pane shell
			101: {ppid: 100, start: 1001},                   // agent: exits on TERM
			102: {ppid: 101, start: 1002, ignoreTerm: true}, // gate: ignores TERM, needs KILL
			103: {ppid: 102, start: 1003},                   // grandchild: reparented to pid 1 during tab close
			200: {ppid: 1, start: 2000},                     // unrelated
		})

		// When fake herdr runs tab close it creates closed; on the next
		// describe, the shell exits and pid 103 is reparented to pid 1,
		// matching an orphan whose snapshot was taken before the close.
		closed := filepath.Join(t.TempDir(), "closed")
		var reparentOnce sync.Once
		baseDescribe := table.describe
		describe := func(pid int) (peer.Stat, error) {
			if _, err := os.Stat(closed); err == nil {
				reparentOnce.Do(func() {
					table.mu.Lock()
					delete(table.procs, 100)
					if p := table.procs[103]; p != nil {
						p.ppid = 1
					}
					table.mu.Unlock()
				})
			}
			return baseDescribe(pid)
		}

		// Gate kill so we can assert Stop returns before terminateProcs finishes.
		allowKill := make(chan struct{})
		done := make(chan struct{})
		ops := &procOps{
			list:     table.list,
			describe: describe,
			kill: func(pid int, sig syscall.Signal) error {
				<-allowKill
				return table.kill(pid, sig)
			},
			grace:  60 * time.Millisecond,
			poll:   5 * time.Millisecond,
			onDone: func() { close(done) },
		}
		h := &Herdr{
			Bin: fakeHerdrBin(t, `case "$1 $2" in
  "tab close") : > `+closed+`; echo '{"result":{"type":"ok"}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`),
			procs: ops,
		}
		handle := map[string]any{
			"tab":         "t1",
			"pane":        "p1",
			"shell_pid":   float64(100), // float64 as after JSON round-trip in the store
			"shell_start": float64(1000),
		}
		if err := h.Stop(ctx, handle); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		// Stop must return after tab close without waiting for TERM/grace/KILL.
		select {
		case <-done:
			t.Fatal("Stop waited for background kill goroutine")
		default:
		}
		close(allowKill)
		waitDone(t, done)

		if got := table.signalsFor(101); !slices.Equal(got, []syscall.Signal{syscall.SIGTERM}) {
			t.Errorf("pid 101 signals = %v, want [SIGTERM]", got)
		}
		if got := table.signalsFor(102); !slices.Equal(got, []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}) {
			t.Errorf("pid 102 signals = %v, want [SIGTERM SIGKILL]", got)
		}
		if got := table.signalsFor(103); !slices.Equal(got, []syscall.Signal{syscall.SIGTERM}) {
			t.Errorf("pid 103 (reparented) signals = %v, want [SIGTERM]", got)
		}
		for _, untouched := range []int{50, 100, 200} {
			if got := table.signalsFor(untouched); len(got) != 0 {
				t.Errorf("pid %d should not be signalled, got %v", untouched, got)
			}
		}
	})

	t.Run("reused descendant pid before TERM gets no signal", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			100: {ppid: 1, start: 1000},
			101: {ppid: 100, start: 1001}, // replaced during tab close
			102: {ppid: 100, start: 1002}, // still ours
		})
		closed := filepath.Join(t.TempDir(), "closed")
		var reuseOnce sync.Once
		baseDescribe := table.describe
		describe := func(pid int) (peer.Stat, error) {
			if _, err := os.Stat(closed); err == nil {
				reuseOnce.Do(func() {
					table.mu.Lock()
					table.procs[101] = &fakeProc{ppid: 1, start: 9999, state: 'S'}
					table.mu.Unlock()
				})
			}
			return baseDescribe(pid)
		}
		done := make(chan struct{})
		ops := table.ops(done, 50*time.Millisecond)
		ops.describe = describe
		h := &Herdr{
			Bin: fakeHerdrBin(t, `case "$1 $2" in
  "tab close") : > `+closed+`; echo '{"result":{"type":"ok"}}' ;;
  *) echo '{"result":{"type":"ok"}}' ;;
esac`),
			procs: ops,
		}
		if err := h.Stop(ctx, map[string]any{"tab": "t1", "shell_pid": 100, "shell_start": 1000}); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		waitDone(t, done)

		if got := table.signalsFor(101); len(got) != 0 {
			t.Errorf("reused pid 101 got signals %v, want none", got)
		}
		if got := table.signalsFor(102); !slices.Equal(got, []syscall.Signal{syscall.SIGTERM}) {
			t.Errorf("pid 102 signals = %v, want [SIGTERM]", got)
		}
		if st, err := table.describe(101); err != nil || st.Start != 9999 {
			t.Errorf("unrelated process at reused pid 101 was disturbed: %+v, %v", st, err)
		}
	})

	t.Run("reused descendant pid during grace gets no KILL", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			100: {ppid: 1, start: 1000},
			101: {
				ppid:       100,
				start:      1001,
				ignoreTerm: true,
				onTerm: func(f *fakeProcTable) {
					// Process exits after TERM and another process reuses its pid.
					f.mu.Lock()
					f.procs[101] = &fakeProc{ppid: 1, start: 8888, state: 'S'}
					f.mu.Unlock()
				},
			},
		})
		done := make(chan struct{})
		h := &Herdr{
			Bin:   fakeHerdrBin(t, `echo '{"result":{"type":"ok"}}'`),
			procs: table.ops(done, 50*time.Millisecond),
		}
		if err := h.Stop(ctx, map[string]any{"tab": "t1", "shell_pid": 100, "shell_start": 1000}); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		waitDone(t, done)

		if got := table.signalsFor(101); !slices.Equal(got, []syscall.Signal{syscall.SIGTERM}) {
			t.Errorf("pid 101 signals = %v, want [SIGTERM] only (no SIGKILL after reuse)", got)
		}
		if st, err := table.describe(101); err != nil || st.Start != 8888 {
			t.Errorf("reused pid 101 was disturbed: %+v, %v", st, err)
		}
	})

	t.Run("reused, dead or unverifiable shell pid signals nothing", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			handle map[string]any
		}{
			{"reused shell", map[string]any{"tab": "t1", "shell_pid": 100, "shell_start": 999}},
			{"dead shell", map[string]any{"tab": "t1", "shell_pid": 404, "shell_start": 1000}},
			{"missing shell_start", map[string]any{"tab": "t1", "shell_pid": 100}},
			{"missing shell_pid", map[string]any{"tab": "t1", "shell_start": 1000}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				table := newFakeProcTable(map[int]*fakeProc{
					100: {ppid: 1, start: 1000},
					101: {ppid: 100, start: 1001},
				})
				h := &Herdr{
					Bin:   fakeHerdrBin(t, `echo '{"result":{"type":"ok"}}'`),
					procs: table.ops(nil, 50*time.Millisecond),
				}
				if err := h.Stop(ctx, tc.handle); err != nil {
					t.Fatalf("Stop: %v", err)
				}
				if got := table.recordedSignals(); len(got) != 0 {
					t.Errorf("signals = %v, want none", got)
				}
			})
		}
	})

	t.Run("failed tab close signals nothing", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			100: {ppid: 1, start: 1000},
			101: {ppid: 100, start: 1001},
		})
		h := &Herdr{
			Bin:   fakeHerdrBin(t, `echo '{"error":{"code":"server_not_running","message":"down"}}' >&2; exit 1`),
			procs: table.ops(nil, 50*time.Millisecond),
		}
		if err := h.Stop(ctx, map[string]any{"tab": "t1", "shell_pid": 100, "shell_start": 1000}); err == nil {
			t.Fatal("Stop = nil, want error on failed tab close")
		}
		if got := table.recordedSignals(); len(got) != 0 {
			t.Errorf("signals = %v, want none when tab close fails", got)
		}
	})

	t.Run("not_found tab close still signals captured descendants", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			100: {ppid: 1, start: 1000},
			101: {ppid: 100, start: 1001},
		})
		done := make(chan struct{})
		h := &Herdr{
			Bin:   fakeHerdrBin(t, `echo '{"error":{"code":"tab_not_found","message":"gone"}}' >&2; exit 1`),
			procs: table.ops(done, 50*time.Millisecond),
		}
		if err := h.Stop(ctx, map[string]any{"tab": "t1", "shell_pid": 100, "shell_start": 1000}); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		waitDone(t, done)
		if got := table.signalsFor(101); !slices.Equal(got, []syscall.Signal{syscall.SIGTERM}) {
			t.Errorf("pid 101 signals = %v, want [SIGTERM]", got)
		}
	})

	t.Run("shell pid reused during snapshot signals nothing", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			100: {ppid: 1, start: 1000},
			101: {ppid: 100, start: 1001},
		})
		ops := table.ops(nil, 50*time.Millisecond)
		baseList := table.list
		ops.list = func(ctx context.Context) ([]procEntry, error) {
			entries, err := baseList(ctx)
			table.mu.Lock()
			table.procs[100] = &fakeProc{ppid: 1, start: 7777, state: 'S'}
			table.mu.Unlock()
			return entries, err
		}
		h := &Herdr{
			Bin:   fakeHerdrBin(t, `echo '{"result":{"type":"ok"}}'`),
			procs: ops,
		}
		if err := h.Stop(ctx, map[string]any{"tab": "t1", "shell_pid": 100, "shell_start": 1000}); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if got := table.recordedSignals(); len(got) != 0 {
			t.Errorf("signals = %v, want none when shell_pid was reused mid-snapshot", got)
		}
	})

	t.Run("cyclic process table does not loop", func(t *testing.T) {
		t.Parallel()
		table := newFakeProcTable(map[int]*fakeProc{
			100: {ppid: 1, start: 1000},
			101: {ppid: 100, start: 1001},
			102: {ppid: 101, start: 1002},
		})
		ops := table.ops(nil, 50*time.Millisecond)
		// Feed a cyclic list directly to collectDescendants.
		entries := []procEntry{
			{pid: 100, ppid: 1},
			{pid: 101, ppid: 100},
			{pid: 102, ppid: 101},
			{pid: 101, ppid: 102},
		}
		got := collectDescendants(100, entries, *ops)
		if len(got) != 2 {
			t.Fatalf("collectDescendants = %v, want 2 entries (101, 102)", got)
		}
	})
}

// TestHerdrStopKillsSurvivingPaneChild starts an isolated real herdr server,
// opens a pane whose shell backgrounds a nohup process that traps SIGTERM,
// stops the session through Herdr.Stop, and verifies the surviving process is
// gone within 10 seconds (after stopKillGrace triggers SIGKILL).
func TestHerdrStopKillsSurvivingPaneChild(t *testing.T) {
	t.Parallel()
	if !peer.HaveStat() {
		t.Skip("OS reports no process state")
	}
	herdrBin, err := exec.LookPath("herdr")
	if err != nil {
		t.Skip("herdr not on PATH")
	}
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl not on PATH")
	}

	// Short temp dir outside t.TempDir so the unix socket path stays within
	// macOS's 104-byte limit.
	dir, err := os.MkdirTemp("", "yh-stop-")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "h")
	cfg := filepath.Join(dir, "c")
	state := filepath.Join(dir, "s")
	herdrCfg := filepath.Join(cfg, "herdr")
	for _, d := range []string{home, herdrCfg, state} {
		mustT(t, os.MkdirAll(d, 0o700))
	}
	mustT(t, os.WriteFile(filepath.Join(herdrCfg, "config.toml"), []byte(
		"onboarding = false\n[terminal]\ndefault_shell = \"/bin/sh\"\nshell_mode = \"non_login\"\n",
	), 0o600))

	sock := filepath.Join(herdrCfg, "herdr.sock")
	isoEnv := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + cfg,
		"XDG_STATE_HOME=" + state,
		"HERDR_SOCKET_PATH=" + sock,
		"TMPDIR=" + dir,
		"PATH=/usr/local/bin:/usr/bin:/bin",
	}
	if enc := os.Getenv("__CF_USER_TEXT_ENCODING"); enc != "" {
		isoEnv = append(isoEnv, "__CF_USER_TEXT_ENCODING="+enc)
	}

	// Wrapper invokes the real herdr binary with env -i so neither TestMain's
	// dummy HERDR_SOCKET_PATH nor the caller's session can leak in.
	wrapper := filepath.Join(dir, "herdr-iso")
	var envArgs strings.Builder
	for _, kv := range isoEnv {
		fmt.Fprintf(&envArgs, " %q", kv)
	}
	scripttest.Write(t, wrapper, fmt.Sprintf("#!/bin/sh\nexec env -i%s %q \"$@\"\n", envArgs.String(), herdrBin))

	srv := exec.Command(herdrBin, "server")
	srv.Env = isoEnv
	var srvLog bytes.Buffer
	srv.Stdout, srv.Stderr = &srvLog, &srvLog
	mustT(t, srv.Start())
	srvDone := make(chan struct{})
	go func() { _ = srv.Wait(); close(srvDone) }()

	var survivorPID int
	var survivorStart uint64
	t.Cleanup(func() {
		if survivorPID > 1 && peer.Alive(survivorPID, survivorStart) {
			_ = syscall.Kill(survivorPID, syscall.SIGKILL)
		}
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(stopCtx, wrapper, "server", "stop").Run()
		select {
		case <-srvDone:
		case <-time.After(2 * time.Second):
			_ = srv.Process.Kill()
			<-srvDone
		}
		_ = os.RemoveAll(dir)
	})

	ctx := context.Background()
	h := &Herdr{Bin: wrapper, Socket: sock}

	// Wait for the isolated herdr server and prove it holds no external agents.
	var agentsRaw json.RawMessage
	readyDeadline := time.Now().Add(10 * time.Second)
	for {
		raw, err := h.run(ctx, "agent", "list")
		if err == nil {
			agentsRaw = raw
			break
		}
		if time.Now().After(readyDeadline) {
			t.Fatalf("isolated herdr server did not start: %v\nlog:\n%s", err, srvLog.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(string(agentsRaw), `"agents":[]`) {
		t.Fatalf("isolated herdr server is not empty: %s", agentsRaw)
	}

	raw, err := h.run(ctx, "workspace", "create", "--cwd", dir, "--label", "stop-test", "--no-focus")
	mustT(t, err)
	var ws herdrResult
	mustT(t, json.Unmarshal(raw, &ws))
	if ws.Tab.ID == "" || ws.RootPane.ID == "" {
		t.Fatalf("workspace create returned no tab/pane: %s", raw)
	}

	handle := map[string]any{"tab": ws.Tab.ID, "pane": ws.RootPane.ID}
	h.shellOn(ctx, ws.RootPane.ID, handle)
	shellPID, okPID := runner.UintOf(handle["shell_pid"])
	shellStart, okStart := runner.UintOf(handle["shell_start"])
	if !okPID || !okStart || !peer.Alive(int(shellPID), shellStart) {
		t.Fatalf("pane shell not recorded as alive: %v", handle)
	}

	// Background a descendant that detaches into its own session (setsid) and
	// ignores SIGTERM, while keeping a waiting parent under the pane's shell so
	// it descends from shell_pid until tab close kills the shell and reparents
	// it to pid 1.
	pidFile := filepath.Join(dir, "survivor.pid")
	shCmd := fmt.Sprintf(`trap "" TERM; echo $$ > %s.tmp && mv %s.tmp %s; while :; do sleep 1; done`, pidFile, pidFile, pidFile)
	cmd := fmt.Sprintf(
		`perl -MPOSIX=setsid -e 'my $p = fork(); if ($p == 0) { POSIX::setsid() or die; exec @ARGV or die; } waitpid($p, 0);' sh -c '%s' </dev/null >/dev/null 2>&1 &`,
		shCmd,
	)
	if out, err := exec.CommandContext(ctx, wrapper, "pane", "run", ws.RootPane.ID, cmd).CombinedOutput(); err != nil {
		t.Fatalf("herdr pane run: %v: %s", err, out)
	}

	pidText := waitFile(t, pidFile)
	survivorPID, err = strconv.Atoi(strings.TrimSpace(pidText))
	if err != nil || survivorPID <= 1 {
		t.Fatalf("unexpected survivor pid %q (%v)", pidText, err)
	}
	st, err := peer.Describe(survivorPID)
	mustT(t, err)
	survivorStart = st.Start
	if !peer.Alive(survivorPID, survivorStart) {
		t.Fatalf("survivor pid %d is not alive before Stop", survivorPID)
	}
	if !slices.Contains(peer.Ancestors(survivorPID), int(shellPID)) {
		t.Fatalf("survivor pid %d ancestors %v do not include shell %d", survivorPID, peer.Ancestors(survivorPID), shellPID)
	}

	stopStart := time.Now()
	mustT(t, h.Stop(ctx, handle))

	deadline := time.Now().Add(10 * time.Second)
	for peer.Alive(survivorPID, survivorStart) {
		if time.Now().After(deadline) {
			t.Fatalf("survivor pid %d still alive 10 s after Stop", survivorPID)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("survivor pid %d (initial ppid %d, shell %d) gone %s after Stop", survivorPID, st.PPID, shellPID, time.Since(stopStart).Round(time.Millisecond))
}
