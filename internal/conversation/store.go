package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"

	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Store adapts this package's concrete conversation authority to
// seam.MessageStore (internal/seam/ports.go), so internal/message can be
// constructed against the seam port.
// The concrete functions in commit.go, standing.go, and transcript.go remain
// the implementation; Store only converts identities, shapes, and errors.
type Store struct {
	homes                           *homes.Homes
	log                             *slog.Logger
	standingAuthority               *config.Authority
	configRevisionCheck             func(context.Context, uint64) error
	workBindingValidator            func(context.Context, uint64, seam.WorkBindingIntent) error
	workDispatchValidator           func(context.Context, uint64, seam.WorkBindingIntent, seam.Accepted) error
	workRouteModelValidator         func(context.Context, uint64, seam.RouteModelCoordinate) error
	workRouteModelDispatchValidator func(context.Context, uint64, seam.RouteModelCoordinate, seam.Accepted) error
	qualifyWorkerTarget             func(context.Context, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)
	liveParentRuns                  func(context.Context, seam.OpaqueID) ([]LiveParentRun, error)
	pendingJobResults               func(context.Context, seam.OpaqueID) ([]string, error)
	// dagRunCaller names the operation that submitted a Jobs run; set by composition.
	dagRunCaller               func(context.Context, seam.OpaqueID) (seam.OpaqueID, error)
	hostProcessObserver        seam.HostProcessObserver
	dispatchActivityReader     seam.DispatchActivityReader
	modelAgentPreferenceReader seam.ConversationAgentPreferenceReader
	activityReader             seam.AgentActivityReader
	commandJobActivity         seam.CommandJobActivityReader
	inboxSourcePolicy          InboxSourcePolicy
	currentEndpoint            *seam.SurfaceEndpoint
	globalWorkMu               sync.Mutex
	globalWorkJobReasons       string
	globalWorkDiagnostic       string
	transcriptFiles            *TranscriptFiles
	browserLibrary             *browserlibrary.Store
	admissionSweepDone         atomic.Bool
}

// SetStandingAgentAuthority is installed before the production store is
// shared. It lets admission resolve Palace snapshots before acquiring writers.
func (s *Store) SetStandingAgentAuthority(authority *config.Authority) {
	s.standingAuthority = authority
	hub.setAuthority(authority)
}

// SetConfigRevisionCheck is configured once before the production store is
// shared. The config owner fences acceptance in the journal.
func (s *Store) SetConfigRevisionCheck(check func(context.Context, uint64) error) {
	s.configRevisionCheck = check
}

// SetDAGWorkerTargetQualifier installs the DAG-owned exact target reader once
// at startup. Conversation persists the resulting coordinate but never reads
// DAG state or reconstructs their qualification query.
func (s *Store) SetDAGWorkerTargetQualifier(check func(context.Context, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)) {
	s.qualifyWorkerTarget = check
}

// LiveParentRun names a Jobs run that is not finished and whose parent is a conversation.
type LiveParentRun struct{ Title, State string }

// SetLiveParentRunReader installs the DAG-owned read of unfinished runs a conversation started. Archive and
// delete refuse such a conversation; conversation never reads DAG state itself.
func (s *Store) SetLiveParentRunReader(read func(context.Context, seam.OpaqueID) ([]LiveParentRun, error)) {
	s.liveParentRuns = read
}

// SetPendingJobResultReader installs the Jobs-owned read of finished jobs whose result has not been
// delivered into a conversation yet (returns their job ids). Archive and delete refuse such a conversation.
func (s *Store) SetPendingJobResultReader(read func(context.Context, seam.OpaqueID) ([]string, error)) {
	s.pendingJobResults = read
}

// SetInboxSourcePolicy installs the startup-owned lifecycle projection before
// inbox delivery becomes concurrent with the UI or work pump.
func (s *Store) SetInboxSourcePolicy(policy InboxSourcePolicy) {
	s.inboxSourcePolicy = policy
}

// NewStore builds the seam-facing adapter over the data root homes.
func NewStore(l *homes.Homes, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	hub.bind(l, log)
	return &Store{homes: l, log: log}
}

