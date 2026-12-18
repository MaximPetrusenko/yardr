package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A wait belongs to one call. Only mail takes a cursor from the caller:
// replaying old stages could tell someone about work before it was theirs.
type waitSpec struct {
	work, stage, from string
	after             uint64
	timeout           time.Duration
}

func waitArgs(args map[string]any, limit time.Duration) (waitSpec, error) {
	w := waitSpec{timeout: limit}
	for k, v := range args {
		switch k {
		case "work", "stage", "mail_from":
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" {
				return w, fmt.Errorf("%s must be a nonempty name", k)
			}
			switch k {
			case "work":
				w.work = s
			case "stage":
				w.stage = s
			case "mail_from":
				w.from = s
			}
		case "timeout_seconds", "after":
			num, ok := v.(json.Number)
			n, err := strconv.ParseUint(num.String(), 10, 64)
			if !ok || err != nil {
				return w, fmt.Errorf("%s must be a whole number at least zero", k)
			}
			if k == "after" {
				w.after = n
				continue
			}
			if n < 1 || n > 1800 {
				return w, fmt.Errorf("timeout_seconds must be between 1 and 1800")
			}
			w.timeout = time.Duration(n) * time.Second
		default:
			return w, fmt.Errorf("unknown wait argument %q", k)
		}
	}
	_, cursor := args["after"]
	if w.from != "" {
		if w.work != "" || w.stage != "" {
			return w, fmt.Errorf("choose either mail_from or work and stage")
		}
	} else if w.work == "" || w.stage == "" || cursor {
		return w, fmt.Errorf("give work and stage together, or mail_from with an optional after number")
	}
	return w, nil
}

// The log carries the transition even when another follows it before we
// read the work again. Check ownership again before reporting either one.
func (s *Service) stageResult(ctx context.Context, w waitSpec, event string) (*Result, error) {
	rows, err := s.Yard.OwnBeads(ctx, s.User, time.Unix(0, 0), s.User)
	if err != nil {
		return nil, err
	}
	for _, b := range rows {
		if b.ID != w.work {
			continue
		}
		reason := "condition_met"
		text := "The work reached the requested stage."
		if event != "advanced" && b.Stage != w.stage {
			if event != "closed" && b.Status != "closed" {
				return nil, nil
			}
			reason = "closed"
			text = "The work closed before the wait matched."
		}
		return &Result{Text: text, Structured: map[string]any{"reason": reason, "work": w.work, "stage": b.Stage}}, nil
	}
	return nil, refusal("I can't find that piece of work among yours")
}

func (s *Service) waitUntil(ctx context.Context, args map[string]any, progress func(string)) (*Result, error) {
	w, err := waitArgs(args, s.Wait)
	if err != nil {
		return nil, err
	}
	ctx = s.ctx(ctx)
	// Read the head before checking the current stage. Subscribe replays
	// commits since that head, including those racing the initial read.
	if _, given := args["after"]; !given {
		w.after, err = s.Yard.Head(ctx)
		if err != nil {
			return nil, err
		}
	}
	if w.work != "" {
		if res, err := s.stageResult(ctx, w, ""); err != nil || res != nil {
			return res, err
		}
	}
	wait, cancel := context.WithTimeout(ctx, w.timeout)
	event, err := s.nextEvent(wait, w, progress, "waiting for a matching yard event")
	cancel()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		out := map[string]any{"reason": "timeout"}
		if w.from != "" {
			out["after"] = w.after
			out["mail_from"] = w.from
		}
		return &Result{Text: "The wait ended without a match.", Structured: out}, nil
	}
	if err != nil {
		return nil, err
	}
	if w.work != "" {
		return s.stageResult(ctx, w, event.Kind)
	}
	return &Result{Text: "A message arrived. Use its number to read it.", Structured: map[string]any{"reason": "condition_met", "mail": event.Seq, "mail_from": w.from, "after": event.Seq}}, nil
}

// A wake carries no mail text or other event contents to the client.
// Progress is for the waiting client only and never triggers a yard read.
func (s *Service) nextEvent(ctx context.Context, w waitSpec, progress func(string), message string) (store.Event, error) {
	events, err := s.Yard.Subscribe(ctx, w.after)
	if err != nil {
		return store.Event{}, err
	}
	var tick <-chan time.Time
	if progress != nil {
		every := s.ProgressInterval
		if every <= 0 {
			every = 15 * time.Second
		}
		timer := time.NewTicker(every)
		defer timer.Stop()
		tick = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			return store.Event{}, ctx.Err()
		case <-tick:
			progress(message)
		case e, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					return store.Event{}, ctx.Err()
				}
				return store.Event{}, fmt.Errorf("the yard event stream ended before the wait completed")
			}
			if e.Seq <= w.after {
				continue
			}
			if w.from != "" {
				if e.Kind == "mail" && e.Data["to_user"] == true && store.MailReceiver(e) == s.User && store.MailSender(e) == w.from {
					return e, nil
				}
			} else if e.Bead != nil && *e.Bead == w.work && (e.Kind == "closed" || e.Kind == "advanced" && e.Data["to"] == w.stage) {
				return e, nil
			}
		}
	}
}
