package palace

// projection_source.go — the Store's half of the projection seam.
//
// Gormlin-native file, written by the Store owner. projection.go declares the shapes
// and the rules; this file is the only implementation of ProjectionSource, and
// the view it hands out is in projection_view.go. DatabaseNames and
// AcquireViews (all-or-nothing) are implemented here.
//
// Three properties are load-bearing and each one is visible in the code below.
// A view never shares structure with the Store: the acquisition reads the
// published bytes and decodes its own copy, so a rollback that swaps the
// Store's cached pointer back cannot change what a view already answers for.
// A view is acquired with the Store mutex held and read with no lock held, so
// an expensive rebuild never blocks a mutation and no lock nests either way.
// Nothing here creates, backfills or repairs a database: an absent, unreadable
// or catalog-mismatched database is projection_unavailable, never an empty
// view, because no projection may conclude "no citations" from a failed load.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ ProjectionSource = (*Store)(nil)

// errNotCatalogued: the catalog lists every database that has been created, so
// a name absent from it was never created (nothing has been remembered yet).
// That is an expected empty state. A catalogued database whose file is missing
// or unreadable is a real failure; both are logged per database by
// projection_unreadable.go, and the caller that loses something owns the WARN.
var errNotCatalogued = errors.New("named Palace database is not catalogued")