// EnableTranscriptFiles opens the append-only JSONL transcripts in absRoot
// (<data root>/transcripts) as this Store's message bodies.
func (s *Store) EnableTranscriptFiles(absRoot string) error {
	if s == nil || s.homes == nil {
		return errors.New("conversation transcript files require open homes")
	}
	if s.transcriptFiles != nil {
		return errors.New("conversation transcript files are already enabled")
	}
	files, err := NewTranscriptFiles(absRoot)
	if err != nil {
		return err
	}
	if err := registerTranscriptFiles(s.homes, files); err != nil {
		return err
	}
	s.transcriptFiles = files
	return s.rebuildCommittedRollovers(context.Background(), files)
}

// Compile-time proof that the adapter satisfies the seam port.
var _ seam.MessageStore = (*Store)(nil)

// LoadTranscript maps the transcript messages onto
// seam.TranscriptEntry pairs: the user message of a generation is the entry's
// Input and the assistant message of the same generation is its Response.
//
// SEAM GAP, mirrored from internal/message.s own notes: messages carry no
// per-message retry generation, terminal outcome, or receipt reference. MessageGeneration is therefore reported
// as seam.FirstMessageGeneration, Outcome as OutcomeCompleted (only completed
// commits write messages), and ReceiptID stays empty.
func (s *Store) LoadTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	var t Transcript
	var err error
	if s.transcriptFiles != nil {
		t, err = loadTranscriptWithFiles(ctx, string(conversationID), s.transcriptFiles)
	} else {
		t, err = LoadTranscript(ctx, s.homes, string(conversationID))
	}
	if err != nil {
		return seam.Transcript{}, err
	}
	return transcriptToSeam(t)
}

// LoadHistoricalTranscript is LoadTranscript that also reads an archived conversation, for retained exports
// (a Jobs run's transcript evidence) that must keep working after the operator archives the conversation.
func (s *Store) LoadHistoricalTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	out, err := s.LoadTranscript(ctx, conversationID)
	var missing *NotFoundError
	var typed seam.TypedError
	if err == nil || !(errors.As(err, &missing) || (errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing)) {
		return out, err
	}
	files, ferr := settledFiles(s.transcriptFiles)
	if ferr != nil {
		return out, err
	}
	view, verr := files.archiveView()
	if verr != nil {
		return out, err
	}
	t, lerr := loadTranscriptWithFiles(ctx, string(conversationID), view)
	if lerr != nil {
		var stillMissing *NotFoundError
		if errors.As(lerr, &stillMissing) {
			return out, err
		}
		return out, lerr
	}
	return transcriptToSeam(t)
}

// EnsureStandingMain forwards to the concrete standing authority.
func (s *Store) EnsureStandingMain(ctx context.Context) (seam.Conversation, error) {
	st, err := EnsureStandingMain(ctx, s.homes, s.log)
	if err != nil {
		return seam.Conversation{}, err
	}
	return seam.Conversation{
		ConversationID:  seam.OpaqueID(st.ConversationID),
		HeadID:          seam.OpaqueID(st.HeadID),
		Generation:      int(st.Generation),
		StandingAgentID: seam.OpaqueID(st.StandingAgentID),
	}, nil
}

