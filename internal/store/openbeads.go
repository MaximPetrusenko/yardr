package store

import (
	"sync"

	bolt "go.etcd.io/bbolt"
)

// openSnap is the open beads as one read decoded them, kept for the reads
// that follow until the store is written to. The dispatcher's pass asks
// four questions of the open beads (ExpireMemories, the trains in in-pr,
// Dispatchable, Stranded) and a listing asks on every page, mostly of a
// store nothing has changed in since the last one asked: decoding them for
// each was most of what an idle server did at 20,000 beads.
type openSnap struct {
	mu   sync.Mutex
	ok   bool
	txid int
	rows []*beadRow
}

// openBeads is every open bead, in the order of the beads bucket, read
// through the open index, each with its Train set and no Peer. They are
// decoded once for a state of the store: a read transaction carries the id
// of the last write committed before it, so what one decoded is what any
// other with the same id would. The rows are therefore shared by every
// reader: they are read and never changed, and a bead handed out of the
// store is a copy (Bead.clone).
func (s *Store) openBeads(tx *bolt.Tx) ([]*beadRow, error) {
	decode := func() ([]*beadRow, error) {
		rows := []*beadRow{}
		for _, u := range keys(tx, bBeadOpen, "") {
			r := new(beadRow)
			if ok, err := get(tx, bBeads, u, r); err != nil {
				return nil, err
			} else if !ok {
				continue
			}
			r.Train = trainOf(tx, r.UUID)
			rows = append(rows, r)
		}
		s.beadReads.Add(int64(len(rows)))
		return rows, nil
	}
	// A write transaction sees its own changes, which its id does not name
	// until it commits.
	if tx.Writable() {
		return decode()
	}
	// Held while decoding, so readers that arrive together decode once.
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	if s.open.ok && s.open.txid == tx.ID() {
		return s.open.rows, nil
	}
	rows, err := decode()
	// A read that began before the write the kept rows are from does not
	// replace them with older ones.
	if err == nil && (!s.open.ok || tx.ID() > s.open.txid) {
		s.open.ok, s.open.txid, s.open.rows = true, tx.ID(), rows
	}
	return rows, err
}
