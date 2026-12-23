package store

import (
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// servesNot says why the caller does not serve the user as, "" when it
// does. A grant as a user is that person's trust in what works for them, so
// it is usable where the caller does: a bead's session serves the bead's
// originator, a conversation session its user, and the line session, or a
// crew member told by its actor alone, the one user of a yard that has no
// other. The operator serves whom they try a call as (may).
func (c *sourceCaller) servesNot(tx *bolt.Tx, as string) (string, error) {
	if c.sess != nil {
		b, err := loadBead(tx, c.sess.Bead)
		if err != nil {
			return "", err
		}
		whose := b.Originator
		if whose == "" {
			if whose, err = operatorIn(tx); err != nil {
				return "", err
			}
		}
		if whose == as {
			return "", nil
		}
		return fmt.Sprintf("bead %s is for %s, and a session makes calls as the person its bead is for alone: a call as %s is made from a session of group %s on a bead for %s", b.ID, or(whose, "nobody"), as, c.sess.Group, as), nil
	}
	if c.user == as {
		return "", nil
	}
	if c.user != "" {
		return fmt.Sprintf("this is %s's conversation with crew member %s, which makes calls as %s alone: a call as %s is made from %s's own conversation with it", c.user, c.crew.Name, c.user, as, as), nil
	}
	if users := keys(tx, bUsers, ""); len(users) == 1 && users[0] == as {
		return "", nil
	}
	return fmt.Sprintf("the yard has more than one person, and this is no one's own conversation with crew member %s: a call as %s is made from %s's, which the operator gives them with: yardr crew set %s env_for_%s=<file>", c.crew.Name, as, as, c.crew.Name, as), nil
}
