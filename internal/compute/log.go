package compute

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type record struct {
	Ticket
	Ended   int64  `json:"ended"`
	Actor   string `json:"actor,omitempty"`
	Tickets string `json:"tickets,omitempty"`
}

func (p *Pool) end(path string, t Ticket) error {
	if err := p.appendLog(record{Ticket: t}); err != nil {
		return err
	}
	return os.Remove(path)
}

func (p *Pool) appendLog(r record) error {
	f, err := os.OpenFile(filepath.Join(p.dir, "log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	r.Ended = p.now().UnixNano()
	return json.NewEncoder(f).Encode(r)
}

// A process can die after appending but before removing its ticket.
// Keep the first end for each id. Count changes have no ticket id.
func readLog(lines *bufio.Scanner, since int64) ([]record, error) {
	seen := make(map[string]bool)
	var records []record
	for lines.Scan() {
		var r record
		if json.Unmarshal(lines.Bytes(), &r) != nil || r.Ended < since {
			continue
		}
		if r.ID != "" {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
		}
		records = append(records, r)
	}
	return records, lines.Err()
}

// Most scans need only the oldest line. Replace the log under log.lock
// so no append can be lost while the retained lines are copied.
func (p *Pool) trimLog() error {
	path := filepath.Join(p.dir, "log")
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	cutoff := p.now().Add(-7 * 24 * time.Hour).UnixNano()
	lines := bufio.NewScanner(f)
	var first record
	if !lines.Scan() {
		return lines.Err()
	}
	if json.Unmarshal(lines.Bytes(), &first) == nil && first.Ended >= cutoff {
		return nil
	}
	records, err := readLog(lines, cutoff)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, r := range records {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return p.replace(path, b.Bytes())
}
