package palace

import (
	"context"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A page borrows the authority's immutable views, but does not build or retain
// a scope-wide projection. The lease owns only the matcher, working data for a
// source (or a drift batch), and the bounded page. All counts still describe
// the complete requested scope.
type citationPageRead struct {
	ctx     context.Context
	views   ViewSet
	scope   []string
	matcher *citationMatcher
	lease   *citationLease
	page    citationPage
}

func (r *citationPageRead) exists(ref MemoryRef) bool {
	view, ok := r.views.View(ref.Database)
	if !ok {
		return false
	}
	_, ok = view.Memory(ref.ID)
	return ok
}

func (r *citationPageRead) resolve(db string, memory Memory, fn func(MemoryRef, ResolvedRefs, []MemoryRef) error) error {
	scratch := r.lease.p.newCitationLease()
	defer scratch.release()
	src := MemoryRef{Database: db, ID: memory.ID}
	refs, ordered, err := resolveCitationWithMatcher(r.ctx, r.matcher, src, memory.Subject, memory.Content, r.exists, scratch)
	if err != nil {
		return err
	}
	return fn(src, refs, ordered)
}

func (s *citationServiceImpl) scopePage(ctx context.Context, q seam.PalaceCitationsQuery, scope []string, limit int) (seam.PalaceCitationsReply, error) {
	if q.Action == "forward" && (q.Database == "" || !inScope(scope, q.Database) || q.MemoryID < 1) {
		return seam.PalaceCitationsReply{}, projectionRefused("The Palace citation forward query is invalid.", "citation_query_invalid")
	}
	if q.Action == "backlinks" && (q.Database == "" || !validName(q.Database) || q.MemoryID < 1) {
		return seam.PalaceCitationsReply{}, projectionRefused("The Palace citation backlinks query is invalid.", "citation_query_invalid")
	}
	cursor, err := parseCitationCursor(q.Cursor)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	started := time.Now()
	for attempt := 1; attempt <= citationProjectionReadAttempts; attempt++ {
		out, err := s.readScopePage(ctx, q, scope, limit, cursor)
		if err != citationRebuildRetry {
			return out, err
		}
		if cursor.Version != 0 {
			return seam.PalaceCitationsReply{}, citationCursorStale()
		}
		s.readRetryDiagnostic(q.Action, scope, started, attempt)
	}
	return seam.PalaceCitationsReply{}, citationInputsChangedError()
}

func (s *citationServiceImpl) readScopePage(ctx context.Context, q seam.PalaceCitationsQuery, scope []string, limit int, cursor citationCursor) (seam.PalaceCitationsReply, error) {
	p := s.projection
	_, release, err := p.enterCitationRebuild(ctx, scope)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer release()
	vocabulary, vocabLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer vocabLease.release()
	queryStamp := citationPageQueryStamp(q, scope)
	if cursor.Version != 0 && cursor.QueryStamp != queryStamp {
		return seam.PalaceCitationsReply{}, citationCursorInvalid()
	}
	if cursor.Version != 0 {
		// A removed database no longer has an authority view to stamp. An
		// otherwise matching cursor is stale, not a new unavailable query.
		for _, database := range scope {
			if !slices.Contains(vocabulary, database) {
				return seam.PalaceCitationsReply{}, citationCursorStale()
			}
		}
	}
	var views ViewSet
	if wide, ok := p.source.(interface {
		AcquireViewsUpTo(context.Context, []string, int) (ViewSet, error)
	}); ok {
		views, err = wide.AcquireViewsUpTo(ctx, scope, CitationMaxScopeDatabases)
	} else {
		views, err = p.source.AcquireViews(ctx, scope)
	}
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer views.Release()
	for _, database := range scope {
		if _, present := views.View(database); !present {
			return seam.PalaceCitationsReply{}, projectionUnavailable("A named Palace database in the citation scope is unavailable.", CauseProjectionUnavailable)
		}
	}
	generations := views.Generations()
	var cross citationCrossRead
	if q.Action == "drift" {
		cross, err = p.citationCrossSnapshot(ctx)
		if err != nil {
			return seam.PalaceCitationsReply{}, err
		}
	}
	dataStamp := citationPageDataStamp(vocabulary, generations, cross.revision)
	if cursor.Version != 0 && cursor.DataStamp != dataStamp {
		return seam.PalaceCitationsReply{}, citationCursorStale()
	}
	lease := p.newCitationLease()
	defer lease.release()
	if err := lease.reserve(ctx, len(scope)+limit+1, 4096+1024*(len(scope)+limit+1)); err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	matcher, err := newCitationMatcher(ctx, vocabulary, func(entries, bytes int) error { return lease.reserve(ctx, entries, bytes) })
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	read := citationPageRead{ctx: ctx, views: views, scope: scope, matcher: matcher, lease: lease,
		page: citationPage{cursor: cursor, queryStamp: queryStamp, dataStamp: dataStamp, limit: limit, keys: make([]citationPageKey, 0, limit+1)}}
	reply := s.reply(q.Action, scope, generations, func(*seam.PalaceCitationsReply) {})
	if q.Action == "drift" {
		err = read.drift(cross, &reply)
	} else {
		err = read.postings(q, &reply)
	}
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	vocabNow, nextLease, err := p.citationVisibleVocabulary(ctx)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	defer nextLease.release()
	fresh, err := p.freshView(ctx, scope, generations)
	if err != nil {
		return seam.PalaceCitationsReply{}, err
	}
	if !fresh || !sameScope(vocabulary, vocabNow) {
		return seam.PalaceCitationsReply{}, citationRebuildRetry
	}
	if cross.revision != nil {
		current, err := p.source.(CrosslinkRowSource).CrosslinkRevision(ctx)
		if err != nil {
			return seam.PalaceCitationsReply{}, err
		}
		if current != *cross.revision {
			return seam.PalaceCitationsReply{}, citationRebuildRetry
		}
	}
	if len(reply.NextCursor) > citationCursorMaxBytes {
		return seam.PalaceCitationsReply{}, citationBoundExceeded()
	}
	return reply, nil
}

func (r *citationPageRead) postings(q seam.PalaceCitationsQuery, reply *seam.PalaceCitationsReply) error {
	target := MemoryRef{Database: q.Database, ID: q.MemoryID}
	total, outOfScope := 0, 0
	add := func(src, dst MemoryRef, ordinal int) {
		total++
		r.page.add(citationPageKey{Source: src, Target: dst, Ordinal: ordinal})
	}
	if q.Action == "forward" {
		view, _ := r.views.View(q.Database)
		if memory, ok := view.Memory(q.MemoryID); ok {
			if err := r.resolve(q.Database, memory, func(src MemoryRef, _ ResolvedRefs, ordered []MemoryRef) error {
				for i, ref := range ordered {
					add(src, ref, i)
				}
				return nil
			}); err != nil {
				return err
			}
		}
	} else {
		for _, db := range r.scope {
			view, _ := r.views.View(db)
			var parseErr error
			err := view.EachMemory(r.ctx, func(memory Memory) bool {
				if q.Action == "backlinks" && memory.IsArchived && !q.IncludeArchived {
					return true
				}
				parseErr = r.resolve(db, memory, func(src MemoryRef, refs ResolvedRefs, ordered []MemoryRef) error {
					if q.Action == "backlinks" {
						for _, ref := range ordered {
							if ref == target {
								add(src, ref, 0)
								break
							}
						}
					} else {
						for _, ref := range refs.Dangling {
							if inScope(r.scope, ref.Database) {
								add(src, ref, 0)
							} else {
								outOfScope++
							}
						}
					}
					return nil
				})
				return parseErr == nil
			})
			if parseErr != nil {
				return parseErr
			}
			if err != nil {
				return err
			}
		}
	}
	keys, next := r.page.finish()
	postings := make([]seam.PalaceCitationsPosting, 0, len(keys))
	for _, key := range keys {
		postings = append(postings, wirePosting(key.Source, key.Target, r.exists(key.Target), inScope(r.scope, key.Target.Database)))
	}
	switch q.Action {
	case "forward":
		reply.Forward = postings
	case "backlinks":
		reply.Backlinks = postings
	case "dangling":
		reply.Dangling = postings
		reply.OutOfScope = &outOfScope
	}
	reply.VisibleTotal, reply.NextCursor = total, next
	return nil
}
