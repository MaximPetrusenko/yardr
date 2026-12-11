package rpc

import (
	"context"
	"fmt"
	"net/http"

	"yardr.dev/yardr/internal/store"
)

type edgeReqKey struct{}

func (u *UserServer) withEdge(r *http.Request) context.Context {
	if !u.fromEdge(r) {
		return r.Context()
	}
	return context.WithValue(r.Context(), edgeReqKey{}, true)
}

func fromEdgeCtx(ctx context.Context) bool { v, _ := ctx.Value(edgeReqKey{}).(bool); return v }

// pageViewer returns empty over the edge so no published page, pointer or event crosses it.
func pageViewer(ctx context.Context) string {
	if fromEdgeCtx(ctx) {
		return ""
	}
	return userOf(ctx)
}

func (u *UserServer) pages(ctx context.Context, _ string) ([]store.PageRow, error) {
	if fromEdgeCtx(ctx) {
		return []store.PageRow{}, nil
	}
	return u.st.Pages(ctx, userOf(ctx))
}

func (u *UserServer) pageBlob(r *http.Request, user, hash string) (*store.BlobRef, error) {
	if u.fromEdge(r) {
		return nil, store.ErrNotFound
	}
	return u.st.KeptPageBlob(r.Context(), user, hash)
}

func (u *UserServer) pageNoteBlob(r *http.Request, user string, seq uint64, n int) (*store.BlobRef, error) {
	if u.fromEdge(r) {
		return nil, store.ErrNotFound
	}
	return u.st.KeptPageNoteFileBlob(r.Context(), user, seq, n)
}

func (u *UserServer) pageEventOK(ctx context.Context, user string, e store.Event) bool {
	if e.Bead == nil || *e.Bead == "" {
		return true
	}
	viewer := user
	if fromEdgeCtx(ctx) {
		viewer = ""
	}
	ok, err := u.st.KeptPageEventsOK(ctx, viewer, []store.Event{e})
	return err == nil && len(ok) == 1 && ok[0]
}

func (u *UserServer) checkBeadPage(ctx context.Context, id string) error {
	if ok, err := u.st.KeptPageCanSee(ctx, pageViewer(ctx), id); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("bead %s: %w", id, store.ErrNotFound)
	}
	return nil
}

func (u *UserServer) filterBeadNotes(ctx context.Context, notes []store.BeadNote) ([]store.BeadNote, error) {
	viewer, cache, out := pageViewer(ctx), map[string]bool{}, make([]store.BeadNote, 0, len(notes))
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
	if err := u.checkBeadPage(ctx, id); err != nil {
		return err
	}
	return u.st.AddNote(ctx, id, text, actor, files...)
}
