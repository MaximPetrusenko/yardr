package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// bFormerUsers holds the name of each removed user, with when and by whom
// they were removed. What they did stands under it, so nobody new gets it.
var bFormerUsers = []byte("former_users")

func init() { allBuckets = append(allBuckets, bFormerUsers) }

// checkNewName refuses a name no user can have: a crew member's, and the route
// keyword any, since an originator is a person.
func checkNewName(tx *bolt.Tx, name string) error {
	if err := checkUserName(name); err != nil {
		return err
	}
	switch {
	case name == OriginatorAny:
		return fmt.Errorf("user %s: that is a route keyword, not a user, and mail to a name reaches one party: choose another", name)
	case tx.Bucket(bCrew).Get([]byte(name)) != nil:
		return fmt.Errorf("user %s: that is a crew member's name, and mail to a name reaches one party: choose another", name)
	}
	return nil
}

// usedBefore is the removal of the last user of name, nil for none: their
// entry, else the event of a removal from before the yard kept entries, for
// as long as the log holds it.
func usedBefore(tx *bolt.Tx, name string) (*Event, error) {
	e := new(Event)
	if ok, err := get(tx, bFormerUsers, name, e); err != nil || ok {
		return e, err
	}
	return lastEvent(tx, "user_removed", naming("user", name)), nil
}

// refuseTaken refuses name for a new user where a user has it, or a removed
// one had it.
func refuseTaken(tx *bolt.Tx, name string) error {
	if tx.Bucket(bUsers).Get([]byte(name)) != nil {
		return fmt.Errorf("%w: there is a user %s already", ErrConflict, name)
	}
	e, err := usedBefore(tx, name)
	if err != nil || e == nil {
		return err
	}
	return fmt.Errorf("user %s: that name was %s's who was removed on %s, and their beads, mail and answers stand under it: choose another, %s say", name, name, e.At.Local().Format("2 Jan 2006"), freeName(tx, name))
}

// freeName is the first of name2, name3, ... that no user, crew member or
// former user has, cut where the number would make it too long for a name.
func freeName(tx *bolt.Tx, name string) string {
	for n := 2; ; n++ {
		free := fmt.Sprintf("%.60s%d", name, n)
		if e, _ := usedBefore(tx, free); e == nil && tx.Bucket(bUsers).Get([]byte(free)) == nil && tx.Bucket(bCrew).Get([]byte(free)) == nil {
			return free
		}
	}
}

// UserLeft is what stays under a removed user's name until someone hands it
// on: their open beads, the open questions put to them ("ask 3 on yd-1") and
// the manual groups whose members name them.
type UserLeft struct {
	Beads  []string `json:"beads,omitempty"`
	Asks   []string `json:"asks,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

// LeftBy reads what user would leave, as actor. It is read before the
// removal: the yard answers no questions of a name that is no user's.
func LeftBy(ctx context.Context, st API, user, actor string) (l UserLeft, err error) {
	asks, askErr := st.UserOpenAsks(ctx, user, actor)
	beads, beadErr := st.ListBeads(ctx, BeadFilter{Viewer: actor})
	groups, groupErr := st.Groups(ctx)
	if err := errors.Join(askErr, beadErr, groupErr); err != nil {
		return l, err
	}
	for _, b := range beads {
		if b.Originator == user {
			l.Beads = append(l.Beads, b.ID)
		}
	}
	for _, a := range asks.Open {
		l.Asks = append(l.Asks, fmt.Sprintf("ask %d on %s", a.Ask, a.Bead))
	}
	for _, g := range groups {
		if g.Runner == "manual" && slices.Contains(g.Members, user) {
			l.Groups = append(l.Groups, g.Name)
		}
	}
	return l, nil
}

// Empty reports whether nothing of the user's is left to hand on.
func (l UserLeft) Empty() bool { return len(l.Beads)+len(l.Asks)+len(l.Groups) == 0 }

// Said is what user leaves, a line for each kind that names 20 at most.
func (l UserLeft) Said(user string) (out []string) {
	say := func(what string, ids []string) {
		if more := len(ids) - 20; more > 0 {
			ids = append(ids[:20:20], fmt.Sprintf("and %d more", more))
		}
		if len(ids) > 0 {
			out = append(out, what+": "+strings.Join(ids, ", ")+".")
		}
	}
	say("Open beads stay "+user+"'s until an operator hands them on (yardr bead update <id> --originator <user>)", l.Beads)
	say("Open questions put to them wait for an operator's answer", l.Asks)
	say("Groups still name them as a member (yardr group set <group> --members <users>)", l.Groups)
	return out
}
