package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// A link shows one published page to whoever holds its address, with no
// account: the edge sends the token in the address down the preview link, and
// the yard alone says whether it is good (OpenPageLink). The token is answered
// once, to who made the link, and only its SHA-256 is kept, as a device's is.

const (
	// PageLinkDays is how long a link stands unless its maker says, and
	// MaxPageLinkDays the longest it may.
	PageLinkDays, MaxPageLinkDays = 7, 30
	// ActLinkPage is held to who may erase the page (mayErasePage).
	ActLinkPage Action = "link a page"
)

var bPageLinks = []byte("page_links") // <token's SHA-256, hex>

func init() {
	allBuckets = append(allBuckets, bPageLinks)
	coreRules[ActLinkPage] = mayErasePage
}

// PageLink is a link as the yard tells it. ID is the first 8 characters of its
// key, and Version 0 where it follows the page's current version.
type PageLink struct {
	ID      string    `json:"id"`
	Page    string    `json:"page"`
	Version int       `json:"version,omitempty"`
	Expires time.Time `json:"expires"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
}

// NewPageLink is a link as LinkPage answers it, the one time its token is told.
type NewPageLink struct {
	PageLink
	Token string `json:"token"`
}

// linkable is the page id and its versions, where a link to version (0 for the
// current one) that stands for days may be made of it.
func (w *wtx) linkable(id string, version, days int) (*beadRow, []Note, error) {
	row, err := w.loadBead(id)
	if err != nil {
		return nil, nil, err
	} else if row.Type != TypePage {
		return nil, nil, fmt.Errorf("bead %s is a %s, not a page", row.ID, row.Type)
	} else if days < 1 || days > MaxPageLinkDays {
		return nil, nil, fmt.Errorf("a link to a page stands for 1 to %d days, not %d", MaxPageLinkDays, days)
	}
	vers, err := pageVersions(w.Tx, row)
	if err != nil {
		return nil, nil, err
	}
	n := version
	if n == 0 {
		n = len(vers)
	}
	if n < 1 || n > len(vers) {
		return nil, nil, fmt.Errorf("page %s has no version %d: it has %s", row.ID, version, countNoun(len(vers), "version"))
	} else if !slices.ContainsFunc(vers[n-1].Files, BlobRef.IsPage) {
		return nil, nil, fmt.Errorf("version %d of page %s has no HTML file, so a link would show nothing", n, row.ID)
	}
	return row, vers, nil
}

// LinkPage makes a link to the page id and answers it with its token. A page
// that had no link standing loses the link host its row holds: the edge may
// have ended that host with the last link, so its next answer gives the host.
func (s *Store) LinkPage(ctx context.Context, id string, version, days int, actor string) (*NewPageLink, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	out := &NewPageLink{Token: base64.RawURLEncoding.EncodeToString(secret)}
	key := tokenHash(out.Token)
	err := s.write(func(w *wtx) error {
		author, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		row, _, err := w.linkable(id, version, days)
		if err != nil {
			return err
		}
		if err := w.may(ctx, author, ActLinkPage, Object{Kind: KindBead, Name: row.ID, Whose: row.Originator}); err != nil {
			return fmt.Errorf("%w. For them to run: %s", err, runCommandLine(pageLinkArgv(row.ID, version, days)))
		}
		standing, err := pageLinks(w.Tx, row.ID)
		if err != nil {
			return err
		}
		app, p := WatchApp(row.ID), Preview{}
		if ok, err := get(w.Tx, bPreviews, app, &p); err != nil {
			return err
		} else if ok && len(standing) == 0 && p.LinkHost != "" {
			p.LinkHost = ""
			if err := put(w.Tx, bPreviews, app, p); err != nil {
				return err
			}
		}
		at := now()
		out.PageLink = PageLink{ID: key[:8], Page: row.ID, Version: version, Expires: at.AddDate(0, 0, days), By: author, At: at}
		if err := put(w.Tx, bPageLinks, key, out.PageLink); err != nil {
			return err
		}
		return w.event(row.UUID, "page_linked", author, out.told())
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// told is what an event says of a link, beside its actor.
func (l PageLink) told() map[string]any {
	return map[string]any{"link": l.ID, "version": l.Version, "expires": l.Expires}
}

// pageLinks are the links of page that stand, or of every page for "", the
// first made first.
func pageLinks(tx *bolt.Tx, page string) ([]PageLink, error) {
	out := []PageLink{}
	err := each(tx, bPageLinks, "", func(_ []byte, l *PageLink) error {
		if (page == "" || l.Page == page) && now().Before(l.Expires) {
			out = append(out, *l)
		}
		return nil
	})
	slices.SortFunc(out, func(a, b PageLink) int { return a.At.Compare(b.At) })
	return out, err
}

// PageLinks lists the links that stand, of the page id or of every page for "".
func (s *Store) PageLinks(ctx context.Context, id string) (out []PageLink, err error) {
	err = s.read(func(tx *bolt.Tx) error {
		if id != "" {
			row, err := loadBead(tx, id)
			if err != nil {
				return err
			} else if row.Type != TypePage {
				return fmt.Errorf("bead %s is a %s, not a page", row.ID, row.Type)
			}
			id = row.ID
		}
		out, err = pageLinks(tx, id)
		return err
	})
	return out, err
}

// OpenPageLink is the link of page that token opens now, ErrNotFound for any
// other token. It is the server's own read and is not on the socket.
func (s *Store) OpenPageLink(ctx context.Context, page, token string) (*PageLink, error) {
	l := new(PageLink)
	return l, s.read(func(tx *bolt.Tx) error {
		ok, err := get(tx, bPageLinks, tokenHash(token), l)
		if err == nil && (!ok || l.Page != page || !now().Before(l.Expires)) {
			return fmt.Errorf("a link to page %s: %w", page, ErrNotFound)
		}
		return err
	})
}

// UnlinkPage ends the link of the page id, or all that stand for link "", and
// answers those it ended. Anyone in the yard may: it only narrows.
func (s *Store) UnlinkPage(ctx context.Context, id, link, actor string) (out []PageLink, err error) {
	err = s.write(func(w *wtx) error {
		out = nil
		author, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		row, err := w.loadBead(id)
		if err != nil {
			return err
		}
		if err := w.dropPageLinks(func(l *PageLink) bool {
			ends := l.Page == row.ID && now().Before(l.Expires) && (link == "" || l.ID == link)
			if ends {
				out = append(out, *l)
			}
			return ends
		}); err != nil {
			return err
		}
		if len(out) == 0 {
			return fmt.Errorf("page %s has no link %sthat stands (yardr page links %s): %w", row.ID, strings.TrimLeft(link+" ", " "), row.ID, ErrNotFound)
		}
		for _, l := range out {
			if err := w.event(row.UUID, "page_unlinked", author, l.told()); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// dropPageLinks deletes the links gone says are.
func (w *wtx) dropPageLinks(gone func(*PageLink) bool) error {
	var ended []string
	err := each(w.Tx, bPageLinks, "", func(key []byte, l *PageLink) error {
		if gone(l) {
			ended = append(ended, string(key))
		}
		return nil
	})
	for _, key := range ended {
		err = errors.Join(err, w.Bucket(bPageLinks).Delete([]byte(key)))
	}
	return err
}
