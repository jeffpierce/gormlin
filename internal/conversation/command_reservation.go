package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	commandOwnerDispatch = "dispatch"
	commandOwnerDecision = "work-decision"
	commandOwnerOrphan   = "orphan-release"
	commandOwnerNative   = "native-abandon"
	commandOwnerChild    = "child-admission"
	maxPendingCommands   = 4096
	// Identity wrappers include bounded host provenance as well as the command;
	// do not shrink the command owner's existing 8 MiB request limit.
	maxCommandIdentityBytes = 2*seam.MaxWorkCommandBytes + 64*1024
)

// Only in-progress commands, and the rare claim kept for a pending work
// decision, live here. A finished command is dropped: its owner (the dispatch
// intent, decision, release or abandon record) is what a resend of the same
// command id meets, so the resend is refused as already sent without a
// permanent claim. No durable command ledger is added.
var pendingCommands = struct {
	sync.Mutex
	entries map[seam.OpaqueID]*commandClaim
}{entries: make(map[seam.OpaqueID]*commandClaim)}

type commandClaim struct {
	id        seam.OpaqueID
	kind      string
	digest    [32]byte
	effects   bool
	uncertain bool
	existing  bool
	operation seam.OpaqueID
	committed bool
	refusals  commandRefusals
	created   time.Time
}

type commandClaimContextKey struct{}

func withCommandClaim(ctx context.Context, claim *commandClaim) context.Context {
	return context.WithValue(ctx, commandClaimContextKey{}, claim)
}

func commandClaimFromContext(ctx context.Context) *commandClaim {
	claim, _ := ctx.Value(commandClaimContextKey{}).(*commandClaim)
	return claim
}

// reserveOwnedCommand acquires before effects. Existing books are inspected
// only after releasing the registry mutex, while this command is reserved.
func reserveOwnedCommand(kind string, id seam.OpaqueID, request any) (*commandClaim, error) {
	if !boundedIdentity(string(id), 512) {
		return nil, journalError(seam.CodeProtocolUnqualified, "command_identity", "An exact command identity is required.")
	}
	encoded, err := json.Marshal(request)
	if err != nil || len(encoded) > maxCommandIdentityBytes {
		return nil, journalError(seam.CodeProtocolUnqualified, "command_bounds", "The command identity cannot be qualified within its size bound.")
	}
	claim := &commandClaim{id: id, kind: kind, digest: sha256.Sum256(encoded), created: time.Now()}
	pendingCommands.Lock()
	if prior := pendingCommands.entries[id]; prior != nil {
		priorKind, priorDigest, uncertain, operation := prior.kind, prior.digest, prior.uncertain, prior.operation
		pendingCommands.Unlock()
		compatibleWork := (kind == commandOwnerDecision && priorKind == commandOwnerDispatch) || (kind == commandOwnerDispatch && priorKind == commandOwnerDecision)
		if (priorKind != kind && !compatibleWork) || priorDigest != claim.digest {
			return nil, journalError(seam.CodeConversationActionConflict, "command_identity_conflict", "This command belongs to a different request or action.")
		}
		if compatibleWork && operation != "" {
			return nil, unsettledWorkAdmission(operation, fmt.Errorf("the original work command is still settling"))
		}
		if uncertain {
			return nil, prior.refuse("command_effect_uncertain", "This message was already sent; it was not sent again.")
		}
		return nil, prior.refuse("command_in_progress", "This exact command is still in progress. Retry after it settles.")
	}
	evicted, entries := evictOldestUncertainLocked()
	pendingCommands.entries[id] = claim
	pendingCommands.Unlock()
	if evicted != nil {
		slog.Default().Warn("conversation.command.claim_evicted", "module", string(seam.ModuleConversation), "decision_point", "command_reservation",
			"command_id", evicted.id, "owner", evicted.kind, "operation_id", evicted.operation, "held_for", time.Since(evicted.created).Round(time.Second),
			"entries", entries, "limit", maxPendingCommands,
			"effect", "the oldest kept claim is dropped to make room; a resend of that command id still meets its owner record")
	}
	owners := existingCommandOwners(id)
	if len(owners) > 0 && owners[0] != kind && !((kind == commandOwnerDispatch && owners[0] == commandOwnerDecision) || (kind == commandOwnerDecision && owners[0] == commandOwnerDispatch)) {
		claim.finish(true)
		return nil, journalError(seam.CodeConversationActionConflict, "command_identity_conflict", "This command belongs to a different action.")
	}
	claim.existing = len(owners) > 0
	return claim, nil
}

func (c *commandClaim) markPossibleEffect() {
	if c == nil {
		return
	}
	pendingCommands.Lock()
	if pendingCommands.entries[c.id] == c {
		c.effects = true
	}
	pendingCommands.Unlock()
}

