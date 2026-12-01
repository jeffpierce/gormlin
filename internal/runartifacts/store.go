package runartifacts

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type EditorConfig struct {
	Executable string
	Arguments  []string
	Revision   uint64
}

type EditorReader func() EditorConfig

// Store persists explicit run publications and stable catalog snapshots.
// Source adapters remain typed to their owning domains; this package does not
// discover repository state by enumerating a working tree.
type Store struct {
	transcriptCapture  sync.Mutex
	transcriptStatusMu sync.Mutex
	transcriptStatus   map[seam.OpaqueID][]seam.RunArtifactIssue
	mem                *memory
	records            evidenceRecords // evidence_record.go: finished runs' exports, on disk
	sources            RunSources
	objects            objects.Store
	artifactManifests  string
	callers            seam.RunArtifactCallerQualifier
	callerWriter       RunArtifactCallerRequalifier
	review             ReviewDiffReader
	transcripts        TranscriptReader
	transcriptTargets  TranscriptTargetResolver
	worktreeAttempts   AttemptWorktreeReader
	agentNames         AgentNameReader
	editor             EditorReader
	jobs               CommandJobs
	log                *slog.Logger
	noted              diag.Transition // repeat_log.go: one episode per degraded-evidence key
	genMu              sync.Mutex      // evidence_generation.go
	gens               map[seam.OpaqueID]uint64
	sinkMu             sync.Mutex
	sink               seam.StateChangeSink
	pushPending        bool         // a coalesced evidence push is scheduled
	stamps             jobStamps    // catalog_parts.go: the jobs home's in-process change stamps
	cache              catalogCache // catalog_cache.go
	stats              catalogStats // catalog_trace.go
}

// SetArtifactManifestRoot protects objects retained by immutable document artifacts from transcript pruning.
func (s *Store) SetArtifactManifestRoot(root string) {
	if s != nil && s.artifactManifests == "" {
		s.artifactManifests = root
	}
}

// CommandJobs reads the command jobs of a run: their job files and the output
// kept in jobs/<job_id>.log.
type CommandJobs interface {
	Get(context.Context, seam.JobTarget) (seam.JobRecord, error)
	JobsForRun(context.Context, seam.OpaqueID) ([]seam.JobRecord, error)
	Read(context.Context, seam.JobOutputQuery) (seam.JobOutputPage, error)
}

// SetCommandJobs connects the run's command jobs and their output.
func (s *Store) SetCommandJobs(jobs CommandJobs) {
	if s != nil && s.jobs == nil {
		s.jobs = jobs
	}
}

type ReviewDiffReader interface {
	Query(context.Context, seam.SurfaceEndpoint, seam.ReviewQuery) (seam.ReviewReply, error)
}

type TranscriptReader interface {
	ArtifactTranscript(context.Context, seam.ConversationCoordinate) (seam.ConversationCoordinate, int64, error)
	ReadArtifactTranscript(context.Context, seam.OpaqueID, int64) ([]byte, bool, error)
}

type RunArtifactCallerRequalifier interface {
	ValidateRunArtifactCaller(context.Context, seam.RunArtifactCaller) error
}

type TranscriptTargetResolver interface {
	ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error)
	ValidateRunTranscriptTarget(context.Context, seam.RunTranscriptTarget) error
}

type AttemptWorktreeReader interface {
	WorktreeOfAttempt(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (*seam.WorktreeOrigin, error)
}

func (s *Store) SetAttemptWorktreeReader(reader AttemptWorktreeReader) {
	if s != nil {
		s.worktreeAttempts = reader
	}
}

type AgentNameReader interface {
	ReadDAGAgents(context.Context, []seam.OpaqueID) (uint64, []seam.DAGAgentSummary, error)
}

func (s *Store) SetAgentNameReader(reader AgentNameReader) {
	if s != nil {
		s.agentNames = reader
	}
}

func (s *Store) SetTranscriptReader(reader TranscriptReader) {
	if s != nil && s.transcripts == nil {
		s.transcripts = reader
	}
}

func (s *Store) SetTranscriptTargetResolver(reader TranscriptTargetResolver) {
	if s != nil && s.transcriptTargets == nil {
		s.transcriptTargets = reader
	}
}

func (s *Store) SetCallerWriter(reader RunArtifactCallerRequalifier) {
	if s != nil && s.callerWriter == nil {
		s.callerWriter = reader
	}
}

// SetReviewDiffReader connects exact diff actions to the existing review authority.
func (s *Store) SetReviewDiffReader(review ReviewDiffReader) {
	if s != nil && s.review == nil {
		s.review = review
	}
}

// NewStore reads a run's command jobs through jobStore, the process's one command-job store (the job authority's).
// It must be that one: a jobs.Store keeps its own copy of the archived command jobs, so a second store over the
// same homes reads all of the archive again at boot, beside the first, and holds a second copy. nil (tests, a
// caller with no job authority) gives the run artifacts a store of their own over db.
func NewStore(db *homes.Homes, objectStore objects.Store, jobStore *jobs.Store,
	callers seam.RunArtifactCallerQualifier, editor EditorReader, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	// Command jobs are read from the job files of its homes.
	s := &Store{mem: newMemory(), sources: unavailableSources{}, objects: objectStore, callers: callers, editor: editor, log: log.With("module", "jobs", "component", "run_artifacts")}
	if db != nil {
		if jobStore == nil {
			jobStore = jobs.NewStore(db, log)
		}
		s.jobs = commandJobs{Store: jobStore, out: joboutput.NewStore(db, objectStore, jobStore, log)}
		if db.Jobs != nil {
			s.stamps = db.Jobs
		}
	}
	return s
}

var _ seam.RunArtifactsControl = (*Store)(nil)
var _ seam.RunArtifactPublisher = (*Store)(nil)
var _ seam.RunArtifactEvidenceExporter = (*Store)(nil)

func artifactError(code, message string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/runartifacts", Type: code}}
}
