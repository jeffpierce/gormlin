package runartifacts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// currentWork returns the run's work part: the cached one when nothing it was
// built from has changed (catalog_parts.go says what does), else a new one.
func (s *Store) currentWork(ctx context.Context, run seam.OpaqueID, principal string, prior *workPart, refresh bool, trace *catalogTrace) *workPart {
	started := time.Now()
	raws, publishedErr := s.sources.Publications(ctx, run)
	publications := publicationsPrint(raws, publishedErr)
	trace.stage("publications", started)
	reader, counted := s.sources.(runReviewReader)
	var changes uint64
	if counted {
		changes = reader.ReviewChanges()
	}
	archive := s.archiveStamp()
	// The review is read again only when the book's change count or the
	// archive stamp moved since the part was built (or nothing counts changes).
	review, reviewPrint := (*runReview)(nil), ""
	if prior != nil && prior.counted && counted && changes == prior.reviewChanges && archive == prior.archive {
		review, reviewPrint = prior.review, prior.reviewPrint
	} else {
		review = s.readReviewTraced(ctx, principal, run, trace)
		reviewPrint = review.fingerprint()
		if counted {
			changes = review.changes // the count these rows were read at
		}
	}
	reason := ""
	switch {
	case prior == nil:
		reason = "first_read"
	case refresh:
		reason = "refresh"
	case !prior.counted || !counted:
		reason = "review_uncounted"
	case publications != prior.publications:
		reason = "publications"
	case reviewPrint != prior.reviewPrint:
		reason = "review"
	}
	if reason == "" {
		started = time.Now()
		names := s.readRunAgentNames(ctx, run, review)
		trace.stage("agent_names", started)
		if !sameNames(names, prior.names) {
			reason = "agent_names"
		}
	}
	if reason == "" {
		kept := *prior
		kept.reviewChanges, kept.archive = changes, archive
		if trace.reviewReads > 0 {
			trace.work = "cached_review_unchanged"
		}
		return &kept
	}
	trace.work = "rebuilt:" + reason
	return s.buildWork(ctx, run, raws, publishedErr, publications, review, reviewPrint, changes, archive, counted, trace)
}

func (s *Store) readReviewTraced(ctx context.Context, principal string, run seam.OpaqueID, trace *catalogTrace) *runReview {
	started := time.Now()
	review := s.readRunReview(ctx, principal, run)
	elapsed := time.Since(started)
	depwait.Record(ctx, "run artifacts: review read", elapsed)
	trace.stage("review_read", started)
	trace.reviewReads++
	s.stats.reviewReads.Add(1)
	return review
}

func (s *Store) buildWork(ctx context.Context, run seam.OpaqueID, raws []json.RawMessage, publishedErr error, publications string, review *runReview, reviewPrint string, changes uint64, archive string, counted bool, trace *catalogTrace) *workPart {
	s.stats.workBuilds.Add(1)
	out := catalogSnapshot{Files: []seam.RunArtifactFile{}, Issues: []seam.RunArtifactIssue{}}
	var published []publishedVersion
	if publishedErr == nil {
		pubs, err := decodePublications(run, raws)
		publishedErr = err
		published = versionsOf(pubs)
	}
	started := time.Now()
	names := s.readRunAgentNames(ctx, run, review)
	trace.stage("agent_names", started)
	observations := s.observeRunPaths(ctx, run, published, publishedErr, review, &out, trace)
	started = time.Now()
	s.readSource(run, "publications", &out, func() error { return s.readPublishedFiles(published, publishedErr, observations, &out) })
	s.readSource(run, "review", &out, func() error { return s.readReviewProposals(ctx, run, review, observations, names, &out) })
	trace.stage("work_files", started)
	return &workPart{version: s.cache.nextVersion(), files: out.Files, issues: out.Issues, review: review, reviewPrint: reviewPrint,
		reviewChanges: changes, archive: archive, publications: publications, names: names, counted: counted}
}
