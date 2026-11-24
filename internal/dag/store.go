package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	producerKind     = seam.DAGRunWorkProducerKind
	producerRevision = int64(1)
	maxAttempts      = 8
	maxLogs          = 1000
	maxRecentLogs    = 100
	maxPage          = 100
)

type StoreConfig struct {
	Homes            *homes.Homes
	Conversations    *conversation.Store
	Configuration    *config.Authority
	Lifetime         context.Context
	Logger           *slog.Logger
	WorkerWaiting    func(seam.OpaqueID, string) bool
	Objects          *objects.Store
	ResolveWorkspace WorkspaceResolver
	Pools            PoolSource // route pools a task may name; nil refuses pool tasks
}

type Store struct {
	homes             *homes.Homes
	conversations     *conversation.Store
	configuration     *config.Authority
	lifetime          context.Context
	log               *slog.Logger
	workerWaiting     func(seam.OpaqueID, string) bool
	objects           *objects.Store
	resolveWorkspace  WorkspaceResolver
	pools             PoolSource
	checkMember       func(context.Context, config.Snapshot, seam.RouteModelCoordinate) (seam.RouteModelCoordinate, error) // test seam
	mu                sync.Mutex                                                                                           // guards reg, goalExecutions and goalStates; held only for in-memory work, never across a run file write
	runLocks          sync.Map                                                                                             // run id -> *sync.Mutex: one writer per run, so a write to one run never blocks another run or any read
	reg               registry
	deletionGuardUses deletionGuardUseBook
	admissionUses     deletionGuardUseBook
	worktreeOfferUses deletionGuardUseBook
	goalExecutions    GoalExecutionReader
	goalStates        GoalStateReader
	activation        sync.Mutex // Stop and executable publication only; never workspace/provisioning
	admit             sync.Mutex // shared gate for background admission and related operations
	admittingRuns     sync.Map   // exact run IDs with an active admission owner
	retryStops        sync.Map   // qualified Stop/Cancel deliveries, ordered by runLock
	offering          sync.Mutex // one worktree offer pass at a time, so a task is offered once
	offerer           seam.WorktreeOfferer
	stall             stallTimers                                                                     // armed checks for admitted attempts that never started (dispatch_stall_timer.go)
	hasRollover       func(seam.OpaqueID) bool                                                        // test seam; nil asks the conversation store
	closeoutOf        func(seam.OpaqueID) (seam.OpaqueID, bool)                                       // test seam; nil asks the conversation store
	acceptedCaller    func(context.Context, seam.LiveControlActor) (seam.Accepted, error)             // test seam; nil asks the conversation store
	spawnParent       func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, bool, error) // test seam; nil asks the conversation store
}

// SetWorktreeOfferer installs review's changeset offer. Review is built after
// the DAG store because it qualifies workers through it.
func (s *Store) SetWorktreeOfferer(o seam.WorktreeOfferer) { s.offerer = o }

type CancelWork struct {
	CommandID    seam.OpaqueID
	RunID        seam.OpaqueID
	TaskID       seam.OpaqueID
	AttemptID    seam.OpaqueID
	WorkOriginID seam.OpaqueID
}

func NewStore(c StoreConfig) (*Store, error) {
	if c.Homes == nil || c.Conversations == nil || c.Configuration == nil {
		return nil, errors.New("dag: homes, conversation store, and configuration are required")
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
	return &Store{homes: c.Homes, conversations: c.Conversations, configuration: c.Configuration, lifetime: c.Lifetime, log: c.Logger, workerWaiting: c.WorkerWaiting, objects: c.Objects, resolveWorkspace: c.ResolveWorkspace, pools: c.Pools}, nil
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
	return s.openWorkProducer(ctx, lifetime, runID, s.admissionRead)
}

// OpenStopProducer uses the active run directly for both producer identity and
// validation. It delegates child authority to the same conversation store.
func (s *Store) OpenStopProducer(ctx, lifetime context.Context, runID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	return s.openWorkProducer(ctx, lifetime, runID, func(ctx context.Context, id seam.OpaqueID, fn func(*runDoc) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		run, _, err := s.exactRun(id)
		if err != nil {
			return err
		}
		return fn(run)
	})
}

func (s *Store) openWorkProducer(ctx, lifetime context.Context, runID seam.OpaqueID, read func(context.Context, seam.OpaqueID, func(*runDoc) error) error) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	var id seam.WorkProducerIdentity
	var principal, agent, conv, def string
	if err := read(ctx, runID, func(r *runDoc) error {
		principal, agent, conv, def = r.Principal, string(r.Parent.StandingAgentID), string(r.Parent.ConversationID), r.DefinitionDigest
		return nil
	}); err != nil {
		return nil, id, err
	}
	live, err := s.conversations.ReadHistoricalConversationCoordinate(ctx, seam.OpaqueID(conv))
	if err != nil {
		return nil, id, err
	}
	if string(live.StandingAgentID) != agent {
		return nil, id, invalid("producer_parent_scope", "DAG run parent authority no longer matches")
	}
	id = seam.WorkProducerIdentity{Kind: producerKind, ResourceID: runID, PrincipalID: seam.OpaqueID(principal), StandingAgentID: seam.OpaqueID(agent), ConversationID: seam.OpaqueID(conv)}
	validator := func(ctx context.Context, got seam.WorkProducerIdentity, rev int64) error {
		if rev != producerRevision || got != id {
			return invalid("producer_revision", "DAG producer revision is immutable")
		}
		return read(ctx, runID, func(r *runDoc) error {
			if r.DefinitionDigest != def ||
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
