// Command term gives an isolated herdr server a client with colours,
// without needing a person at a terminal.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func main() {
	if len(os.Args) != 3 && len(os.Args) != 5 {
		log.Fatal("usage: term D SECONDS [ROWS COLS]")
	}
	d := os.Args[1]
	duration, err := time.ParseDuration(os.Args[2] + "s")
	if err != nil || duration <= 0 {
		log.Fatal("term needs a positive number of seconds")
	}
	size := unix.Winsize{Row: 45, Col: 170}
	if len(os.Args) == 5 {
		size.Row = dimension(os.Args[3])
		size.Col = dimension(os.Args[4])
	}
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		log.Fatal(err)
	}
	fd := int(master.Fd())
	name, err := unlock(fd)
	if err != nil {
		log.Fatal(err)
	}
	slave, err := os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		log.Fatal(err)
	}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &size); err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(d, "e"), "herdr")
	cmd.Dir = filepath.Join(d, "h")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		log.Fatal(err)
	}
	slave.Close()
	go answer(master, master)
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func dimension(s string) uint16 {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		log.Fatalf("invalid terminal dimension %q", s)
	}
	return uint16(n)
}

// Queries may cross a pty read. Only keep a possible query, including
// the second escape in an OSC string terminator. Discard the drawing.
func answer(r io.Reader, w io.Writer) {
	replies := map[string]string{
		"\x1b[c": "\x1b[?62;22c", "\x1b[0c": "\x1b[?62;22c",
		"\x1b[>c": "\x1b[>1;10;0c", "\x1b[>0c": "\x1b[>1;10;0c",
		"\x1b[6n": "\x1b[1;1R", "\x1b[?u": "\x1b[?0u", "\x1b[>0q": "\x1bP>|pty-host 1\x1b\\",
	}
	for _, end := range []string{"\a", "\x1b\\"} {
		for n, colour := range []string{"rgb:cccc/cccc/cccc", "rgb:1e1e/1e1e/1e1e", "rgb:cccc/cccc/cccc"} {
			prefix := fmt.Sprintf("\x1b]%d;", n+10)
			replies[prefix+"?"+end] = prefix + colour + end
		}
	}
	prefixes := make(map[string]bool)
	for query := range replies {
		for i := 1; i < len(query); i++ {
			prefixes[query[:i]] = true
		}
	}
	in := bufio.NewReader(r)
	var seq []byte
	for {
		b, err := in.ReadByte()
		if err != nil {
			return
		}
		if len(seq) == 0 && b != '\x1b' {
			continue
		}
		seq = append(seq, b)
		if prefixes[string(seq)] {
			continue
		}
		if reply := replies[string(seq)]; reply != "" {
			if _, err := io.WriteString(w, reply); err != nil {
				return
			}
		}
		seq = seq[:0]
		if b == '\x1b' {
			seq = append(seq, b)
		}
	}
}
