package palace

// whiff_pipeline_databases.go — Gormlin-native. One database that is empty,
// unembedded or failing never costs the other databases their hits (w2miss).
//
// Before this file, any one database's trouble was the whole run's: a profile
// that added the empty database "codex" marked every page degraded
// (degraded_empty_cohort), which installed the anchor-only gate for every
// candidate of every database, and the eval's expected hits fell from 57/89 to
// 2/89; one unreadable database failed the run's all-or-nothing ViewSet and
// with it every database; and one database whose recall failed took its whole
// recall group's page with it. Now:
//
//   - an empty database (nothing eligible to search) is noted at DEBUG by name
//     and is not a failure;
//   - an unembedded database keeps the anchor-only rule for its OWN candidates;
//   - a database whose View or recall fails is left out of the rest of the run
//     by name, and the others are read without it.
//
// Each of those is one per-database failure on the run's unit (lost_context
// names the database) and in WhiffObservation.DatabaseFailures, which the
// caller logs under the streak rule. The run is degraded as a whole only when
// the trouble is the run's own (segmentation, a query-level degradation, a
// recall group that fails even without its failing members) or when no
// database with anything to search was read cleanly.

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WhiffDatabaseCauseDegraded is the DatabaseFailures cause of a database that
// was read but searched anchor-only (an incomplete embedding cohort): its
// exact-match hits still come through, so it is degraded, not missing.
const WhiffDatabaseCauseDegraded = "recall_degraded"

// whiffDatabases is one run's per-database account.
type whiffDatabases struct {
	failures   map[string]string // database -> first cause this run
	order      []string          // failed databases, first failure first
	unreadable map[string]bool   // left out of every later recall this run
	degraded   map[string]*WhiffDegradedStage
	read       map[string]bool // a recall page covered it, empty or not
	searched   bool            // a database with something to search read cleanly
	empty      map[string]bool
}

// failDatabase records one database's lost context without degrading the run.
func (r *whiffRun) failDatabase(cause, database string, segment int) {
	if r.dbs.failures == nil {
		r.dbs.failures = map[string]string{}
	}
	if _, seen := r.dbs.failures[database]; !seen {
		r.dbs.failures[database] = cause
		r.dbs.order = append(r.dbs.order, database)
	}
	r.record(WhiffDecision{Stage: whiffRetrievalStageName, Reason: WhiffReasonDegradedFailClosed, Applied: WhiffAdmissionThreshold()})
	r.report.fail(cause, database, segment)
}

// leaveOut fails a database and keeps it out of every later recall this run.
func (r *whiffRun) leaveOut(cause, database string, segment int) {
	if r.dbs.unreadable == nil {
		r.dbs.unreadable = map[string]bool{}
	}
	r.dbs.unreadable[database] = true
	r.failDatabase(cause, database, segment)
}

// readable is databases without the ones this run already left out.
func (r *whiffRun) readable(databases []string) []string {
	return slices.DeleteFunc(slices.Clone(databases), func(name string) bool { return r.dbs.unreadable[name] })
}

// degradedFor is the anchor-only gate for a candidate of database: the run's
// own when the whole run is degraded, else that database's, else nil.
func (r *whiffRun) degradedFor(database string) *WhiffDegradedStage {
	if r.degraded != nil {
		return r.degraded
	}
	return r.dbs.degraded[database]
}

// scopeDegradation settles a degraded page per database from its coverage.
// It returns false when the degradation is not any one database's (a query
// with no vector, or a page that names no coverage), which the caller treats
// as the whole run's, as before.
func (r *whiffRun) scopeDegradation(page seam.PalaceRecallPage, databases []string, segment int) bool {
	scoped := false
	for _, coverage := range page.Coverage {
		if coverage.Degradation == nil {
			continue
		}
		database := coverage.Generation.Database
		if database == "" && len(databases) == 1 {
			database = databases[0]
		}
		switch {
		case database == "":
			return false
		case coverage.Eligible == 0:
			r.noteEmpty(database, coverage.Degradation.Mode)
		case coverage.Degradation.Mode == RetrievalModeDegradedNoEmbedding:
			return false // the query has no vector: every database lost its dense arm
		default:
			if r.dbs.degraded == nil {
				r.dbs.degraded = map[string]*WhiffDegradedStage{}
			}
			if r.dbs.degraded[database] == nil {
				r.dbs.degraded[database] = NewWhiffDegradedStage() // no observation: the run is not degraded
			}
			r.failDatabase(WhiffDatabaseCauseDegraded, database, segment)
		}
		scoped = true
	}
	return scoped
}