// CommitCompleted converts the wire result/receipt pair into this package's
// CommitRequest and performs the one atomic head-advancing commit.
//
// input is the original accepted user content. History and tool continuation
// content never replace it. Older rows with missing user content remain as
// stored; there is no trustworthy source from which to reconstruct them.
// The assistant message identity is minted here because the result carries
// no separate assistant message id.
func (s *Store) CommitCompleted(ctx context.Context, res seam.Result, rec seam.Receipt, input seam.Content) (seam.Commit, error) {
	res.Delivery = nil
	resultJSON, err := json.Marshal(res)
	if err != nil {
		return seam.Commit{}, err
	}
	receiptJSON, err := json.Marshal(rec)
	if err != nil {
		return seam.Commit{}, fmt.Errorf("conversation: marshal receipt %q: %w", rec.ReceiptID, err)
	}
	userContent, err := encodeContent(&input)
	if err != nil {
		return seam.Commit{}, err
	}
	assistantContent, err := encodeContent(res.Response)
	if err != nil {
		return seam.Commit{}, err
	}
	inboxItems, err := acceptedInboxItems(res.OperationID)
	if err != nil {
		return seam.Commit{}, err
	}

	result, err := CommitCompleted(ctx, s.homes, s.log, CommitRequest{
		ConversationID:     string(res.ConversationID),
		OperationID:        string(res.OperationID),
		CommandID:          string(rec.CommandID),
		ExpectedGeneration: int64(res.ConversationGeneration),
		UserMessage:        Message{MessageID: string(res.MessageID), Content: userContent, InboxItems: inboxItems, WorkingTurns: res.WorkingTurns},
		AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: assistantContent,
			Outcome: res.Outcome, WorkingTurns: res.WorkingTurns, FinalAssistantReport: res.FinalAssistantReport,
			SentKeyframe: res.SentKeyframe, HostPromptAppends: res.HostPromptAppends},
		Receipt:           receiptJSON,
		Result:            resultJSON,
		SentKeyframe:      res.SentKeyframe,
		HostPromptAppends: res.HostPromptAppends,
		ReceiptID:         string(rec.ReceiptID),
		ConfigRevision:    revisionValue(res.ConfigRevision),
		TranscriptFiles:   s.transcriptFiles,
	})
	if err != nil {
		return seam.Commit{}, commitError(err)
	}
	return seam.Commit{
		HeadID:     seam.OpaqueID(result.NewHead.HeadID),
		Generation: int(result.NewHead.Generation),
	}, nil
}

// RecordReceipt ends an operation with a non-advancing terminal outcome. The
// outcome words are the operation state words, so the outcome is also the
// terminal state.
func (s *Store) RecordReceipt(ctx context.Context, rec seam.Receipt) error {
	return recordNonCompleted(ctx, s.homes, s.log,
		string(rec.OperationID), string(rec.ReceiptID), string(rec.Outcome),
		RecordReceiptCoordinates{
			ConversationID: string(rec.Causal.ConversationID),
			CommandID:      string(rec.CommandID),
			MessageID:      string(rec.Causal.MessageID),
		}, nil)
}

// commitError converts this package's typed refusals into the seam's typed
// error contract: a stale generation is the CAS conflict ports.go documents
// (TypedError with CodeCommitConflict).
// Every other error passes through unchanged, typed by its producer.
func commitError(err error) error {
	var stale *StaleGenerationError
	if errors.As(err, &stale) {
		return seam.TypedError{
			Code: seam.CodeCommitConflict, Phase: seam.PhaseCommit,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNotApplicable,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationTransient,
			Message: "conversation head commit lost a generation race",
			UnderlyingCause: seam.UnderlyingCause{
				Source: "internal/conversation", Type: "stale_generation", Message: err.Error(),
			},
		}
	}
	return err
}

// decodeContent parses one stored content value. A JSON "null"
// (what encodeContent writes for absent content) decodes to the empty value.
func decodeContent(m Message) (seam.Content, error) {
	var content seam.Content
	if len(m.Content) == 0 {
		return content, nil
	}
	if err := json.Unmarshal(m.Content, &content); err != nil {
		return content, fmt.Errorf("conversation: decode content of message %q: %w", m.MessageID, err)
	}
	return content, nil
}

// encodeContent renders canonical content for the transcript; nil stores JSON null
// so absence stays distinguishable from an empty block list.
func encodeContent(content *seam.Content) (json.RawMessage, error) {
	if content == nil {
		return json.RawMessage("null"), nil
	}
	encoded, err := json.Marshal(content)
	if err != nil {
		return nil, fmt.Errorf("conversation: encode content: %w", err)
	}
	return encoded, nil
}

// revisionValue narrows the envelope's opaque config_revision to the uint64
// the commit results carry. The configuration authority mints
// integer revisions (internal/config/revision.go); a non-integer or absent
// revision is recorded as 0 rather than failing a commit over a
// diagnostic field.
func revisionValue(revision seam.ConfigRevision) uint64 {
	raw := revision.String()
	if raw == "" {
		return 0
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return value
}
