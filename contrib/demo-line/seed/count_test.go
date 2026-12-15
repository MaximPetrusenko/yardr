package main

import "testing"

func TestCountWords(t *testing.T) {
	tests := []struct {
		name string
		text string
		want int
	}{
		{"nothing", "", 0},
		{"one word", "one", 1},
		{"words split by spaces", "one two three", 3},
		{"tabs and newlines split words too", "one\ttwo\nthree\r\nfour", 4},
		{"extra white space is no word", "  one \n\n two\t ", 2},
		{"only white space", " \n\t ", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := countWords([]byte(tt.text)); got != tt.want {
				t.Errorf("countWords(%q) = %d, want %d", tt.text, got, tt.want)
			}
		})
	}
}
