package rpc

import (
	"context"
	"time"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// SourceStatusBoard is what the store holds of the yard's declared sources, a
// row each in name order. The list is an array, empty where the yard has none.
type SourceStatusBoard struct {
	Sources []SourceStatusRow `json:"sources"`
}

// SourceStatusRow says of one declared source whether a call of it can be
// made now and how its service last answered. Credential is set, missing,
// held or unread (sourceRow); Check is the name of the call its file names as
// the check, empty for none; Last is absent where no call was answered.
type SourceStatusRow struct {
	Source     string      `json:"source"`
	Credential string      `json:"credential"`
	Check      string      `json:"check"`
	Last       *SourceLast `json:"last,omitempty"`
}

// SourceLast is the last call of a source that its service answered, a check
// call included: which call, the status it was answered with and when.
type SourceLast struct {
	Call   string    `json:"call"`
	Status int       `json:"status"`
	At     time.Time `json:"at"`
}

// sourceStatus answers SourceStatus from the store: the sources' declarations
// and the last call of each that a service answered (store.LastSourceAnswers).
// It makes no call and runs no command, so a client may ask as often as it
// likes; what it does read, as every call does, is the file a source's
// credential is read from, to say whether a call can be made.
func sourceStatus(ctx context.Context, st *store.Store) (*SourceStatusBoard, error) {
	srcs, err := st.Sources(ctx)
	if err != nil {
		return nil, err
	}
	last, err := st.LastSourceAnswers(ctx)
	if err != nil {
		return nil, err
	}
	board := SourceStatusBoard{Sources: make([]SourceStatusRow, 0, len(srcs))}
	for _, src := range srcs {
		board.Sources = append(board.Sources, sourceRow(src, last))
	}
	return &board, nil
}

// sourceRow is the row of src. Its credential is looked at and not used, as
// yardr doctor looks at it, and only its class is said, never the file or why:
// set where a read call can be made (a file that names no credential is set
// too), missing where the file the call reads it from is not set up, cannot be
// used or sets no name, or the file names a mint and the source has no command
// to make it, held where it was given for another host than the calls go to
// now, and unread where this yardr does not read the source's file.
func sourceRow(src store.Source, last map[string]store.Event) SourceStatusRow {
	row := SourceStatusRow{Source: src.Name, Credential: "unread"}
	if d, err := src.Declaration(); err == nil {
		row.Credential, row.Check = "set", d.Check
		sel, err := d.SelectCredential(src.EnvFile, source.Read, store.ReadEnvFileEntries)
		switch {
		case err != nil || (sel.Inputs != nil && len(src.Mint) == 0):
			row.Credential = "missing"
		case src.CredentialHeld(d) != "":
			row.Credential = "held"
		}
	}
	if e, ok := last[src.Name]; ok {
		status, _ := e.Data["status"].(float64)
		row.Last = &SourceLast{Call: eventString(e, "call"), Status: int(status), At: e.At}
	}
	return row
}
