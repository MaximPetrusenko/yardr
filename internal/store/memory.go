package store

import (
	"cmp"
	"context"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

// MemoryInfo is a memory as listed: enough to decide whether to read it.
type MemoryInfo struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Scope     string     `json:"scope"`
	Expires   *time.Time `json:"expires,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	KeptAt    *time.Time `json:"kept_at,omitempty"`
}

// dueSince is the later of CreatedAt and KeptAt: when the quiet period began.
func (m MemoryInfo) dueSince() time.Time {
	if m.KeptAt != nil && m.KeptAt.After(m.CreatedAt) {
		return *m.KeptAt
	}
	return m.CreatedAt
}

type NewMemory struct {
	Title    string
	Body     string
	Scope    string // "all" or "crew:<name>" (or any label)
	Expires  *time.Time
	Replaces []string
}

// Remember stores a memory and atomically closes and links the memories it replaces.
func (s *Store) Remember(ctx context.Context, m NewMemory, actor string) (*Bead, error) {
	m.Scope = cmp.Or(m.Scope, "all")
	meta := map[string]any{"scope": m.Scope}
	if m.Expires != nil {
		meta["expires_at"] = m.Expires.UTC().Format(time.RFC3339)
	}
	create, err := s.newBead(ctx, NewBead{Title: m.Title, Body: m.Body, Type: TypeMemory, Stage: "memory",
		Prefix: "mem", Labels: []string{"scope:" + m.Scope}, Metadata: meta}, actor)
	if err != nil {
		return nil, err
	}
	var gated []string
	for _, ref := range m.Replaces {
		gated = append(gated, s.blocksTargets(ctx, ref)...)
	}
	look := &untilLooks{repos: s.gateRepos(ctx, gated...), memo: flowMemo{}}
	var created *Bead
	err = s.writeVia(ctx, func(w *wtx) error {
		targets, seen := make([]*beadRow, 0, len(m.Replaces)), map[string]bool{}
		for _, ref := range m.Replaces {
			old, err := w.loadBead(ref)
			if err != nil {
				return fmt.Errorf("replaces %s: %w", ref, err)
			}
			if err := w.checkCloseOwn(ctx, old); err != nil {
				return err
			}
			switch sc, _ := old.Metadata["scope"].(string); {
			case seen[old.UUID]:
				return fmt.Errorf("replaces %s: named twice", old.ID)
			case old.Type != TypeMemory:
				return fmt.Errorf("replaces %s: bead is type %s, not a memory", old.ID, old.Type)
			case sc != m.Scope:
				return fmt.Errorf("replaces %s: scope is %q, not %q", old.ID, sc, m.Scope)
			}
			seen[old.UUID], targets = true, append(targets, old)
		}
		row, err := create(w)
		if err != nil {
			return err
		}
		reason, resolved := "replaced by "+row.ID, *row.CreatedBy
		for _, old := range targets {
			if old.open() {
				if _, err = w.closeBead(old, reason, resolved, look); err != nil {
					return err
				}
			}
			if err = w.addDep(row, old, DepReplaces, "", "", resolved); err != nil {
				return err
			}
		}
		if row, err = w.loadBead(row.UUID); err == nil {
			created = &row.Bead
		}
		return err
	})
	return created, err
}

// metaTime parses an RFC 3339 timestamp from b's metadata key, nil if absent.
func metaTime(b *Bead, key string) *time.Time {
	if s, ok := b.Metadata[key].(string); ok {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return &t
		}
	}
	return nil
}

// ExpireMemories closes expired memories and reports how many; the dispatcher reads only open beads each pass.
func (s *Store) ExpireMemories(ctx context.Context) (int, error) {
	var due []string
	at := time.Now()
	err := s.read(func(tx *bolt.Tx) error {
		rows, err := s.openBeads(tx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Type != TypeMemory {
				continue
			}
			if t := metaTime(&r.Bead, "expires_at"); t != nil && at.After(*t) {
				due = append(due, r.ID)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range due {
		if _, err := s.CloseBead(ctx, id, "expired", Expect{}, "yard"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
