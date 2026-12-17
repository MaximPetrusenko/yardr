package main

import (
	"strings"
	"testing"
	"testing/iotest"
)

func TestQueries(t *testing.T) {
	t.Parallel()
	draw := "draw\x1b[0m\x1b]10;?\a\x1b]11;?\x1b\\more\x1b[0c\x1b[>c\x1b[6n\x1b[?u\x1b[>0q"
	var out strings.Builder
	answer(iotest.OneByteReader(strings.NewReader(draw)), &out)
	want := "\x1b]10;rgb:cccc/cccc/cccc\a\x1b]11;rgb:1e1e/1e1e/1e1e\x1b\\\x1b[?62;22c\x1b[>1;10;0c\x1b[1;1R\x1b[?0u\x1bP>|pty-host 1\x1b\\"
	if out.String() != want {
		t.Errorf("replies %q, want %q", out.String(), want)
	}
}
