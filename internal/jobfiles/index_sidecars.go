package jobfiles

import (
	"fmt"
	"os"
	"strings"
)

// Which ids carry a sidecar of one extension is kept in memory so
// ListSidecars never stats two paths per job under Store.mu. A set is read from
// every kind's two folders the first time its extension is listed (without mu, redone
// if a sidecar changed meanwhile) and afterwards follows every sidecar write,
// move and delete the Store performs. Every sidecar write goes through
// WriteSidecar, WithSidecarPath or BeginSidecarMutation; each marks the id so
// the next listing re-checks that id's files.

const (
	homeActive  uint8 = 1
	homeArchive uint8 = 2
)

// sidecarSet maps an id to the homes holding its sidecar of one extension.
type sidecarSet struct {
	homes map[string]uint8
	dirty map[string]struct{} // ids whose files changed since the set was last checked
}

// noteSidecarLocked marks id's sidecar of ext as possibly changed.
func (s *Store) noteSidecarLocked(id, ext string) {
	if s.sidecarGen == nil {
		s.sidecarGen = make(map[string]uint64)
	}
	s.sidecarGen[ext]++
	if set := s.sidecarSets[ext]; set != nil {
		set.dirty[id] = struct{}{}
	}
}

// noteSidecarsLocked marks every sidecar of id (a move or a delete).
func (s *Store) noteSidecarsLocked(id string) {
	for _, ext := range Sidecars {
		s.noteSidecarLocked(id, ext)
	}
}

// scanSidecars reads every kind's two folders for ext. It takes no lock.
func (s *Store) scanSidecars(ext string) (map[string]uint8, error) {
	homes := map[string]uint8{}
	kinds, err := s.knownKinds(true)
	if err != nil {
		return nil, err
	}
	folders := map[string]uint8{}
	for _, kind := range kinds {
		folders[KindFolder(kind)], folders[KindArchiveFolder(kind)] = homeActive, homeArchive
	}
	for folder, bit := range folders {
		abs, err := s.files.Path(folder)
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(abs)
		if IsMissing(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", folder, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ext) || strings.HasPrefix(name, ".") {
				continue
			}
			if id := strings.TrimSuffix(name, ext); validID.MatchString(id) {
				homes[id] |= bit
			}
		}
	}
	return homes, nil
}

// sidecarSetLocked returns the current set for ext, reading it from disk the
// first time. It may release mu while it scans.
func (s *Store) sidecarSetLocked(ext string) (*sidecarSet, error) {
	for attempt := 0; s.sidecarSets[ext] == nil; attempt++ {
		var homes map[string]uint8
		var err error
		gen := s.sidecarGen[ext]
		if attempt < 3 {
			s.mu.Unlock()
			homes, err = s.scanSidecars(ext)
			s.mu.Lock()
		} else { // sidecars keep changing: scan once with mu held
			homes, err = s.scanSidecars(ext)
			gen = s.sidecarGen[ext]
		}
		if err != nil {
			return nil, err
		}
		if s.sidecarSets[ext] != nil || s.sidecarGen[ext] != gen {
			continue
		}
		if s.sidecarSets == nil {
			s.sidecarSets = make(map[string]*sidecarSet)
		}
		s.sidecarSets[ext] = &sidecarSet{homes: homes, dirty: map[string]struct{}{}}
	}
	set := s.sidecarSets[ext]
	for id := range set.dirty {
		mask, err := s.sidecarMaskLocked(id, ext)
		if err != nil {
			return nil, err
		}
		if mask == 0 {
			delete(set.homes, id)
		} else {
			set.homes[id] = mask
		}
		delete(set.dirty, id)
	}
	return set, nil
}

// listSidecarsLocked answers ListSidecars from the set: ids whose envelope is
// active and which carry a sidecar of ext in either home. Only ids that have
// a sidecar are checked on disk (their envelope's home), never every job.
func (s *Store) listSidecarsLocked(ext string) ([]string, error) {
	set, err := s.sidecarSetLocked(ext)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(set.homes))
	for id, mask := range set.homes {
		folder, err := s.jobFolderLocked(id, s.kindHintLocked(id))
		if err != nil {
			if IsMissing(err) {
				continue // a sidecar with no envelope is an orphan, not a member
			}
			return nil, err
		}
		if homeArchived(folder) {
			continue
		}
		if mask == homeActive|homeArchive {
			return nil, fmt.Errorf("job %s has conflicting %s copies in both homes; both preserved", id, ext)
		}
		ids = append(ids, id)
	}
	return ids, nil
}
