package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// WriterPick is an answered ask whose limited pick still has a use or a time left. Left drops pickLeft's leading separator.
type WriterPick struct {
	Bead     string    `json:"bead"`
	Ask      uint64    `json:"ask"`
	By       string    `json:"by"`
	Option   int       `json:"option"`
	Label    string    `json:"label"`
	Left     string    `json:"left"`
	Question string    `json:"question"`
	Since    time.Time `json:"since"`
	Session  string    `json:"session,omitempty"`
}

// WriterAskList is the combined read used by bead list --asked-by.
type WriterAskList struct {
	Asks  []WriterAsk  `json:"asks"`
	Picks []WriterPick `json:"picks"`
}

func (s *Store) primeAsks(ctx context.Context, name, user string, p *Prime) error {
	asks, picks, err := s.writerAsks(ctx, name, user, func(session string) bool { return session == user })
	if err != nil {
		return err
	}
	if len(asks) > PrimeAsks {
		p.AsksOmitted, asks = len(asks)-PrimeAsks, asks[:PrimeAsks]
	}
	p.Asks, p.Picks = asks, picks
	return nil
}
func (s *Store) writerAsks(ctx context.Context, writer, viewer string, keep func(string) bool) ([]WriterAsk, []WriterPick, error) {
	beads, err := s.ListBeads(ctx, BeadFilter{All: true, Knowledge: true, Viewer: viewer})
	if err != nil {
		return nil, nil, err
	}
	at := now()
	asks, picks := []WriterAsk{}, []WriterPick{}
	for _, b := range beads {
		notes, err := s.Notes(ctx, b.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range ResolveAsks(notes, at) {
			if r.AskErr != nil || r.Note.Author != writer || !keep(r.Note.Session) {
				continue
			}
			if r.State == AskOpen || r.State == AskAside {
				asks = append(asks, WriterAsk{Bead: b.ID, Ask: r.Note.Seq, To: r.Ask.To, Question: r.Ask.Question, State: r.State.String(), Since: r.Note.At, Session: r.Note.Session})
			} else if pk, ok := pickStillGood(b.ID, r); ok {
				picks = append(picks, pk)
			}
		}
	}
	slices.SortStableFunc(asks, func(a, b WriterAsk) int { return cmp.Compare(a.Ask, b.Ask) })
	slices.SortStableFunc(picks, func(a, b WriterPick) int { return cmp.Compare(a.Ask, b.Ask) })
	return asks, picks, nil
}
func pickStillGood(id string, r ResolvedAsk) (WriterPick, bool) {
	left, err := r.pickLeft()
	if err != nil || r.Current == nil {
		return WriterPick{}, false
	}
	nums := pickNumbers(r.Current.Answer)
	if len(nums) != 1 {
		return WriterPick{}, false
	}
	n, label := nums[0], ""
	if n > 0 && n <= len(r.Ask.Options) {
		label = r.Ask.Options[n-1].Label
	}
	return WriterPick{Bead: id, Ask: r.Note.Seq, By: r.Current.Note.Author, Option: n, Label: label, Left: strings.TrimPrefix(left, " · "), Question: r.Ask.Question, Since: r.Note.At, Session: r.Note.Session}, true
}
