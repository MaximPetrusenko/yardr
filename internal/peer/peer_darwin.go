package peer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/sys/unix"
)

// macOS reports the peer's pid through LOCAL_PEERPID and, having no /proc,
// a process's state, start time and parent through kern.proc.pid.
func peerPID(fd int) (int, error) {
	return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}

func HaveStat() bool { return true }

// stat reads kern.proc.pid. The start time is microseconds since the
// epoch, as the kernel stamps it at fork. A pid with no process is
// fs.ErrNotExist: sysctl answers it with no record, which the wrapper
// reports as EIO.
func stat(pid int) (Stat, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if errors.Is(err, unix.EIO) || errors.Is(err, unix.ESRCH) {
		return Stat{}, fmt.Errorf("pid %d: %w", pid, fs.ErrNotExist)
	}
	if err != nil {
		return Stat{}, fmt.Errorf("pid %d: %w", pid, err)
	}
	p := k.Proc
	// p_stat: SIDL 1, SRUN 2, SSLEEP 3, SSTOP 4, SZOMB 5.
	state := byte('?')
	if p.P_stat >= 1 && p.P_stat <= 5 {
		state = "IRSTZ"[p.P_stat-1]
	}
	start := uint64(p.P_starttime.Sec)*1_000_000 + uint64(p.P_starttime.Usec)
	// e_tdev is NODEV, -1, where there is no controlling terminal.
	var tty uint64
	if k.Eproc.Tdev != -1 {
		tty = uint64(uint32(k.Eproc.Tdev))
	}
	return Stat{State: state, Start: start, PPID: int(k.Eproc.Ppid), TTY: tty}, nil
}

// environ reads kern.procargs2, which holds the arguments of pid as well as
// its environment.
func environ(pid int) ([]byte, error) {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, fmt.Errorf("pid %d: environment: %w", pid, err)
	}
	return b, nil
}

// envBlock is the environment within what kern.procargs2 answers: the count
// of the arguments, the program's path, NULs to align what follows, the
// arguments, then the environment.
func envBlock(b []byte) []byte {
	if len(b) < 4 {
		return nil
	}
	argc := binary.NativeEndian.Uint32(b)
	_, b, _ = bytes.Cut(b[4:], []byte{0})
	b = bytes.TrimLeft(b, "\x00")
	for ; argc > 0 && len(b) > 0; argc-- {
		_, b, _ = bytes.Cut(b, []byte{0})
	}
	return b
}

// session is the id of pid's session, which is its leader's pid. getsid
// answers for a process of any session.
func session(pid int) (int, error) { return unix.Getsid(pid) }

// group is unsupported: a group's states are read from Linux's /proc alone,
// and macOS has none.
func group(int) ([]Member, error) { return nil, errors.ErrUnsupported }
