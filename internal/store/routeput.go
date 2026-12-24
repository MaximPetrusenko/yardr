package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// RouteEdit is what SetRoute changes of a route: the first group (Group,
// with its condition), the further groups (Else), the Note and Name. An
// empty Else drops the further groups. What it does not name is kept. Which
// beads the route takes — its stage, type, depot, labels, bead priority and
// originator — is not changed here: that is a different route, removed and
// added anew.
type RouteEdit struct {
	Group *RouteGroup   `json:"group,omitempty"`
	Else  *[]RouteGroup `json:"else,omitempty"`
	Note  *string       `json:"note,omitempty"`
	Name  *string       `json:"name,omitempty"`
}

// RouteChange is a route as SetRoute found it and as it left it.
type RouteChange struct {
	Was Route `json:"was"`
	Is  Route `json:"is"`
}

// SetRoute changes a route's chain (gateRoutes), name or note and keeps its id and
// bead match. It logs route_set only when the route changes.
func (s *Store) SetRoute(ctx context.Context, id string, e RouteEdit, actor string) (*RouteChange, error) {
	var ch *RouteChange
	err := s.write(func(w *wtx) error {
		resolved, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		ch, err = w.setRoute(ctx, id, e, resolved)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

// setRoute is SetRoute inside the write, for an actor already resolved.
func (w *wtx) setRoute(ctx context.Context, id string, e RouteEdit, actor string) (*RouteChange, error) {
	ch := new(RouteChange)
	if ok, err := get(w.Tx, bRoutes, id, &ch.Was); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("route %s: %w", id, ErrNotFound)
	}
	// Read again, not copied: the two share no slice.
	if _, err := get(w.Tx, bRoutes, id, &ch.Is); err != nil {
		return nil, err
	}
	r := &ch.Is
	if e.Group != nil {
		r.Group, r.When = e.Group.Name, e.Group.When
	}
	if e.Else != nil {
		r.Else = slices.Clone(*e.Else)
		if len(r.Else) == 0 {
			r.Else = nil
		}
	}
	if e.Note != nil {
		r.Note = *e.Note
	}
	if e.Name != nil {
		r.Name = *e.Name
	}
	routes := []Route{}
	if err := each(w.Tx, bRoutes, "", func(_ []byte, route *Route) error {
		routes = append(routes, *route)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := checkRouteName(r.Name, routes, id); err != nil {
		return nil, err
	}
	// Compared as stored, as SetGroup compares.
	was, err := json.Marshal(ch.Was)
	if err != nil {
		return nil, err
	}
	if is, err := json.Marshal(r); err != nil {
		return nil, err
	} else if bytes.Equal(was, is) {
		ch.Is = ch.Was
		return ch, nil
	}
	first, err := checkRouteGroups(w.Tx, *r)
	if err != nil {
		return nil, err
	}
	if err := checkSeat(*r, first); err != nil {
		return nil, err
	}
	if r.Role != "" {
		if err := w.maySetSeat(ctx, *r, actor); err != nil {
			return nil, err
		}
	}
	if err := w.gateRoutes(ctx, actor, false, func() error { return put(w.Tx, bRoutes, id, *r) }); err != nil {
		return nil, err
	}
	return ch, w.event("", "route_set", actor, map[string]any{"was": routeEvent(ch.Was), "is": routeEvent(*r)})
}

// DeleteRoute removes a route and logs route_removed.
func (s *Store) DeleteRoute(ctx context.Context, id, actor string) error {
	return s.write(func(w *wtx) error {
		resolved, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		return w.deleteRoute(ctx, id, resolved)
	})
}

// deleteRoute is DeleteRoute inside the write, for an actor already resolved.
func (w *wtx) deleteRoute(ctx context.Context, id, actor string) error {
	if err := w.packRemoveRoute(ctx, id, actor); err != nil {
		return err
	}
	var r Route
	if ok, err := get(w.Tx, bRoutes, id, &r); err != nil || !ok {
		return err
	}
	if err := w.gateRoutes(ctx, actor, true, func() error { return w.Bucket(bRoutes).Delete([]byte(id)) }); err != nil {
		return err
	}
	return w.event("", "route_removed", actor, routeEvent(r))
}

// PutRoute adds, changes or removes a yard-default route with no card.
func (s *Store) PutRoute(ctx context.Context, op, id string, add Route, e RouteEdit, expect *Route, actor string, weighed bool) (*RouteChange, error) {
	if err := weighedWriteRefusal("changing a route", weighed); err != nil {
		return nil, err
	}
	switch {
	case op == "add" && add.Depot != nil:
		return nil, fmt.Errorf("changing a route: it names depot %s, and a depot's own routes are set in its Line window", *add.Depot)
	case op == "add":
		r, err := s.AddRoute(ctx, add, actor)
		if err != nil {
			return nil, err
		}
		return &RouteChange{Is: *r}, nil
	case op != "set" && op != "rm":
		return nil, fmt.Errorf("changing a route: op is add, set or rm, not %q", op)
	case expect == nil:
		return nil, fmt.Errorf("changing route %s: a set or an rm gives the route as it was read (expect), so that a route that moved since is refused", id)
	}
	var ch *RouteChange
	err := s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		var cur Route
		if ok, err := get(w.Tx, bRoutes, id, &cur); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("route %s: %w", id, ErrNotFound)
		}
		if cur.Depot != nil {
			return fmt.Errorf("route %s is depot %s's own: a depot's own routes are set in its Line window", id, *cur.Depot)
		}
		if !sameChain(cur, *expect) || cur.Note != expect.Note {
			return fmt.Errorf("route %s changed since it was read: %s (note %q) → %s (note %q)", id, expect.GroupList(), expect.Note, cur.GroupList(), cur.Note)
		}
		if op == "rm" {
			ch = &RouteChange{Was: cur}
			return w.deleteRoute(ctx, id, actor)
		}
		ch, err = w.setRoute(ctx, id, e, actor)
		return err
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}
