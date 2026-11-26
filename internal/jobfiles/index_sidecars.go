package jobfiles

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Which ids carry a sidecar of one extension is kept in memory so
// ListSidecars never stats two paths per job under Store.mu. A set is read from
// every kind's two folders the first time its extension is listed (without mu, redone
// if a sidecar changed meanwhile) and afterwards follows every sidecar write,
// move and delete the Store performs. Every sidecar write goes through
// WriteSidecar, WithSidecarPath or BeginSidecarMutation; each marks the id so
// the next listing re-checks that id's files. Which of those ids are active
// (their envelope's home) is looked up outside mu (listSidecars).

const (
	homeActive  uint8 = 1
	homeArchive uint8 = 2
)

// sidecarSet maps an id to the homes holding its sidecar of one extension.
type sidecarSet struct {
	homes map[string]uint8
	dirty map[string]struct{} // ids whose files changed since the set was last checked
	// watches are the listings looking up envelopes without mu right now; each collects the ids changed meanwhile.
	watches map[*sidecarWatch]struct{}
}

// sidecarWatch is the ids whose files changed while one listing looked up envelopes outside mu.
type sidecarWatch struct{ ids map[string]struct{} }

// noteSidecarLocked marks id's sidecar of ext as possibly changed.
func (s *Store) noteSidecarLocked(id, ext string) {
	if s.sidecarGen == nil {
		s.sidecarGen = make(map[string]uint64)
	}
	s.sidecarGen[ext]++
	if set := s.sidecarSets[ext]; set != nil {
		set.dirty[id] = struct{}{}
		for watch := range set.watches {
			watch.ids[id] = struct{}{}
		}
	}
}

// noteSidecarsLocked marks every sidecar of id (a move or a delete).
func (s *Store) noteSidecarsLocked(id string) {
	for _, ext := range Sidecars {
		s.noteSidecarLocked(id, ext)
	}
}