// noteEmpty logs, once per run, a database that has nothing to search.
func (r *whiffRun) noteEmpty(database, mode string) {
	if r.dbs.empty[database] {
		return
	}
	if r.dbs.empty == nil {
		r.dbs.empty = map[string]bool{}
	}
	r.dbs.empty[database] = true
	r.log.Debug("whiff database empty", "module", string(seam.ModulePalaceToolFace), "db", database, "mode", mode,
		"effect", "nothing to search there; the other databases are searched as before")
}

// noteRead records the databases one completed page covered.
func (r *whiffRun) noteRead(databases []string) {
	if r.dbs.read == nil {
		r.dbs.read = map[string]bool{}
	}
	for _, name := range databases {
		r.dbs.read[name] = true
		if !r.dbs.empty[name] && r.dbs.failures[name] == "" {
			r.dbs.searched = true
		}
	}
}

// isolate is a failed recall group's second chance: each member alone, so a
// failing database is named and left out. It returns the members that read.
func (p *WhiffPipeline) isolate(ctx context.Context, run *whiffRun, opts seam.RecallOptions, databases []string, segment int, err error) []string {
	if len(databases) == 1 {
		run.leaveOut(whiffRetrievalCause(err), databases[0], segment)
		return nil
	}
	var healthy []string
	for _, name := range databases {
		if _, probeErr := p.recallPage(ctx, run, opts, []string{name}); probeErr != nil {
			if run.ctx.Err() != nil {
				return nil
			}
			run.leaveOut(whiffRetrievalCause(probeErr), name, segment)
			continue
		}
		healthy = append(healthy, name)
	}
	return healthy
}

// settleDatabases hands the per-database account to the caller, and degrades
// the run when its failures left nothing with anything to search read cleanly.
func (r *whiffRun) settleDatabases() {
	if len(r.dbs.failures) > 0 {
		r.observation.DatabaseFailures = make(map[string]string, len(r.dbs.failures))
		for name, cause := range r.dbs.failures {
			r.observation.DatabaseFailures[name] = cause
		}
	}
	for name := range r.dbs.read {
		if _, failed := r.dbs.failures[name]; !failed {
			r.observation.DatabasesRead = append(r.observation.DatabasesRead, name)
		}
	}
	sort.Strings(r.observation.DatabasesRead)
	if len(r.dbs.order) > 0 && !r.dbs.searched {
		r.markWhiffDegraded(r.dbs.failures[r.dbs.order[0]])
	}
}

// acquireEachView is the ViewSet fallback when the set as a whole failed: one
// View per database, so one unreadable database is the only one missing. The
// members were current at their own instants rather than one; every database
// still reads one Generation for the whole run. known is the member the set
// already named as the one that failed it; it is not read a second time.
func acquireEachView(ctx context.Context, source ProjectionSource, names []string, known string) (ViewSet, map[string]string) {
	set := &whiffViewSets{}
	failed := map[string]string{}
	for _, name := range names {
		if name == known {
			failed[name] = "view_unavailable"
			continue
		}
		one, err := source.AcquireViews(ctx, []string{name})
		if err != nil || one == nil {
			if one != nil {
				one.Release()
			}
			failed[name] = "view_unavailable"
			continue
		}
		set.names, set.sets = append(set.names, name), append(set.sets, one)
	}
	if len(set.sets) == 0 {
		return nil, failed
	}
	return set, failed
}

// whiffViewSets is several one-database ViewSets read as one.
type whiffViewSets struct {
	names []string
	sets  []ViewSet
}

var _ ViewSet = (*whiffViewSets)(nil)

func (s *whiffViewSets) Databases() []string { return slices.Clone(s.names) }

func (s *whiffViewSets) View(database string) (View, bool) {
	for _, set := range s.sets {
		if view, ok := set.View(database); ok {
			return view, true
		}
	}
	return nil, false
}

func (s *whiffViewSets) Generations() []Generation {
	var out []Generation
	for _, set := range s.sets {
		out = append(out, set.Generations()...)
	}
	return out
}

func (s *whiffViewSets) Release() {
	for _, set := range s.sets {
		set.Release()
	}
}

// WhiffDatabaseFailureText renders DatabaseFailures as "db:cause,..." sorted.
func WhiffDatabaseFailureText(failures map[string]string) string {
	parts := make([]string, 0, len(failures))
	for name, cause := range failures {
		parts = append(parts, name+":"+cause)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}
