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
	Homes                *homes.Homes
	Conversations        *conversation.Store
	Configuration        *config.Authority
	Lifetime             context.Context
	Logger               *slog.Logger
	WorkerWaiting        func(seam.OpaqueID, string) bool
	Objects              *objects.Store
	ResolveWorkspace     WorkspaceResolver
	Pools                PoolSource // route pools a task may name; nil refuses pool tasks
	CaptureOperatorGrant func(context.Context, seam.OperatorGrantSnapshot) (*seam.OperatorGrantSnapshot, error)
	CheckOperatorGrant   func(context.Context, *seam.OperatorGrantSnapshot) error
	ReviewPools          PoolReader // saved pool choices available before the executor is ready
}

type Store struct {
	homes                 *homes.Homes
	conversations         *conversation.Store
	configuration         *config.Authority
	lifetime              context.Context
	log                   *slog.Logger
	workerWaiting         func(seam.OpaqueID, string) bool
	objects               *objects.Store
	resolveWorkspace      WorkspaceResolver
	routePoolsMu          sync.RWMutex
	pools                 PoolSource
	captureOperatorGrant  func(context.Context, seam.OperatorGrantSnapshot) (*seam.OperatorGrantSnapshot, error)
	checkOperatorGrant    func(context.Context, *seam.OperatorGrantSnapshot) error
	savedReviewPools      PoolReader
	checkMember           func(context.Context, config.Snapshot, seam.RouteModelCoordinate) (seam.RouteModelCoordinate, error) // test seam
	mu                    sync.Mutex                                                                                           // guards reg, goalExecutions and goalStates; held only for in-memory work, never across a run file write
	runLocks              sync.Map                                                                                             // run id -> *runLocks: physical writes and final enrollment have separate gates
	reg                   registry
	admissionUses         deletionGuardUseBook
	worktreeOfferUses     deletionGuardUseBook
	goalExecutions        GoalExecutionReader
	goalStates            GoalStateReader
	activation            sync.Mutex                                                // Stop and executable publication only; never workspace/provisioning
	admit                 sync.Mutex                                                // shared gate for background admission and related operations
	admittingRuns         sync.Map                                                  // exact run IDs with an active admission owner
	checkouts             checkoutFence                                             // run creation vs startup-sweep removal of a worker checkout
	offering              sync.Mutex                                                // one worktree offer pass at a time, so a task is offered once
	removeWorktree        func(context.Context, *slog.Logger, string, string) error // injectable only for removal retry regression coverage
	commandJobActivity    seam.CommandJobActivityReader
	worktreeCleanupReview interface {
		CanCleanupWorktree(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, string) (bool, error)
	}
	offerer        seam.WorktreeOfferer
	stall          stallTimers                                                                     // armed checks for admitted attempts that never started (dispatch_stall_timer.go)
	hasRollover    func(seam.OpaqueID) bool                                                        // test seam; nil asks the conversation store
	closeoutOf     func(seam.OpaqueID) (seam.OpaqueID, bool)                                       // test seam; nil asks the conversation store
	acceptedCaller func(context.Context, seam.LiveControlActor) (seam.Accepted, error)             // test seam; nil asks the conversation store
	spawnParent    func(context.Context, seam.OpaqueID) (seam.ConversationCoordinate, bool, error) // test seam; nil asks the conversation store
}

// SetWorktreeOfferer installs review's changeset offer. Review is built after
// the DAG store because it qualifies workers through it.
func (s *Store) SetWorktreeOfferer(o seam.WorktreeOfferer) { s.offerer = o }

func (s *Store) SetCommandJobActivityReader(r seam.CommandJobActivityReader) {
	s.commandJobActivity = r
}
func (s *Store) SetWorktreeCleanupReview(r interface {
	CanCleanupWorktree(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, string) (bool, error)
}) {
	s.worktreeCleanupReview = r
}

type CancelWork struct {
	CommandID    seam.OpaqueID
	RunID        seam.OpaqueID
	TaskID       seam.OpaqueID
	AttemptID    seam.OpaqueID
	WorkOriginID seam.OpaqueID
	stopProducer *stopTargetProducer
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
	return &Store{homes: c.Homes, conversations: c.Conversations, configuration: c.Configuration, lifetime: c.Lifetime, log: c.Logger, workerWaiting: c.WorkerWaiting, objects: c.Objects, resolveWorkspace: c.ResolveWorkspace, pools: c.Pools, savedReviewPools: c.ReviewPools, captureOperatorGrant: c.CaptureOperatorGrant, checkOperatorGrant: c.CheckOperatorGrant}, nil
}

