package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Store adapts this package's concrete conversation authority to
// seam.MessageStore (internal/seam/ports.go), so internal/message can be
// constructed against the seam port when wave 2 wires the message authority.
// The concrete functions in commit.go, standing.go, and transcript.go remain
// the implementation; Store only converts identities, shapes, and errors.
type Store struct {
	ledger                          *ledger.Ledger
	log                             *slog.Logger
	standingAuthority               *config.Authority
	configRevisionCheck             func(context.Context, *ledger.WriteTx, uint64) error
	workBindingValidator            func(context.Context, *ledger.WriteTx, uint64, seam.WorkBindingIntent) error
	workDispatchValidator           func(context.Context, *ledger.WriteTx, uint64, seam.WorkBindingIntent, seam.Accepted) error
	workRouteModelValidator         func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate) error
	workRouteModelDispatchValidator func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate, seam.Accepted) error
	qualifyWorkerTargetTx           func(context.Context, *ledger.WriteTx, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)
	hostProcessObserver             seam.HostProcessObserver
	dispatchActivityReader          seam.DispatchActivityReader
	modelAgentPreferenceReader      seam.ConversationAgentPreferenceReader
	activityReader                  seam.AgentActivityReader
	commandJobActivity              seam.CommandJobActivityReader
	inboxSourcePolicy               InboxSourcePolicy
	currentEndpoint                 *seam.SurfaceEndpoint
	policyParksEnabled              bool
	globalWorkMu                    sync.Mutex
	globalWorkDiagnostic            string
	transcriptFiles                 *TranscriptFiles
}

// SetStandingAgentAuthority is installed before the production store is
// shared. It lets admission resolve Palace snapshots before acquiring writers.
func (s *Store) SetStandingAgentAuthority(authority *config.Authority) {
	s.standingAuthority = authority
	hub.setAuthority(authority)
}

// SetConfigRevisionCheck is configured once before the production store is
// shared. The config owner fences acceptance inside the journal transaction.
func (s *Store) SetConfigRevisionCheck(check func(context.Context, *ledger.WriteTx, uint64) error) {
	s.configRevisionCheck = check
}

// SetDAGWorkerTargetQualifier installs the DAG-owned exact target reader once
// at startup. Conversation persists the resulting coordinate but never reads
// DAG tables or reconstructs their qualification query.
func (s *Store) SetDAGWorkerTargetQualifier(check func(context.Context, *ledger.WriteTx, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)) {
	s.qualifyWorkerTargetTx = check
}

// SetInboxSourcePolicy installs the startup-owned lifecycle projection before
// inbox delivery becomes concurrent with the UI or work pump.
func (s *Store) SetInboxSourcePolicy(policy InboxSourcePolicy) {
	s.inboxSourcePolicy = policy
}

// NewStore builds the seam-facing adapter over an opened, migrated ledger.
func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	hub.bind(l, log)
	return &Store{ledger: l, log: log}
}

// EnableTranscriptFiles opens the append-only JSONL transcripts in absRoot
// (<data root>/transcripts) as this Store's message bodies.
func (s *Store) EnableTranscriptFiles(ctx context.Context, absRoot string) error {
	if s == nil || s.ledger == nil {
		return errors.New("conversation transcript files require an open ledger")
	}
	if s.transcriptFiles != nil {
		return errors.New("conversation transcript files are already enabled")
	}
	files, err := NewTranscriptFiles(absRoot)
	if err != nil {
		return err
	}
	if err := recordTranscriptRoot(ctx, s.ledger, files.root); err != nil {
		return err
	}
	if err := registerTranscriptFiles(s.ledger, files); err != nil {
		return err
	}
	s.transcriptFiles = files
	return nil
}

// Compile-time proof that the adapter satisfies the seam port.
var _ seam.MessageStore = (*Store)(nil)

// LoadTranscript maps the durable role-ordered message rows onto
// seam.TranscriptEntry pairs: the user row of a generation is the entry's
// Input and the assistant row of the same generation is its Response.
//
// SEAM GAP, mirrored from internal/message's own notes: the durable schema
// (schema.go) stores no per-message retry generation, terminal outcome, or
// receipt reference on message rows. MessageGeneration is therefore reported
// as seam.FirstMessageGeneration, Outcome as OutcomeCompleted (only completed
// commits write message rows this wave), and ReceiptID stays empty until a
// later wave joins receipts into the transcript read.
func (s *Store) LoadTranscript(ctx context.Context, conversationID seam.OpaqueID) (seam.Transcript, error) {
	var t Transcript
	var err error
	if s.transcriptFiles != nil {
		t, err = loadTranscriptWithFiles(ctx, s.ledger, string(conversationID), s.transcriptFiles)
	} else {
		t, err = LoadTranscript(ctx, s.ledger, string(conversationID))
	}
	if err != nil {
		return seam.Transcript{}, err
	}
	return transcriptToSeam(t)
}

// EnsureStandingMain forwards to the concrete standing authority.
func (s *Store) EnsureStandingMain(ctx context.Context) (seam.Conversation, error) {
	st, err := EnsureStandingMain(ctx, s.ledger, s.log)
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

	result, err := CommitCompleted(ctx, s.ledger, s.log, CommitRequest{
		ConversationID:     string(res.ConversationID),
		OperationID:        string(res.OperationID),
		CommandID:          string(rec.CommandID),
		ExpectedGeneration: int64(res.ConversationGeneration),
		UserMessage:        Message{MessageID: string(res.MessageID), Content: userContent, WorkingTurns: res.WorkingTurns},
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

// RecordReceipt durably records a non-advancing terminal receipt. The
// operations state enum and the wire outcome enum use the same words, so the
// receipt outcome is also the terminal operation state. The operation
// coordinates ride the receipt's own causal envelope (wave-4 join: the
// receipts table needs an operations row — see RecordReceiptCoordinates).
func (s *Store) RecordReceipt(ctx context.Context, rec seam.Receipt) error {
	receiptJSON, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("conversation: marshal receipt %q: %w", rec.ReceiptID, err)
	}
	return RecordReceipt(ctx, s.ledger, s.log,
		string(rec.OperationID), string(rec.ReceiptID), string(rec.Outcome), receiptJSON, string(rec.Outcome),
		RecordReceiptCoordinates{
			ConversationID: string(rec.Causal.ConversationID),
			CommandID:      string(rec.CommandID),
			MessageID:      string(rec.Causal.MessageID),
		},
		revisionValue(rec.ConfigRevision))
}

// commitError converts this package's typed refusals into the seam's typed
// error contract: a stale generation is the CAS conflict ports.go documents
// (TypedError with CodeCommitConflict), and a busy ledger carries the F01
// amendment-proposal code declared in seam/errors.go for exactly this seam.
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
	var busy *ledger.BusyError
	if errors.As(err, &busy) {
		return seam.TypedError{
			Code: seam.CodeLedgerBusy, Phase: seam.PhaseCommit,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNotApplicable,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
			Message: "operational ledger was busy at receipt-commit time",
			UnderlyingCause: seam.UnderlyingCause{
				Source: "internal/ledger", Type: "ledger_busy", Message: err.Error(),
			},
		}
	}
	return err
}

// decodeContent parses one durable content_json value. A SQL-level "null"
// (what encodeContent stores for absent content) decodes to the empty value.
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

// encodeContent renders canonical content for storage; nil stores JSON null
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
// this package's operations row stores. The configuration authority mints
// integer revisions (internal/config/revision.go); a non-integer or absent
// revision is recorded as 0 rather than failing a durable commit over a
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