// scanSidecars reads every folder of every kind for ext (active, flat archive, each month). It takes no lock.
func (s *Store) scanSidecars(ext string) (map[string]uint8, error) {
	homes := map[string]uint8{}
	kinds, err := s.knownKinds(true)
	if err != nil {
		return nil, err
	}
	folders := map[string]uint8{}
	for _, kind := range kinds {
		folders[KindFolder(kind)] = homeActive
		for _, archive := range s.archiveHomes(kind) {
			folders[archive] = homeArchive
		}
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

// sidecarEntry is one id of a set, copied under mu so its envelope can be looked up outside it (the homes holding
// its sidecar, the kind to look in first), and what the lookup found.
type sidecarEntry struct {
	id, hint string
	mask     uint8
	member   bool  // its envelope is in the active folder
	err      error // the lookup failed or found the sidecar in both homes
}

// listSidecars answers ListSidecars: ids whose envelope is active and which carry a sidecar of ext in either home.
// The jobs-home mutex is held only to bring the set up to date and copy it; every id's envelope is then looked up
// outside the mutex. On Jeff's data the set holds thousands of archived runs, and those lookups (2-6 stats per id)
// held the mutex 141-348 ms while every job read and control write waited (gormlin_bugs:281).
//
// A lookup made without the mutex can race a move or delete of that same id (it may see the envelope in neither
// home or the sidecar in both). Every move, delete and sidecar write notes its id with the mutex held, and the
// listing watches those notes from its copy to its recheck (sidecarWatch), so the ids noted meanwhile are exactly
// the ones that may have raced: those alone are looked up again with the mutex held. Any other id's files did not
// change, so its lookup stands, an error included.
func (s *Store) listSidecars(ext string) (ids []string, err error) {
	started := time.Now()
	var lookups time.Duration
	listed, rechecked := 0, 0
	defer func() { s.sidecarListReceipt(ext, listed, len(ids), rechecked, lookups, time.Since(started), err) }()
	site := "sidecar list " + ext
	unlock := s.lockFor(site)
	if err = s.ensureSidecarSetLocked(ext, site, &unlock); err != nil {
		unlock()
		return nil, err
	}
	set := s.sidecarSets[ext]
	if err = s.refreshSidecarSetLocked(set, ext); err != nil {
		unlock()
		return nil, err
	}
	entries := make([]sidecarEntry, 0, len(set.homes))
	for id, mask := range set.homes {
		entries = append(entries, sidecarEntry{id: id, hint: s.kindHintLocked(id), mask: mask})
	}
	watch := &sidecarWatch{ids: map[string]struct{}{}}
	if set.watches == nil {
		set.watches = map[*sidecarWatch]struct{}{}
	}
	set.watches[watch] = struct{}{}
	unlock()
	listed = len(entries)
	from := time.Now()
	for i := range entries {
		s.lookupSidecarEnvelope(ext, &entries[i])
	}
	lookups = time.Since(from)

	unlock = s.lockFor("sidecar list recheck " + ext)
	delete(set.watches, watch)
	moved := watch.ids
	if err = s.refreshSidecarSetLocked(set, ext); err != nil {
		unlock()
		return nil, err
	}
	again := make([]sidecarEntry, 0, len(moved))
	for id := range moved {
		if mask, ok := set.homes[id]; ok {
			entry := sidecarEntry{id: id, hint: s.kindHintLocked(id), mask: mask}
			s.lookupSidecarEnvelope(ext, &entry)
			again = append(again, entry)
		}
	}
	unlock()
	rechecked = len(moved)
	ids = make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, raced := moved[entry.id]; !raced {
			again = append(again, entry)
		}
	}
	for _, entry := range again {
		if entry.err != nil {
			return nil, entry.err
		}
		if entry.member {
			ids = append(ids, entry.id)
		}
	}
	return ids, nil
}

// ensureSidecarSetLocked reads ext's set from disk the first time it is listed. The scan runs without mu (*unlock
// releases it, and it is taken again for site) and is redone if a sidecar of ext changed meanwhile; a fourth scan
// runs with mu held. The caller holds mu.
func (s *Store) ensureSidecarSetLocked(ext, site string, unlock *func()) error {
	for attempt := 1; s.sidecarSets[ext] == nil; attempt++ {
		gen, held := s.sidecarGen[ext], attempt > 3
		if !held {
			(*unlock)()
		}
		homes, err := s.scanSidecars(ext)
		if !held {
			*unlock = s.lockFor(site)
		}
		if err != nil {
			return err
		}
		if s.sidecarSets[ext] != nil || s.sidecarGen[ext] != gen {
			continue // installed by another listing, or a sidecar changed during the scan
		}
		if s.sidecarSets == nil {
			s.sidecarSets = make(map[string]*sidecarSet)
		}
		s.sidecarSets[ext] = &sidecarSet{homes: homes, dirty: map[string]struct{}{}}
	}
	return nil
}

// refreshSidecarSetLocked checks on disk each id marked since the set was last brought up to date. The caller
// holds mu.
func (s *Store) refreshSidecarSetLocked(set *sidecarSet, ext string) error {
	for id := range set.dirty {
		mask, err := s.sidecarMaskLocked(id, ext)
		if err != nil {
			return err
		}
		if mask == 0 {
			delete(set.homes, id)
		} else {
			set.homes[id] = mask
		}
		delete(set.dirty, id)
	}
	return nil
}

// lookupSidecarEnvelope finds which home holds entry's envelope. It needs no mu (the lookups are stats and the kind
// list has its own mutex); listSidecars looks again, with mu held, at any id that moved meanwhile. A sidecar with
// no envelope is an orphan, not a member.
func (s *Store) lookupSidecarEnvelope(ext string, entry *sidecarEntry) {
	folder, err := s.jobFolderLocked(entry.id, entry.hint)
	switch {
	case err != nil && IsMissing(err):
	case err != nil:
		entry.err = err
	case homeArchived(folder):
	case entry.mask == homeActive|homeArchive:
		entry.err = fmt.Errorf("job %s has conflicting %s copies in both homes; both preserved", entry.id, ext)
	default:
		entry.member = true
	}
}

// sidecarListReceipt records one ListSidecars: how many ids the set held, how many are active members, how many
// moved or changed during the lookups and were looked up again with the mutex held, how long the lookups outside
// it took, and the outcome. Debug when the call took lockNoted or more, rechecked an id, or failed; the holds
// themselves are receipted per site ("sidecar list <ext>", "sidecar list recheck <ext>"; lockReceipt).
func (s *Store) sidecarListReceipt(ext string, listed, members, rechecked int, lookups, elapsed time.Duration, err error) {
	if elapsed < lockNoted && rechecked == 0 && err == nil {
		return
	}
	attrs := []any{"module", "jobs", "ext", ext, "caller", callerOutsideJobfiles(), "listed", listed, "ids", members, "rechecked", rechecked,
		"lookup_us", lookups.Microseconds(), "elapsed_us", elapsed.Microseconds(), "ok", err == nil}
	if err != nil {
		attrs = append(attrs, "cause", err.Error())
	}
	s.log.Debug("job sidecar list", attrs...)
}
