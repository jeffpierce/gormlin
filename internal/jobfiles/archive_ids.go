package jobfiles

import (
	"context"
	"strings"
	"time"
)

// ArchivedIDs lists the ids of kind's archived envelopes (every kind's when kind is "") by file name only: one
// directory read per archive folder, no envelope opened or decoded, and no lock held. It is the cheap way to know what the
// archive holds before deciding what to read.
func (s *Store) ArchivedIDs(ctx context.Context, kind string) ([]string, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	started := time.Now()
	kinds := []string{kind}
	if kind == "" {
		if kinds, err = s.knownKinds(true); err != nil {
			return nil, err
		}
	} else if checkKind(kind) != nil {
		return nil, nil
	}
	var ids []string
	folders := 0
	for _, k := range kinds {
		for _, folder := range s.archiveHomes(k) { // the flat folder and each month folder
			folders++
			names, err := s.files.List(folder, ".json")
			if err != nil {
				return nil, err
			}
			for _, name := range names {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if id := strings.TrimSuffix(name, ".json"); validID.MatchString(id) {
					ids = append(ids, id)
				}
			}
		}
	}
	s.log.Debug("archived job ids listed", "module", "jobs", "kind", kind, "folders", folders, "files", len(ids),
		"elapsed_us", time.Since(started).Microseconds())
	return ids, nil
}
