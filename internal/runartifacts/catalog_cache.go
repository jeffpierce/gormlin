package runartifacts

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxCachedRuns bounds the runs whose catalog parts are kept; the least
// recently read run's parts are dropped first.
const maxCachedRuns = 16

type cacheEntry struct {
	work                         *workPart
	evidence                     *evidencePart
	snapshotID                   seam.OpaqueID
	workVersion, evidenceVersion uint64
}

// catalogCache keeps each recently read run's catalog parts and the snapshot
// assembled from them.
type catalogCache struct {
	mu      sync.Mutex
	runs    map[seam.OpaqueID]cacheEntry
	order   []seam.OpaqueID
	version uint64
}

func (c *catalogCache) nextVersion() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version++
	return c.version
}

func (c *catalogCache) get(run seam.OpaqueID) cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runs[run]
}

func (c *catalogCache) put(run seam.OpaqueID, entry cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs == nil {
		c.runs = make(map[seam.OpaqueID]cacheEntry)
	}
	c.runs[run] = entry
	for i, id := range c.order {
		if id == run {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	c.order = append(c.order, run)
	for len(c.order) > maxCachedRuns {
		delete(c.runs, c.order[0])
		c.order = c.order[1:]
	}
}

// currentSnapshot answers a query for the run's current catalog. When neither
// part was built again and the snapshot assembled from them is still held, it
// is the answer; otherwise a new snapshot is assembled from the parts.
func (s *Store) currentSnapshot(ctx context.Context, runID seam.OpaqueID, refresh bool) (catalogSnapshot, error) {
	trace := newCatalogTrace(runID, refresh)
	started := time.Now()
	run, err := s.sources.ReadRun(ctx, runID)
	trace.stage("run", started)
	if err != nil {
		s.logCatalogRead(ctx, trace, catalogSnapshot{RunID: runID}, false, err)
		return catalogSnapshot{}, err
	}
	prior := s.cache.get(runID)
	work := s.currentWork(ctx, runID, run.Principal, prior.work, refresh, trace)
	evidence := s.currentEvidence(ctx, runID, run.Principal, prior.evidence, refresh, trace)
	if prior.snapshotID != "" && prior.workVersion == work.version && prior.evidenceVersion == evidence.version {
		if rec, ok := s.mem.snapshot(prior.snapshotID, runID); ok {
			s.cache.put(runID, cacheEntry{work: work, evidence: evidence, snapshotID: prior.snapshotID, workVersion: work.version, evidenceVersion: evidence.version})
			s.logCatalogRead(ctx, trace, rec.Snapshot, true, nil)
			return rec.Snapshot, nil
		}
	}
	started = time.Now()
	snapshot := s.assembleSnapshot(runID, run, work, evidence)
	trace.stage("assemble", started)
	s.cache.put(runID, cacheEntry{work: work, evidence: evidence, snapshotID: snapshot.SnapshotID, workVersion: work.version, evidenceVersion: evidence.version})
	s.logCatalogRead(ctx, trace, snapshot, false, nil)
	return snapshot, nil
}

// assembleSnapshot joins the parts into one immutable snapshot and keeps it
// for paging and exact actions. The parts are copied, never changed.
func (s *Store) assembleSnapshot(runID seam.OpaqueID, run RunInfo, work *workPart, evidence *evidencePart) catalogSnapshot {
	out := catalogSnapshot{RunID: runID, SnapshotID: seam.NewOpaqueID(), Revision: run.Revision, ObservedAt: time.Now().UTC(),
		Files: cloneArtifactFiles(work.files), Resources: cloneResources(evidence.resources),
		OpenReceipts: append([]seam.RunArtifactsOpenReceipt{}, evidence.receipts...),
		Issues:       append(append([]seam.RunArtifactIssue{}, work.issues...), evidence.issues...)}
	for _, file := range cloneArtifactFiles(evidence.files) {
		out.Files = mergeFile(out.Files, file)
	}
	sort.Slice(out.Files, func(i, j int) bool {
		if out.Files[i].Group != out.Files[j].Group {
			return out.Files[i].Group < out.Files[j].Group
		}
		if out.Files[i].LocationID != out.Files[j].LocationID {
			return out.Files[i].LocationID < out.Files[j].LocationID
		}
		return out.Files[i].Path < out.Files[j].Path
	})
	out.FileCount = intPtr(len(out.Files))
	out.UncommittedCount = intPtr(countGroup(out.Files, seam.RunArtifactUncommitted))
	out.ResourceCount = intPtr(len(out.Resources))
	if fileMembershipIncomplete(out.Issues, "publications", "review", "dag_logs", "job_output", "transcripts") {
		out.FileCount = nil
	}
	if uncommittedMembershipIncomplete(out.Issues) {
		out.UncommittedCount = nil
	}
	if resourceReadIncomplete(out.Issues, "job_output", "transcripts") {
		out.ResourceCount = nil
	}
	if out.UncommittedCount != nil && *out.UncommittedCount > 0 {
		out.SourceSetID = seam.NewOpaqueID()
		out.SourceSetDigest = sourceSetDigest(out.Files)
	}
	s.mem.putSnapshot(seam.OpaqueID(run.Principal), out)
	return out
}

func cloneResources(resources []seam.RunArtifactResource) []seam.RunArtifactResource {
	out := make([]seam.RunArtifactResource, len(resources))
	for i, resource := range resources {
		out[i] = resource
		out[i].Sources = append([]seam.RunArtifactSourceRef{}, resource.Sources...)
	}
	return out
}