// markPossibleEffectFor records the operation that owns the effect and that
// the effect may have happened. The claim is already ours; binding records it.
func (c *commandClaim) markPossibleEffectFor(operation seam.OpaqueID) error {
	if c == nil || operation == "" {
		return fmt.Errorf("a command operation is required")
	}
	pendingCommands.Lock()
	c.operation = operation
	c.effects = true
	pendingCommands.Unlock()
	return nil
}

func (c *commandClaim) MarkPossibleEffect(operation seam.OpaqueID) error {
	return c.markPossibleEffectFor(operation)
}

// BindOperation records the operation that owns the claim without asserting
// that it has acted.
func (c *commandClaim) BindOperation(operation seam.OpaqueID) error {
	if c == nil || operation == "" {
		return fmt.Errorf("a command operation is required")
	}
	pendingCommands.Lock()
	c.operation = operation
	pendingCommands.Unlock()
	return nil
}

// EffectState is a process-local panic diagnostic, never a durable absence
// proof. A missing, changed or mismatched claim is explicitly unknown.
func (c *commandClaim) EffectState(operation seam.OpaqueID) string {
	if c == nil || operation == "" {
		return "unknown"
	}
	pendingCommands.Lock()
	defer pendingCommands.Unlock()
	if pendingCommands.entries[c.id] != c || c.operation != operation {
		return "unknown"
	}
	if c.effects {
		return "possible_effect"
	}
	return "no_effect"
}

// Finish does not discard a potentially effective attempt merely because an
// ingress reported completion: an existing owner must actually retain it.
func (c *commandClaim) Finish(completed bool) {
	pendingCommands.Lock()
	committed := c.committed
	pendingCommands.Unlock()
	completed = completed || committed
	if completed {
		owners := existingCommandOwners(c.id)
		if len(owners) != 1 || (owners[0] != c.kind && !(c.kind == commandOwnerDispatch && owners[0] == commandOwnerDecision)) {
			completed = false
		}
	}
	c.finish(completed)
}

func (c *commandClaim) markCommitted() {
	pendingCommands.Lock()
	if pendingCommands.entries[c.id] == c {
		c.committed = true
	}
	pendingCommands.Unlock()
}

// resumeOwnedCommand resumes the kept claim for a command id and kind. The
// retry's own request and operation are not compared: the claim is the one the
// earlier attempt left, and it is resumed to finish that attempt's decision.
func resumeOwnedCommand(kind string, id seam.OpaqueID, _ any, _ seam.OpaqueID) (*commandClaim, error) {
	pendingCommands.Lock()
	defer pendingCommands.Unlock()
	claim := pendingCommands.entries[id]
	if claim == nil || claim.kind != kind {
		return nil, fmt.Errorf("the command reservation for this id is not held")
	}
	if !claim.uncertain {
		return nil, journalError(seam.CodeRouteUnavailable, "command_in_progress", "This exact command is still in progress.")
	}
	claim.uncertain = false
	return claim, nil
}

// existingCommandOwners examines in-process owners without touching files or
// calling external code. Multiple owners are damaged evidence, not absence.
func existingCommandOwners(id seam.OpaqueID) []string {
	owners := make([]string, 0, 2)
	journal.mu.Lock()
	for _, in := range journal.intents {
		if in.CommandID == string(id) {
			owners = append(owners, commandOwnerDispatch)
		}
	}
	journal.mu.Unlock()
	work.mu.Lock()
	if _, ok := work.decided[id]; ok {
		owners = append(owners, commandOwnerDecision)
	}
	work.mu.Unlock()
	orphanMem.mu.Lock()
	if _, ok := orphanMem.releases[id]; ok {
		owners = append(owners, commandOwnerOrphan)
	}
	orphanMem.mu.Unlock()
	live.mu.Lock()
	for _, reply := range live.abandoned {
		if reply.CommandID == id {
			owners = append(owners, commandOwnerNative)
		}
	}
	live.mu.Unlock()
	return owners
}

func requireCommandClaim(ctx context.Context, id seam.OpaqueID) (*commandClaim, error) {
	claim := commandClaimFromContext(ctx)
	if claim == nil || claim.id != id || claim.kind != commandOwnerDispatch {
		return nil, fmt.Errorf("dispatch command reservation is unavailable")
	}
	pendingCommands.Lock()
	valid := pendingCommands.entries[id] == claim && !claim.uncertain
	pendingCommands.Unlock()
	if !valid {
		return nil, fmt.Errorf("dispatch command reservation is no longer active")
	}
	return claim, nil
}

// requireWorkCommandClaim returns the reservation this call already holds in
// its context. The work command was reserved before entering; the app does not
// re-qualify its own claim.
func requireWorkCommandClaim(ctx context.Context, _ seam.WorkDispatchCommand, _ seam.WorkProducerIdentity) (*commandClaim, error) {
	claim := commandClaimFromContext(ctx)
	if claim == nil {
		return nil, fmt.Errorf("the work command reservation is unavailable")
	}
	return claim, nil
}
