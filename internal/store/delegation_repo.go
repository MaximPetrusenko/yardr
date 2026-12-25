// The packs repository, as the store reads it: the fetching its owning process
// registers, which the card of a line or connector by its URL is written from
// and approved on (runask_packurl.go, ReadRepoPack). No delegated run takes a
// line from there: what a URL serves is a stranger's to write, and the store
// checks who wrote the mail a run cites, not what it asks for. The telling of
// a delegated pack apply stands here too.
package store

import (
	"context"
	"fmt"
	"strings"
)

// PackFetcher fetches the pack of the packs repository that from names and
// holds it to digest, the pin: the process that owns the store registers
// it (SetPackFetcher) as it registers its reading of the packs it embeds.
// It refuses a URL that is not that repository's, a pack that is not the
// pinned one and any failure of the fetch, in its own words, and answers
// the reading of the bytes it checked: the store never reads a pack of the
// repository from anything else, and never takes it from a caller.
type PackFetcher func(ctx context.Context, from, digest string) (PackReader, error)

// SetPackFetcher tells the store how its owning process fetches a pack of
// the packs repository. A store no server owns has none, and a card of a URL
// is refused naming the server (packURLNoFetcher).
func (s *Store) SetPackFetcher(f PackFetcher) { s.packFetcher = f }

// packBackByHand is the taking-back words of a delegated pack run: the record
// holds no digest of what stood before.
const packBackByHand = "no one command takes an apply back: an operator reads this record and sets each updated object back from the before-state it holds, or re-applies what stood before where its digest is known"

// delegatedPackMail is a delegated pack apply's telling: at the start,
// that the run has started on the operator's mail; at its end, its state,
// what was written before a failure and the error. The before-state and
// diffs stand in the record alone, as every delegated telling's do. The
// command stands as far as half the mail: the record's body is always in its
// blob, so that says nothing of how long the command is.
func delegatedPackMail(rec Delegation, body DelegatedBody) string {
	command := body.Command
	if len(command) > MaxMailBytes/2 {
		command = command[:MaxMailBytes/2] + "…"
	}
	text := fmt.Sprintf("yardmaster for %s ran, on your mail %d (record %d, which yardr delegation show %d reads):\n  %s\n%s: %s, digest sha256:%s",
		rec.For, rec.Mail, rec.ID, rec.ID, or(command, "(no command words were sent)"), rec.Of, body.Pack, body.Digest)
	switch rec.State {
	case "started":
		text += "\nstate: started"
	case "done":
		text += "\nstate: done"
	case "failed":
		text += "\nstate: failed: " + body.Error
		if len(body.Written) > 0 {
			text += "\nobjects written before it: " + strings.Join(body.Written, ", ")
		}
		text += "\nthe partial import stays, and applying again finishes it"
	}
	if rec.State != "started" && body.Back != "" {
		text += "\ntaken back by: " + body.Back
	}
	if len(text) > MaxMailBytes {
		text = text[:MaxMailBytes-len("…")] + "…"
	}
	return text
}
