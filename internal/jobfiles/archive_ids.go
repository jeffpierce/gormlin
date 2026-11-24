package jobfiles

import (
	"context"
	"strings"
)

// ArchivedIDs lists the ids of the archived envelopes by file name only: no envelope is opened or decoded,
// and no lock is held. It is the cheap way to know what the archive holds before deciding what to read.
func (s *Store) ArchivedIDs(ctx context.Context) ([]string, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	names, err := s.files.List(ArchiveFolder, ".json")
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if id := strings.TrimSuffix(name, ".json"); validID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
