package store

import (
	"context"
	"encoding/json"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// Delegations lists the delegated records newest first, at most limit of them
// (50 where limit is not above 0, and never more than 500), read by actor
// under the check of Delegation, which it repeats: an operator's alone, and
// anyone else is told none is there, so the list does not say whether any
// stands. It reads each record's inline fields and never its blob.
func (s *Store) Delegations(ctx context.Context, actor string, limit int) ([]Delegation, error) {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 500)
	out := []Delegation{}
	err := s.read(func(tx *bolt.Tx) error {
		resolved, err := paneAuthor(tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		if u, err := getUser(tx, resolved); err != nil || !u.IsOperator() {
			return fmt.Errorf("delegated records: %w", ErrNotFound)
		}
		c := tx.Bucket(bDelegations).Cursor()
		for k, raw := c.Last(); k != nil && len(out) < limit; k, raw = c.Prev() {
			var rec Delegation
			if err := json.Unmarshal(raw, &rec); err != nil {
				return fmt.Errorf("%s/%q: %w", bDelegations, k, err)
			}
			out = append(out, rec)
		}
		return nil
	})
	return out, err
}
