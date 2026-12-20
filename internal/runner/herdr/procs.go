package herdr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/runner"
)

const (
	// stopKillGrace is how long Stop waits after SIGTERM for a closed pane's
	// surviving descendants to exit before sending SIGKILL.
	stopKillGrace = 5 * time.Second

	// stopKillPoll is how often Stop re-checks whether signalled descendants
	// have exited while waiting out stopKillGrace.
	stopKillPoll = 50 * time.Millisecond

	// stopSnapshotTimeout bounds the ps read that snapshots a pane's
	// descendants before the tab closes: Stop runs inside the dispatcher's
	// pass, so a hung ps must not stall it.
	stopSnapshotTimeout = 5 * time.Second
)

// trackedProc is one descendant process captured before a tab closes, paired
// with its OS start time so signalling never hits a later process that reused
// the same pid.
type trackedProc struct {
	pid   int
	start uint64
}

// procEntry is one (pid, ppid) row from the process table.
type procEntry struct {
	pid  int
	ppid int
}

// procOps abstracts process listing, stat inspection, signalling and timing so
// Stop's descendant walk and TERM-then-KILL sequence can be driven with a fake
// process table in tests. Any nil or zero field uses the OS default.
type procOps struct {
	list     func(ctx context.Context) ([]procEntry, error)
	describe func(pid int) (peer.Stat, error)
	alive    func(pid int, start uint64) bool
	kill     func(pid int, sig syscall.Signal) error
	grace    time.Duration
	poll     time.Duration
	onDone   func()
}

func (h *Herdr) procOps() procOps {
	if h.procs == nil {
		return procOps{}
	}
	return *h.procs
}

func (o procOps) canStat() bool {
	return o.describe != nil || o.alive != nil || peer.HaveStat()
}

func (o procOps) listProcs(ctx context.Context) ([]procEntry, error) {
	if o.list != nil {
		return o.list(ctx)
	}
	return listProcesses(ctx)
}

func (o procOps) procDescribe(pid int) (peer.Stat, error) {
	if o.describe != nil {
		return o.describe(pid)
	}
	return peer.Describe(pid)
}

func (o procOps) procAlive(pid int, start uint64) bool {
	if o.alive != nil {
		return o.alive(pid, start)
	}
	if o.describe != nil {
		st, err := o.describe(pid)
		return err == nil && st.State != 'Z' && st.Start == start
	}
	return peer.Alive(pid, start)
}

func (o procOps) sendSignal(pid int, sig syscall.Signal) error {
	if o.kill != nil {
		return o.kill(pid, sig)
	}
	if pid <= 1 || pid == os.Getpid() {
		return nil
	}
	return syscall.Kill(pid, sig)
}

// listProcesses reads the current process table in one ps call.
func listProcesses(ctx context.Context) ([]procEntry, error) {
	psCtx, cancel := context.WithTimeout(ctx, stopSnapshotTimeout)
	defer cancel()
	out, err := exec.CommandContext(psCtx, "ps", "-A", "-o", "pid=,ppid=").Output()
	if err != nil {
		return nil, err
	}
	return parseProcessTable(out), nil
}

// parseProcessTable parses lines of `<pid> <ppid>` printed by `ps -A -o pid=,ppid=`.
func parseProcessTable(out []byte) []procEntry {
	var entries []procEntry
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil || pid <= 0 || ppid < 0 {
			continue
		}
		entries = append(entries, procEntry{pid: pid, ppid: ppid})
	}
	return entries
}

// paneDescendants returns every live descendant of handle's recorded pane shell
// together with its start time, or nil when the shell cannot be verified as
// still the session's own process. Taking the snapshot before the tab closes
// catches processes that get reparented to pid 1 when the shell exits.
func (h *Herdr) paneDescendants(ctx context.Context, handle map[string]any) []trackedProc {
	ops := h.procOps()
	if !ops.canStat() {
		return nil
	}
	pid, hasPID := runner.UintOf(handle["shell_pid"])
	start, hasStart := runner.UintOf(handle["shell_start"])
	if !hasPID || !hasStart || pid <= 1 || uint64(int(pid)) != pid {
		return nil
	}
	shellPID := int(pid)
	if ops.kill == nil && shellPID == os.Getpid() {
		return nil
	}
	if !ops.procAlive(shellPID, start) {
		return nil
	}
	entries, err := ops.listProcs(ctx)
	if err != nil {
		if h.Log != nil {
			h.Log.Warn("snapshot pane descendants", "shell_pid", shellPID, "err", err)
		}
		return nil
	}
	// Re-check that shell_pid was not reused by another process while ps ran;
	// a shell that simply exited still owned the descendants ps just saw.
	if st, err := ops.procDescribe(shellPID); err == nil && st.Start != start {
		return nil
	}
	return collectDescendants(shellPID, entries, ops)
}

// collectDescendants walks entries from shellPID (excluding shellPID itself)
// and records each live descendant's start time from procDescribe.
func collectDescendants(shellPID int, entries []procEntry, ops procOps) []trackedProc {
	children := make(map[int][]int, len(entries))
	for _, e := range entries {
		if e.pid <= 1 || e.pid == e.ppid {
			continue
		}
		children[e.ppid] = append(children[e.ppid], e.pid)
	}
	seen := map[int]bool{shellPID: true}
	queue := append([]int(nil), children[shellPID]...)
	var procs []trackedProc
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		queue = append(queue, children[p]...)
		if ops.kill == nil && p == os.Getpid() {
			continue
		}
		st, err := ops.procDescribe(p)
		if err != nil || st.State == 'Z' {
			continue
		}
		procs = append(procs, trackedProc{pid: p, start: st.Start})
	}
	return procs
}

// terminateProcs sends SIGTERM to each process in procs that is still alive
// with its recorded start time, waits up to stopKillGrace for them to exit,
// and sends SIGKILL to any that are still alive with the same start time.
func terminateProcs(procs []trackedProc, ops procOps) {
	if ops.onDone != nil {
		defer ops.onDone()
	}
	var live []trackedProc
	for _, p := range procs {
		if !ops.procAlive(p.pid, p.start) {
			continue
		}
		err := ops.sendSignal(p.pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM) {
			continue
		}
		live = append(live, p)
	}
	if len(live) == 0 {
		return
	}

	grace := ops.grace
	if grace <= 0 {
		grace = stopKillGrace
	}
	poll := ops.poll
	if poll <= 0 {
		poll = stopKillPoll
	}
	if poll > grace {
		poll = grace
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		live = filterAlive(live, ops)
		if len(live) == 0 {
			return
		}
		select {
		case <-timer.C:
			for _, p := range live {
				if !ops.procAlive(p.pid, p.start) {
					continue
				}
				_ = ops.sendSignal(p.pid, syscall.SIGKILL)
			}
			return
		case <-ticker.C:
		}
	}
}

func filterAlive(procs []trackedProc, ops procOps) []trackedProc {
	kept := procs[:0]
	for _, p := range procs {
		if ops.procAlive(p.pid, p.start) {
			kept = append(kept, p)
		}
	}
	return kept
}
