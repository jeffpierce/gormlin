package runartifacts

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Catalog snapshots, action receipts and evidence exports are in-process
// state: they end when Gormlin exits. What they point at (object-store bytes,
// job logs, transcripts, review proposals) lives in its own home; the catalog
// is rebuilt from those on the next query. Run publications are not here: the
// run's job body keeps them (publications.go).
const maxSnapshots = 64

type versionRecord struct {
	ID                 seam.OpaqueID
	LocationID         string
	Intent, Repository string
	Path, Commit       string
	CommitScope        string
	Mode               string
	Exists             bool
	Digest, Media      string
	Size               int64
	Created            time.Time
}

type publicationRecord struct {
	ID                            seam.OpaqueID
	Principal, Run, Task, Attempt seam.OpaqueID
	WorkOrigin, Operation         seam.OpaqueID
	ToolCall, Intent              string
	Created                       time.Time
	Versions                      []versionRecord
	Resources                     []seam.RunArtifactResourceInput
}

type snapshotRecord struct {
	Principal seam.OpaqueID
	Snapshot  catalogSnapshot
}

type openRecord struct {
	Principal, Run, Snapshot, Artifact, Source seam.OpaqueID
	CommandID                                  seam.OpaqueID
	ConfigRevision                             uint64
	State                                      string
	Receipt                                    seam.RunArtifactsOpenReceipt
	Created                                    time.Time
}

type exportRecord struct {
	ID, Artifact, Source seam.OpaqueID
	Principal, Run       seam.OpaqueID
	Kind                 string // "job_output" or "transcript"
	Resource, Attempt    seam.OpaqueID
	Path, Digest, Media  string
	Size                 int64
	Coverage             string
	ExitObserved         bool
	ExitCode             *int
	Created              time.Time
	// Referenced marks a transcript export of a run that has not ended: it points at the live
	// conversation (Resource at Head/Generation) and holds no copy, so Digest, Size and Path are
	// empty. transcript_refs.go makes the copy when the run ends or the operator opens it.
	Referenced bool
	Head       string
	Generation int
	Target     seam.RunTranscriptTarget
}

type memory struct {
	mu        sync.Mutex
	snapshots map[seam.OpaqueID]*snapshotRecord
	snapOrder []seam.OpaqueID
	opens     []*openRecord
	exports   []*exportRecord
}

func newMemory() *memory { return &memory{snapshots: map[seam.OpaqueID]*snapshotRecord{}} }

func cloneArtifactFiles(files []seam.RunArtifactFile) []seam.RunArtifactFile {
	out := make([]seam.RunArtifactFile, len(files))
	for i, file := range files {
		out[i] = file
		out[i].Sources = append([]seam.RunArtifactSourceRef{}, file.Sources...)
		out[i].AgentAttributions = make([]seam.RunArtifactAgentAttribution, len(file.AgentAttributions))
		for j, attribution := range file.AgentAttributions {
			out[i].AgentAttributions[j] = attribution
			out[i].AgentAttributions[j].Sources = append([]seam.RunArtifactSourceRef{}, attribution.Sources...)
		}
		if file.Action != nil {
			action := *file.Action
			out[i].Action = &action
		}
		if file.ExitCode != nil {
			exitCode := *file.ExitCode
			out[i].ExitCode = &exitCode
		}
	}
	return out
}

type publishedVersion struct {
	Version       versionRecord
	Publication   seam.OpaqueID
	Task, Attempt seam.OpaqueID
}

func (m *memory) putSnapshot(principal seam.OpaqueID, snapshot catalogSnapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snapshot.Files = cloneArtifactFiles(snapshot.Files)
	m.snapshots[snapshot.SnapshotID] = &snapshotRecord{Principal: principal, Snapshot: snapshot}
	m.snapOrder = append(m.snapOrder, snapshot.SnapshotID)
	for len(m.snapOrder) > maxSnapshots {
		evicted := m.snapOrder[0]
		m.snapOrder = m.snapOrder[1:]
		delete(m.snapshots, evicted)
		slog.Debug("run artifact snapshot evicted", "module", "jobs", "component", "run_artifacts", "snapshot_id", evicted, "decision", "snapshot_bound")
	}
}

func (m *memory) snapshot(snapshot, run seam.OpaqueID) (snapshotRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.snapshots[snapshot]
	if !ok || rec.Snapshot.RunID != run {
		return snapshotRecord{}, false
	}
	copy := *rec
	copy.Snapshot.Files = cloneArtifactFiles(rec.Snapshot.Files)
	return copy, true
}

func (m *memory) addOpen(rec *openRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opens = append(m.opens, rec)
}

func (m *memory) finishOpen(principal, command seam.OpaqueID, receipt seam.RunArtifactsOpenReceipt) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.opens {
		if rec.CommandID == command && rec.State == "launching" {
			rec.State, rec.Receipt = string(receipt.State), receipt
			return
		}
	}
}

func (m *memory) opensFor(principal, run seam.OpaqueID) []seam.RunArtifactsOpenReceipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []seam.RunArtifactsOpenReceipt
	for _, rec := range m.opens {
		if rec.Run == run {
			out = append(out, rec.Receipt)
		}
	}
	return out
}

func (m *memory) addExport(rec *exportRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exports = append(m.exports, rec)
}

func (m *memory) export(principal, run seam.OpaqueID, kind string, resource, attempt seam.OpaqueID) (exportRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.exports {
		if rec.Run == run && rec.Kind == kind && rec.Resource == resource && rec.Attempt == attempt {
			return *rec, true
		}
	}
	return exportRecord{}, false
}

// transcriptExports lists a run's transcript exports, newest first.
func (m *memory) transcriptExports(principal, run seam.OpaqueID) []exportRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []exportRecord
	for i := len(m.exports) - 1; i >= 0; i-- {
		rec := m.exports[i]
		if rec.Run == run && rec.Kind == "transcript" {
			out = append(out, *rec)
		}
	}
	return out
}

func (m *memory) hasTranscriptDigest(principal, run, conversation, attempt seam.OpaqueID, digest string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.exports {
		if rec.Run == run && rec.Kind == "transcript" && rec.Resource == conversation && rec.Attempt == attempt && rec.Digest == digest {
			return true
		}
	}
	return false
}

// exportBySource finds the evidence export (job output or transcript) with
// the exact source version, for a snapshot's run and principal.
func (m *memory) exportBySource(principal, run, source seam.OpaqueID) (exportRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.exports {
		if rec.Run == run && rec.Source == source {
			return *rec, true
		}
	}
	return exportRecord{}, false
}

// hasTranscriptExport reports whether the run has a transcript export for the resource.
func (m *memory) hasTranscriptExport(principal, run, resource, attempt seam.OpaqueID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.exports {
		if rec.Run == run && rec.Kind == "transcript" && rec.Resource == resource && rec.Attempt == attempt {
			return true
		}
	}
	return false
}

func (m *memory) snapshotByID(id seam.OpaqueID) (snapshotRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.snapshots[id]
	if !ok {
		return snapshotRecord{}, false
	}
	copy := *rec
	copy.Snapshot.Files = cloneArtifactFiles(rec.Snapshot.Files)
	return copy, true
}

// errUnretained means the exact source is not held by this process.
var errUnretained = errors.New("run artifacts: source is not retained")
