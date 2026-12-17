package compute

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"time"
)

func TestWait(t *testing.T) {
	t.Parallel()
	home := t.TempDir()

	p := New(home, idle)
	now := time.Now()
	p.now = func() time.Time { return now }
	check(t, p.Set(t.Context(), "1", "ada", ""))
	r := Request{Session: "one", Class: "build", Weight: 1, Bead: "yardr-ab12", Command: "go test"}
	holder := p.ask(r)
	_, _, err := holder.try(t.Context(), p, "")
	check(t, err)
	check(t, os.WriteFile(filepath.Join(p.dir, "tickets"), []byte("bad"), 0600))
	// Keep the automatic count at one on every host.
	p.read = func(context.Context, string) (Reading, error) { return Reading{Pressure: 50}, nil }
	check(t, os.Remove(filepath.Join(p.dir, "reading")))
	var b bytes.Buffer
	waiter := p.ask(r)
	start := fmt.Sprintf("compute: wait started at %d", now.Unix())
	ticks := 0
	after := func(d time.Duration) <-chan time.Time {
		if d != time.Second || ticks > 121 {
			t.Fatalf("tick %d after %v", ticks, d)
		}
		if got := strings.Count(b.String(), "1st in line"); got != 1+ticks/60 {
			t.Fatalf("after %d seconds: %s", ticks, b.String())
		}
		ticks++
		now = now.Add(d)
		if ticks == 121 {
			check(t, holder.finish(p))
		}
		ch := make(chan time.Time, 1)
		ch <- now
		return ch
	}
	check(t, waiter.wait(t.Context(), p, "", &b, after))
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 6 || lines[0] != InvalidCount || lines[1] != start {
		t.Fatal(b.String())
	}
	for minute, line := range lines[2:5] {
		want := fmt.Sprintf("compute: 1st in line. 1 of %d tickets in effect (pressure 50%%). Held: yardr-ab12, weight 1, go test, %d m.", max(1, runtime.NumCPU()/3), minute)
		if line != want {
			t.Fatalf("got %q, want %q", line, want)
		}
	}
	check(t, waiter.finish(p))
	if !strings.HasSuffix(b.String(), "compute: waited 121 s\n") {
		t.Fatal(b.String())
	}
}

func TestRun(t *testing.T) {
	t.Parallel()
	p := New(t.TempDir(), idle)
	check(t, p.Set(t.Context(), "1", "ada", ""))
	r := Request{Session: "child", Class: "review", Weight: 1}
	run := func(p *Pool, script, id string, want int) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = []string{heldKey + id}
		var out bytes.Buffer
		cmd.Stdout = &out
		code, err := p.Run(ctx, r, cmd)
		check(t, err)
		if code != want {
			t.Fatalf("%s: exit %d, want %d", script, code, want)
		}
		return out.String()
	}
	o := p.ask(r)
	_, _, err := o.try(t.Context(), p, "")
	check(t, err)
	const show = `printf '%s' "$YARDR_COMPUTE_HELD"`
	if got := run(p, show, o.ID, 0); got != o.ID {
		t.Fatal(got)
	}
	check(t, o.finish(p))
	if got := run(p, show, o.ID, 0); got == "" || got == o.ID {
		t.Fatal(got)
	}
	run(p, "exit 37", "", 37)
	run(p, "kill -TERM $$", "", 143)
	if rows := logOf(t, p); len(rows) != 5 {
		t.Fatal(rows)
	}
	run(New("", idle), `test -z "${YARDR_COMPUTE_HELD+x}"`, o.ID, 0)
}

