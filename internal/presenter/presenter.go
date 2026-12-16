// Package presenter maps the edge's presenter header, the address of the
// account that presents a request it sends down the link, to a user of the
// yard. A pairing's redemption (internal/rpc) and a member's read of a kept
// page (internal/preview) both map it, and by this one rule.
package presenter

import (
	"context"
	"errors"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// Header is the edge's word, on a request it sends down the link, for the
// account that presents it: the address of the signed-in account the edge
// resolved, set by the edge after it drops any copy the browser sent. A
// pairing's redemption reads it (rpc.PresenterHeader says why it is believed
// there), and so does a member's read of a kept page on the preview link's
// member path (internal/preview). It is no credential an app is given: the
// preview supervisor drops it before a request reaches one.
const Header = "X-Edge-Presenter"

var (
	// ErrNone is a request that names no presenter, or names one more
	// than once: it names nobody, the strict way.
	ErrNone = errors.New("the request names no single presenter")
	// ErrBlank is a presenter named once and empty.
	ErrBlank = errors.New("the presenter is empty")
)

// User is the yard user the address in a Header maps to in web_jwt_users,
// matched as the web view matches a token's email, without regard to case,
// given the header's values as the request carries them. For an address that
// maps to nobody it answers "" with the users the mapping names, non-nil even
// where the yard set none. A header sent twice or not at all is ErrNone, an
// empty one ErrBlank, and a mapping that cannot be read is its error: each
// names nobody, so a caller refuses whatever the presenter would be let in
// to, which is the safe way to fail. No error holds the address, so a caller
// may log it; whether an unmapped address is worth a warning is the caller's
// to say.
func User(ctx context.Context, st interface {
	Settings(context.Context) (map[string]string, error)
}, named []string) (user string, mapped map[string]bool, err error) {
	if len(named) != 1 {
		return "", nil, ErrNone
	}
	if strings.TrimSpace(named[0]) == "" {
		return "", nil, ErrBlank
	}
	all, err := st.Settings(ctx)
	var users map[string]string
	// ParseWebJWTUsers takes no empty mapping; a yard that set none maps
	// nobody.
	if mapping := all[store.WebJWTUsersSetting]; err == nil && mapping != "" {
		users, err = store.ParseWebJWTUsers(mapping)
	}
	if err != nil {
		return "", nil, err
	}
	if user := users[strings.ToLower(strings.TrimSpace(named[0]))]; user != "" {
		return user, nil, nil
	}
	mapped = map[string]bool{}
	for _, name := range users {
		mapped[name] = true
	}
	return "", mapped, nil
}
