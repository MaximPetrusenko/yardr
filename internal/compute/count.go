package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Reading struct {
	Load     int `json:"load"`
	Pressure int `json:"pressure"`
}

type Count struct {
	Reading
	Cores     int  `json:"cores"`
	Tickets   int  `json:"tickets"`
	Effective int  `json:"effective"`
	Auto      bool `json:"auto"`
	Off       bool `json:"off"`
	Invalid   bool `json:"invalid,omitempty"`
}

func positive(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}

// Set changes the one count all the user's yards see on their next turn.
func (p *Pool) Set(ctx context.Context, value, actor, session string) error {
	if _, ok := positive(value); !ok && value != "auto" && value != "off" {
		return fmt.Errorf("tickets must be a positive number, off or auto")
	}
	lock, err := p.grantLock(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	log, err := p.lock(ctx, "log.lock")
	if err != nil {
		return err
	}
	defer log.Close()
	path := filepath.Join(p.dir, "tickets")
	if value == "auto" {
		err = os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		err = p.replace(path, []byte(value+"\n"))
	}
	if err != nil {
		return err
	}
	if err := p.trimLog(); err != nil {
		return err
	}
	return p.appendLog(record{Ticket: Ticket{Request: Request{Session: session}}, Actor: actor, Tickets: value})
}

func (p *Pool) replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Join(p.dir, "scratch"), "write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (p *Pool) count(ctx context.Context, save bool) (Count, error) {
	c := Count{Cores: runtime.NumCPU()}
	b, err := os.ReadFile(filepath.Join(p.dir, "tickets"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	value := strings.TrimSpace(string(b))
	if value == "off" {
		c.Off = true
		return c, nil
	}
	if n, ok := positive(value); ok {
		c.Tickets = n
	} else {
		c.Auto = true
		c.Invalid = err == nil
		c.Tickets = max(1, c.Cores/3)
	}
	c.Reading, err = p.reading(ctx, save)
	c.Effective = max(1, c.Tickets-max(0, c.Load/100-1))
	if c.Pressure >= 50 {
		c.Effective = 1
	}
	return c, err
}

// The reading belongs to the pool so a line of waiters costs one
// machine measurement, even when they all look once a second.
func (p *Pool) reading(ctx context.Context, save bool) (Reading, error) {
	path := filepath.Join(p.dir, "reading")
	var saved struct {
		Reading
		At time.Time
	}
	b, err := os.ReadFile(path)
	if err == nil && json.Unmarshal(b, &saved) == nil {
		if age := p.now().Sub(saved.At); age >= 0 && age < 10*time.Second {
			return saved.Reading, nil
		}
	}
	// A missing machine window must not turn off the queue. Keep the
	// configured count until the machine can answer again.
	saved.Reading, err = p.read(ctx, p.dir)
	if err != nil {
		saved.Reading = Reading{}
	}
	if ctx.Err() != nil {
		return Reading{}, ctx.Err()
	}
	if !save {
		return saved.Reading, nil
	}
	saved.At = p.now()
	b, err = json.Marshal(saved)
	if err != nil {
		return Reading{}, err
	}
	return saved.Reading, p.replace(path, b)
}
