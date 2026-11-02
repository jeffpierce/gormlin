package seam

import "context"

// Provider live controls are invocation-scoped capabilities, never recovered
// from a saved home/thread. MessageAuthority supplies the registration hooks.
// Detach belongs to the executor/waiter owner and is not a provider mutation.
type ProviderLiveControlHooks struct {
	Register func(context.Context, ProviderLiveControl) (ProviderLiveControlRegistration, error)
}

type ProviderLiveControlRegistration interface {
	// Publish follows durable provider/usage identity qualification. A stale
	// registration cannot update or remove a successor invocation.
	Publish(context.Context, ProviderLiveState) error
	Close(context.Context, string) error
}

type ProviderLivePhase string

const (
	// ProviderLiveNone is the zero phase: no provider owner has published yet.
	ProviderLiveNone          ProviderLivePhase = ""
	ProviderLivePendingThread ProviderLivePhase = "pending_thread"
	ProviderLivePendingTurn   ProviderLivePhase = "pending_turn"
	ProviderLiveRunning       ProviderLivePhase = "live"
	ProviderLiveStopping      ProviderLivePhase = "stopping"
	ProviderLiveTerminal      ProviderLivePhase = "terminal"
	ProviderLiveFailed        ProviderLivePhase = "failed"
	ProviderLiveUnavailable   ProviderLivePhase = "unavailable"
)

// Snapshot returns a deep immutable copy and performs no I/O. Revision advances
// when native identity, phase or control admission changes. The host separately
// owns boot epoch, registration, accepted authority and control generation.
type ProviderLiveState struct {
	ParticipantID  OpaqueID          `json:"participant_id"`
	Revision       uint64            `json:"revision"`
	Session        ProviderSession   `json:"provider_session"`
	Phase          ProviderLivePhase `json:"phase"`
	CanSteer       bool              `json:"can_steer"`
	CanInterrupt   bool              `json:"can_interrupt"`
	Reason         string            `json:"reason"`
	TerminalStatus string            `json:"terminal_status,omitempty"`
}

type ProviderLiveAction string

const (
	ProviderLiveStop  ProviderLiveAction = "stop"
	ProviderLiveSteer ProviderLiveAction = "steer"
)

type ProviderLiveCommand struct {
	CommandID OpaqueID
	Expected  ProviderLiveState
	Action    ProviderLiveAction
	// Text is private conversation content. Nonblank UTF-8 <=64KiB for Steer;
	// empty for Stop. Never include it in logs or structural error messages.
	Text string
}

// Apply only supplies native same-turn controls. An unsupported capability is
// not a substitute dispatch. MessageAuthority owns any queued boundary fallback.
// BeforeEffect must retain the exact control reservation before an RPC can issue.
// It is invoked outside native locks; native identity is rechecked afterwards.
// Caller cancellation never cancels the target merely by ending this control
// request. Issued effects reconcile under the provider owner's bounded lifetime.
type ProviderLiveControl interface {
	Snapshot() ProviderLiveState
	Apply(context.Context, ProviderLiveCommand, func(context.Context) error) (ProviderLiveResult, error)
}

type ProviderLiveResult struct {
	State            ProviderLiveState `json:"state"`
	Issued           bool              `json:"issued"`
	Acknowledged     bool              `json:"acknowledged"`
	TerminalObserved bool              `json:"terminal_observed"`
	ReturnedTurnID   string            `json:"returned_turn_id,omitempty"`
	TerminalStatus   string            `json:"terminal_status,omitempty"`
	Reason           string            `json:"reason"`
}
