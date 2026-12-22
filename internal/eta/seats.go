package eta

import (
	"context"

	"yardr.dev/yardr/internal/store"
)

// seatOf is Queue.Seat for the yard: the group a bead whose flow gives it a
// role would go to, the first of its seat that is not paused, since the
// dispatcher passes a paused one over. Conditions are not judged, as they are
// not for a route.
func seatOf(ctx context.Context, st store.API, routes []store.Route, groups []store.Group, operator string) (func(store.Bead) (string, bool), error) {
	seats, err := store.ReadSeating(ctx, st)
	if err != nil || seats == nil {
		return nil, err
	}
	byName := make(map[string]store.Group, len(groups))
	for _, g := range groups {
		byName[g.Name] = g
	}
	return func(b store.Bead) (string, bool) {
		r, path := seats.Route(routes, b, operator, byName)
		switch {
		case path == nil || path.ByRoute:
			return "", false
		case r == nil:
			return "", true
		}
		for _, g := range r.Groups() {
			if have, ok := byName[g.Name]; ok && have.Limit > 0 {
				return g.Name, true
			}
		}
		return r.Worker(), true
	}, nil
}
