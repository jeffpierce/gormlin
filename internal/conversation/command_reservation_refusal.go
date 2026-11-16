package conversation

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// commandRefusalLogInterval bounds how often a command that keeps being
// refused is logged after its first refusal.
const commandRefusalLogInterval = time.Minute

// commandRefusals counts how often one exact command was refused because an
// earlier owner still holds it. Guarded by pendingCommands.
type commandRefusals struct {
	count  int
	first  time.Time
	logged time.Time
}

// refuse is the decision point for a retry that finds this command still held.
// The first refusal logs a WARN; later ones log at most one line per interval
// with the running count, so a command refused for hours is visible without
// debug logging and its log stays bounded.
func (c *commandClaim) refuse(cause, message string) error {
	now := time.Now()
	pendingCommands.Lock()
	r := &c.refusals
	r.count++
	if r.count == 1 {
		r.first = now
	}
	due := r.count == 1 || now.Sub(r.logged) >= commandRefusalLogInterval
	if due {
		r.logged = now
	}
	count, first, kind, operation, effects := r.count, r.first, c.kind, c.operation, c.effects
	pendingCommands.Unlock()
	if due {
		effect := "this exact command is refused until its earlier attempt settles"
		if cause == "command_effect_uncertain" {
			effect = "this exact command is refused until its original operation is reconciled; every retry of it repeats this refusal"
		}
		slog.Default().Warn("conversation.command.refused", "module", string(seam.ModuleConversation), "decision_point", "command_reservation",
			"command_id", c.id, "owner", kind, "operation_id", operation, "possible_effect", effects, "cause", cause,
			"refusals", count, "refused_for", now.Sub(first).Round(time.Second), "effect", effect)
	}
	return journalError(seam.CodeRouteUnavailable, cause, message)
}
