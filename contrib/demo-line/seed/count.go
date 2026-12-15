package main

import "bytes"

// countWords returns how many words text holds. A word is a run of
// characters with no white space in it.
func countWords(text []byte) int {
	return len(bytes.Fields(text))
}