// DatabaseNames is the catalog's vocabulary, sorted, read under the catalog
// lock alone. It loads no snapshot, acquires nothing, and creates
// nothing, so a citation parser can know a name is spellable without any
// database being read: what is read is still only what a caller explicitly
// names.
func (s *Store) DatabaseNames(ctx context.Context) ([]string, error) {
	if s == nil {
		return nil, projectionUnavailable("The Palace projection source is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.catalog))
	for name := range s.catalog {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// AcquireView returns one database's read view at its current Generation.
func (s *Store) AcquireView(ctx context.Context, database string) (View, error) {
	started := time.Now()
	if err := s.projectionPreflight(ctx, database); err != nil {
		return nil, err
	}
	s.mu.Lock()
	view, err := s.acquireViewLocked(database)
	news := ""
	if err == nil {
		news = s.acquireNewsLocked(database, view.generation)
	}
	s.mu.Unlock()
	if err != nil {
		s.projectionReadFailed("projection_acquire", database, started, err, supplementProjectionAttrs(ctx)...)
		return nil, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	s.projectionReadable("projection_acquire", database)
	level, logged := acquireLevel(news, started)
	s.projectionDiagnostic(level, "projection_acquire", database, view.generation, started, "acquired", "",
		"memories", len(view.ids), "edges", view.edgeCount, "malformed_rows", view.malformed, "logged_because", logged)
	return view, nil
}

// AcquireViews acquires several databases inside one mutex hold, so every
// member's Generation was current at the same instant. It is all-or-nothing —
// one unavailable member releases the views already taken and the
// whole call fails, and a consumer that wants per-role provenance calls
// AcquireView per role instead. Names are deduplicated and sorted, so the set
// a projection iterates is deterministic.
func (s *Store) AcquireViews(ctx context.Context, databases []string) (ViewSet, error) {
	return s.AcquireViewsUpTo(ctx, databases, ProjectionMaxViewSetDatabases)
}

// AcquireViewsUpTo is AcquireViews with the caller's own set bound; the
// citation projection names every catalogued database in one set.
func (s *Store) AcquireViewsUpTo(ctx context.Context, databases []string, maxDatabases int) (ViewSet, error) {
	set, _, err := s.acquireViewsNaming(ctx, databases, maxDatabases)
	return set, err
}

// acquireViewsNaming is AcquireViewsUpTo that also names the member that
// failed the set, so a caller falling back to one View per database does not
// read that one again (whiff_pipeline_views.go).
func (s *Store) acquireViewsNaming(ctx context.Context, databases []string, maxDatabases int) (ViewSet, string, error) {
	started := time.Now()
	if s == nil {
		return nil, "", projectionUnavailable("The Palace projection source is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, "", err
	}
	names, err := projectionViewSetNames(databases, maxDatabases)
	if err != nil {
		return nil, "", err
	}
	s.mu.Lock()
	views := make(map[string]*storeView, len(names))
	for _, database := range names {
		view, acquireErr := s.acquireViewLocked(database)
		if acquireErr != nil {
			for _, acquired := range views {
				acquired.Release()
			}
			s.mu.Unlock()
			s.projectionReadFailed("projection_acquire_set", database, started, acquireErr, append([]any{"databases", len(names)}, supplementProjectionAttrs(ctx)...)...)
			return nil, database, projectionUnavailable("A named Palace database in the set is unavailable.", CauseProjectionUnavailable)
		}
		views[database] = view
	}
	s.mu.Unlock()
	set := &storeViewSet{names: names, views: views}
	s.projectionReadable("projection_acquire_set", names...)
	s.projectionDiagnostic(citationSourceReadLevel(ctx), "projection_acquire_set", "", Generation{}, started, "acquired", "", "databases", len(names))
	return set, "", nil
}

// CurrentGeneration answers the freshness question a projection asks at most
// once per served read. Repeat sightings of the same durable bytes are answered
// from the file identity and the digest alone with no gob decode, as the seam
// allows; the first sighting of new bytes decodes once, because GraphRevision
// is a field inside the snapshot and this call will not report a revision it
// has not read. It never creates or backfills a database.
func (s *Store) CurrentGeneration(ctx context.Context, database string) (Generation, error) {
	started := time.Now()
	if err := s.projectionPreflight(ctx, database); err != nil {
		return Generation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, wal, err := s.readPublishedArtifactsLocked(database)
	if err != nil {
		s.projectionReadFailed("projection_generation", database, started, err, supplementProjectionAttrs(ctx)...)
		return Generation{}, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	digest := journalGenerationDigest(raw, wal)
	if previous, ok := s.generations[database]; ok && previous.Digest == digest {
		s.projectionReadable("projection_generation", database)
		s.projectionDiagnostic(citationSourceReadLevel(ctx), "projection_generation", database, previous, started, "unchanged", "", "decoded", false)
		return previous, nil
	}
	snap, _, err := replayJournalArtifacts(raw, wal, database)
	if err != nil {
		s.projectionReadFailed("projection_generation", database, started, err, supplementProjectionAttrs(ctx)...)
		return Generation{}, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	s.projectionReadable("projection_generation", database)
	generation := s.generationLocked(database, digest, snap.GraphRevision)
	s.projectionDiagnostic(citationSourceReadLevel(ctx), "projection_generation", database, generation, started, "published", "", "decoded", true)
	return generation, nil
}

// acquireViewLocked decodes the published bytes into a private copy and stamps
// it. The Store's own cache is deliberately left alone: the view owns its copy,
// so neither a later mutation nor a rolled-back save can reach it.
func (s *Store) acquireViewLocked(database string) (*storeView, error) {
	raw, wal, err := s.readPublishedArtifactsLocked(database)
	if err != nil {
		return nil, err
	}
	snap, _, err := replayJournalArtifacts(raw, wal, database)
	if err != nil {
		return nil, err
	}
	return newStoreView(database, s.generationLocked(database, journalGenerationDigest(raw, wal), snap.GraphRevision), snap, s.log), nil
}

func (s *Store) readPublishedArtifactsLocked(database string) ([]byte, []byte, error) {
	snapshot, err := s.readPublishedBytesLocked(database)
	if err != nil {
		return nil, nil, err
	}
	wal, err := readOptionalRegularBytes(journalPath(s.dir, database))
	if err != nil {
		return nil, nil, err
	}
	return snapshot, wal, nil
}

// readPublishedBytesLocked reads the exact durable bytes the Generation digest
// is taken from. A catalogued database whose file is missing or is not a
// regular file is an error here and projection_unavailable to the caller; it is
// never created, and never answered as an empty snapshot.
func (s *Store) readPublishedBytesLocked(database string) ([]byte, error) {
	if s.catalog == nil {
		return nil, errors.New("Palace catalog is unavailable")
	}
	if _, ok := s.catalog[database]; !ok {
		return nil, errNotCatalogued
	}
	path := filepath.Join(s.dir, database+".gob")
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Palace snapshot is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// generationLocked keeps Sequence monotonic per database for this Store's
// lifetime. Identical bytes are the same Generation, so a repeat acquisition of
// unchanged state returns the identical stamp and never advances the order.
func (s *Store) generationLocked(database, digest string, graphRevision uint64) Generation {
	if s.generations == nil {
		s.generations = map[string]Generation{}
	}
	next := Generation{Database: database, Sequence: 1, Digest: digest, GraphRevision: graphRevision}
	if previous, ok := s.generations[database]; ok {
		if previous.Digest == digest {
			return previous
		}
		next.Sequence = previous.Sequence + 1
	}
	s.generations[database] = next
	return next
}

func projectionDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *Store) projectionPreflight(ctx context.Context, database string) error {
	if s == nil {
		return projectionUnavailable("The Palace projection source is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return err
	}
	return projectionDatabaseValid(database)
}

func projectionDatabaseValid(database string) error {
	if database == "" || !validName(database) || !utf8.ValidString(database) || len([]byte(database)) > maxInstructionDatabase {
		return projectionRefused("The named Palace database is invalid.", "projection_database_invalid")
	}
	return nil
}

func projectionViewSetNames(databases []string, maxDatabases int) ([]string, error) {
	if len(databases) == 0 {
		return nil, projectionRefused("A Palace view set must name at least one database.", "projection_viewset_empty")
	}
	if len(databases) > maxDatabases {
		return nil, projectionError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever,
			"The Palace view set names too many databases.", CauseProjectionBoundExceeded)
	}
	seen := make(map[string]struct{}, len(databases))
	names := make([]string, 0, len(databases))
	for _, database := range databases {
		if err := projectionDatabaseValid(database); err != nil {
			return nil, err
		}
		if _, duplicate := seen[database]; duplicate {
			return nil, projectionRefused("A Palace view set names one database twice.", "projection_viewset_duplicate")
		}
		seen[database] = struct{}{}
		names = append(names, database)
	}
	sort.Strings(names)
	return names, nil
}
