package conversation

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) History(ctx context.Context, actor seam.LiveControlActor, query seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	if !boundedIdentity(string(actor.PrincipalID), 512) {
		return nil, admissionProtocol("live_control_principal", "The live-control history principal is invalid.")
	}
	if !boundedIdentity(string(query.OperationID), 512) || (query.UsageAttemptID != "" && !boundedIdentity(string(query.UsageAttemptID), 512)) {
		return nil, admissionProtocol("live_control_history_target", "The control history operation is invalid.")
	}
	limit := query.Limit
	if limit <= 0 || limit > seam.LiveControlMaxHistory {
		limit = seam.LiveControlMaxHistory
	}
	if err := validateLiveControlActorReadTx(ctx, nil, actor); err != nil {
		return nil, err
	}
	f := s.flight()
	f.mu.Lock()
	var commands []seam.LiveControlCommand
	for _, rec := range f.live {
		c := rec.cmd
		if rec.principal != actor.PrincipalID || c.Target.OperationID != query.OperationID ||
			(query.UsageAttemptID != "" && c.Target.UsageAttemptID != query.UsageAttemptID) {
			continue
		}
		commands = append(commands, c)
	}
	f.mu.Unlock()
	sort.Slice(commands, func(i, j int) bool { return commands[i].UpdatedAt.After(commands[j].UpdatedAt) })
	out := make([]seam.LiveControlReceipt, 0, limit)
	for _, c := range commands {
		result := seam.LiveControlResult{State: c.State, Target: c.Target}
		if c.Result != nil {
			result = *c.Result
		}
		out = append(out, seam.LiveControlReceipt{OperationID: c.OperationID, TraceID: c.TraceID, ReceiptID: c.ReceiptID, CommandID: c.CommandID,
			Action: c.Action, State: result.State, Digest: c.Digest, Text: c.Text, Waiter: c.Waiter, Target: c.Target, Result: result,
			CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, FinishedAt: result.FinishedAt})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}
