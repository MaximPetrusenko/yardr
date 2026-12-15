package main

import (
	"strings"
	"testing"
)

func TestInputReadsStandardInput(t *testing.T) {
	got, err := input(nil, strings.NewReader("one two\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "one two\n"; string(got) != want {
		t.Errorf("input() = %q, want %q", got, want)
	}
}
