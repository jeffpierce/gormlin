package palace

// projection_source.go — the Store's half of the projection seam.
//
// Gormlin-native file, written by the Store owner. projection.go declares the shapes
// and the rules; this file is the only implementation of ProjectionSource, and
// the view it hands out is in projection_view.go. DatabaseNames and
// AcquireViews (all-or-nothing) are implemented here.
//
// Three properties are load-bearing and each one is visible in the code below.
// A view holds the Store's published engine of that instant, shared and never
// copied (engine_published.go): a published engine is never written, and a
// mutation publishes a new one, so nothing can change what a view already
// answers for. Acquiring is O(databases): no read, no decode, no hash, unless
// the files changed outside the Store or the engine was dropped, which reloads
// once and says so. A view is acquired with the Store mutex held and read with
// no lock held, so an expensive rebuild never blocks a mutation and no lock
// nests either way.
// Nothing here creates, backfills or repairs a database: an absent, unreadable
// or catalog-mismatched database is projection_unavailable, never an empty
// view, because no projection may conclude "no citations" from a failed load.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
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
	hold := s.lockFor("projection_acquire", database)
	view, err := s.acquireViewLocked(database)
	news := ""
	if err == nil {
		news = s.acquireNewsLocked(database, view.generation)
	}
	held := hold.unlock()
	if err != nil {
		s.projectionReadFailed("projection_acquire", database, started, err, supplementProjectionAttrs(ctx)...)
		return nil, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	view.held = held
	s.projectionReadable("projection_acquire", database)
	level, logged := acquireLevel(news, started)
	s.projectionDiagnostic(level, "projection_acquire", database, view.generation, started, "acquired", "",
		"memories", len(view.snap.Memories), "engine_source", view.source, "lock_hold_ms", held.Milliseconds(), "logged_because", logged)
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
	hold := s.lockFor("projection_acquire_set", strings.Join(names, ","))
	views := make(map[string]*storeView, len(names))
	reloaded := 0
	for _, database := range names {
		view, acquireErr := s.acquireViewLocked(database)
		if acquireErr != nil {
			for _, acquired := range views {
				acquired.Release()
			}
			hold.unlock()
			s.projectionReadFailed("projection_acquire_set", database, started, acquireErr, append([]any{"databases", len(names)}, supplementProjectionAttrs(ctx)...)...)
			return nil, database, projectionUnavailable("A named Palace database in the set is unavailable.", CauseProjectionUnavailable)
		}
		if view.source == engineSourceReloaded {
			reloaded++
		}
		views[database] = view
	}
	held := hold.unlock()
	set := &storeViewSet{names: names, views: views, held: held}
	s.projectionReadable("projection_acquire_set", names...)
	s.projectionDiagnostic(citationSourceReadLevel(ctx), "projection_acquire_set", "", Generation{}, started, "acquired", "",
		"databases", len(names), "reloaded_databases", reloaded, "lock_hold_ms", held.Milliseconds())
	return set, "", nil
}

// CurrentGeneration answers the freshness question a projection asks at most
// once per served read. It reads the published engine's recorded token: no
// file is read, decoded or hashed unless the files changed outside the Store
// (then the engine reloads once, engine_published.go). It never creates or
// backfills a database.
func (s *Store) CurrentGeneration(ctx context.Context, database string) (Generation, error) {
	started := time.Now()
	if err := s.projectionPreflight(ctx, database); err != nil {
		return Generation{}, err
	}
	hold := s.lockFor("projection_generation", database)
	p, source, err := s.viewEngineLocked(database)
	var generation Generation
	unchanged := false
	if err == nil {
		previous, seen := s.generations[database]
		generation = s.generationLocked(database, p.token, p.snap.GraphRevision)
		unchanged = seen && previous.Digest == p.token
	}
	held := hold.unlock()
	if err != nil {
		s.projectionReadFailed("projection_generation", database, started, err, supplementProjectionAttrs(ctx)...)
		return Generation{}, projectionUnavailable("The named Palace database is unavailable.", CauseProjectionUnavailable)
	}
	s.projectionReadable("projection_generation", database)
	outcome := "published"
	if unchanged {
		outcome = "unchanged"
	}
	s.projectionDiagnostic(citationSourceReadLevel(ctx), "projection_generation", database, generation, started, outcome, "",
		"engine_source", source, "lock_hold_ms", held.Milliseconds())
	return generation, nil
}

// acquireViewLocked stamps a view of the published engine. The view shares it;
// nothing is copied, because a published engine is never written.
func (s *Store) acquireViewLocked(database string) (*storeView, error) {
	p, source, err := s.viewEngineLocked(database)
	if err != nil {
		return nil, err
	}
	generation := s.generationLocked(database, p.token, p.snap.GraphRevision)
	return newPublishedView(database, generation, p, source, s.log), nil
}

// viewEngineLocked is the published engine a view or a Generation reads. A
// catalogued database whose file is missing or is not a regular file is an
// error here and projection_unavailable to the caller; it is never created,
// and never answered as an empty snapshot.
func (s *Store) viewEngineLocked(database string) (*publishedEngine, string, error) {
	if s.catalog == nil {
		return nil, "", errors.New("Palace catalog is unavailable")
	}
	if _, ok := s.catalog[database]; !ok {
		return nil, "", errNotCatalogued
	}
	return s.publishedLocked(database)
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
