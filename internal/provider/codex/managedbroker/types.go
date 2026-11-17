// Package managedbroker owns exact operation participants in one authenticated
// native process. Credentials remain opaque handles owned by credentialauthority.
package managedbroker

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxParticipants       = 128
	reconcileTimeout      = 30 * time.Second
	interruptTimeout      = 8 * time.Second
	retainedIdentityCache = 4096 // cache only; exact identities remain on disk
)

type Spec struct {
	Home                 *managedhome.Home
	Admission            managedprocess.Admission
	Binding              seam.BindingCoordinate
	RouteModel           *seam.RouteModelCoordinate
	OperationID, TraceID string
	Kind                 managedhome.Purpose
	ThreadID, TurnID     string
	// ObserveLateUsage persists exact original-attempt usage after the stream
	// stops consuming it. The callback must honor its bounded context.
	ObserveLateUsage func(context.Context, managedprocess.Event) error
	RetainedUsage    *UsageRetention
}

type route struct {
	id         seam.OpaqueID
	generation int64
}

type Coordinator struct {
	mu       sync.Mutex
	launcher *managedprocess.Launcher
	log      *slog.Logger
	brokers  map[processKey]*broker
	retired  map[route]bool
	closed   bool
	changed  chan struct{}
}

// All mutable broker/participant fields are protected by Coordinator.mu.
type broker struct {
	owner            *Coordinator
	launcher         *managedprocess.Launcher
	key              processKey
	spec             Spec
	ready, done      chan struct{}
	startupCancel    context.CancelFunc
	process          *managedprocess.Process
	err, closeErr    error
	opening, closing bool
	waiters          int
	servedDispatch   bool // the process ran a turn; it stays for the home's next one (idle.go)
	idleKept         bool
	participants     map[*Participant]bool
	threads          map[string]*Participant
	fences           map[string]bool
	tombstones       map[turnKey]bool
	retentionReaders int
	retentionClosing bool
	retention        *retentionIndex
	retentionErr     error
	retentionVersion uint64
	retentionPending map[retentionKey]*retentionPublication
	eventRouter      *brokerEventRouter
	replayGates      map[string]int
	usageWriters     map[seam.OpaqueID]usageRetentionWriter
	pendingThread    *Participant
	pendingTurns     map[string]*Participant
	early            []managedprocess.Event
	// unowned counts events per thread that no turn of this host started.
	unowned              map[string]int
	callbacks            int
	rejections           chan rejection
	lateOwners           map[turnKey]*lateOwner
	lateQueue            chan lateUsage
	lateDone, eventsDone chan struct{}
	lateCancel           context.CancelFunc
	latePending          int
	lateSealed           bool
	lateErr              error
	threadResources      map[threadResourceKey]io.Closer
}

type turnKey struct{ thread, turn string }

type Participant struct {
	broker                                                                *broker
	spec                                                                  Spec
	id                                                                    seam.OpaqueID
	events                                                                chan managedprocess.Event
	backlog                                                               []managedprocess.Event
	draining                                                              bool
	done, terminal                                                        chan struct{}
	closeDone                                                             chan struct{}
	callSlot                                                              chan struct{}
	closing, released, terminalSeen, turnIssued, threadIssued, doneClosed bool
	compactionIssued, resumed                                             bool // resumed: thread/resume succeeded for thread
	thread, turn                                                          string
	controls, ambiguous                                                   bool
	interruptIssued                                                       bool
	interrupt                                                             *interruptOperation
	live                                                                  liveControlState
	terminalStatus                                                        string
	late                                                                  *lateOwner
	failure, closeErr                                                     error
	callbacks                                                             map[*callback]bool
	closeOnce                                                             sync.Once
}

func New(launcher *managedprocess.Launcher, log *slog.Logger) (*Coordinator, error) {
	if launcher == nil || launcher.Fingerprint() == "" {
		return nil, failure("launcher_missing")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Coordinator{launcher: launcher, log: log, brokers: make(map[processKey]*broker), retired: make(map[route]bool), changed: make(chan struct{})}, nil
}

func (c *Coordinator) signalLocked() { close(c.changed); c.changed = make(chan struct{}) }
func (b *broker) record(p *Participant, state, cause string, extra ...any) {
	attrs := []any{"module", "provider.codex.broker", "receipt", true, "home_id", b.key.affinity.HomeID,
		"route_id", b.key.route.id, "route_generation", b.key.route.generation, "state", state, "cause_type", cause}
	if b.launcher != nil {
		attrs = append(attrs, "executable", b.launcher.Executable(), "launch_fingerprint", b.key.fingerprint)
	}
	if b.process != nil {
		attrs = append(attrs, "pid", b.process.PID())
	}
	if p != nil {
		attrs = append(attrs, "participant_id", p.id, "operation_id", p.spec.OperationID, "trace_id", p.spec.TraceID, "thread_id", p.thread, "turn_id", p.turn)
	}
	attrs = append(attrs, extra...)
	if cause == "ownership_unconfirmed" || state == "failed" || state == "broker_failed" || state == "startup_failed" || state == "semantic_event_rejected" || state == "process_warning" || (cause != "none" && settleState(state)) {
		lvl := slog.LevelWarn
		if state == "startup_failed" || state == "broker_failed" {
			lvl = slog.LevelError
		}
		b.owner.log.Log(context.Background(), lvl, "managed Codex broker state", append(attrs, "effect", "managed Codex turns on this home may fail or be interrupted")...)
	} else {
		b.owner.log.Info("managed Codex broker state", attrs...)
	}
}

// settleState marks lifecycle records whose cause means the stop, interrupt
// or release itself went wrong; any cause other than "none" warns.
func settleState(state string) bool {
	switch state {
	case "closed", "released", "interrupt_reply", "interrupt_settled", "participant_released":
		return true
	}
	return false
}

func failure(cause string) error {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseProvider,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation: seam.PresentationOperatorAttention, Message: failureMessage(cause),
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.broker", Type: cause}}
}

// failureMessage says what happened in words the person reading the chat can
// use. The cause's own name stays on the error for the log.
func failureMessage(cause string) string {
	switch cause {
	case "mutation_reply_unconfirmed", "thread_start_reply_lost":
		return "Codex closed its connection before it answered, so it is not known whether this request took effect. Try again."
	case "thread_owned_or_fenced", "thread_reconciliation_required", "thread_mutation_owned":
		return "This conversation is waiting on an earlier Codex request whose result is not known yet. Try again in a moment."
	case "participant_limit":
		return "Codex is already running as many of this conversation's requests as it allows at once. Try again when one finishes."
	case "turn_start_refused", "thread_start_refused":
		return "Codex refused to start this turn. The log line \"managed Codex broker state\" has its reason."
	}
	return "Codex could not carry out this request (" + strings.ReplaceAll(cause, "_", " ") + "). The log line \"managed Codex broker state\" has the detail."
}
