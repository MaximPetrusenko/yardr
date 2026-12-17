// Package linuxtest tests contrib/linux-test/run, which runs go test for a
// commit and package pattern inside an Ubuntu 24.04 container like CI's runner.
package linuxtest

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/testload"
)

func TestMain(m *testing.M) {
	code := m.Run()
	scripttest.Remove()
	os.Exit(code)
}

// fuse guards against a hanging container or build on an idle box;
// testload.Scale sizes it for a loaded gate leg.
const fuse = 3 * time.Minute

func TestRunWithoutDocker(t *testing.T) {
	t.Parallel()

	t.Run("docker missing from PATH", func(t *testing.T) {
		t.Parallel()
		empty := t.TempDir()
		cmd := exec.Command("/bin/sh", "./run", "HEAD", "./internal/version")
		cmd.Env = []string{"PATH=" + empty, "HOME=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		assertExit2OneLine(t, out, err, "docker")
	})

	t.Run("docker daemon not running", func(t *testing.T) {
		t.Parallel()
		bin := t.TempDir()
		scripttest.Write(t, filepath.Join(bin, "docker"), "exit 1\n")
		cmd := exec.Command("/bin/sh", "./run", "HEAD", "./internal/version")
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		assertExit2OneLine(t, out, err, "docker")
	})

	t.Run("missing arguments", func(t *testing.T) {
		t.Parallel()
		cmd := exec.Command("/bin/sh", "./run", "HEAD")
		out, err := cmd.CombinedOutput()
		assertExit2OneLine(t, out, err, "usage:")
	})
}

func assertExit2OneLine(t *testing.T, out []byte, err error, wantSubstr string) {
	t.Helper()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 {
		t.Fatalf("got err=%v (want exit 2)\noutput:\n%s", err, out)
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || strings.Contains(trimmed, "\n") {
		t.Fatalf("want exactly one output line, got:\n%s", out)
	}
	if !strings.Contains(trimmed, wantSubstr) {
		t.Fatalf("output %q does not contain %q", trimmed, wantSubstr)
	}
}

func TestRunInLinuxContainer(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not on PATH")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("docker is not running: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(fuse))
	defer cancel()

	cmd := exec.CommandContext(ctx, "./run", "HEAD", "./internal/version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("contrib/linux-test/run HEAD ./internal/version: %v\n%s", err, out)
	}
	s := string(out)
	for _, want := range []string{
		"linux-test: commit ",
		"image yardr-linux-test:",
		"linux-test: go: go version go",
		"linux-test: /usr/bin/go: go version go",
		"yardr.dev/yardr/internal/version",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q:\n%s", want, s)
		}
	}
}
