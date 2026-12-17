package compute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

const heldKey = "YARDR_COMPUTE_HELD="

var errOff = errors.New("tickets off")

// TakeAll waits for the full count in effect at grant time. The daemon
// supervises the command itself, so it needs the id to pass to the gate
// and the release to call after the process group has stopped.
func (p *Pool) TakeAll(ctx context.Context, command string) (string, func() error, error) {
	o := p.ask(Request{Class: "landing", Weight: math.MaxInt, Command: oneLine(command)})
	release := func() error { return o.finish(p) }
	if err := o.wait(ctx, p, "", io.Discard, time.After); err != nil {
		if errors.Is(err, errOff) {
			return "", func() error { return nil }, release()
		}
		return "", nil, errors.Join(err, release())
	}
	return o.ID, release, nil
}

// Run borrows a live hold or waits for a new one, then returns the
// command's status. A nonzero status needs no diagnostic of our own.
func (p *Pool) Run(ctx context.Context, r Request, cmd *exec.Cmd) (int, error) {
	if !slices.Contains(classes, r.Class) {
		return 0, fmt.Errorf("unknown compute class %q, want landing, review or build", r.Class)
	}
	if r.Weight < 1 {
		return 0, errors.New("compute weight must be positive")
	}
	if r.Command == "" {
		r.Command = strings.Join(cmd.Args[:min(len(cmd.Args), 4)], " ")
	}
	r.Command = oneLine(r.Command)
	warn := cmd.Stderr
	if warn == nil {
		warn = io.Discard
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(signals)
	var inherited string
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(s string) bool {
		if id, ok := strings.CutPrefix(s, heldKey); ok {
			inherited = id
			return true
		}
		return false
	})
	o := p.ask(r)
	release := func() {
		if err := o.finish(p); err != nil {
			fmt.Fprintln(warn, "compute: release:", err)
		}
	}
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan error, 1)
	go func() { ready <- o.wait(waitCtx, p, inherited, warn, time.After) }()
	select {
	case sig := <-signals:
		cancel()
		<-ready
		release()
		return 128 + int(sig.(syscall.Signal)), nil
	case err := <-ready:
		if err != nil {
			release()
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			fmt.Fprintf(warn, "compute: %v, running without a ticket\n", err)
		} else {
			defer release()
			cmd.Env = append(cmd.Env, heldKey+o.ID)
		}
	}
	return runGroup(cmd, signals)
}

func oneLine(s string) string {
	words := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	runes := []rune(words)
	if len(runes) > 100 {
		return string(runes[:99]) + "…"
	}
	return words
}

func (o *owner) wait(ctx context.Context, p *Pool, inherited string, w io.Writer, after func(time.Duration) <-chan time.Time) error {
	var next time.Time
	warned := false
	for {
		l, place, err := o.try(ctx, p, inherited)
		if err != nil {
			return err
		}
		if l.Invalid && !warned {
			fmt.Fprintln(w, InvalidCount)
			warned = true
		}
		if place == 0 {
			if !next.IsZero() {
				fmt.Fprintf(w, "compute: waited %d s\n", p.now().Sub(time.Unix(0, o.Asked))/time.Second)
			}
			if l.Off {
				return errOff
			}
			return nil
		}
		now := p.now()
		if next.IsZero() {
			fmt.Fprintf(w, "compute: wait started at %d\n", time.Unix(0, o.Asked).Unix())
		}
		if !now.Before(next) {
			fmt.Fprintln(w, l.waitLine(place))
			next = now.Add(time.Minute)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-after(time.Second):
		}
	}
}

// A foreground command must also own the terminal while it runs, or
// the kernel stops its new process group on the first read from stdin.
func runGroup(cmd *exec.Cmd, signals <-chan os.Signal) (int, error) {
	attr := &syscall.SysProcAttr{Setpgid: true}
	if in, ok := cmd.Stdin.(*os.File); ok {
		fd := int(in.Fd())
		if group, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err == nil && group == syscall.Getpgrp() {
			attr.Foreground, attr.Ctty = true, fd
			defer func() {
				// Reclaiming the terminal is itself a background terminal write.
				signal.Ignore(syscall.SIGTTOU)
				_ = unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, group)
				signal.Reset(syscall.SIGTTOU)
			}()
		}
	}
	cmd.SysProcAttr = attr
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case sig := <-signals:
			_ = syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
		case err := <-done:
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return 0, err
			}
			status := exit.Sys().(syscall.WaitStatus)
			if status.Signaled() {
				return 128 + int(status.Signal()), nil
			}
			return status.ExitStatus(), nil
		}
	}
}
