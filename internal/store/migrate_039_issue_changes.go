package store

import bolt "go.etcd.io/bbolt"

// migrateIssueChanges carries what waited in the two buckets of before schema
// 39, issue_moves and issue_comments, into the one that holds both
// (bIssueChanges). A comment gets the ID that tells it from the move the same
// event made through the same hook.
func migrateIssueChanges(tx *bolt.Tx, from uint64) error {
	if from >= 39 {
		return nil
	}
	for bucket, suffix := range map[string]string{"issue_moves": "", "issue_comments": commentID} {
		if tx.Bucket([]byte(bucket)) == nil {
			continue
		}
		if err := each(tx, []byte(bucket), "", func(_ []byte, c *IssueChange) error {
			c.ID += suffix
			return putIssueChange(tx, *c)
		}); err != nil {
			return err
		}
		if err := tx.DeleteBucket([]byte(bucket)); err != nil {
			return err
		}
	}
	return nil
}
