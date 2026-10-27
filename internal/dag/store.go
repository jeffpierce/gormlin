package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	producerKind     = "dag.run"
	producerRevision = int64(1)
	maxTasks         = 32
	maxEdges         = 256
	maxAttempts      = 8
	maxLogs          = 1000
	maxRecentLogs    = 100
	maxPage          = 100
)

type StoreConfig struct {
	Ledger           *ledger.Ledger
	Conversations    *conversation.Store
	Configuration    *config.Authority
	Lifetime         context.Context
	Logger           *slog.Logger
	WorkerWaiting    func(seam.OpaqueID, string) bool
	Objects          *objects.Store
	ResolveWorkspace WorkspaceResolver
}

type Store struct {
	ledger           *ledger.Ledger
	conversations    *conversation.Store
	configuration    *config.Authority
	lifetime         context.Context
	log              *slog.Logger
	workerWaiting    func(seam.OpaqueID, string) bool
	objects          *objects.Store
	resolveWorkspace WorkspaceResolver
	mu               sync.Mutex // guards reg
	reg              registry
	admit            sync.Mutex // one child admission at a time
}

type CancelWork struct {
	CommandID    seam.OpaqueID
	RunID        seam.OpaqueID
	TaskID       seam.OpaqueID
	AttemptID    seam.OpaqueID
	WorkOriginID seam.OpaqueID
}

func NewStore(c StoreConfig) (*Store, error) {
	if c.Ledger == nil || c.Conversations == nil || c.Configuration == nil {
		return nil, errors.New("dag: ledger, conversation store, and configuration are required")
	}
	if c.Lifetime == nil {
		c.Lifetime = context.Background()
	}
	if err := c.Lifetime.Err(); err != nil {
		return nil, err
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	c.Conversations.SetWorkBindingValidator(c.Configuration.ValidateWorkBinding)
	c.Conversations.SetWorkRouteModelValidators(c.Configuration.ValidateWorkRouteModel, c.Configuration.ValidateWorkRouteModelDispatch)
	return &Store{ledger: c.Ledger, conversations: c.Conversations, configuration: c.Configuration, lifetime: c.Lifetime, log: c.Logger, workerWaiting: c.WorkerWaiting, objects: c.Objects, resolveWorkspace: c.ResolveWorkspace}, nil
}

func digest(v any) (string, []byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", nil, err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), b, nil
}
func rawDigest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func now() string               { return time.Now().UTC().Format(time.RFC3339Nano) }

func typed(code seam.Code, phase seam.Phase, typ, msg string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: msg, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: typ}}
}
func invalid(typ, msg string) error {
	return typed(seam.CodeDAGInvalid, seam.PhaseValidation, typ, msg)
}
func conflict(typ, msg string) error {
	return typed(seam.CodeDAGConflict, seam.PhaseValidation, typ, msg)
}
func held(typ, msg string) error { return typed(seam.CodeDAGHeld, seam.PhaseValidation, typ, msg) }

func (s *Store) OpenWorkProducer(ctx, lifetime context.Context, runID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	var id seam.WorkProducerIdentity
	var principal, agent, conv, def string
	if err := s.read(runID, func(r *runDoc) error {
		if rawDigest(r.Definition) != r.DefinitionDigest {
			return invalid("definition_digest", "DAG run definition digest is invalid")
		}
		principal, agent, conv, def = r.Principal, string(r.Parent.StandingAgentID), string(r.Parent.ConversationID), r.DefinitionDigest
		return nil
	}); err != nil {
		return nil, id, err
	}
	live, err := s.conversations.ReadConversationCoordinateTx(ctx, nil, seam.OpaqueID(conv))
	if err != nil {
		return nil, id, err
	}
	if string(live.StandingAgentID) != agent {
		return nil, id, invalid("producer_parent_scope", "DAG run parent authority no longer matches")
	}
	id = seam.WorkProducerIdentity{Kind: producerKind, ResourceID: runID, PrincipalID: seam.OpaqueID(principal), StandingAgentID: seam.OpaqueID(agent), ConversationID: seam.OpaqueID(conv)}
	validator := func(ctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, rev int64) error {
		if rev != producerRevision || got != id {
			return invalid("producer_revision", "DAG producer revision is immutable")
		}
		return s.read(runID, func(r *runDoc) error {
			if rawDigest(r.Definition) != r.DefinitionDigest || r.DefinitionDigest != def || r.Principal != string(got.PrincipalID) ||
				r.Parent.StandingAgentID != got.StandingAgentID || r.Parent.ConversationID != got.ConversationID {
				return invalid("producer_identity", "DAG run producer identity changed")
			}
			return nil
		})
	}
	if lifetime == nil {
		lifetime = s.lifetime
	}
	p, err := s.conversations.NewWorkProducer(lifetime, id, validator)
	return p, id, err
}

var _ seam.DAGControl = (*Store)(nil)
