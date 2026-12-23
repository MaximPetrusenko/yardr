package store

import (
	"fmt"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// hereBefore is the header's line for a bead whose card at stage was answered
// in an earlier stay, "" where none was, so the person asked in the same words
// knows who picked what and when, then what brought the bead back, with the
// first line of its reporter's note. An answer on an option-bearing card
// counts; one put aside or taken back does not. The outcome is the first move
// after that stay not going on past stage, by f's order; there is none where
// that was the pick's own move or one made by hand. The note is left out where
// the card put by that move already quotes it (framed). Input cards and a hand
// question's own card have no line.
func (t *AskTemplate) hereBefore(tx *bolt.Tx, uuid string, notes []Note, f *Flow, stage string, entry uint64) (string, error) {
	var last ResolvedAsk
	for _, r := range ResolveAsks(notes, now()) {
		if r.AskErr == nil && r.Ask.Stage == stage && len(r.Ask.Options) > 0 && r.State == AskAnswered && r.Current != nil {
			last = r
		}
	}
	if last.Current == nil || t.Kind == AskInput {
		return "", nil
	}
	pick, at := last.Current.Note, slices.Index(f.Stages, stage)
	line := fmt.Sprintf("Here before: %s answered %s on %s", OneLine(pick.Author),
		last.Ask.pickLabels(pickNumbers(last.Current.Answer)), limitTime(pick.At))
	for _, k := range keys(tx, bEventsBy, uuid+"\x00") {
		var e Event
		if ok, err := get(tx, bEvents, k[len(uuid)+1:], &e); err != nil {
			return "", err
		} else if !ok || e.Kind != "advanced" || e.Seq <= last.Ask.Entry {
			continue
		}
		from, _ := e.Data["from"].(string)
		to, _ := e.Data["to"].(string)
		outcome, _ := e.Data["outcome"].(string)
		i, j := slices.Index(f.Stages, from), slices.Index(f.Stages, to)
		if i < 0 || j < 0 || j > at {
			continue
		}
		if i > at && outcome != "" {
			line += fmt.Sprintf("; then %s %s", from, outcome)
			// Only what the reporter wrote since the pick, up to the move.
			said := slices.DeleteFunc(slices.Clone(notes), func(n Note) bool {
				return n.Author != e.Actor || n.Seq < pick.Seq || n.At.After(e.At)
			})
			quoted := e.Seq == entry && (outcome == questionOutcome || outcome == failedOutcome)
			if quote := questionQuote(said, e.Actor); len(quote) > 0 && !quoted {
				line += ": " + strings.TrimSuffix(quote[0], ".")
			}
		}
		break
	}
	return line + ".", nil
}