// Only a separate process can lose its own locks to SIGKILL. Its command
// blocks on the test's pipe, so it stays alive across the next scan.
func TestSignals(t *testing.T) {
	t.Parallel()
	if script := os.Getenv("COMPUTE_TEST_SCRIPT"); script != "" {
		p := New(os.Getenv("HOME"), idle)
		cmd := exec.Command("sh", "-c", script)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		code, err := p.Run(t.Context(), Request{Session: os.Getenv("YARDR_SESSION"), Class: "build", Weight: 1}, cmd)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(code)
	}
	home := t.TempDir()
	p := New(home, idle)
	check(t, p.Set(t.Context(), "1", "ada", ""))
	type child struct {
		cmd   *exec.Cmd
		lines *bufio.Reader
		send  *os.File
	}
	start := func(yard, session, script string) child {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestSignals$")
		cmd.Env = []string{"HOME=" + home, "YARDR_HOME=" + filepath.Join(home, yard), "YARDR_SESSION=" + session, "COMPUTE_TEST_SCRIPT=" + script, "PATH=/bin:/usr/bin"}
		in, send, err := os.Pipe()
		cmd.Stdin = in
		check(t, err)
		out, w, err := os.Pipe()
		check(t, err)
		cmd.Stdout, cmd.Stderr = w, w
		check(t, cmd.Start())
		w.Close()
		in.Close()
		t.Cleanup(func() {
			send.Close()
			out.Close()
			if cmd.ProcessState == nil {
				cmd.Process.Kill()
				cmd.Wait()
			}
		})
		check(t, out.SetReadDeadline(time.Now().Add(15*time.Second)))
		return child{cmd, bufio.NewReader(out), send}
	}
	line := func(c child, want string) {
		t.Helper()
		got, err := c.lines.ReadString('\n')
		if err != nil || !strings.Contains(got, want) {
			t.Fatalf("read %q, %v, want %q", got, err, want)
		}
	}
	wait := func(c child, want int) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- c.cmd.Wait() }()
		select {
		case err := <-done:
			if got := c.cmd.ProcessState.ExitCode(); got != want {
				t.Fatalf("exit %d, want %d: %v", got, want, err)
			}
		case <-time.After(10 * time.Second):
			c.cmd.Process.Kill()
			<-done
			t.Fatal("caller did not exit")
		}
	}
	holder := start("a", "holder", "echo ready; read answer && echo survived")
	line(holder, "ready")
	queued := start("b", "queued", "echo ran")
	line(queued, "wait started")
	// Another caller may have stopped to read the machine. The waiter
	// must still be able to give up its place without waiting for that read.
	grant, err := p.grantLock(t.Context())
	check(t, err)
	t.Cleanup(func() { grant.Close() })
	check(t, queued.cmd.Process.Signal(syscall.SIGTERM))
	wait(queued, 143)
	check(t, grant.Close())
	files, err := os.ReadDir(filepath.Join(p.dir, "waiting"))
	check(t, err)
	if len(files) != 0 {
		t.Fatal(files)
	}
	dead := start("b", "dead", "echo ran")
	line(dead, "wait started")
	check(t, dead.cmd.Process.Kill())
	wait(dead, -1)
	a := start("a", "first", "echo ran")
	b := start("b", "second", "echo ran")
	for _, c := range []child{a, b} {
		line(c, "wait started")
	}
	if l := list(t, p); len(l.Held) != 1 || len(l.Waiting) != 2 || l.Tickets != 1 {
		t.Fatal(l)
	}
	check(t, p.Set(t.Context(), "off", "ada", ""))
	for _, c := range []child{a, b} {
		line(c, "in line")
		line(c, "waited")
		line(c, "tickets off")
		line(c, "ran")
		wait(c, 0)
	}
	check(t, holder.cmd.Process.Kill())
	wait(holder, -1)
	check(t, p.Set(t.Context(), "1", "ada", ""))
	if l := list(t, p); len(l.Waiting)+len(l.Held) != 0 {
		t.Fatal(l)
	}
	// Wait must not have closed the child's input. Prove that the
	// ticket disappeared while the orphan still had its descriptors.
	_, err = fmt.Fprintln(holder.send, "continue")
	check(t, err)
	line(holder, "survived")
	rows := logOf(t, p)
	ended := map[string]bool{}
	for _, r := range rows {
		if r.ID == "" {
			continue
		}
		if r.Asked == 0 || r.Ended < r.Asked || (r.Granted != 0) != (r.Session == "holder") {
			t.Fatal(r)
		}
		ended[r.Session] = true
	}
	for _, s := range []string{"holder", "dead", "queued", "first", "second"} {
		if !ended[s] {
			t.Errorf("missing %s in %+v", s, rows)
		}
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		c := start("a", "forward", "echo ready; read answer")
		line(c, "ready")
		check(t, c.cmd.Process.Signal(sig))
		wait(c, 128+int(sig))
	}
}
