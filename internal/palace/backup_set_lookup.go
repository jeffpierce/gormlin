package palace

// backup_set_lookup.go — read-only set_id → database names, for the Palace face
// access gate (docs/contracts/palace-face-access.md section 4). The
// palace_backup family must authorize restore, verify and list against the
// databases a recorded set actually names BEFORE it calls the service, and the
// request only carries a set_id or an optional database filter. These two
// methods answer from the set records and nothing else: no set directory is
// opened, no artifact is decoded, nothing is written.
//
// W-native; no quarry provenance.

import (
	"context"
	"sort"
)

// BackupSetDatabases returns the database names the recorded set names, sorted.
// An unknown set is the same typed refusal restore and verify give, so the
// family can return it unchanged without calling either; an unreadable record
// is the same ERR-ROUTE-UNAVAILABLE the backup leaf reports.
func (s *Store) BackupSetDatabases(_ context.Context, setID string) ([]string, error) {
	if err := requireSetID(setID); err != nil {
		return nil, err
	}
	receipt, found, err := s.backupRecordBySetID(setID)
	if err != nil {
		return nil, backupUnreadableError("the Palace backup records are unreadable")
	}
	if !found {
		return nil, backupSetNotFoundError(setID)
	}
	return receiptDatabaseNames(receipt), nil
}

// BackupListDatabases returns every database a list call with this optional
// filter would disclose: each summary a list returns names ALL of its set's
// databases, not just the filtered one. An empty filter discloses every
// recorded set. The result is sorted and de-duplicated, and includes the filter
// itself when one is given.
func (s *Store) BackupListDatabases(_ context.Context, database string) ([]string, error) {
	all, err := s.backupRecordAll()
	if err != nil {
		return nil, backupUnreadableError("the Palace backup records are unreadable")
	}
	seen := map[string]struct{}{}
	if database != "" {
		seen[database] = struct{}{}
	}
	for _, receipt := range all {
		if database != "" && !receiptNamesDatabase(receipt, database) {
			continue
		}
		for _, name := range receiptDatabaseNames(receipt) {
			seen[name] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func receiptDatabaseNames(receipt backupReceipt) []string {
	out := make([]string, 0, len(receipt.Databases))
	for _, db := range receipt.Databases {
		out = append(out, db.Database)
	}
	sort.Strings(out)
	return out
}
