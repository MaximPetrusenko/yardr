package rpc

import (
	"context"
	"fmt"
	"reflect"

	"yardr.dev/yardr/internal/store"
)

// Device page reads use the same boundary reading leg on every route.
func (u *UserServer) pages(ctx context.Context, _ string) ([]store.PageRow, error) {
	return u.st.Pages(ctx, userOf(ctx))
}

func (u *UserServer) pageEventOK(ctx context.Context, user string, e store.Event) bool {
	if e.Bead == nil || *e.Bead == "" {
		return true
	}
	ok, err := u.st.KeptPageEventsOK(ctx, user, []store.Event{e})
	return err == nil && len(ok) == 1 && ok[0]
}

// CheckBeadPage answers a page the device's user cannot read as a missing bead.
func (u *UserServer) CheckBeadPage(ctx context.Context, id string) error {
	if ok, err := u.st.KeptPageCanSee(ctx, userOf(ctx), id); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("bead %s: %w", id, store.ErrNotFound)
	}
	return nil
}

// SetPageLinks serves a device the calls on a page's outside links that calls
// holds by name: internal/preview's, which this package may not import.
func (u *UserServer) SetPageLinks(calls map[string]any) {
	for name, fn := range calls {
		u.api.methods[name] = method{name, reflect.ValueOf(fn)}
	}
}

// noPageLinks are the calls of a server given none.
var errNoPageLinks = fmt.Errorf("this yard makes no page links")
var noPageLinks = map[string]any{
	"LinksOfPage":  func(context.Context, string, string) (any, error) { return nil, errNoPageLinks },
	"MakePageLink": func(context.Context, string, int, int, string) (any, error) { return nil, errNoPageLinks },
	"EndPageLink":  func(context.Context, string, string, string) (any, error) { return nil, errNoPageLinks },
}

func (u *UserServer) filterBeadNotes(ctx context.Context, notes []store.BeadNote) ([]store.BeadNote, error) {
	viewer, cache, out := userOf(ctx), map[string]bool{}, make([]store.BeadNote, 0, len(notes))
	for _, n := range notes {
		if n.Ref != "" {
			ok, seen := cache[n.Ref]
			if !seen {
				var err error
				if ok, err = u.st.KeptPageCanSee(ctx, viewer, n.Ref); err != nil {
					return nil, err
				}
				cache[n.Ref] = ok
			}
			if !ok {
				continue
			}
		}
		out = append(out, n)
	}
	return out, nil
}

// addNote is a device's AddNote: a comment on a page lands only where the
// device's user holds a leg, so a private page answers as a missing bead and a
// note cannot be written to, or its id found by, one with no leg.
func (u *UserServer) addNote(ctx context.Context, id, text, actor string, files ...store.BlobFile) error {
	if err := u.CheckBeadPage(ctx, id); err != nil {
		return err
	}
	return u.st.AddNote(ctx, id, text, actor, files...)
}