// BindRoutePools installs the full runtime's route pools. A retained Jobs
// read can already be projecting a review hold while this binding happens.
func (s *Store) BindRoutePools(pools PoolSource) {
	s.routePoolsMu.Lock()
	defer s.routePoolsMu.Unlock()
	s.pools = pools
}

func (s *Store) routePools() PoolSource {
	s.routePoolsMu.RLock()
	defer s.routePoolsMu.RUnlock()
	return s.pools
}

func (s *Store) reviewPools() PoolReader {
	if s.savedReviewPools != nil {
		return s.savedReviewPools
	}
	return s.routePools()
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
	return s.openWorkProducer(ctx, lifetime, runID, s.admissionRead, "")
}

// OpenReconcileProducer reads child results for a run. Reconciliation can
// settle retained host state without requiring the parent conversation to keep
// the same standing-agent metadata it had at admission.
func (s *Store) OpenReconcileProducer(ctx, lifetime context.Context, runID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	return s.openWorkProducer(ctx, lifetime, runID, s.admissionRead, "reconcile")
}

func (s *Store) openWorkProducer(ctx, lifetime context.Context, runID seam.OpaqueID, read func(context.Context, seam.OpaqueID, func(*runDoc) error) error, maintenanceAction string) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	var proof runProducerIdentity
	if err := read(ctx, runID, func(r *runDoc) error {
		proof = producerIdentityForRun(r)
		return nil
	}); err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	p, err := s.newWorkProducer(ctx, lifetime, proof, read, maintenanceAction)
	return p, proof.identity, err
}

type runProducerIdentity struct {
	identity   seam.WorkProducerIdentity
	definition string
}

func producerIdentityForRun(r *runDoc) runProducerIdentity {
	return runProducerIdentity{
		identity: seam.WorkProducerIdentity{Kind: producerKind, ResourceID: r.RunID, PrincipalID: seam.OpaqueID(r.Principal),
			StandingAgentID: r.Parent.StandingAgentID, ConversationID: r.Parent.ConversationID},
		definition: r.DefinitionDigest,
	}
}

func (s *Store) newWorkProducer(ctx, lifetime context.Context, proof runProducerIdentity, read func(context.Context, seam.OpaqueID, func(*runDoc) error) error, maintenanceAction string) (*conversation.WorkProducer, error) {
	id := proof.identity
	if maintenanceAction == "" {
		live, err := s.conversations.ReadHistoricalConversationCoordinate(ctx, id.ConversationID)
		if err != nil {
			return nil, err
		}
		if live.StandingAgentID != id.StandingAgentID {
			return nil, invalid("producer_parent_scope", "DAG run parent authority no longer matches")
		}
	} else {
		live, err := s.conversations.ReadHistoricalConversationCoordinate(ctx, id.ConversationID)
		cause := ""
		if err != nil {
			cause = "parent_coordinate_unavailable"
		} else if live.StandingAgentID != id.StandingAgentID {
			cause = "parent_standing_agent_changed"
		}
		if cause != "" {
			s.log.Info("DAG maintenance producer opened with parent scope disagreement", "module", "dag", "receipt", true,
				"run_id", id.ResourceID, "action", maintenanceAction, "cause", cause, "effect", "producer_opened_without_parent_scope_comparison")
		}
	}
	validator := func(ctx context.Context, got seam.WorkProducerIdentity, rev int64) error {
		if rev != producerRevision || got != id {
			return invalid("producer_revision", "DAG producer revision is immutable")
		}
		return read(ctx, id.ResourceID, func(r *runDoc) error {
			if producerIdentityForRun(r) != proof {
				return invalid("producer_identity", "DAG run producer identity changed")
			}
			return nil
		})
	}
	if lifetime == nil {
		lifetime = s.lifetime
	}
	return s.conversations.NewWorkProducer(lifetime, id, validator)
}

var _ seam.DAGControl = (*Store)(nil)
